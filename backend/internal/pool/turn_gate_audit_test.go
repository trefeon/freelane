// turn_gate_audit_test.go — OMP concurrency audit (slice C) regressions.
//
// Hermetic stateful enforcement: the mocks below refuse overlapping wire
// chats on one account with 409 session_superseded (the user-reported ground
// truth for two overlapping same-model OMP clients), while sequential chats
// on one session instance always succeed (paid hourly reuse). Pre-fix these
// tests are red (the collision reaches upstream); with the per-account turn
// gate (turn_gate.go) they are green: the second turn waits on the first
// turn's stream, reusing the same session with no new admission.
//
// Run (coordinator):
//
//	go test ./backend/internal/pool/ -run 'TestOmpAuditTurnGate' -count=1 -race
//
// Red run (without the fix):
//
//	git stash push backend/internal/pool/turn_gate.go backend/internal/pool/pool.go backend/internal/pool/maturity.go
//	go test ./backend/internal/pool/ -run 'TestOmpAuditTurnGateSerializes' -count=1
//	git stash pop
package pool

import (
	"context"
	"errors"
	"fmt"
	"freebuff-proxy/backend/internal/config"
	"freebuff-proxy/backend/internal/session"
	"freebuff-proxy/backend/internal/testutil"
	"freebuff-proxy/backend/internal/upstream"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// ompAuditEnforcer refuses overlapping chats on its account with 409
// session_superseded and serves sequential chats with per-request content.
// The first arrival waits up to latch for a companion so the pre-fix
// collision is deterministic (both POSTs land inside the window), while the
// post-fix run simply pays the latch per serialized chat and records zero
// collisions.
type ompAuditEnforcer struct {
	mu         sync.Mutex
	inFlight   int
	chats      int
	collisions int
	delay      time.Duration
	latch      time.Duration
	seq        atomic.Int64
}

func (e *ompAuditEnforcer) handler(w http.ResponseWriter, r *http.Request) {
	// NOTE: the request body is NOT read here. The mock's handleChat drains
	// it before delegating to ChatHandler, so a re-read always yields "".
	// Per-request bodies are asserted via mock.RecordedChatBodiesSnapshot().
	e.mu.Lock()
	if e.inFlight > 0 {
		e.collisions++
		e.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, `{"error":"session_superseded","message":"Another instance of freebuff has taken over this session. Only one instance per account is allowed."}`)
		return
	}
	e.inFlight++
	e.chats++
	arrival := e.chats
	e.mu.Unlock()

	defer func() {
		e.mu.Lock()
		e.inFlight--
		e.mu.Unlock()
	}()

	// Rendezvous latch: wait briefly for a companion arrival so a colliding
	// second POST is witnessed deterministically instead of by scheduling
	// luck. Serialized (fixed) chats simply out-wait it.
	if e.latch > 0 {
		deadline := time.Now().Add(e.latch)
		for time.Now().Before(deadline) {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(5 * time.Millisecond):
			}
			e.mu.Lock()
			seen := e.chats
			e.mu.Unlock()
			if seen > arrival {
				break
			}
		}
	}
	if e.delay > 0 {
		select {
		case <-r.Context().Done():
			return
		case <-time.After(e.delay):
		}
	}

	n := e.seq.Add(1)
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, testutil.SSEEvent(fmt.Sprintf(`{"id":"chatcmpl-omp-%d","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"turn-resp-%d"},"finish_reason":null}]}`, n, n)))
	_, _ = io.WriteString(w, testutil.SSEEvent(fmt.Sprintf(`{"id":"chatcmpl-omp-%d","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`, n)))
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
}

func (e *ompAuditEnforcer) snapshot() (chats, collisions int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.chats, e.collisions
}

// ompAuditFullTurn runs one engine-faithful turn: chat, close, step, FINISH,
// release. Callers assert the error themselves.
func ompAuditFullTurn(ctx context.Context, p *Pool, lease *Lease, content string) error {
	opts := upstream.ChatOptions{Model: lease.Model, RunID: lease.Run.RunID, SessionInstanceID: lease.SessionInstanceID}
	body := []byte(`{"model":"` + lease.Model + `","messages":[{"role":"user","content":"` + content + `"}]}`)
	rc, err := p.Chat(ctx, lease, opts, body)
	if err != nil {
		return err
	}
	_, _ = io.ReadAll(rc)
	_ = rc.Close()
	p.RecordRunStep(lease, "")
	p.FinishLeaseRun(ctx, lease)
	p.LeaseRelease(lease)
	return nil
}

