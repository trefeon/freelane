// slot_ledger.go — MASQ slot ledger: live-turn slot semaphore, keyed per
// (account, model).
//
// SLOTS_PER_ACCOUNT (default 2; 0 = unlimited) is a hard wall per
// (account, model) on live turns: a lease is granted only while the token
// holds fewer live turns for that model than the cap; LeaseRelease/
// LeaseAbandon returns the slot. One account may hold 2 turns of model A
// and 2 turns of model B at the same time — lanes for different models
// never share counters. QUEUE_WAIT (default 30s) deadline and the
// QUEUE_DEPTH (default 16) cap. Overflow and timeout return the typed
// queue-exhausted signal below, which the spill loop consumes — never a new
// client error code.
// One slot state per (token entry, model) lane, with
// the per-lane FIFO waiter park below. Pooled waiters park on the global
// per-model queue instead (model_queue.go); pooled lane-local queues stay
// empty, and a pooled Release hands the freed slot to the model queue head.
//
// Slot/queue state is in-memory only and resets to zero on restart: it
// rides no pool_state rows and invents no SQL.
package pool

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"freebuff-proxy/backend/internal/config"
	"freebuff-proxy/backend/internal/session"
	"freebuff-proxy/backend/internal/upstream"
	"sync/atomic"
	"time"
)

// slotQueueHint is the Retry-After hint carried by end-of-chain
// queue-exhausted 429s: a minimal local backoff (spill to a free account
// is the first resort, so the hint only paces single-account pools).
const slotQueueHint = time.Second

// slotQueueExhaustedError is the typed queue-exhausted signal: a lane's
// live-turn slots were full and the waiter either found a full queue
// (reason "full") or ran out of QUEUE_WAIT (reason "timeout"). The spill
// loop consumes it; only when no lane is left does it surface as the
// existing 429 rate-limit shape — never verbatim. Token is the 1-based
// pooled display index.
type slotQueueExhaustedError struct {
	Reason string // "full" or "timeout"
	Token  int    // 1-based display index
	Cap    int    // live-turn cap in force
	Live   int    // live turns observed
	Wait   time.Duration
}

func (e *slotQueueExhaustedError) Error() string {
	scope := ""
	if e.Token > 0 {
		scope = fmt.Sprintf("token-%d ", e.Token)
	}
	if e.Reason == "timeout" {
		return fmt.Sprintf("pool: %slive-turn queue wait (%s) elapsed with %d live turns (cap %d)", scope, e.Wait, e.Live, e.Cap)
	}
	return fmt.Sprintf("pool: %slive-turn queue full (%d live turns, cap %d)", scope, e.Live, e.Cap)
}

// slotKey is one ledger lane: the entry (*tokenEntry) plus the model. Slots and FIFO queues are tracked per lane, so
// one account's turns for model A never consume model B's cap.
type slotKey struct {
	entry any
	model string
}

// DefaultSlotsPerAccount is the live-turn slot cap per (account, model)
// lane when no config is present. It mirrors the loader default
// (config SlotsPerAccount ptrInt(3)): a nil config must provision exactly
// what production runs, never one slot less. The const lives here (not in
// config/) so the pool owns its fallback without importing loader
// internals; if the loader default ever changes, this must follow.
const DefaultSlotsPerAccount = 3

// slotParams resolves the live slot cap, queue depth and wait bound for
// one acquire. A nil config yields the documented defaults; the loader
// floors a negative SLOTS_PER_ACCOUNT to 0 and rejects negative
// QUEUE_DEPTH, so the defensive branches below only fire for hand-built
// configs that bypass Load (unit tests). A cap <= 0 means UNLIMITED: the
// acquire hook skips slot gating entirely (no counter, no queue).
func slotParams(cfg *config.Config) (cap, depth int, wait time.Duration) {
	cap, depth, wait = DefaultSlotsPerAccount, 16, 30*time.Second
	if cfg == nil {
		return cap, depth, wait
	}
	cap = cfg.SlotsPerAccount
	if cfg.QueueDepth >= 0 {
		depth = cfg.QueueDepth
	}
	if cfg.QueueWait > 0 {
		wait = cfg.QueueWait
	}
	return cap, depth, wait
}

