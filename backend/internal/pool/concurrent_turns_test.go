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

// concurrentTurnsWitness serves overlapping chats on one session instance:
// unlike ompAuditEnforcer it never 409s a collision — it records the peak
// overlap so the knob-on path proves both POSTs shared the wire. The first
// arrival latches until the companion lands, so the overlap is rendezvoused,
// not scheduling luck.
type concurrentTurnsWitness struct {
	mu           sync.Mutex
	inFlight     int
	maxInFlight  int
	chats        int
	latch        time.Duration
	delay        time.Duration
	seq          atomic.Int64
	sampleAtPeak func()
}

func (w *concurrentTurnsWitness) handler(rw http.ResponseWriter, r *http.Request) {
	w.mu.Lock()
	w.inFlight++
	w.chats++
	peak := w.inFlight
	if peak > w.maxInFlight {
		w.maxInFlight = peak
	}
	arrival := w.chats
	sample := w.sampleAtPeak
	w.mu.Unlock()

	defer func() {
		w.mu.Lock()
		w.inFlight--
		w.mu.Unlock()
	}()

	// The second arrival proves the overlap: sample the gate while both
	// turns are inside their upstream POSTs.
	if arrival == 2 && sample != nil {
		sample()
	}

	// Rendezvous latch: the first arrival waits for its companion so both
	// POSTs deterministically share the window. Later arrivals never latch
	// (their own arrival is the proof the window is shared).
	if arrival == 1 && w.latch > 0 {
		deadline := time.Now().Add(w.latch)
		for time.Now().Before(deadline) {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(5 * time.Millisecond):
			}
			w.mu.Lock()
			seen := w.chats
			w.mu.Unlock()
			if seen > arrival {
				break
			}
		}
	}
	if w.delay > 0 {
		select {
		case <-r.Context().Done():
			return
		case <-time.After(w.delay):
		}
	}

	n := w.seq.Add(1)
	rw.Header().Set("Content-Type", "text/event-stream")
	rw.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(rw, testutil.SSEEvent(fmt.Sprintf(`{"id":"chatcmpl-conc-%d","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"conc-resp-%d"},"finish_reason":null}]}`, n, n)))
	_, _ = io.WriteString(rw, testutil.SSEEvent(fmt.Sprintf(`{"id":"chatcmpl-conc-%d","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`, n)))
	_, _ = io.WriteString(rw, "data: [DONE]\n\n")
}

func (w *concurrentTurnsWitness) snapshot() (chats, maxInFlight int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.chats, w.maxInFlight
}

// TestConcurrentTurnsOverlapDispatchesOnSharedInstance is the knob-on proof:
// with CONCURRENT_TURNS=true two overlapping same-model turns on one account
// both POST on the already-open session instance — arrival overlap asserted,
// both bodies independent, one session create, the gate never held.
func TestConcurrentTurnsOverlapDispatchesOnSharedInstance(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	witness := &concurrentTurnsWitness{latch: 5 * time.Second, delay: 100 * time.Millisecond}
	mock.ChatHandler = witness.handler
	p := newTestPoolCfg(t, func(c *config.Config) {
		c.ConcurrentTurns = true
	}, mock)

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

	var gateHeldAtPeak atomic.Bool
	witness.sampleAtPeak = func() {
		leaseA.entry.turn.mu.Lock()
		held, queued := leaseA.entry.turn.holder != nil, len(leaseA.entry.turn.queue)
		leaseA.entry.turn.mu.Unlock()
		if held || queued != 0 {
			gateHeldAtPeak.Store(true)
		}
	}

	barrier := make(chan struct{})
	errs := make(chan error, 2)
	go func() { <-barrier; errs <- ompAuditFullTurn(context.Background(), p, leaseA, "concurrent-alpha") }()
	go func() { <-barrier; errs <- ompAuditFullTurn(context.Background(), p, leaseB, "concurrent-beta") }()
	close(barrier)
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatalf("overlapping turn failed: %v (want both 200 on the shared instance)", err)
		}
	}

	chats, maxInFlight := witness.snapshot()
	if chats != 2 {
		t.Errorf("admitted chats = %d, want 2 (both turns served, none swallowed)", chats)
	}
	if maxInFlight != 2 {
		t.Errorf("peak wire overlap = %d, want 2 (both POSTs shared the window, no serialization)", maxInFlight)
	}
	if gateHeldAtPeak.Load() {
		t.Error("turn gate held while both chats were in flight (knob-on must never take the gate)")
	}
	joined := strings.Join(mock.RecordedChatBodiesSnapshot(), "\n")
	for _, marker := range []string{"concurrent-alpha", "concurrent-beta"} {
		if strings.Count(joined, marker) != 1 {
			t.Errorf("upstream bodies carry %q %d times, want exactly once (independent bodies, zero shared-response)", marker, strings.Count(joined, marker))
		}
	}
	if got := mock.SessionCreatesSnapshot(); got != 1 {
		t.Errorf("session creates = %d, want 1 (same session reused, no paid session per turn)", got)
	}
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
	}
	ompAuditAssertGateIdle(t, leaseA)
}

// TestConcurrentTurnsStaleLeaseFailsFast proves the knob-on path keeps the
// fail-fast: a rotation between Acquire and Chat returns the typed 409
// session_superseded with zero upstream contact, and the fresh session is
// untouched.
func TestConcurrentTurnsStaleLeaseFailsFast(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	mock.ChatBody = testutil.SSEEvent(`{"id":"chatcmpl-fresh","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"fresh"},"finish_reason":"stop"}]}`)
	p := newTestPoolCfg(t, func(c *config.Config) {
		c.ConcurrentTurns = true
	}, mock)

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
		t.Errorf("upstream chats = %d, want 0 (stale fails before contact, even with the knob on)", got)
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
	ompAuditAssertGateIdle(t, fresh)
}
