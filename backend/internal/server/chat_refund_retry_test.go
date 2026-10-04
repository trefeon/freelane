package server

// LB-7 pin (coordinator ruling (b), 2026-10-04): the refunded-purchase 409
// path retries EXACTLY ONCE even with autoRetry off — keep behavior, pin by
// test. Rationale: the turn was never billed (refund wording), so the single
// retry does not violate spend safety; gating it would change user-visible
// error behavior (a policy change this track forbids). Cost if wrong: one
// extra Acquire+Chat per refunded 409 with the knob off — bounded, never a
// loop. A takeover 409 (live holder, no refund wording) still surfaces
// immediately with exactly one Chat.

import (
	"context"
	"errors"
	"freebuff-proxy/backend/internal/config"
	"freebuff-proxy/backend/internal/pool"
	"freebuff-proxy/backend/internal/runs"
	"freebuff-proxy/backend/internal/upstream"
	"io"
	"log/slog"
	"strings"
	"testing"
)

func refundedSupersededErr() *upstream.SessionSupersededError {
	return &upstream.SessionSupersededError{Status: 409, Body: `{"error":"session_superseded","message":"This model purchase was refunded. Start a new session to try again."}`}
}

func takeoverSupersededErr() *upstream.SessionSupersededError {
	return &upstream.SessionSupersededError{Status: 409, Body: `{"error":"session_superseded","message":"Session was superseded by another client."}`}
}

func TestChatAttemptRefundedRetriesOnceKnobOff(t *testing.T) {
	runA := &runs.Run{RunID: "run-1", TraceSessionID: "trace-1", ClientID: "client-1", AgentID: "agent-1"}
	lease := &pool.Lease{Token: 0, Model: "deepseek/deepseek-v4-flash", AgentID: "agent-1", Run: runA, SessionInstanceID: "inst-1"}
	acquires, chats := 0, 0
	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	s.cfg.Store(&config.Config{})
	backend := &fakeAttemptBackend{
		acquire: func(ctx context.Context, model string) (*pool.Lease, error) {
			acquires++
			return lease, nil
		},
		chat: func(ctx context.Context, l *pool.Lease, opts upstream.ChatOptions, body []byte) (io.ReadCloser, error) {
			chats++
			if chats == 1 {
				return nil, refundedSupersededErr()
			}
			return io.NopCloser(strings.NewReader("ok")), nil
		},
		invalidate: func(l *pool.Lease) {},
		supersede:  func(l *pool.Lease) {},
	}
	up, _, err := s.chatAttempt(context.Background(), "deepseek/deepseek-v4-flash", []byte(`{}`), &chatTraceState{reqID: "req-refund"}, backend, false)
	if err != nil {
		t.Fatalf("refunded 409 (knob off) = %v, want success after exactly one retry", err)
	}
	if up != nil {
		_ = up.Close()
	}
	if chats != 2 {
		t.Errorf("chats = %d, want exactly 2 (one retry, never a loop)", chats)
	}
	if acquires != 2 {
		t.Errorf("acquires = %d, want 2 (retry re-admits on a fresh row)", acquires)
	}
}

func TestChatAttemptTakeoverSurfacesImmediatelyKnobOff(t *testing.T) {
	runA := &runs.Run{RunID: "run-1", TraceSessionID: "trace-1", ClientID: "client-1", AgentID: "agent-1"}
	lease := &pool.Lease{Token: 0, Model: "deepseek/deepseek-v4-flash", AgentID: "agent-1", Run: runA, SessionInstanceID: "inst-1"}
	acquires, chats := 0, 0
	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	s.cfg.Store(&config.Config{})
	backend := &fakeAttemptBackend{
		acquire: func(ctx context.Context, model string) (*pool.Lease, error) {
			acquires++
			return lease, nil
		},
		chat: func(ctx context.Context, l *pool.Lease, opts upstream.ChatOptions, body []byte) (io.ReadCloser, error) {
			chats++
			return nil, takeoverSupersededErr()
		},
		invalidate: func(l *pool.Lease) {},
		supersede:  func(l *pool.Lease) {},
	}
	_, _, err := s.chatAttempt(context.Background(), "deepseek/deepseek-v4-flash", []byte(`{}`), &chatTraceState{reqID: "req-takeover"}, backend, false)
	var sse *upstream.SessionSupersededError
	if !errors.As(err, &sse) {
		t.Fatalf("takeover 409 (knob off) = %v, want SessionSupersededError immediately", err)
	}
	if chats != 1 || acquires != 1 {
		t.Errorf("chats/acquires = %d/%d, want 1/1 (no retry on takeover)", chats, acquires)
	}
}
