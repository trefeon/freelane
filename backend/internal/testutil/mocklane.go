// Package testutil provides scriptable test doubles for the gateway's test
// suites: the OpenAI-shaped keyless-lane upstream (MockLane) and env
// scrubbing helpers for config.Load.
package testutil

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// SSEEvent renders a single OpenAI-style SSE chunk.
func SSEEvent(data string) string { return "data: " + data + "\n\n" }

// MockLane is a scriptable keyless-lane upstream: it answers the OpenAI chat
// shape the lanewire transport posts (single-shot JSON or SSE) on ANY path
// the lane declares, records every request body + header for envelope
// assertions, and supports failure injection (scripted statuses, delayed or
// blocked responses, full handler overrides).
//
// It replaces the retired pooled MockUpstream: the vendor simulation (session
// create/poll, agent runs, token probing) died with the pooled transport
// (docs/decisions/freebuff-removal.md); a lane carries no session and no run,
// only an OpenAI-shaped chat call.
type MockLane struct {
	srv *httptest.Server

	mu sync.Mutex

	// ChatStatus is the status served when no ChatHandler is set; 200 by
	// default. ChatErrorBody is served on ChatStatus >= 400 (a JSON default
	// when empty).
	ChatStatus    int
	ChatBody      string // raw body served on a 200 (SSE frames or JSON)
	ChatErrorBody string // body served on ChatStatus >= 400
	ChatDelay     time.Duration
	ChatBlocks    bool // block until the request context is canceled
	// AbortDetected is set when a blocked/delayed request observed its
	// context canceled (client-disconnect tests).
	AbortDetected atomic.Bool
	// ChatHandler is an optional full override for the request.
	ChatHandler func(w http.ResponseWriter, r *http.Request)

	RecordedChatHeaders []http.Header
	RecordedChatBodies  []string

	requests int
}

// NewLane starts a mock lane server on a loopback listener. Callers must
// Close it.
func NewLane() *MockLane {
	m := &MockLane{}
	m.srv = httptest.NewServer(http.HandlerFunc(m.handle))
	return m
}

// URL returns the mock lane base URL (http://127.0.0.1:port).
func (m *MockLane) URL() string { return m.srv.URL }

// Close shuts the mock lane down.
func (m *MockLane) Close() { m.srv.Close() }

func (m *MockLane) handle(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	m.mu.Lock()
	m.requests++
	m.RecordedChatHeaders = append(m.RecordedChatHeaders, r.Header.Clone())
	m.RecordedChatBodies = append(m.RecordedChatBodies, string(body))
	status, errBody := m.ChatStatus, m.ChatErrorBody
	blocks, delay := m.ChatBlocks, m.ChatDelay
	chatBody := m.ChatBody
	handler := m.ChatHandler
	m.mu.Unlock()

	if handler != nil {
		handler(w, r)
		return
	}

	if status >= 400 {
		if errBody == "" {
			errBody = `{"error":"mock lane error"}`
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, errBody)
		return
	}

	if blocks {
		select {
		case <-r.Context().Done():
			m.AbortDetected.Store(true)
			return
		case <-time.After(30 * time.Second):
			return
		}
	}

	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			m.AbortDetected.Store(true)
			return
		}
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	if chatBody != "" {
		_, _ = io.WriteString(w, chatBody)
	}
}

// BodyContains reports whether any recorded chat body contains substr.
func (m *MockLane) BodyContains(substr string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, b := range m.RecordedChatBodies {
		if strings.Contains(b, substr) {
			return true
		}
	}
	return false
}

// LastChatBody returns the most recently recorded chat request body, or "".
func (m *MockLane) LastChatBody() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.RecordedChatBodies) == 0 {
		return ""
	}
	return m.RecordedChatBodies[len(m.RecordedChatBodies)-1]
}

// RecordedChatBodiesSnapshot returns a locked copy of the recorded chat bodies.
func (m *MockLane) RecordedChatBodiesSnapshot() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.RecordedChatBodies...)
}

// RecordedChatHeadersSnapshot returns a locked copy of the recorded headers.
func (m *MockLane) RecordedChatHeadersSnapshot() []http.Header {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]http.Header, 0, len(m.RecordedChatHeaders))
	for _, h := range m.RecordedChatHeaders {
		out = append(out, h.Clone())
	}
	return out
}

// RequestsSnapshot returns a locked copy of the total-request counter (tests
// assert it stays unchanged while a path must not touch the upstream at all).
func (m *MockLane) RequestsSnapshot() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.requests
}

// RequestCount returns the total number of requests served so far
// (synchronized).
func (m *MockLane) RequestCount() int { return m.RequestsSnapshot() }
