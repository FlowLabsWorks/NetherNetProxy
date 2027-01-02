// Command nethernet-proxy announces remote NetherNet Bedrock servers as LAN worlds and, when a
// console joins one of them, sends a Transfer packet that makes the console reconnect to the
// real server like to any remote server. The console then authenticates itself against the
// real server with its own Microsoft identity; this proxy never sees or forwards it.
//
// The only third-party code is pion's DTLS and SCTP; LAN discovery, signaling, SDP, ICE-lite,
// data channels and the Bedrock handshake are implemented in this repository.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"hash/fnv"
	"log/slog"
	"net"
	"os"
	ossignal "os/signal"
	"runtime/debug"
	"strconv"
	"sync"
	"syscall"
	"time"
)

// version is set at build time (-ldflags "-X main.version=..."). A binary built with
// "go install ...@v1.2.3" has no such flag; it falls back to the module version Go recorded.
var version = "dev"

func init() {
	if version != "dev" {
		return
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		version = info.Main.Version
	}
}

// dumpPackets logs the packet IDs of every session (debugging).
var dumpPackets bool

func main() {
	configPath := flag.String("config", "config.json", "path to the JSON config (optional when -server is used)")
	var servers stringList
	flag.Var(&servers, "server", "server to announce, as host:port (repeatable; no config file needed)")
	check := flag.Bool("check", false, "ask the configured servers once, print the result and exit")
	verbose := flag.Bool("v", false, "debug logging")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.BoolVar(&dumpPackets, "dump", false, "log the ID and size of every Bedrock packet (debugging)")
	suffix := flag.String("suffix", "", "text appended to every world name in the LAN list (overrides \"suffix\" in the config)")
	watch := flag.Bool("watch", false, "follow changes of the config file; an empty list or a missing file announces none of its servers")
	maxAge := flag.Duration("max-age", 0, "with -watch: do not announce the servers of a config file older than this (0: any age)")
	flag.Parse()
	if *showVersion {
		fmt.Println("NetherNetProxy", version)
		return
	}
	// Which flags were given at all, as opposed to left at their default.
	explicit, suffixSet := false, false
	flag.Visit(func(f *flag.Flag) {
		explicit = explicit || f.Name == "config"
		suffixSet = suffixSet || f.Name == "suffix"
	})

	level := slog.LevelInfo
	if *verbose {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level}))

	load := func() (Config, error) { return resolveConfig(*configPath, explicit, servers) }
	if *watch {
		load = func() (Config, error) { return resolveWatched(*configPath, servers) }
	}
	before := freshStamp(*configPath, *maxAge)
	cfg, err := load()
	if err != nil {
		log.Error("configuration", "error", err)
		os.Exit(1)
	}
	// The flag wins over the file even when empty: -suffix="" switches a configured suffix off.
	if suffixSet {
		cfg.Suffix = *suffix
	}
	if *check {
		os.Exit(checkServers(cfg, os.Stdout))
	}

	ctx, stop := ossignal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	conn, err := net.ListenPacket("udp4", cfg.Bind)
	if err != nil {
		log.Error("listen for LAN discovery", "error", err)
		os.Exit(1)
	}
	m := &mux{conn: conn, log: log, ctx: ctx, peers: map[uint64]peerEntry{}, worlds: map[uint64]*world{}, rel: newReliability(),
		sem: make(chan struct{}, maxNegotiations), suffix: cfg.Suffix}
	go m.pruneLoop()

	if *watch {
		fixed, err := serverArgs(servers)
		if err != nil {
			log.Error("configuration", "error", err)
			os.Exit(1)
		}
		m.fixed = fixed.Worlds
		if *maxAge > 0 && before == (fileStamp{}) {
			cfg.Worlds = m.fixed
		}
	}
	m.apply(cfg.Worlds)
	if *watch {
		go m.watchConfig(*configPath, *maxAge, before, load)
	}
	log.Info("announcing worlds on LAN", "version", version, "bind", cfg.Bind, "worlds", len(cfg.Worlds))
	go m.run()

	<-ctx.Done()
	_ = conn.Close()
}

