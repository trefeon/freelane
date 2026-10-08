package pool

import (
	"context"
	"freebuff-proxy/backend/internal/config"
	"freebuff-proxy/backend/internal/testutil"
	"testing"
	"time"
)

// TestCrossModelScalesOutToIdleSibling pins the two-model case: account 0 is
// warm AND actively executing a turn on modelA; a request for a DIFFERENT model
// (modelB) must be served by admitting modelB on an idle sibling account, NOT by
// disturbing account 0's in-flight modelA session.
//
// This is the multi-model analogue of TestSubagentConcurrencyScalesOutToIdleAccount
// (which covers the same-model case). Both must hold with DEFAULT config: a user
// running two different models at once must not have the hot account's session
// rotated out from under it, and must not be made to queue behind it either.
func TestCrossModelScalesOutToIdleSibling(t *testing.T) {
	mock0 := testutil.NewMock()
	t.Cleanup(mock0.Close)
	mock1 := testutil.NewMock()
	t.Cleanup(mock1.Close)

	// Default shape: one live turn per account, no ImmediateSpill/least_busy.
	p := newSmartTestPool(t, func(c *config.Config) {
		c.SlotsPerAccount = 1
	}, mock0, mock1)

	// Account 0 holds a warm session for modelA; account 1 stays cold.
	smartWarmLane(t, p, modelA, 0)

	// Simulate account 0 mid-turn on modelA (seat + turn held).
	toks := p.roster.Load()
	tok0 := (*toks)[0]
	hold, err := p.acquireTurn(context.Background(), tok0, tok0.session.Snapshot().InstanceID)
	if err != nil {
		t.Fatalf("acquireTurn on tok0: %v", err)
	}
	defer p.releaseTurn(tok0, hold)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	lease, err := p.Acquire(ctx, modelB)
	if err != nil {
		t.Fatalf("Acquire(modelB): %v (want admission on idle sibling account 1)", err)
	}
	defer p.LeaseRelease(lease)

	if lease.Token != 1 {
		t.Fatalf("modelB lease on account #%d, want #2: a request for a different model must scale out to an idle sibling, never disturb the busy account's session", lease.Token+1)
	}

	// The hot account's session must still be modelA.
	if got := tok0.session.Snapshot().Model; got != modelA {
		t.Fatalf("account #1 session model = %q, want %q untouched (hot account must not be rotated)", got, modelA)
	}
}
