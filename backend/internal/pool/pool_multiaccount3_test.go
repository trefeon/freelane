package pool

// pool_multiaccount3_test.go — N=3 mock proof for pooled multi-account
// correctness (proxy-side only). Every test builds a 3-token pool backed by
// three independent mock upstreams and proves one acceptance behavior:
//
//  1. admission walks every lane (spill grants land on tokens 0, 1, 2),
//  2. concurrent turns on different accounts never serialize behind each
//     other (turn gate is per-account),
//  3. one dead/quarantined token fails over to healthy capacity (no 502
//     while any lane can serve; a fully-dead pool surfaces the typed
//     refusal, never the generic 502),
//  4. per-token quota/spend isolation (one lane's 429/spend never gates or
//     leaks into another lane),
//  5. the roster exposes N independent rows.
//
// Single-token behavior is untouched: no defaults change, no new knobs.

import (
	"context"
	"errors"
	"freebuff-proxy/backend/internal/config"
	"freebuff-proxy/backend/internal/testutil"
	"freebuff-proxy/backend/internal/upstream"
	"testing"
	"time"
)

// multi3Pool builds the N=3 mock pool with the production slot shape
// (cap 3 per (account, model)) unless the test overrides knobs.
func multi3Pool(t *testing.T, mut func(*config.Config)) (*Pool, []*testutil.MockUpstream) {
	t.Helper()
	mocks := []*testutil.MockUpstream{testutil.NewMock(), testutil.NewMock(), testutil.NewMock()}
	for _, m := range mocks {
		t.Cleanup(m.Close)
	}
	p := newTestPoolCfg(t, func(c *config.Config) {
		c.SlotsPerAccount = 3
		c.QueueWait = 30 * time.Second
		c.QueueDepth = 16
		if mut != nil {
			mut(c)
		}
	}, mocks...)
	return p, mocks
}

// TestMulti3RosterShowsThreeRows pins the roster read path: three pooled
// accounts surface as three independent snapshot rows (plus the pool-wide
// view, the head-of-walk hint, and the probe-status triple).
func TestMulti3RosterShowsThreeRows(t *testing.T) {
	p, _ := multi3Pool(t, nil)

	snaps := p.Snapshot()
	if len(snaps) != 3 {
		t.Fatalf("Snapshot() rows = %d, want 3", len(snaps))
	}
	seen := map[int]bool{}
	for _, s := range snaps {
		if s.Token < 0 || s.Token > 2 {
			t.Errorf("row Token = %d, want 0..2", s.Token)
		}
		seen[s.Token] = true
		if s.Quarantined {
			t.Errorf("row %d quarantined on a fresh pool", s.Token)
		}
		if s.Spend24h != 0 || s.SpendDay != 0 || s.SpendLimited != 0 {
			t.Errorf("row %d spend = %d/%d limited=%d, want zeros on a fresh pool",
				s.Token, s.Spend24h, s.SpendDay, s.SpendLimited)
		}
	}
	if len(seen) != 3 {
		t.Errorf("distinct row Tokens = %v, want {0,1,2}", seen)
	}

	if got := len(p.PoolSnapshot().Tokens); got != 3 {
		t.Errorf("PoolSnapshot().Tokens rows = %d, want 3", got)
	}
	if _, ok := p.NextEligibleForModel(modelA, nil); !ok {
		t.Error("NextEligibleForModel on a fresh 3-token pool: ok = false, want a head-of-walk hint")
	}
	if rows := p.ProbeStatus(time.Now()); len(rows) != 3 {
		t.Errorf("ProbeStatus rows = %d, want 3", len(rows))
	}
}

