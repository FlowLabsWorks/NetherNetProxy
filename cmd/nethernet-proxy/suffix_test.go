package main

import (
	"bytes"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func TestSuffixOnLANCard(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(rw, `{"level":"SURVIVAL"}`)
	}))
	defer srv.Close()
	host, portText, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil {
		t.Fatal(err)
	}

	m := &mux{log: slog.New(slog.NewTextHandler(io.Discard, nil)), suffix: " (on proxy)"}
	w := newWorld(m, WorldConfig{Host: host, Port: uint16(port)})
	w.refresh()

	if !bytes.Contains(w.currentCard(), []byte("SURVIVAL (on proxy)")) {
		t.Fatalf("suffix missing from LAN card: %q", w.currentCard())
	}
}