func ompAuditFinishedByRun(mock *testutil.MockUpstream) map[string][]testutil.FinishedRun {
	out := map[string][]testutil.FinishedRun{}
	for _, f := range mock.FinishedRunsSnapshot() {
		out[f.RunID] = append(out[f.RunID], f)
	}
	return out
}

func ompAuditAssertGateIdle(t *testing.T, lease *Lease) {
	t.Helper()
	if lease == nil || lease.entry == nil {
		t.Fatal("lease has no backing entry")
	}
	lease.entry.turn.mu.Lock()
	holder, queued := lease.entry.turn.holder, len(lease.entry.turn.queue)
	lease.entry.turn.mu.Unlock()
	if holder != nil || queued != 0 {
		t.Errorf("turn gate not drained: holder=%v queued=%d", holder != nil, queued)
	}
}

// TestOmpAuditTurnGateSerializesOverlappingSameModel is the core regression:
// two overlapping same-model turns on one account share one session instance
// and both finish with independent bodies under an enforcing upstream. The
// second turn waits on the first turn's stream — no new admission, no
// replacement of the active session, FINISH exactly once per run.
func TestOmpAuditTurnGateSerializesOverlappingSameModel(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	enforcer := &ompAuditEnforcer{latch: time.Second, delay: 100 * time.Millisecond}
	mock.ChatHandler = enforcer.handler
	p := newTestPool(t, mock)

	leaseA, err := p.Acquire(context.Background(), modelA)
	if err != nil {
		t.Fatal(err)
	}
	leaseB, err := p.Acquire(context.Background(), modelA)
	if err != nil {
		t.Fatal(err)
	}
	if leaseA.SessionInstanceID == "" || leaseB.SessionInstanceID != leaseA.SessionInstanceID {
		t.Fatalf("leases share no session: %q vs %q (want one reused instance)", leaseA.SessionInstanceID, leaseB.SessionInstanceID)
	}
	runA, runB := leaseA.Run.RunID, leaseB.Run.RunID
	if runA == runB {
		t.Fatal("overlapping turns share a run id (want distinct per-turn runs)")
	}

	barrier := make(chan struct{})
	errs := make(chan error, 2)
	go func() { <-barrier; errs <- ompAuditFullTurn(context.Background(), p, leaseA, "alpha-turn") }()
	go func() { <-barrier; errs <- ompAuditFullTurn(context.Background(), p, leaseB, "beta-turn") }()
	close(barrier)
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatalf("overlapping turn failed: %v (want both 200 under the gate)", err)
		}
	}

	chats, collisions := enforcer.snapshot()
	if collisions != 0 {
		t.Errorf("upstream collisions = %d, want 0 (gate must serialize the wire)", collisions)
	}
	if chats != 2 {
		t.Errorf("admitted chats = %d, want 2 (both turns served, none swallowed)", chats)
	}
	// Request bodies come from the mock's locked record: the mock drains the
	// wire body before delegating to the enforcer, so the handler itself
	// cannot re-read them.
	joined := strings.Join(mock.RecordedChatBodiesSnapshot(), "\n")
	for _, marker := range []string{"alpha-turn", "beta-turn"} {
		if strings.Count(joined, marker) != 1 {
			t.Errorf("upstream bodies carry %q %d times, want exactly once (independent bodies)", marker, strings.Count(joined, marker))
		}
	}
	if got := mock.SessionCreatesSnapshot(); got != 1 {
		t.Errorf("session creates = %d, want 1 (same session reused, no paid session per turn)", got)
	}
	// The predecessor drain owns the first turn's FINISH asynchronously: turn
	// B's mint drained runA, so turn A's FinishLeaseRun skips (TurnRun guard)
	// and the drain worker FINISHes it. Poll — a synchronous read races the
	// worker and reports run-0001 as never FINISHed.
	eventually(t, "both runs FINISHed", func() bool {
		return len(mock.FinishedRunsSnapshot()) == 2
	})
	byRun := ompAuditFinishedByRun(mock)
	for _, runID := range []string{runA, runB} {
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
	ompAuditAssertGateIdle(t, leaseA)
}

