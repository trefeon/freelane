package dashboard

import (
	"fmt"
	"net/http"
	"sync"
	"time"
)

// eventStreamHub tracks the connected admin SPA clients of the SSE stream
// (GET /admin/api/events). The stream is a keep-alive channel: the hub
// heartbeats every connected client so intermediaries do not drop the
// connection, and future live pushes ride the same broadcast path.
//
// Backpressure: each client channel buffers 4 messages; a client that does
// not drain in time is dropped (single-operator UI — a stalled tab must not
// pin the broadcast loop). The heartbeat loop stops itself when the last
// client disconnects.
type eventStreamHub struct {
	mu      sync.Mutex
	clients map[chan eventMsg]struct{}
	stop    chan struct{}
	stopped bool
}

type eventMsg struct {
	event string
	data  string
}

const (
	eventHeartbeatEvery = 15 * time.Second
	eventClientBuffer   = 4
	eventMaxClients     = 8
)

func newEventStreamHub() *eventStreamHub {
	return &eventStreamHub{clients: make(map[chan eventMsg]struct{})}
}

// broadcastLocked sends msg to every registered client, evicting any whose
// buffer is full (slow/stalled tab). Called with h.mu held by the loop.
func (h *eventStreamHub) broadcastLocked(msg eventMsg) {
	for ch := range h.clients {
		select {
		case ch <- msg:
		default:
			delete(h.clients, ch)
			close(ch)
		}
	}
}

// loop heartbeats while at least one client is connected. It runs on its
// own goroutine (started by subscribe) and stops itself when the last
// client leaves.
func (h *eventStreamHub) loop() {
	heartbeat := time.NewTicker(eventHeartbeatEvery)
	defer heartbeat.Stop()
	for {
		select {
		case <-h.stop:
			return
		case <-heartbeat.C:
			h.mu.Lock()
			h.broadcastLocked(eventMsg{event: "ping"})
			h.mu.Unlock()
		}
	}
}

// subscribe registers a client and returns its message channel plus a
// cancel func. The heartbeat loop starts lazily on the first subscriber and
// stops when the last unsubscribes.
func (h *eventStreamHub) subscribe() (<-chan eventMsg, func()) {
	ch := make(chan eventMsg, eventClientBuffer)
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.clients) >= eventMaxClients {
		// Evict the oldest client (map iteration order is random; any
		// eviction is fine — the evicted tab falls back to polling).
		for old := range h.clients {
			delete(h.clients, old)
			break
		}
	}
	h.clients[ch] = struct{}{}
	if len(h.clients) == 1 {
		h.stop = make(chan struct{})
		h.stopped = false
		go h.loop()
	}
	cancel := func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if _, ok := h.clients[ch]; ok {
			delete(h.clients, ch)
			close(ch)
			if len(h.clients) == 0 && !h.stopped {
				close(h.stop)
				h.stopped = true
			}
		}
	}
	return ch, cancel
}

// HandleEvents serves GET /admin/api/events as a text/event-stream. The
// session cookie gate is applied by the route table (AuthDashboard).
func (d *Dashboard) HandleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, "retry: 3000\n\n")
	flusher.Flush()

	ch, cancel := d.events.subscribe()
	defer cancel()

	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(eventHeartbeatEvery * 2))
	for {
		select {
		case <-r.Context().Done():
			return
		case msg, ok := <-ch:
			if !ok {
				return
			}
			_ = rc.SetWriteDeadline(time.Now().Add(eventHeartbeatEvery * 2))
			if msg.event == "ping" {
				_, _ = fmt.Fprint(w, ": ping\n\n")
			} else {
				_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", msg.event, msg.data)
			}
			flusher.Flush()
		}
	}
}