// slotWaiter is one parked FIFO waiter. ch is closed exactly once on
// grant (under Pool.routeMu); granted is set in the same critical section
// so a concurrent timeout/ctx-expiry either takes the grant or dequeues,
// never both and never neither. at is the arrival instant, read under
// routeMu to report how long the oldest waiter has been parked.
type slotWaiter struct {
	ch      chan struct{}
	granted bool
	element *list.Element
	at      time.Time
}

// slotState is one lane's live-turn counter plus its FIFO waiter queue
// (arrival order = grant order).
type slotState struct {
	live    int
	waiters *list.List // of *slotWaiter, front = head
}

// slotPermit is one held live-turn slot. Release returns it: with a
// non-empty queue the slot transfers directly to the FIFO head (the live
// count is unchanged — a third live turn never exists); otherwise the live
// count decrements. Nil-safe (legacy/off-path and synthetic leases carry
// no permit) and idempotent.
type slotPermit struct {
	pool     *Pool
	key      slotKey
	released atomic.Bool
}

// Release returns the live-turn slot: with lane-local waiters parked the
// slot transfers directly to the FIFO head (the live count is unchanged —
// a third live turn never exists); otherwise the live count decrements and
// a pooled lane hands the freed slot to its model queue head
// (model_queue.go — work-conserving handoff across lanes). Nil-safe and
// idempotent.
func (s *slotPermit) Release() {
	if s == nil || s.pool == nil || !s.released.CompareAndSwap(false, true) {
		return
	}
	p := s.pool
	p.routeMu.Lock()
	defer p.routeMu.Unlock()
	st, ok := p.routeSlots[s.key]
	if !ok || st == nil {
		return
	}
	if front := st.waiters.Front(); front != nil {
		w := front.Value.(*slotWaiter)
		st.waiters.Remove(front)
		w.granted = true
		close(w.ch)
		return
	}
	if st.live > 0 {
		st.live--
	}
	p.handoffModelQueueLocked(s.key, st)
	if st.live == 0 && st.waiters.Len() == 0 {
		delete(p.routeSlots, s.key)
	}
}

// slotStateLocked returns the lane's slot state, creating it. Caller
// holds p.routeMu.
func (p *Pool) slotStateLocked(key slotKey) *slotState {
	if p.routeSlots == nil {
		p.routeSlots = make(map[slotKey]*slotState)
	}
	st, ok := p.routeSlots[key]
	if !ok || st == nil {
		st = &slotState{waiters: list.New()}
		p.routeSlots[key] = st
	}
	if st.waiters == nil {
		st.waiters = list.New()
	}
	return st
}

// slotAcquire takes one live-turn slot for the lane — a pooled token entry
// paired with the requested model — parking FIFO when
// full. The fast path (free slot) grants immediately; otherwise the caller
// queues behind earlier waiters until the head is granted, the caller ctx
// expires, or wait elapses. It returns the permit, whether the caller
// parked, and either a *slotQueueExhaustedError (full queue or wait
// elapsed — the caller spills to the next lane) or ctx.Err() (the caller's
// own deadline, matching the retired gates' behavior). displayIdx is the
// pooled 1-based token number for the error message.
func (p *Pool) slotAcquire(ctx context.Context, key slotKey, displayIdx int, cap, depth int, wait time.Duration) (*slotPermit, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if cap < 1 {
		cap = 1
	}
	p.routeMu.Lock()
	st := p.slotStateLocked(key)
	if st.live < cap && st.waiters.Len() == 0 {
		st.live++
		p.routeMu.Unlock()
		return &slotPermit{pool: p, key: key}, false, nil
	}
	if depth <= 0 || st.waiters.Len() >= depth {
		qerr := &slotQueueExhaustedError{Reason: "full", Token: displayIdx, Cap: cap, Live: st.live}
		p.routeMu.Unlock()
		return nil, false, qerr
	}
	w := &slotWaiter{ch: make(chan struct{}), at: time.Now()}
	w.element = st.waiters.PushBack(w)
	live := st.live
	laneWait := wait
	p.routeMu.Unlock()

	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-w.ch:
		return &slotPermit{pool: p, key: key}, true, nil
	case <-ctx.Done():
		p.routeMu.Lock()
		if w.granted {
			p.routeMu.Unlock()
			return &slotPermit{pool: p, key: key}, true, nil
		}
		if w.element != nil {
			st.waiters.Remove(w.element)
			w.element = nil
		}
		p.routeMu.Unlock()
		return nil, true, ctx.Err()
	case <-timer.C:
		p.routeMu.Lock()
		if w.granted {
			p.routeMu.Unlock()
			return &slotPermit{pool: p, key: key}, true, nil
		}
		if w.element != nil {
			st.waiters.Remove(w.element)
			w.element = nil
		}
		p.routeMu.Unlock()
		return nil, true, &slotQueueExhaustedError{Reason: "timeout", Token: displayIdx, Cap: cap, Live: live, Wait: laneWait}
	}
}

