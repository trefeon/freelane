package pool

import (
	"context"
	"freebuff-proxy/backend/internal/config"
	"freebuff-proxy/backend/internal/testutil"
	"strings"
	"testing"
	"time"
)

// TestCrossModelGateFailsOverFromBusyAccount pins the cross-model invariant
// on the WALK path: account #1 is warm on modelA and mid-turn, account #2 is
// cold, and the request for modelB must land on account #2 with account #1's
// session untouched.
//
// Scope note (deliberate, not an oversight): this exercises scaleoutFrom's
// pre-check, not the admission-funnel gate in admitOnLane. Reproducing the
// funnel bypass needs a PARKED FIFO waiter on a lane that is simultaneously
// full for this model and busy on another — slot keys are per (account,
// model), so a merely busy foreign lane is not "full" and never parks. That
// scenario is not constructed here, so the funnel gate is justified by the
// invariant and code reading, not by a failing test.
func TestCrossModelGateFailsOverFromBusyAccount(t *testing.T) {
	mock0 := testutil.NewMock()
	t.Cleanup(mock0.Close)
	mock1 := testutil.NewMock()
	t.Cleanup(mock1.Close)

	p := newSmartTestPool(t, func(c *config.Config) {
		c.SlotsPerAccount = 1
		c.ModelTakeoverIdle = time.Minute
	}, mock0, mock1)

	smartWarmLane(t, p, modelA, 0)
	tok0 := (*p.roster.Load())[0]
	hold, err := p.acquireTurn(context.Background(), tok0, tok0.session.Snapshot().InstanceID)
	if err != nil {
		t.Fatalf("acquireTurn: %v", err)
	}
	defer p.releaseTurn(tok0, hold)
	tok0.lastOKAt.Store(time.Now().UnixNano())

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	lease, err := p.Acquire(ctx, modelB)
	if err != nil {
		t.Fatalf("Acquire(modelB): %v", err)
	}
	defer p.LeaseRelease(lease)

	if lease.Token == 0 {
		t.Fatalf("modelB granted on the busy modelA account (#1): the queue handoff bypassed the cross-model gate")
	}
	if got := tok0.session.Snapshot().Model; got != modelA {
		t.Fatalf("account #1 session model = %q, want %q untouched", got, modelA)
	}
}

// TestCrossModelGateRefusesWhenNoLaneMayServe is the other half: with a single
// account the request must be REFUSED naming the knob, never granted by
// quietly switching the account's live session. Same scope note as above.
func TestCrossModelGateRefusesWhenNoLaneMayServe(t *testing.T) {
	mock := testutil.NewMock()
	t.Cleanup(mock.Close)

	p := newSmartTestPool(t, func(c *config.Config) {
		c.SlotsPerAccount = 1
		c.ModelTakeoverIdle = time.Minute
	}, mock)

	smartWarmLane(t, p, modelA, 0)
	tok0 := (*p.roster.Load())[0]
	hold, err := p.acquireTurn(context.Background(), tok0, tok0.session.Snapshot().InstanceID)
	if err != nil {
		t.Fatalf("acquireTurn: %v", err)
	}
	defer p.releaseTurn(tok0, hold)
	tok0.lastOKAt.Store(time.Now().UnixNano())

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err = p.Acquire(ctx, modelB)
	if err == nil {
		t.Fatal("Acquire(modelB) on a single busy account = nil, want refusal")
	}
	if !strings.Contains(err.Error(), "MODEL_TAKEOVER_IDLE") {
		t.Errorf("refusal %q does not name MODEL_TAKEOVER_IDLE", err)
	}
	if got := tok0.session.Snapshot().Model; got != modelA {
		t.Fatalf("account #1 session model = %q, want %q untouched", got, modelA)
	}
}
