package main

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCardText(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(rw, `{"name":"Real name","level":"Real level"}`)
	}))
	defer srv.Close()
	host, port := splitHostPort(t, srv.Listener.Addr().String())

	for _, tc := range []struct {
		title, subtitle string
		want, not       []string
	}{
		{"", "", []string{"Real name", "Real level"}, nil},
		{"Family server", "", []string{"Real name", "Family server (x)"}, []string{"Real level"}},
		{"Family server", "Our world", []string{"Our world", "Family server (x)"}, []string{"Real level", "Real name"}},
	} {
		m := &mux{log: slog.New(slog.NewTextHandler(io.Discard, nil)), suffix: " (x)"}
		w := newWorld(m, WorldConfig{Host: host, Port: port, Title: tc.title, Subtitle: tc.subtitle})
		w.refresh()
		card := w.currentCard()
		for _, text := range tc.want {
			if !bytes.Contains(card, []byte(text)) {
				t.Errorf("%q/%q: %q missing from the card %q", tc.title, tc.subtitle, text, card)
			}
		}
		for _, text := range tc.not {
			if bytes.Contains(card, []byte(text)) {
				t.Errorf("%q/%q: %q still on the card %q", tc.title, tc.subtitle, text, card)
			}
		}
	}
}
