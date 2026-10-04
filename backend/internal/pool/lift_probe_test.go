package pool

// LB-10 regression: the lifted-quarantine liveness probe runs unaccounted —
// up to 15s per lifted lane with no bound against the request's own deadline
// and no contribution to the reported queue wait. Two pins:
//  1. liftProbeTimeout caps the probe at the caller's remaining budget
//     (15s default, less when the ctx deadline is nearer).
//  2. A lifted-lane walk counts the probe dwell in the granted lease's
//     QueueWait, so the telemetry reports the true lane dwell.

import (
	"context"
	"freebuff-proxy/backend/internal/testutil"
	"testing"
	"time"
)

func TestLiftProbeTimeoutCapsAtDeadline(t *testing.T) {
	if got := liftProbeTimeout(context.Background()); got != 15*time.Second {
		t.Errorf("liftProbeTimeout(no deadline) = %v, want 15s", got)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if got := liftProbeTimeout(ctx); got <= 0 || got > 3*time.Second {
		t.Errorf("liftProbeTimeout(3s deadline) = %v, want in (0, 3s]", got)
	}
	// A deadline already past yields no budget (fail over fast). Note:
	// cancel() alone does NOT move the deadline (Deadline reports the
	// original instant), so the past case needs a genuinely past instant.
	past, pastCancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer pastCancel()
	if got := liftProbeTimeout(past); got > 0 {
		t.Errorf("liftProbeTimeout(past deadline) = %v, want <= 0 (fail over fast)", got)
	}
}

func TestLiftedProbeCountsInQueueWait(t *testing.T) {
	mock := testutil.NewMock()
	t.Cleanup(mock.Close)
	p := newSmartTestPool(t, nil, mock)
	smartWarmLane(t, p, modelA, 0)
	// Simulate a just-lifted time-limited quarantine: no quarantine marker
	// (the lane is admissible) but the lift timestamp forces the
	// zero-cost liveness probe before admission.
	toks := p.roster.Load()
	(*toks)[0].quarantineLiftedAt.Store(time.Now().UnixNano())
	before := mock.SessionProbesSnapshot()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	lease, err := p.Acquire(ctx, modelA)
	if err != nil {
		t.Fatalf("acquire on lifted lane: %v", err)
	}
	defer p.LeaseRelease(lease)
	if got := mock.SessionProbesSnapshot(); got <= before {
		t.Fatalf("session probes = %d (before %d): lifted lane skipped the liveness probe", got, before)
	}
	if lease.QueueWait <= 0 {
		t.Errorf("lease QueueWait = %v, want > 0 (lifted-lane probe dwell counted)", lease.QueueWait)
	}
}
