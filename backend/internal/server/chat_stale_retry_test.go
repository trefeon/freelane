package server

// Stale-lease single-retry pins: a zero-contact stale lease (rotation landed
// between Acquire and Chat — common with parallel tool calls in one
// assistant turn) self-heals once with exactly one upstream chat total; a
// double rotation still surfaces 409 after exactly one retry (no loops, no
// storm). Upstream-issued 409s never retry (pinned by
// TestChatAttemptTakeoverSurfacesImmediately + TestChatAttemptRefundedRetriesOnce).

import (
	"context"
	"errors"
	"freebuff-proxy/backend/internal/config"
	"freebuff-proxy/backend/internal/pool"
	"freebuff-proxy/backend/internal/runs"
	"freebuff-proxy/backend/internal/upstream"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
)

func staleLeaseErr(old, cur string) *upstream.SessionSupersededError {
	return &upstream.SessionSupersededError{
		Status: http.StatusConflict,
		Body:   `proxy: lease session "` + old + `" superseded before chat (current "` + cur + `"); no upstream contact`,
	}
}

func TestChatAttemptStaleRetriesOnceThenSucceeds(t *testing.T) {
	runOld := &runs.Run{RunID: "run-old", TraceSessionID: "trace-old", ClientID: "client-1", AgentID: "agent-1"}
	runNew := &runs.Run{RunID: "run-new", TraceSessionID: "trace-new", ClientID: "client-1", AgentID: "agent-1"}
	leaseOld := &pool.Lease{Token: 0, Model: "deepseek/deepseek-v4-flash", AgentID: "agent-1", Run: runOld, SessionInstanceID: "inst-old"}
	leaseNew := &pool.Lease{Token: 0, Model: "deepseek/deepseek-v4-flash", AgentID: "agent-1", Run: runNew, SessionInstanceID: "inst-new"}
	acquires, backendChats, upstreamChats := 0, 0, 0
	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	s.cfg.Store(&config.Config{})
	backend := &fakeAttemptBackend{
		acquire: func(ctx context.Context, model string) (*pool.Lease, error) {
			acquires++
			if acquires == 1 {
				return leaseOld, nil
			}
			return leaseNew, nil
		},
		chat: func(ctx context.Context, l *pool.Lease, opts upstream.ChatOptions, body []byte) (io.ReadCloser, error) {
			backendChats++
			if l.SessionInstanceID == "inst-old" {
				// Zero-contact stale: rotation landed between Acquire and
				// Chat — no upstream call burned, so upstreamChats stays 0.
				return nil, staleLeaseErr("inst-old", "inst-new")
			}
			upstreamChats++
			return io.NopCloser(strings.NewReader("ok")), nil
		},
		invalidate: func(l *pool.Lease) {},
		supersede:  func(l *pool.Lease) {},
	}
	st := &chatTraceState{reqID: "req-stale-retry"}
	up, _, err := s.chatAttempt(context.Background(), "deepseek/deepseek-v4-flash", []byte(`{}`), st, backend)
	if err != nil {
		t.Fatalf("stale-then-fresh = %v, want success after exactly one retry", err)
	}
	if up != nil {
		_ = up.Close()
	}
	if backendChats != 2 {
		t.Errorf("backend chats = %d, want exactly 2 (stale + retry, never a loop)", backendChats)
	}
	if acquires != 2 {
		t.Errorf("acquires = %d, want 2 (retry re-acquires fresh once)", acquires)
	}
	if upstreamChats != 1 {
		t.Errorf("upstream chats = %d, want exactly 1 (stale burned zero contact)", upstreamChats)
	}
	if !st.retried {
		t.Error("st.retried = false, want true (single retry taken)")
	}
	if st.attempts != 2 {
		t.Errorf("st.attempts = %d, want 2", st.attempts)
	}
}

func TestChatAttemptDoubleStaleSurfaces409AfterOneRetry(t *testing.T) {
	runA := &runs.Run{RunID: "run-a", TraceSessionID: "trace-a", ClientID: "client-1", AgentID: "agent-1"}
	runB := &runs.Run{RunID: "run-b", TraceSessionID: "trace-b", ClientID: "client-1", AgentID: "agent-1"}
	leaseA := &pool.Lease{Token: 0, Model: "deepseek/deepseek-v4-flash", AgentID: "agent-1", Run: runA, SessionInstanceID: "inst-a"}
	leaseB := &pool.Lease{Token: 0, Model: "deepseek/deepseek-v4-flash", AgentID: "agent-1", Run: runB, SessionInstanceID: "inst-b"}
	acquires, backendChats, upstreamChats := 0, 0, 0
	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	s.cfg.Store(&config.Config{})
	backend := &fakeAttemptBackend{
		acquire: func(ctx context.Context, model string) (*pool.Lease, error) {
			acquires++
			if acquires == 1 {
				return leaseA, nil
			}
			return leaseB, nil
		},
		chat: func(ctx context.Context, l *pool.Lease, opts upstream.ChatOptions, body []byte) (io.ReadCloser, error) {
			backendChats++
			// Both attempts stale (second rotation landed before the
			// retry's chat): zero upstream contact on both.
			return nil, staleLeaseErr(l.SessionInstanceID, l.SessionInstanceID+"-next")
		},
		invalidate: func(l *pool.Lease) {},
		supersede:  func(l *pool.Lease) {},
	}
	st := &chatTraceState{reqID: "req-double-stale"}
	_, _, err := s.chatAttempt(context.Background(), "deepseek/deepseek-v4-flash", []byte(`{}`), st, backend)
	var sse *upstream.SessionSupersededError
	if !errors.As(err, &sse) {
		t.Fatalf("double stale = %v, want SessionSupersededError 409", err)
	}
	if !pool.IsStaleLease(err) {
		t.Errorf("IsStaleLease(second stale) = false, want true")
	}
	if backendChats != 2 || acquires != 2 {
		t.Errorf("chats/acquires = %d/%d, want 2/2 (exactly one retry, never a loop)", backendChats, acquires)
	}
	if upstreamChats != 0 {
		t.Errorf("upstream chats = %d, want 0 (both stales zero-contact)", upstreamChats)
	}
	if !st.retried {
		t.Error("st.retried = false, want true (one retry taken before surfacing)")
	}
}

func TestChatAttemptStaleDoesNotCatchUpstream409(t *testing.T) {
	// Guard: the stale retry arm keys on the proxy marker only. A vendor
	// takeover 409 must stay IsStaleLease==false so the upstream-409 arm
	// (never retry) is untouched.
	takeover := &upstream.SessionSupersededError{Status: 409, Body: `{"error":"session_superseded","message":"Session was superseded by another client."}`}
	if pool.IsStaleLease(takeover) {
		t.Fatal("IsStaleLease(upstream takeover 409) = true, want false (must NEVER retry)")
	}
	refunded := &upstream.SessionSupersededError{Status: 409, Body: `{"error":"session_superseded","message":"This model purchase was refunded. Start a new session to try again."}`}
	if pool.IsStaleLease(refunded) {
		t.Fatal("IsStaleLease(refunded 409) = true, want false (separate retry arm)")
	}
}