// TestOmpAuditTurnGateSeparateAccountsIndependent proves the gate is
// per-account: overlapping chats on two eligible accounts proceed
// concurrently and both finish.
func TestOmpAuditTurnGateSeparateAccountsIndependent(t *testing.T) {
	mock0 := testutil.NewMock()
	defer mock0.Close()
	mock1 := testutil.NewMock()
	defer mock1.Close()

	var mu sync.Mutex
	inFlight := map[int]int{}
	crossOverlap := false
	collisions := 0
	handlerFor := func(idx int, mock *testutil.MockUpstream) func(http.ResponseWriter, *http.Request) {
		_ = mock
		return func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			if inFlight[idx] > 0 {
				collisions++
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusConflict)
				_, _ = io.WriteString(w, `{"error":"session_superseded"}`)
				return
			}
			inFlight[idx]++
			for j, n := range inFlight {
				if j != idx && n > 0 {
					crossOverlap = true
				}
			}
			mu.Unlock()
			defer func() {
				mu.Lock()
				inFlight[idx]--
				mu.Unlock()
			}()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(300 * time.Millisecond):
			}
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, testutil.SSEEvent(`{"id":"chatcmpl-x","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":"stop"}]}`))
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
		}
	}
	mock0.ChatHandler = handlerFor(0, mock0)
	mock1.ChatHandler = handlerFor(1, mock1)
	p := newTestPool(t, mock0, mock1)
	lease0, err := p.Acquire(context.Background(), modelA)
	if err != nil {
		t.Fatal(err)
	}
	// Force the second turn onto the other eligible account: with a live
	// warm session the walk would keep both turns on account 1
	// (hot-session-first), so cool account 1 for new admissions. The held
	// lease's own chat path is unaffected by the cooldown.
	p.CooldownToken(0, time.Hour)
	lease1, err := p.Acquire(context.Background(), modelA)
	if err != nil {
		t.Fatal(err)
	}
	if lease1.Token == lease0.Token {
		t.Fatalf("both turns landed on account %d, want separate eligible accounts", lease0.Token+1)
	}
	barrier := make(chan struct{})
	errs := make(chan error, 2)
	go func() { <-barrier; errs <- ompAuditFullTurn(context.Background(), p, lease0, "turn-zero") }()
	go func() { <-barrier; errs <- ompAuditFullTurn(context.Background(), p, lease1, "turn-one") }()
	close(barrier)
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatalf("cross-account turn failed: %v", err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if collisions != 0 {
		t.Errorf("same-account collisions = %d, want 0", collisions)
	}
	if !crossOverlap {
		t.Error("accounts never overlapped on the wire (want concurrent cross-account turns)")
	}
	if got := mock0.SessionCreatesSnapshot(); got != 1 {
		t.Errorf("account 0 creates = %d, want 1", got)
	}
	if got := mock1.SessionCreatesSnapshot(); got != 1 {
		t.Errorf("account 1 creates = %d, want 1", got)
	}
}

// TestOmpAuditTurnGateWaiterCancellation proves a waiter cancelled while
// parked never POSTs upstream, frees its slot/seat, and its run is still
// FINISHed exactly once (cancelled) — while the holder completes normally.
func TestOmpAuditTurnGateWaiterCancellation(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	mock.ChatBody = testutil.SSEEvent(`{"id":"chatcmpl-hold","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"held"},"finish_reason":"stop"}]}`)
	mock.ChatDelay = 800 * time.Millisecond
	p := newTestPool(t, mock)

	leaseH, err := p.Acquire(context.Background(), modelA)
	if err != nil {
		t.Fatal(err)
	}
	holderDone := make(chan error, 1)
	go func() {
		holderDone <- ompAuditFullTurn(context.Background(), p, leaseH, "holder-turn")
	}()
	eventually(t, "holder chat in flight", func() bool {
		// Locked snapshot: the mock appends headers/bodies under its own
		// mutex while the holder streams, so a raw len() read races here.
		return len(mock.RecordedChatBodiesSnapshot()) == 1
	})

	leaseW, err := p.Acquire(context.Background(), modelA)
	if err != nil {
		t.Fatal(err)
	}
	waiterRun := leaseW.Run.RunID
	wctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	opts := upstream.ChatOptions{Model: leaseW.Model, RunID: waiterRun, SessionInstanceID: leaseW.SessionInstanceID}
	_, werr := p.Chat(wctx, leaseW, opts, []byte(`{"model":"m","messages":[{"role":"user","content":"waiter"}]}`))
	if werr == nil || (!errors.Is(werr, context.DeadlineExceeded) && !errors.Is(werr, context.Canceled)) {
		t.Fatalf("waiter chat err = %v, want context cancellation (never POST)", werr)
	}
	if got := len(mock.RecordedChatBodiesSnapshot()); got != 1 {
		t.Errorf("upstream chats = %d, want 1 (cancelled waiter never POSTs)", got)
	}
	// Engine parity for a turn that never reached upstream: abandon so the
	// run is FINISHed as cancelled through the bounded queue.
	p.LeaseAbandon(leaseW)

	if err := <-holderDone; err != nil {
		t.Fatalf("holder turn failed: %v", err)
	}
	eventually(t, "both runs FINISHed", func() bool {
		return len(mock.FinishedRunsSnapshot()) == 2
	})
	byRun := ompAuditFinishedByRun(mock)
	if len(byRun[waiterRun]) != 1 || byRun[waiterRun][0].Status != "cancelled" {
		t.Errorf("waiter run finishes = %+v, want exactly one cancelled", byRun[waiterRun])
	}
	if len(byRun[leaseH.Run.RunID]) != 1 || byRun[leaseH.Run.RunID][0].Status != "completed" {
		t.Errorf("holder run finishes = %+v, want exactly one completed", byRun[leaseH.Run.RunID])
	}
	ompAuditAssertGateIdle(t, leaseH)

	// The gate is free: a follow-up turn proceeds immediately.
	lease3, err := p.Acquire(context.Background(), modelA)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- ompAuditFullTurn(context.Background(), p, lease3, "after-cancel") }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("post-cancel turn failed: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("post-cancel turn did not proceed (gate leaked)")
	}
}