// slotLive reports the lane's current live-turn count (tests and
// telemetry).
func (p *Pool) slotLive(key slotKey) int {
	p.routeMu.Lock()
	defer p.routeMu.Unlock()
	if st, ok := p.routeSlots[key]; ok && st != nil {
		return st.live
	}
	return 0
}

// slotQueued reports the lane's parked waiter count (tests).
func (p *Pool) slotQueued(key slotKey) int {
	p.routeMu.Lock()
	defer p.routeMu.Unlock()
	if st, ok := p.routeSlots[key]; ok && st != nil && st.waiters != nil {
		return st.waiters.Len()
	}
	return 0
}

// slotEntryStats aggregates one entry (pooled token) into a
// live/queued/oldest triple for the per-account snapshot: live sums every
// model lane, lane-local queued sums every lane queue;
// pooled lane-local queues stay empty), and each model's global queue
// depth/head age reports on the FIRST admissible lane in roster index order
// (the head lane), 0 on the others — this keeps the existing saturation
// signal and the pinned-lane expectation.
func (p *Pool) slotEntryStats(entry any) (live, queued int, oldestWait time.Duration) {
	p.routeMu.Lock()
	defer p.routeMu.Unlock()
	for key, st := range p.routeSlots {
		if st == nil || key.entry != entry {
			continue
		}
		live += st.live
		if st.waiters != nil {
			queued += st.waiters.Len()
			if st.waiters.Len() > 0 {
				if head, ok := st.waiters.Front().Value.(*slotWaiter); ok && !head.at.IsZero() {
					if d := time.Since(head.at); d > oldestWait {
						oldestWait = d
					}
				}
			}
		}
	}
	toks := p.roster.Load()
	cfg := p.cfg.Load()
	now := time.Now()
	for model, q := range p.routeQueues {
		if q == nil || q.waiters == nil || q.waiters.Len() == 0 {
			continue
		}
		for i := range *toks {
			tok := (*toks)[i]
			if tok == nil {
				continue
			}
			if !p.laneAdmissible(tok, i, model, cfg, now, false) {
				continue
			}
			if any(tok) == entry {
				queued += q.waiters.Len()
				if head, ok := q.waiters.Front().Value.(*modelWaiter); ok && !head.at.IsZero() {
					if d := time.Since(head.at); d > oldestWait {
						oldestWait = d
					}
				}
			}
			break
		}
	}
	return live, queued, oldestWait
}

// slotQueueRateLimit maps a queue-exhausted signal to the existing 429
// rate-limit shape (spill-exhausted bucket): same code the pool surfaces
// for its per-minute cap, with the local queue hint as Retry-After.
func slotQueueRateLimit(qerr *slotQueueExhaustedError, model string, cap int, live int) *upstream.RateLimitError {
	body := ""
	if qerr != nil {
		body = qerr.Error()
	}
	return &upstream.RateLimitError{
		Status:      "rate_limited",
		Model:       model,
		RetryAfter:  slotQueueHint,
		Limit:       float64(cap),
		RecentCount: float64(live),
		Body:        body,
	}
}

// slotIsQueueExhausted reports whether err is the typed queue-exhausted
// signal (overflow or wait timeout), as opposed to the caller's own ctx
// expiry.
func slotIsQueueExhausted(err error) bool {
	var qerr *slotQueueExhaustedError
	return errors.As(err, &qerr)
}

