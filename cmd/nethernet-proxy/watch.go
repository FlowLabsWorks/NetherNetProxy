package main

// Following the config file while running (-watch), for a server list that another program keeps.

import (
	"context"
	"errors"
	"os"
	"time"
)

const watchInterval = time.Second

// fileStamp tells two versions of a file apart. The zero value stands for a missing file.
type fileStamp struct {
	modified time.Time
	size     int64
}

func stampOf(path string) fileStamp {
	info, err := os.Stat(path)
	if err != nil {
		return fileStamp{}
	}
	return fileStamp{info.ModTime(), info.Size()}
}

// freshStamp is stampOf, with a file older than maxAge counted as missing (0: any age). The program
// that keeps the list has to write it again within that time, even unchanged: if it stops, its last
// list says nothing about the servers any more.
func freshStamp(path string, maxAge time.Duration) fileStamp {
	s := stampOf(path)
	if maxAge > 0 && time.Since(s.modified) > maxAge {
		return fileStamp{}
	}
	return s
}

// resolveWatched is resolveConfig for -watch, where a list without servers is not an error: a
// missing file counts as an empty one.
func resolveWatched(path string, servers []string) (Config, error) {
	cfg, err := resolveConfig(path, true, servers)
	if errors.Is(err, os.ErrNotExist) {
		return serverArgs(servers)
	}
	if errors.Is(err, errNoServers) {
		err = nil
	}
	return cfg, err
}

// serverArgs is the configuration without a file: only the servers given with -server. They do
// not age, so they stay announced when the file is missing or too old.
func serverArgs(servers []string) (Config, error) {
	var cfg Config
	for _, s := range servers {
		w, err := parseServerArg(s)
		if err != nil {
			return cfg, err
		}
		cfg.Worlds = append(cfg.Worlds, w)
	}
	err := cfg.normalize()
	if errors.Is(err, errNoServers) {
		err = nil
	}
	return cfg, err
}

// watchConfig applies the server list again whenever the file changes. Polling also notices a
// file that is replaced by a rename. A file that cannot be read changes nothing.
func (m *mux) watchConfig(path string, maxAge time.Duration, last fileStamp, load func() (Config, error)) {
	t := time.NewTicker(watchInterval)
	defer t.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-t.C:
		}
		now := freshStamp(path, maxAge)
		if now == last {
			continue
		}
		last = now
		if maxAge > 0 && now == (fileStamp{}) {
			m.log.Warn("config file is missing or too old, its servers are not announced", "max-age", maxAge)
			m.apply(m.fixed)
			continue
		}
		cfg, err := load()
		if err != nil {
			m.log.Warn("configuration not applied, keeping the current servers", "error", err)
			continue
		}
		m.apply(cfg.Worlds)
	}
}

// apply makes the announced worlds match the list. A world whose entry did not change is left
// alone; a console that is joining a removed one is still sent on.
func (m *mux) apply(list []WorldConfig) {
	m.mu.Lock()
	defer m.mu.Unlock()
	wanted := make(map[WorldConfig]bool, len(list))
	for _, wc := range list {
		wanted[wc] = true
	}
	for id, w := range m.worlds {
		if wanted[w.cfg] {
			delete(wanted, w.cfg)
			continue
		}
		w.stop()
		delete(m.worlds, id)
		w.log.Info("world removed", "id", id)
	}
	for _, wc := range list {
		if !wanted[wc] {
			continue
		}
		w := newWorld(m, wc)
		var ctx context.Context
		ctx, w.stop = context.WithCancel(m.ctx)
		m.worlds[w.id] = w
		go w.refreshLoop(ctx)
	}
}