// mux owns the single UDP discovery socket and routes packets to the worlds.
type mux struct {
	conn net.PacketConn
	log  *slog.Logger
	ctx  context.Context

	mu     sync.RWMutex
	peers  map[uint64]peerEntry // client network ID -> last address
	worlds map[uint64]*world

	rel *reliability

	// fixed are the servers given with -server, announced even without a usable config file (-watch).
	fixed []WorldConfig

	// suffix is appended to the world name on every LAN card.
	suffix string

	// sem bounds simultaneous connection setups; every setup allocates an ICE agent.
	sem chan struct{}
}

const (
	maxNegotiations = 16
	peerTTL         = 15 * time.Minute
)

type peerEntry struct {
	addr net.Addr
	seen time.Time
	// version is the discovery version of the client; above zero it takes reliable signals.
	version uint64
}

// pruneLoop forgets clients that have not been heard from for a while.
func (m *mux) pruneLoop() {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-t.C:
			m.mu.Lock()
			for id, p := range m.peers {
				if time.Since(p.seen) > peerTTL {
					delete(m.peers, id)
				}
			}
			m.mu.Unlock()
		}
	}
}

func (m *mux) run() {
	buf := make([]byte, 65535)
	for {
		n, addr, err := m.conn.ReadFrom(buf)
		if err != nil {
			if m.ctx.Err() == nil {
				m.log.Error("read discovery", "error", err)
			}
			return
		}
		pk, err := openPacket(buf[:n])
		if err != nil {
			continue
		}
		m.mu.RLock()
		_, ours := m.worlds[pk.sender]
		m.mu.RUnlock()
		if ours {
			continue
		}
		m.mu.Lock()
		m.peers[pk.sender] = peerEntry{addr: addr, seen: time.Now(), version: pk.version}
		m.mu.Unlock()

		switch pk.kind {
		case pktRequest:
			m.mu.RLock()
			for _, w := range m.worlds {
				if card := w.currentCard(); card != nil {
					_, _ = m.conn.WriteTo(buildResponse(w.id, card), addr)
				}
			}
			m.mu.RUnlock()
		case pktMessage:
			m.mu.RLock()
			w := m.worlds[pk.recipient]
			m.mu.RUnlock()
			if w != nil && pk.reliable {
				// Acknowledge every copy, handle only the first one.
				_, _ = m.conn.WriteTo(buildAck(w.id, pk.sender, pk.nonce, pk.sequence), addr)
				if !m.rel.first(reliableKey{pk.sender, pk.nonce, pk.sequence}) {
					continue
				}
			}
			if w == nil || pk.data == "" || pk.data == "Ping" {
				continue
			}
			sig, err := parseSignal(pk.data)
			if err != nil {
				m.log.Debug("bad signal", "error", err)
				continue
			}
			w.onSignal(pk.sender, sig)
		case pktAck:
			m.rel.acknowledged(reliableKey{pk.sender, pk.nonce, pk.sequence})
		default:
			m.log.Debug("unknown discovery packet", "kind", pk.kind, "bytes", n, "from", addr.String())
		}
	}
}

type negKey struct{ peer, conn uint64 }

// world is one announced server.
type world struct {
	m     *mux
	cfg   WorldConfig
	id    uint64
	log   *slog.Logger
	nonce string
	stop  context.CancelFunc // ends the refresh loop

	failures int // refreshes that failed in a row; used by the refresh loop only

	mu   sync.Mutex
	card []byte
	negs map[negKey]*negotiation
}

func newWorld(m *mux, cfg WorldConfig) *world {
	h := fnv.New64a()
	_, _ = fmt.Fprintf(h, "%s|%s|%d", cfg.Name, cfg.Host, cfg.Port)
	nonce := make([]byte, 16)
	_, _ = rand.Read(nonce)
	return &world{
		m: m, cfg: cfg, id: h.Sum64() | 1<<62, nonce: hex.EncodeToString(nonce),
		log:  m.log.With("world", cfg.Name),
		negs: map[negKey]*negotiation{},
	}
}

func (w *world) currentCard() []byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.card
}

const (
	refreshInterval = 30 * time.Second
	// retryInterval is the wait after the first failure, so that a stopped server does not stay
	// in the LAN list for another full interval.
	retryInterval = 5 * time.Second
	// maxFailures is how many refreshes in a row may fail before the world is withdrawn. One
	// lost answer does not mean that the server is gone.
	maxFailures = 2
)

