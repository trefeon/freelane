package pool

import (
	"context"
	"errors"
	"fmt"
	"freebuff-proxy/backend/internal/session"
	"freebuff-proxy/backend/internal/testutil"
	"freebuff-proxy/backend/internal/upstream"
	"net/http"
	"testing"
)

// TestIsStaleLeasePinsMarker pins the stale-lease discriminator: true ONLY
// for the turn gate's pre-chat zero-contact 409 (proxy-authored Body
// "superseded before chat ... no upstream contact"), false for every
// upstream-issued 409 and every other error. The engine retries exactly once
// on true and never on false, so a marker leak would either storm takeovers
// or strand parallel-tool-call races as user-visible 409s.
func TestIsStaleLeasePinsMarker(t *testing.T) {
	stale := &upstream.SessionSupersededError{
		Status: http.StatusConflict,
		Body:   `proxy: lease session "inst-old" superseded before chat (current "inst-new"); no upstream contact`,
	}
	upstreamTakeover := &upstream.SessionSupersededError{
		Status: http.StatusConflict,
		Body:   `{"error":"session_superseded","message":"Session was superseded by another client."}`,
	}
	upstreamRefunded := &upstream.SessionSupersededError{
		Status: http.StatusConflict,
		Body:   `{"error":"session_superseded","message":"This model purchase was refunded. Start a new session to try again."}`,
	}
	halfMarker := &upstream.SessionSupersededError{
		Status: http.StatusConflict,
		Body:   `proxy: lease session "x" superseded before chat (current "y")`,
	}

	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"generic", errors.New("boom"), false},
		{"stale", stale, true},
		{"wrapped stale", fmt.Errorf("chat: %w", stale), true},
		{"upstream takeover", upstreamTakeover, false},
		{"upstream refunded", upstreamRefunded, false},
		{"wrapped upstream takeover", fmt.Errorf("chat: %w", upstreamTakeover), false},
		{"half marker", halfMarker, false},
		{"other upstream type", &upstream.UpstreamError{Status: http.StatusBadGateway, Body: "bad"}, false},
	}
	for _, tc := range cases {
		if got := IsStaleLease(tc.err); got != tc.want {
			t.Errorf("IsStaleLease(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestIsStaleLeaseRealGateError ties the marker to the real gate: a
// rotation between Acquire and Chat yields an error IsStaleLease accepts
// with zero upstream contact, while a synthetic upstream 409 stays rejected.
func TestIsStaleLeaseRealGateError(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	p := newTestPool(t, mock)

	stale, err := p.Acquire(context.Background(), modelA)
	if err != nil {
		t.Fatal(err)
	}
	mock.InstanceID = "inst-rotated-stale-marker"
	p.InvalidateLeaseSessionWithReason(stale, session.ReasonSuperseded, http.StatusConflict)
	if _, err := p.Acquire(context.Background(), modelA); err != nil {
		t.Fatal(err)
	}
	opts := upstream.ChatOptions{Model: stale.Model, RunID: stale.Run.RunID, SessionInstanceID: stale.SessionInstanceID}
	_, err = p.Chat(context.Background(), stale, opts, []byte(`{"model":"m","messages":[{"role":"user","content":"stale"}]}`))
	if err == nil {
		t.Fatal("stale chat succeeded, want typed 409 session_superseded")
	}
	if !errors.Is(err, upstream.ErrSessionSuperseded) {
		t.Fatalf("stale chat err = %v, want ErrSessionSuperseded", err)
	}
	if !IsStaleLease(err) {
		t.Errorf("IsStaleLease(real gate stale) = false, want true (Body %q)", err.Error())
	}
	if got := len(mock.RecordedChatHeaders); got != 0 {
		t.Errorf("upstream chats = %d, want 0 (stale fails before contact)", got)
	}
	p.MarkRunFailed(stale)
	p.FinishLeaseRun(context.Background(), stale)
	p.LeaseRelease(stale)

	if IsStaleLease(upstreamTakeoverForMarkerTest()) {
		t.Error("IsStaleLease(upstream 409) = true, want false (must NEVER retry upstream 409s)")
	}
}

func upstreamTakeoverForMarkerTest() error {
	return &upstream.SessionSupersededError{Status: http.StatusConflict, Body: `{"error":"session_superseded"}`}
}
