package dashboard

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"freelane/backend/internal/config"
)

// TestHandleEventsStreamHeadersAndPing verifies the SSE endpoint sets the
// text/event-stream headers, flushes the retry hint immediately, and keeps
// the request alive as a keep-alive stream (the client sees the retry line
// before any heartbeat).
func TestHandleEventsStreamHeadersAndPing(t *testing.T) {
	cfg := &config.Config{}
	d := New(func() *config.Config { return cfg }, nil, nil)
	ts := httptest.NewServer(http.HandlerFunc(d.HandleEvents))
	defer ts.Close()

	req, err := http.NewRequest(http.MethodGet, ts.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Errorf("Content-Type = %q, want text/event-stream", ct)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("Cache-Control = %q, want no-cache", cc)
	}

	rdr := bufio.NewReader(resp.Body)
	line, err := rdr.ReadString('\n')
	if err != nil {
		t.Fatalf("reading stream: %v", err)
	}
	if !strings.HasPrefix(line, "retry: ") {
		t.Errorf("first stream line = %q, want the retry hint", line)
	}
}

// TestEventStreamHubLifecycle verifies the lazy-start / lazy-stop heartbeat
// loop: zero subscribers = no loop; 1 subscriber = loop starts; unsubscribe
// stops it.
func TestEventStreamHubLifecycle(t *testing.T) {
	d := New(func() *config.Config { return &config.Config{} }, nil, nil)
	h := d.events
	h.mu.Lock()
	if len(h.clients) != 0 || h.stop != nil {
		t.Errorf("hub initial state: %d clients, stop chan %v", len(h.clients), h.stop)
	}
	h.mu.Unlock()

	ch1, cancel1 := h.subscribe()
	if ch1 == nil {
		t.Fatal("subscribe returned nil channel")
	}

	h.mu.Lock()
	if len(h.clients) != 1 || h.stop == nil {
		t.Errorf("hub with 1 sub: %d clients, stop chan %v", len(h.clients), h.stop)
	}
	h.mu.Unlock()

	_, cancel2 := h.subscribe()
	h.mu.Lock()
	if len(h.clients) != 2 {
		t.Errorf("hub with 2 subs: %d clients, want 2", len(h.clients))
	}
	h.mu.Unlock()

	cancel1()
	h.mu.Lock()
	if len(h.clients) != 1 {
		t.Errorf("hub after 1 cancel: %d clients, want 1", len(h.clients))
	}
	h.mu.Unlock()

	cancel2()
	h.mu.Lock()
	if len(h.clients) != 0 || !h.stopped {
		t.Errorf("hub after all canceled: %d clients, stopped=%v (want true)", len(h.clients), h.stopped)
	}
	h.mu.Unlock()
}