// TestOmpAuditTurnGateStaleLeaseFailsFast proves a rotation between Acquire
// and Chat never burns a doomed upstream 409: the stale lease fails locally
// with the typed superseded error, the fresh session is untouched, and each
// run still FINISHes exactly once.
func TestOmpAuditTurnGateStaleLeaseFailsFast(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	mock.ChatBody = testutil.SSEEvent(`{"id":"chatcmpl-fresh","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"fresh"},"finish_reason":"stop"}]}`)
	p := newTestPool(t, mock)

	stale, err := p.Acquire(context.Background(), modelA)
	if err != nil {
		t.Fatal(err)
	}
	staleRun := stale.Run.RunID

	mock.InstanceID = "inst-rotated-9"
	// Terminal superseded reason (the engine's real 409 path): a generic
	// reason keeps the precious session by design (lifecycle.go keep), so
	// only the terminal reason rotates the row.
	p.InvalidateLeaseSessionWithReason(stale, session.ReasonSuperseded, http.StatusConflict)
	fresh, err := p.Acquire(context.Background(), modelA)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.SessionInstanceID != "inst-rotated-9" {
		t.Fatalf("fresh instance = %q, want the rotated row", fresh.SessionInstanceID)
	}

	opts := upstream.ChatOptions{Model: stale.Model, RunID: staleRun, SessionInstanceID: stale.SessionInstanceID}
	if _, err := p.Chat(context.Background(), stale, opts, []byte(`{"model":"m","messages":[{"role":"user","content":"stale"}]}`)); err == nil {
		t.Fatal("stale chat succeeded, want typed 409 session_superseded")
	} else if !errors.Is(err, upstream.ErrSessionSuperseded) {
		t.Fatalf("stale chat err = %v, want ErrSessionSuperseded", err)
	}
	if got := len(mock.RecordedChatHeaders); got != 0 {
		t.Errorf("upstream chats = %d, want 0 (stale fails before contact)", got)
	}
	// Engine parity for a refused turn: fail the run, FINISH it, release.
	p.MarkRunFailed(stale)
	p.FinishLeaseRun(context.Background(), stale)
	p.LeaseRelease(stale)

	if err := ompAuditFullTurn(context.Background(), p, fresh, "fresh-turn"); err != nil {
		t.Fatalf("fresh turn failed: %v", err)
	}
	if got := len(mock.RecordedChatHeaders); got != 1 {
		t.Errorf("upstream chats = %d, want 1 (fresh only)", got)
	}
	eventually(t, "both runs FINISHed", func() bool {
		return len(mock.FinishedRunsSnapshot()) == 2
	})
	byRun := ompAuditFinishedByRun(mock)
	if len(byRun[staleRun]) != 1 || byRun[staleRun][0].Status != "failed" {
		t.Errorf("stale run finishes = %+v, want exactly one failed", byRun[staleRun])
	}
	if len(byRun[fresh.Run.RunID]) != 1 {
		t.Errorf("fresh run finishes = %+v, want exactly one", byRun[fresh.Run.RunID])
	}
}