// spillOrder computes the strict index order for one Acquire pass over the
// caller's snapshot (loaded once in Acquire): the order is built against
// the same snapshot the spill walk indexes, so an AddToken racing the call
// can never make the walk index past its own snapshot.
func (p *Pool) spillOrder(toks *[]*tokenEntry, model string) ([]int, []rateLimitEntry) {
	cfg := p.cfg.Load()
	eligible := func(idx int) bool {
		tok := (*toks)[idx]
		if tok.locked.Load() {
			return false
		}
		// Lift-aware quarantine: an expired temporary ban rejoins the
		// order instead of staying excluded until an operator unlocks it.
		if q := tok.quarantine.Load(); q != nil && !p.clearLiftedQuarantine(tok) {
			return false
		}
		if p.pinnedOut(cfg, tok, idx, model) {
			tok.pinSkips.Add(1)
			return false
		}
		if capped, _ := freebucksCapped(tok, model); capped {
			return false
		}
		return true
	}

	var order []int
	for idx := range *toks {
		if eligible(idx) {
			order = append(order, idx)
		}
	}

	if len(order) == 0 {
		// Every lane filtered: fall back to the full index chain so the
		// spill walk still visits each account once and records its
		// refusal in the error buckets (ban/rate-limit/pin) instead of
		// surfacing a context-free generic error.
		order = make([]int, len(*toks))
		for i := range order {
			order[i] = i
		}
		return order, nil
	}
	// Freebucks-capped lanes excluded above are never visited by the walk,
	// so their rate-limit reasons must ride back with the order: when every
	// lane is capped the pool surfaces a real 429 with the earliest window
	// reset instead of a generic combined error.
	inOrder := make(map[int]struct{}, len(order))
	for _, idx := range order {
		inOrder[idx] = struct{}{}
	}
	var quotaLimited []rateLimitEntry
	for idx := range *toks {
		if _, ok := inOrder[idx]; ok {
			continue
		}
		if capped, _ := freebucksCapped((*toks)[idx], model); capped {
			quotaLimited = appendRateLimitEntry(quotaLimited, freebucksLimitError((*toks)[idx], model), idx)
		}
	}
	return order, quotaLimited
}

// bestWaitingRoom picks the queue entry with the lowest position; ties break
// on the lowest queue depth (PRD §3: best-waiting-room-position selection).
func bestWaitingRoom(entries []*session.WaitingRoomError) *session.WaitingRoomError {
	best := entries[0]
	for _, candidate := range entries[1:] {
		if betterWait(candidate, best) {
			best = candidate
		}
	}
	return best
}

// betterWait reports whether a outranks b. Positions <= 0 mean "unknown" and
// rank below any known position (mirrors freebuff2api-quorinex).
func betterWait(a, b *session.WaitingRoomError) bool {
	if b == nil {
		return true
	}
	if a.Position <= 0 {
		return false
	}
	if b.Position <= 0 {
		return true
	}
	if a.Position != b.Position {
		return a.Position < b.Position
	}
	return a.QueueDepth < b.QueueDepth
}

// spillChain tracks one Acquire's walk across lanes: how many spill hops
// it took against MAX_SPILL_ACCOUNTS and the last lane-exhausted signal
// for the end-of-chain surface.
type spillChain struct {
	model string
	max   int // MAX_SPILL_ACCOUNTS; <=0 = unbounded
	hops  int // spill hops taken so far
	err   *slotQueueExhaustedError
	cap   int
}

// newSpillChain starts the lane walk for one Acquire of model.
func newSpillChain(cfg *config.Config, model string) *spillChain {
	max := 0
	if cfg != nil {
		max = cfg.MaxSpillAccounts
	}
	return &spillChain{model: model, max: max}
}

// note records one lane spilling (slots full, queue budget elapsed) and
// reports whether the walk may continue to the next lane. Hops beyond
// MAX_SPILL_ACCOUNTS stop the walk: the caller surfaces exhausted().
func (s *spillChain) note(qerr *slotQueueExhaustedError, cap int) bool {
	s.err = qerr
	s.cap = cap
	s.hops++
	return s.max <= 0 || s.hops <= s.max
}