// TestMulti3DeadTokenFailsOverToHealthy proves failover with one dead
// account: the quarantined lane is skipped without upstream contact and the
// request is served from healthy capacity — never a 502 while any lane can
// serve. Killing every lane surfaces the typed ban refusal, not the generic
// "unable to acquire run" 502.
func TestMulti3DeadTokenFailsOverToHealthy(t *testing.T) {
	p, mocks := multi3Pool(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	mocks[0].SetBan(true)
	first, err := p.Acquire(ctx, modelA)
	if err != nil {
		t.Fatalf("acquire with lane 0 banned: %v (want failover, not 502)", err)
	}
	if first.Token != 1 {
		t.Errorf("failover lease token = %d, want 1 (dead lane 0 skipped)", first.Token)
	}
	p.LeaseRelease(first)

	mocks[1].SetBan(true)
	second, err := p.Acquire(ctx, modelA)
	if err != nil {
		t.Fatalf("acquire with lanes 0-1 banned: %v (want failover to lane 2)", err)
	}
	if second.Token != 2 {
		t.Errorf("failover lease token = %d, want 2 (only healthy lane)", second.Token)
	}
	p.LeaseRelease(second)

	mocks[2].SetBan(true)
	_, err = p.Acquire(ctx, modelA)
	if err == nil {
		t.Fatal("acquire with all 3 lanes banned succeeded, want the typed refusal")
	}
	var be *upstream.BanError
	if !errors.As(err, &be) {
		t.Errorf("all-dead acquire error = %v, want *upstream.BanError (never a generic 502)", err)
	}
	if got := p.PoolSnapshot().Quarantined; got != 3 {
		t.Errorf("PoolSnapshot().Quarantined = %d, want 3", got)
	}
}

// TestMulti3QuotaIsolationAcrossLanes proves one lane's quota exhaustion
// never gates the others: lane 0's long-window 429 fails over to lane 1,
// the grant lands there with zero error, and the next walk skips lane 0
// with no further upstream contact on it.
func TestMulti3QuotaIsolationAcrossLanes(t *testing.T) {
	p, mocks := multi3Pool(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	mocks[0].SetRateLimit(true) // default window is huge: failover, not same-lane requeue.
	requestsBefore := mocks[0].RequestsSnapshot()
	lease, err := p.Acquire(ctx, modelA)
	if err != nil {
		t.Fatalf("acquire with lane 0 quota-exhausted: %v (want failover, not 429)", err)
	}
	if lease.Token != 1 {
		t.Errorf("failover lease token = %d, want 1 (exhausted lane 0 skipped)", lease.Token)
	}
	p.LeaseRelease(lease)
	contacted := mocks[0].RequestsSnapshot()
	if contacted <= requestsBefore {
		t.Errorf("lane 0 requests = %d, want > %d (one doomed admission attempt, then failover)", contacted, requestsBefore)
	}

	again, err := p.Acquire(ctx, modelA)
	if err != nil {
		t.Fatalf("second acquire: %v", err)
	}
	if again.Token != 1 {
		t.Errorf("second lease token = %d, want 1 (lane 0 still remembered-limited)", again.Token)
	}
	p.LeaseRelease(again)
	if got := mocks[0].RequestsSnapshot(); got != contacted {
		t.Errorf("lane 0 requests after second acquire = %d, want %d (remembered limit: no new contact)", got, contacted)
	}
	if got := mocks[1].SessionCreatesSnapshot(); got != 1 {
		t.Errorf("lane 1 session creates = %d, want 1 (one shared session, no admission storm)", got)
	}
}

// TestMulti3SpillGrantsEveryLaneWithIsolatedSpend proves the spill walk
// visits every lane (tokens 0, 1, 2 in strict index order) and that spend
// recorded through each lease lands on exactly that lane's ledger.
func TestMulti3SpillGrantsEveryLaneWithIsolatedSpend(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode: pool spill lane excluded; run `go test ./backend/...` for the full tier")
	}
	p, _ := multi3Pool(t, func(c *config.Config) {
		c.SlotsPerAccount = 1
		c.QueueWait = 300 * time.Millisecond
		c.QueueDepth = 16
	})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var leases []*Lease
	for i := range 3 {
		l, err := p.Acquire(ctx, modelA)
		if err != nil {
			t.Fatalf("acquire %d: %v", i, err)
		}
		leases = append(leases, l)
	}
	for i, l := range leases {
		if l.Token != i {
			t.Errorf("lease %d token = %d, want %d (strict index spill order)", i, l.Token, i)
		}
	}
	// Lanes 1-2 paid a full QUEUE_WAIT park on lane 0 before spilling.
	for i, l := range leases[1:] {
		if l.QueueWait <= 0 {
			t.Errorf("lease %d QueueWait = %v, want >0 (spilled past full lanes)", i+1, l.QueueWait)
		}
	}

	p.RecordSpend(leases[0], 100)
	p.RecordSpend(leases[1], 200)
	p.RecordSpend(leases[2], 300)
	snaps := p.Snapshot()
	if len(snaps) != 3 {
		t.Fatalf("Snapshot() rows = %d, want 3", len(snaps))
	}
	for i, want := range []int64{100, 200, 300} {
		if snaps[i].Spend24h != want || snaps[i].SpendDay != want {
			t.Errorf("row %d spend24h/day = %d/%d, want %d/%d (per-lane isolation)",
				i, snaps[i].Spend24h, snaps[i].SpendDay, want, want)
		}
	}
	for _, l := range leases {
		p.LeaseRelease(l)
	}
}

// TestMulti3ConcurrentTurnsNeverCrossAccounts proves the turn gate is
// per-account: a slow 3s chat on lane 0 never delays a chat on lane 1.
// A global gate would park the second chat for the full 3s.
func TestMulti3ConcurrentTurnsNeverCrossAccounts(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode: timing-sensitive cross-account gate proof excluded")
	}
	p, mocks := multi3Pool(t, func(c *config.Config) {
		c.SlotsPerAccount = 1
		c.QueueWait = 500 * time.Millisecond
		c.QueueDepth = 16
	})
	mocks[0].ChatDelay = 3 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	l0, err := p.Acquire(ctx, modelA)
	if err != nil {
		t.Fatalf("lane 0 acquire: %v", err)
	}
	defer p.LeaseRelease(l0)
	l1, err := p.Acquire(ctx, modelA)
	if err != nil {
		t.Fatalf("lane 1 acquire: %v", err)
	}
	defer p.LeaseRelease(l1)
	if l0.Token != 0 || l1.Token != 1 {
		t.Fatalf("lease tokens = %d/%d, want 0/1", l0.Token, l1.Token)
	}

	chatBody := func(l *Lease) (upstream.ChatOptions, []byte) {
		opts := upstream.ChatOptions{Model: modelA, RunID: l.Run.RunID, SessionInstanceID: l.SessionInstanceID}
		return opts, []byte(`{"model":"` + modelA + `","messages":[{"role":"user","content":"ping"}]}`)
	}
	slowOpts, slowBody := chatBody(l0)
	slowDone := make(chan error, 1)
	go func() {
		rc, err := p.Chat(ctx, l0, slowOpts, slowBody)
		if err != nil {
			slowDone <- err
			return
		}
		slowDone <- rc.Close()
	}()
	// Let the slow chat take lane 0's wire before racing lane 1.
	time.Sleep(200 * time.Millisecond)

	fastOpts, fastBody := chatBody(l1)
	start := time.Now()
	rc, err := p.Chat(ctx, l1, fastOpts, fastBody)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("lane 1 chat while lane 0 busy: %v (want success, no cross-account gate)", err)
	}
	if err := rc.Close(); err != nil {
		t.Fatalf("lane 1 body close: %v", err)
	}
	if elapsed >= 2*time.Second {
		t.Errorf("lane 1 chat took %v while lane 0 held a 3s turn, want <2s (per-account gate)", elapsed)
	}
	if err := <-slowDone; err != nil {
		t.Errorf("lane 0 slow chat: %v", err)
	}
}
