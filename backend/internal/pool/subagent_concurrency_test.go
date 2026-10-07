package pool

import (
	"context"
	"freebuff-proxy/backend/internal/config"
	"freebuff-proxy/backend/internal/testutil"
	"testing"
	"time"
)

// TestWarmSessionPrefersIdleAccount verifies that when multiple accounts
// have warm sessions for the requested model, an idle account is preferred over
// one that is currently executing an active wire turn.
func TestWarmSessionPrefersIdleAccount(t *testing.T) {
	mock0 := testutil.NewMock()
	t.Cleanup(mock0.Close)
	mock1 := testutil.NewMock()
	t.Cleanup(mock1.Close)

	p := newSmartTestPool(t, func(c *config.Config) {
		c.SlotsPerAccount = 2
	}, mock0, mock1)

	// Warm both accounts for modelA
	smartWarmLane(t, p, modelA, 0)
	smartWarmLane(t, p, modelA, 1)

	// Simulate Account 0 being busy with an active wire turn
	toks := p.roster.Load()
	tok0 := (*toks)[0]
	hold, err := p.acquireTurn(context.Background(), tok0, tok0.session.Snapshot().InstanceID)
	if err != nil {
		t.Fatalf("acquireTurn on tok0: %v", err)
	}
	defer p.releaseTurn(tok0, hold)

	// Account 1 is warm for modelA and its turn gate is idle
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	lease, err := p.Acquire(ctx, modelA)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	defer p.LeaseRelease(lease)

	// Must grant on Account 1 (idle warm lane) rather than queueing on Account 0
	if lease.Token != 1 {
		t.Fatalf("lease on account #%d, want #2 (idle warm lane must win over busy warm lane)", lease.Token+1)
	}
}

// TestSubagentConcurrencyScalesOutToIdleAccount verifies subagent concurrency:
// When Account 0 has a warm session but is actively executing a turn, and a concurrent
// subagent request arrives for the SAME model, the pool scales out to Account 1
// (admitting modelA on Account 1) so both subagents execute simultaneously.
func TestSubagentConcurrencyScalesOutToIdleAccount(t *testing.T) {
	mock0 := testutil.NewMock()
	t.Cleanup(mock0.Close)
	mock1 := testutil.NewMock()
	t.Cleanup(mock1.Close)

	p := newSmartTestPool(t, func(c *config.Config) {
		c.SlotsPerAccount = 2
		c.ImmediateSpill = true
	}, mock0, mock1)

	// Warm Account 0 for modelA. Account 1 stays cold.
	smartWarmLane(t, p, modelA, 0)

	// Subagent 1 acquires Account 0 and starts an in-flight wire turn
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	lease1, err := p.Acquire(ctx, modelA)
	if err != nil {
		t.Fatalf("lease1 Acquire: %v", err)
	}
	defer p.LeaseRelease(lease1)
	if lease1.Token != 0 {
		t.Fatalf("lease1 on account #%d, want #1", lease1.Token+1)
	}

	toks := p.roster.Load()
	tok0 := (*toks)[0]
	hold, err := p.acquireTurn(ctx, tok0, lease1.SessionInstanceID)
	if err != nil {
		t.Fatalf("acquireTurn: %v", err)
	}
	defer p.releaseTurn(tok0, hold)

	// Subagent 2 arrives concurrently for the SAME model.
	// Since Account 0's turn is busy, and Account 1 is an idle sibling,
	// the pool must scale out to Account 1 instead of serializing on Account 0.
	lease2, err := p.Acquire(ctx, modelA)
	if err != nil {
		t.Fatalf("lease2 Acquire: %v", err)
	}
	defer p.LeaseRelease(lease2)

	if lease2.Token != 1 {
		t.Fatalf("lease2 on account #%d, want #2 (subagent concurrency must scale out to idle sibling)", lease2.Token+1)
	}

	// Verify Account 1 admitted modelA inline
	if got := mock1.SessionCreatesSnapshot(); got != 1 {
		t.Errorf("account #2 session creates = %d, want 1 (opened session for concurrent subagent)", got)
	}
}

// TestWarmSessionReusedWhenIdle verifies that when an account has a warm session
// and is idle, it is reused immediately without touching cold accounts.
func TestWarmSessionReusedWhenIdle(t *testing.T) {
	mock0 := testutil.NewMock()
	t.Cleanup(mock0.Close)
	mock1 := testutil.NewMock()
	t.Cleanup(mock1.Close)

	p := newSmartTestPool(t, nil, mock0, mock1)
	smartWarmLane(t, p, modelA, 0)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	lease, err := p.Acquire(ctx, modelA)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	defer p.LeaseRelease(lease)

	if lease.Token != 0 {
		t.Fatalf("lease on account #%d, want #1 (warm idle session reused)", lease.Token+1)
	}

	// Account 1 was never touched
	if got := mock1.SessionCreatesSnapshot(); got != 0 {
		t.Errorf("account #2 session creates = %d, want 0", got)
	}
}
