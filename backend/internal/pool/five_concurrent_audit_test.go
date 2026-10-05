package pool

import (
	"context"
	"fmt"
	"freebuff-proxy/backend/internal/config"
	"freebuff-proxy/backend/internal/testutil"
	"strings"
	"testing"
	"time"
)

// TestOmpAuditFiveConcurrentSameSession proves the user-requested shape: 5
// overlapping same-model turns on ONE cli session all finish. The enforcing
// upstream 409s any overlapping wire chat, so all 5 ride the per-account
// turn gate FIFO on one reused session instance: zero collisions, 1 session
// create, 5 STARTs, FINISH exactly once per run with independent bodies.
func TestOmpAuditFiveConcurrentSameSession(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	enforcer := &ompAuditEnforcer{latch: time.Second, delay: 50 * time.Millisecond}
	mock.ChatHandler = enforcer.handler
	p := newTestPoolCfg(t, func(c *config.Config) {
		c.SlotsPerAccount = 5
		c.QueueWait = 30 * time.Second
		c.QueueDepth = 16
	}, mock)

	const n = 5
	leases := make([]*Lease, n)
	runIDs := make([]string, n)
	for i := range leases {
		lease, err := p.Acquire(context.Background(), modelA)
		if err != nil {
			t.Fatal(err)
		}
		leases[i] = lease
		runIDs[i] = lease.Run.RunID
	}
	base := leases[0].SessionInstanceID
	if base == "" {
		t.Fatal("first lease has no session instance")
	}
	for i, lease := range leases {
		if lease.SessionInstanceID != base {
			t.Fatalf("lease %d session %q, want shared %q (one cli session)", i, lease.SessionInstanceID, base)
		}
	}
	seen := map[string]bool{}
	for _, id := range runIDs {
		if seen[id] {
			t.Fatal("two turns share a run id (want distinct per-turn runs)")
		}
		seen[id] = true
	}

	barrier := make(chan struct{})
	errs := make(chan error, n)
	for i := range leases {
		marker := fmt.Sprintf("turn-%d-marker", i)
		go func(idx int, m string) { <-barrier; errs <- ompAuditFullTurn(context.Background(), p, leases[idx], m) }(i, marker)
	}
	close(barrier)
	for range n {
		if err := <-errs; err != nil {
			t.Fatalf("concurrent turn failed: %v (want all 5 served under the gate)", err)
		}
	}

	chats, collisions := enforcer.snapshot()
	if collisions != 0 {
		t.Errorf("upstream collisions = %d, want 0 (gate must serialize the wire)", collisions)
	}
	if chats != n {
		t.Errorf("admitted chats = %d, want %d (all turns served, none swallowed)", chats, n)
	}
	joined := strings.Join(mock.RecordedChatBodiesSnapshot(), "\n")
	for i := range n {
		marker := fmt.Sprintf("turn-%d-marker", i)
		if strings.Count(joined, marker) != 1 {
			t.Errorf("upstream bodies carry %q %d times, want exactly once (independent bodies)", marker, strings.Count(joined, marker))
		}
	}
	if got := mock.SessionCreatesSnapshot(); got != 1 {
		t.Errorf("session creates = %d, want 1 (same session reused, no paid session per turn)", got)
	}
	if got := len(mock.StartedRunsSnapshot()); got != n {
		t.Errorf("started runs = %d, want %d (one START per turn)", got, n)
	}
	eventually(t, "all 5 runs FINISHed", func() bool {
		return len(mock.FinishedRunsSnapshot()) == n
	})
	byRun := ompAuditFinishedByRun(mock)
	for _, runID := range runIDs {
		fin, ok := byRun[runID]
		if !ok {
			t.Errorf("run %s never FINISHed", runID)
			continue
		}
		if len(fin) != 1 {
			t.Errorf("run %s FINISHed %d times, want exactly once", runID, len(fin))
		}
		if fin[0].TotalSteps != 1 {
			t.Errorf("run %s steps = %d, want 1 (per-turn recorded step)", runID, fin[0].TotalSteps)
		}
	}
	ompAuditAssertGateIdle(t, leases[0])
}

// TestOmpAuditSequentialChatsReuseOneSession pins the companion shape:
// sequential same-model turns on one account ride one cli session with no
// re-admission between requests. Each turn takes a fresh lease (fresh run),
// chats, FINISHes and releases; the session outlives every lease, so N
// turns cost exactly 1 session create.
func TestOmpAuditSequentialChatsReuseOneSession(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	enforcer := &ompAuditEnforcer{latch: time.Second, delay: 0}
	mock.ChatHandler = enforcer.handler
	p := newTestPoolCfg(t, func(c *config.Config) {
		c.SlotsPerAccount = 5
		c.QueueWait = 30 * time.Second
		c.QueueDepth = 16
	}, mock)

	const n = 5
	var base string
	for i := range n {
		lease, err := p.Acquire(context.Background(), modelA)
		if err != nil {
			t.Fatal(err)
		}
		if base == "" {
			base = lease.SessionInstanceID
			if base == "" {
				t.Fatal("first lease has no session instance")
			}
		}
		if lease.SessionInstanceID != base {
			t.Fatalf("turn %d session %q, want reused %q (no re-admit between requests)", i, lease.SessionInstanceID, base)
		}
		if err := ompAuditFullTurn(context.Background(), p, lease, fmt.Sprintf("seq-%d-marker", i)); err != nil {
			t.Fatalf("sequential turn %d failed: %v", i, err)
		}
	}
	if got := mock.SessionCreatesSnapshot(); got != 1 {
		t.Errorf("session creates = %d, want 1 (one account, one session, no re-admit)", got)
	}
	if got := len(mock.StartedRunsSnapshot()); got != n {
		t.Errorf("started runs = %d, want %d (one START per turn)", got, n)
	}
	eventually(t, "all 5 runs FINISHed", func() bool {
		return len(mock.FinishedRunsSnapshot()) == n
	})
}