// exhausted surfaces the walk's end: the last lane's signal as the
// existing 429 rate-limit shape, or nil when no lane spilled (other
// buckets own the error).
func (s *spillChain) exhausted() *upstream.RateLimitError {
	if s.err == nil {
		return nil
	}
	return slotQueueRateLimit(s.err, s.model, s.cap, s.err.Live)
}

// quotaRequeueNotBefore decides whether a quota 429 is waited out on the
// same lane: only a short jail is requeued — 0 < RetryAfter <= laneWait,
// the lane's QUEUE_WAIT budget, so a request never parks longer than its
// lane budget for quota. Longer (or windowless) windows degrade to the
// legacy per-lane record. It returns the instant the lane may be retried:
// the upstream RetryAfter passed through unchanged.
func quotaRequeueNotBefore(rle *upstream.RateLimitError, laneWait time.Duration) (time.Time, bool) {
	if rle == nil || rle.RetryAfter <= 0 || rle.RetryAfter > laneWait {
		return time.Time{}, false
	}
	return time.Now().Add(rle.RetryAfter), true
}

// seatCounter counts the chat turns that have begun session admission on one
// account (a pooled token entry) and are about to dispatch,
// or are already dispatching, upstream work on the account's single session
// seat.
//
// Why it exists: upstream keeps ONE session per account for CLI/web clients —
// the vendored contract documents freebuff_multi_session as a Desktop-only
// opt-in (freebuff-models.ts), so EVERY fresh admission (POST
// /freebuff/session/admission) rewrites the account's active_instance_id. The
// previously admitted instance's next chat completion is then refused with
// 409 session_superseded ("Your session ended before this request started"),
// which the gateway surfaces as 503 + Retry-After (server/errors.go).
//
// Ordering is the whole point: the count is taken BEFORE the session
// admission (admitOnLane) and released only when the lease is
// released, so any turn that could lose its instance to a rotation is visible
// to the rotation decision. The runs manager's inflight count cannot serve
// here: it is incremented AFTER the admission returns the instance id, which
// leaves a window in which a rotation races a turn that is already holding
// the old instance.
//
// The counter must never go negative (a negative value would open the gate
// forever and silently restore the bug), so release saturates at zero.
type seatCounter struct {
	n atomic.Int64
}

// acquire marks one turn as begun. Called before the session admission.
func (s *seatCounter) acquire() {
	s.n.Add(1)
}

// release marks one turn as finished (lease release, or a lane that never
// granted a lease). Saturating: a stray extra release cannot corrupt the
// count into opening the gate.
func (s *seatCounter) release() {
	for {
		cur := s.n.Load()
		if cur <= 0 {
			return
		}
		if s.n.CompareAndSwap(cur, cur-1) {
			return
		}
	}
}

// idle reports whether no turn other than the caller's own holds the seat —
// the precondition for a pre-emptive re-admit, which rotates the seat and
// therefore kills anything still in flight on the old instance.
//
// The caller counts itself (it acquired before its own admission), so "1" is
// the caller alone. Callers that do not take a seat (tests, and only tests:
// every production admission path counts itself) must treat a false result as
// "defer", never as an error.
func (s *seatCounter) idle() bool {
	return s.n.Load() <= 1
}

// busy reports whether ANY turn currently holds the seat. Unlike idle, it is
// read by callers that have NOT counted themselves (the ordered-placement
// arrival scan runs before admitOnLane's acquire), so a positive count means
// another turn is mid-admission or dispatching. Preference must skip such a
// lane: admitting on it would rotate the account's single seat out from under
// that turn (seat.go's whole reason to exist).
func (s *seatCounter) busy() bool {
	return s.n.Load() > 0
}

// releaseSeat drops the seat count held by this lease. Nil-safe; paired with
// the acquire inside admitOnLane. LeaseRelease and LeaseAbandon are the only
// release paths, and a lease is released by one of them (a double call is
// absorbed by the saturating release).
func (l *Lease) releaseSeat() {
	if l == nil {
		return
	}
	if l.entry != nil {
		l.entry.seat.release()
	}
}
