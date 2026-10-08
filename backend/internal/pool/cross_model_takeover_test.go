package pool

import (
	"context"
	"freebuff-proxy/backend/internal/config"
	"freebuff-proxy/backend/internal/testutil"
	"strings"
	"testing"
	"time"
)

// TestCrossModelTakeoverHonorsIdleWindow pins the takeover rule: an account
// whose live session serves another model may only be taken over once that
// session has sat unused for MODEL_TAKEOVER_IDLE. Upstream keeps one session
// per account, so switching early would thrash the session; with a single
// account the request is refused instead, naming the knob.
func TestCrossModelTakeoverHonorsIdleWindow(t *testing.T) {
	mock := testutil.NewMock()
	t.Cleanup(mock.Close)

	p := newSmartTestPool(t, func(c *config.Config) {
		c.SlotsPerAccount = 1
		c.ModelTakeoverIdle = time.Minute
	}, mock)

	// Account #1 warm on modelA, then mark it "served just now".
	smartWarmLane(t, p, modelA, 0)
	tok := (*p.roster.Load())[0]
	tok.lastOKAt.Store(time.Now().UnixNano())

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Inside the window: refused, and the reason names the knob.
	if _, err := p.Acquire(ctx, modelB); err == nil {
		t.Fatal("Acquire(modelB) inside the idle window = nil error, want refusal (session must not be thrashed)")
	} else if !strings.Contains(err.Error(), "MODEL_TAKEOVER_IDLE") {
		t.Errorf("refusal %q does not name MODEL_TAKEOVER_IDLE", err)
	}
	if got := tok.session.Snapshot().Model; got != modelA {
		t.Fatalf("account #1 session model = %q, want %q untouched", got, modelA)
	}

	// Past the window: the account may be taken over.
	tok.lastOKAt.Store(time.Now().Add(-2 * time.Minute).UnixNano())
	lease, err := p.Acquire(ctx, modelB)
	if err != nil {
		t.Fatalf("Acquire(modelB) past the idle window: %v (want takeover)", err)
	}
	defer p.LeaseRelease(lease)
	if lease.Token != 0 {
		t.Fatalf("lease on account #%d, want #1 (idle account is taken over)", lease.Token+1)
	}
}

// TestCrossModelTakeoverDisabled pins MODEL_TAKEOVER_IDLE=0: an account is
// never taken over for another model, however long it has been idle.
func TestCrossModelTakeoverDisabled(t *testing.T) {
	mock := testutil.NewMock()
	t.Cleanup(mock.Close)

	p := newSmartTestPool(t, func(c *config.Config) {
		c.SlotsPerAccount = 1
		c.ModelTakeoverIdle = 0
	}, mock)

	smartWarmLane(t, p, modelA, 0)
	tok := (*p.roster.Load())[0]
	tok.lastOKAt.Store(time.Now().Add(-24 * time.Hour).UnixNano())

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := p.Acquire(ctx, modelB); err == nil {
		t.Fatal("Acquire(modelB) with MODEL_TAKEOVER_IDLE=0 = nil error, want refusal (takeover disabled)")
	}
	if got := tok.session.Snapshot().Model; got != modelA {
		t.Fatalf("account #1 session model = %q, want %q untouched", got, modelA)
	}
}

// TestCrossModelNeverTakesOverStreamingLane pins the hard rule: an account
// actively streaming a turn is never taken over, even long past the idle
// window and with takeover enabled.
func TestCrossModelNeverTakesOverStreamingLane(t *testing.T) {
	mock := testutil.NewMock()
	t.Cleanup(mock.Close)

	p := newSmartTestPool(t, func(c *config.Config) {
		c.SlotsPerAccount = 2
		c.ModelTakeoverIdle = time.Nanosecond
	}, mock)

	smartWarmLane(t, p, modelA, 0)
	tok := (*p.roster.Load())[0]
	hold, err := p.acquireTurn(context.Background(), tok, tok.session.Snapshot().InstanceID)
	if err != nil {
		t.Fatalf("acquireTurn: %v", err)
	}
	defer p.releaseTurn(tok, hold)
	// Long idle history, but the turn is live right now.
	tok.lastOKAt.Store(time.Now().Add(-24 * time.Hour).UnixNano())

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := p.Acquire(ctx, modelB); err == nil {
		t.Fatal("Acquire(modelB) on a streaming lane = nil error, want refusal (never take over an active account)")
	}
	if got := tok.session.Snapshot().Model; got != modelA {
		t.Fatalf("streaming account session model = %q, want %q untouched", got, modelA)
	}
}
