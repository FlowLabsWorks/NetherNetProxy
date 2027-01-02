package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestResolveWatched(t *testing.T) {
	file := filepath.Join(t.TempDir(), "config.json")

	cfg, err := resolveWatched(file, nil)
	if err != nil || len(cfg.Worlds) != 0 || cfg.Bind != ":7551" {
		t.Fatalf("missing file: %+v, %v", cfg, err)
	}
	cfg, err = resolveWatched(file, []string{"a.example:1"})
	if err != nil || len(cfg.Worlds) != 1 {
		t.Fatalf("missing file with -server: %+v, %v", cfg, err)
	}
	if err := os.WriteFile(file, []byte(`{"worlds":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if cfg, err = resolveWatched(file, nil); err != nil || len(cfg.Worlds) != 0 {
		t.Fatalf("empty list: %+v, %v", cfg, err)
	}
	if err := os.WriteFile(file, []byte(`{"worlds":[{"port":1}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = resolveWatched(file, nil); err == nil {
		t.Fatal("a server without a host was accepted")
	}
}

func TestWatchConfig(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := &mux{log: slog.New(slog.NewTextHandler(io.Discard, nil)), ctx: ctx, worlds: map[uint64]*world{}}
	file := filepath.Join(t.TempDir(), "config.json")

	// Port 1 on the loopback address refuses at once; no card is needed here.
	replace := func(text string) {
		t.Helper()
		if err := os.WriteFile(file+".new", []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(file+".new", file); err != nil {
			t.Fatal(err)
		}
	}
	announced := func() string {
		m.mu.RLock()
		defer m.mu.RUnlock()
		var names []string
		for _, w := range m.worlds {
			name := w.cfg.Name
			if w.cfg.HTTPS {
				name += "!"
			}
			names = append(names, name)
		}
		sort.Strings(names)
		return strings.Join(names, ",")
	}
	expect := func(want string) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if announced() == want {
				return
			}
		}
		t.Fatalf("announced %q, want %q", announced(), want)
	}
	find := func(name string) *world {
		m.mu.RLock()
		defer m.mu.RUnlock()
		for _, w := range m.worlds {
			if w.cfg.Name == name {
				return w
			}
		}
		return nil
	}

	go m.watchConfig(file, 0, fileStamp{}, func() (Config, error) { return resolveWatched(file, nil) })

	replace(`{"host":"127.0.0.1","worlds":[{"name":"a","port":1},{"name":"b","port":2}]}`)
	expect("a,b")
	a, b := find("a"), find("b")

	replace(`{"host":"127.0.0.1","worlds":[{"name":"a","port":1},{"name":"b","port":2,"https":true},{"name":"c","port":3}]}`)
	expect("a,b!,c")
	if find("a") != a {
		t.Error("an unchanged world was replaced")
	}
	if got := find("b"); got == b || got.id != b.id {
		t.Error("a changed world must be a new one under the same network ID")
	}

	replace(`{"worlds":`)
	time.Sleep(2 * watchInterval)
	expect("a,b!,c")

	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	expect("")
	replace(`{"host":"127.0.0.1","worlds":[{"name":"a","port":1}]}`)
	expect("a")
}

func TestServerArgsStayWithoutFile(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	args := []string{"127.0.0.1:1"}
	fixed, err := serverArgs(args)
	if err != nil {
		t.Fatal(err)
	}
	m := &mux{log: slog.New(slog.NewTextHandler(io.Discard, nil)), ctx: ctx, worlds: map[uint64]*world{}, fixed: fixed.Worlds}
	file := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(file, []byte(`{"worlds":[{"host":"127.0.0.1","port":2}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	expect := func(want int) {
		t.Helper()
		got := -1
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			m.mu.RLock()
			got = len(m.worlds)
			m.mu.RUnlock()
			if got == want {
				return
			}
		}
		t.Fatalf("%d worlds announced, want %d", got, want)
	}
	const maxAge = time.Minute
	go m.watchConfig(file, maxAge, fileStamp{}, func() (Config, error) { return resolveWatched(file, args) })
	expect(2)
	old := time.Now().Add(-2 * maxAge)
	if err := os.Chtimes(file, old, old); err != nil {
		t.Fatal(err)
	}
	expect(1)
	now := time.Now()
	if err := os.Chtimes(file, now, now); err != nil {
		t.Fatal(err)
	}
	expect(2)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	expect(1)
}

func TestOldListAnnouncesNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := &mux{log: slog.New(slog.NewTextHandler(io.Discard, nil)), ctx: ctx, worlds: map[uint64]*world{}}
	file := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(file, []byte(`{"worlds":[{"host":"127.0.0.1","port":1}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	const maxAge = time.Minute
	expect := func(want int) {
		t.Helper()
		got := -1
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			m.mu.RLock()
			got = len(m.worlds)
			m.mu.RUnlock()
			if got == want {
				return
			}
		}
		t.Fatalf("%d worlds announced, want %d", got, want)
	}
	go m.watchConfig(file, maxAge, fileStamp{}, func() (Config, error) { return resolveWatched(file, nil) })
	expect(1)
	old := time.Now().Add(-2 * maxAge)
	if err := os.Chtimes(file, old, old); err != nil {
		t.Fatal(err)
	}
	expect(0)
	now := time.Now()
	if err := os.Chtimes(file, now, now); err != nil {
		t.Fatal(err)
	}
	expect(1)
}