// TestOmpAuditTurnGateGraceExpiryReusesSession proves an expired-but-in-grace
// session keeps serving with no new admission: expiry rides the grace drain,
// it never mints a paid session per turn.
func TestOmpAuditTurnGateGraceExpiryReusesSession(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	mock.ExpiresIn = -time.Minute // past expiry, inside the 30m grace drain
	mock.ChatBody = testutil.SSEEvent(`{"id":"chatcmpl-grace","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"grace"},"finish_reason":"stop"}]}`)
	p := newTestPool(t, mock)

	leaseA, err := p.Acquire(context.Background(), modelA)
	if err != nil {
		t.Fatal(err)
	}
	if err := ompAuditFullTurn(context.Background(), p, leaseA, "grace-one"); err != nil {
		t.Fatalf("grace turn one failed: %v", err)
	}
	leaseB, err := p.Acquire(context.Background(), modelA)
	if err != nil {
		t.Fatal(err)
	}
	if leaseB.SessionInstanceID != leaseA.SessionInstanceID {
		t.Errorf("grace re-admitted %q over %q (want the same draining row)", leaseB.SessionInstanceID, leaseA.SessionInstanceID)
	}
	if err := ompAuditFullTurn(context.Background(), p, leaseB, "grace-two"); err != nil {
		t.Fatalf("grace turn two failed: %v", err)
	}
	if got := mock.SessionCreatesSnapshot(); got != 1 {
		t.Errorf("session creates = %d, want 1 (grace rides, no re-admission)", got)
	}
	ompAuditAssertGateIdle(t, leaseB)
}

// TestOmpAuditTurnGateModelSwitchFailsOver proves a request for a second
// model NEVER rotates an account that is already serving the first: the
// switch lands on another pooled account and the in-flight turn is left
// alone.
//
// This test previously asserted the OPPOSITE contract — that the switch
// rotates the account's single seat and the displaced lease then fails fast
// with 409 session_superseded ("no corruption"). That is precisely the
// "hot account is affected" behavior this project was asked to eliminate: the
// displaced turn dies because the session moved out from under it. The seat
// gate already refused to DELETE the old row in that situation; the defect
// was that refresh then admitted anyway. Now the rotation is refused
// outright (session.ErrAccountSessionInUse) and the walk fails over.
func TestOmpAuditTurnGateModelSwitchFailsOver(t *testing.T) {
	mock0 := testutil.NewMock()
	defer mock0.Close()
	mock0.InstanceID = "inst-modelA"
	mock1 := testutil.NewMock()
	defer mock1.Close()
	mock1.InstanceID = "inst-modelB"
	mock0.ChatBody = testutil.SSEEvent(`{"id":"chatcmpl-sw","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"sw"},"finish_reason":"stop"}]}`)
	mock1.ChatBody = mock0.ChatBody
	p := newSmartTestPool(t, func(c *config.Config) { c.SlotsPerAccount = 1 }, mock0, mock1)

	leaseA, err := p.Acquire(context.Background(), modelA)
	if err != nil {
		t.Fatal(err)
	}
	runA := leaseA.Run.RunID

	leaseB, err := p.Acquire(context.Background(), modelB)
	if err != nil {
		t.Fatalf("modelB acquire: %v (must fail over to the idle account, not rotate the busy one)", err)
	}
	if leaseB.Token == leaseA.Token {
		t.Fatalf("modelB landed on account #%d, the one already serving modelA", leaseB.Token+1)
	}
	if leaseA.SessionInstanceID != "inst-modelA" {
		t.Fatalf("displaced account's instance = %q, want inst-modelA untouched", leaseA.SessionInstanceID)
	}

	// The originally-leased turn must still succeed: nothing superseded it.
	if err := ompAuditFullTurn(context.Background(), p, leaseA, "original-turn"); err != nil {
		t.Fatalf("the in-flight model's turn failed after a second-model request: %v", err)
	}
	_ = runA
	p.LeaseRelease(leaseA)
	p.LeaseRelease(leaseB)
}

// TestOmpAuditTurnGateModelSwitchRefusedSingleAccount is the same contract
// with no sibling to fail over to: the request is REFUSED (naming the knob)
// rather than quietly superseding the in-flight turn.
func TestOmpAuditTurnGateModelSwitchRefusedSingleAccount(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	mock.InstanceID = "inst-modelA"
	mock.ChatBody = testutil.SSEEvent(`{"id":"chatcmpl-sw","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"sw"},"finish_reason":"stop"}]}`)
	p := newSmartTestPool(t, func(c *config.Config) {
		c.SlotsPerAccount = 1
		c.ModelTakeoverIdle = time.Minute
	}, mock)

	leaseA, err := p.Acquire(context.Background(), modelA)
	if err != nil {
		t.Fatal(err)
	}
	defer p.LeaseRelease(leaseA)

	if _, err := p.Acquire(context.Background(), modelB); err == nil {
		t.Fatal("modelB acquire on a single busy account succeeded; it must be refused rather than superseding the modelA session")
	}
	if leaseA.SessionInstanceID != "inst-modelA" {
		t.Errorf("instance = %q, want inst-modelA untouched", leaseA.SessionInstanceID)
	}
}