func (w *world) refreshLoop(ctx context.Context) {
	for {
		w.refresh()
		wait := refreshInterval
		if w.failures > 0 && w.failures < maxFailures {
			wait = retryInterval
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func (w *world) refresh() {
	url := infoURL(w.cfg)
	info, err := fetchInfo(url)
	if err != nil {
		w.log.Warn("server info unavailable", "url", url, "error", err)
		w.failures++
		if w.failures >= maxFailures {
			w.withdraw()
		}
		return
	}
	w.failures = 0
	if w.cfg.Title != "" {
		info.Level = w.cfg.Title
	}
	if w.cfg.Subtitle != "" {
		info.Name = w.cfg.Subtitle
	}
	card := serverCard{
		Name: info.Name, Version: info.Version, Level: info.Level + w.m.suffix, Nonce: w.nonce,
		Protocol: info.Protocol, Players: info.Players, Max: info.MaxPlayers, GameType: info.GameType,
	}.marshal()
	w.mu.Lock()
	first := w.card == nil
	w.card = card
	w.mu.Unlock()
	if first {
		w.log.Info("world announced", "level", info.Level, "version", info.Version, "id", w.id)
	}
}

// withdraw takes the world off the LAN list until the server answers again.
func (w *world) withdraw() {
	w.mu.Lock()
	announced := w.card != nil
	w.card = nil
	w.mu.Unlock()
	if announced {
		w.log.Info("world withdrawn", "id", w.id)
	}
}

// sendSignal delivers a signaling message to a client over LAN discovery.
func (w *world) sendSignal(peer uint64, s signal) {
	w.m.mu.RLock()
	entry, ok := w.m.peers[peer]
	w.m.mu.RUnlock()
	addr := entry.addr
	if !ok {
		w.log.Debug("no address for peer", "peer", peer)
		return
	}
	text := s.String()
	if len(text) > 1140 {
		w.log.Warn("LAN message exceeds 1140 bytes; clients may drop it", "bytes", len(text), "type", s.typ)
	}
	w.log.Debug("signal out", "type", s.typ, "bytes", len(text))
	if entry.version > 0 {
		w.m.rel.send(w.m.conn, addr, w.id, peer, text)
		return
	}
	_, _ = w.m.conn.WriteTo(buildMessage(w.id, peer, text), addr)
}

// onSignal handles a signaling message addressed to this world.
func (w *world) onSignal(peer uint64, s signal) {
	key := negKey{peer, s.connID}
	w.log.Debug("signal in", "type", s.typ, "bytes", len(s.data))
	switch s.typ {
	case sigOffer:
		select {
		case w.m.sem <- struct{}{}:
		default:
			w.log.Warn("too many simultaneous connection setups, offer dropped", "peer", peer)
			w.sendSignal(peer, signal{typ: sigError, connID: s.connID, data: strconv.Itoa(errCodeCreatePeerConnection)})
			return
		}
		w.mu.Lock()
		if _, dup := w.negs[key]; dup {
			w.mu.Unlock()
			<-w.m.sem
			return
		}
		n := newNegotiation()
		w.negs[key] = n
		w.mu.Unlock()
		go func() {
			defer func() { <-w.m.sem }()
			w.negotiate(s, peer, n, w.transfer)
			w.mu.Lock()
			delete(w.negs, key)
			w.mu.Unlock()
		}()
	case sigCandidate:
		w.mu.Lock()
		n := w.negs[key]
		w.mu.Unlock()
		if n != nil {
			select {
			case n.cands <- s.data:
			default:
			}
		}
	case sigError:
		w.mu.Lock()
		n := w.negs[key]
		w.mu.Unlock()
		if n != nil {
			n.abortOnce.Do(func() { close(n.abort) })
		}
	}
}

func (w *world) transfer(conn *nnConn) {
	target := fmt.Sprintf("%s:%d", w.cfg.Host, w.cfg.Port)
	w.log.Info("console joined, transferring", "remote", conn.RemoteAddr(), "target", target)
	if err := serveTransfer(conn, w.cfg.Host, w.cfg.Port, w.log, dumpPackets); err != nil {
		w.log.Warn("session ended", "error", err)
		return
	}
	w.log.Info("console transferred", "target", target)
}
