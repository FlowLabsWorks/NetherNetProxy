package main

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestStoppedServerIsWithdrawn(t *testing.T) {
	var down atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		if down.Load() {
			rw.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = io.WriteString(rw, `{"level":"SURVIVAL"}`)
	}))
	defer srv.Close()
	host, port := splitHostPort(t, srv.Listener.Addr().String())

	w := newWorld(&mux{log: slog.New(slog.NewTextHandler(io.Discard, nil))}, WorldConfig{Host: host, Port: port})
	w.refresh()
	if w.currentCard() == nil {
		t.Fatal("a running server has no LAN card")
	}

	down.Store(true)
	w.refresh()
	if w.currentCard() == nil {
		t.Fatal("one failed refresh already withdrew the world")
	}
	w.refresh()
	if w.currentCard() != nil {
		t.Fatal("a stopped server is still on the LAN list")
	}

	down.Store(false)
	w.refresh()
	if w.currentCard() == nil {
		t.Fatal("the server came back but is not announced again")
	}
}
