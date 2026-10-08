// turn_gate.go — per-account upstream turn serialization (OMP concurrency audit).
//
// Upstream keeps one session per account for CLI-surface clients: every fresh
// admission rewrites the account's active_instance_id and the disowned
// instance's next chat is refused with 409 session_superseded (vendor
// freebuff-models.ts FREEBUFF_MAX_CONCURRENT_PROJECTS comment; the live
// user-reported 409 for two overlapping same-model OMP clients is ground
// truth). Sequential turns reusing one session instance are the supported
// shape (paid hourly reuse: one admission, many turns); overlapping wire
// chats on one instance are not.
//
// The slot ledger (slot_ledger.go, SLOTS_PER_ACCOUNT default 2 per
// (account, model)) deliberately grants up to two live turns on one lane, so
// two overlapping same-model turns can both hold leases on the SAME session
// instance with distinct runs. Without a wire gate their chat POSTs overlap
// and upstream 409s one of them. The turn gate closes exactly that hole: it
// serializes the upstream chat phase per account while leaving admission,
// run START, FINISH, usage accounting, and cross-account concurrency
// untouched.
//
// Rules:
//   - One gate per token entry (per account); separate eligible accounts never
//     block each other.
//   - The gate is acquired in Pool.Chat before the chat POST and released
//     when the returned body is closed (the relay always closes it) or inline
//     on any refusal — never held across anything but the one upstream chat.
//   - Waiters park FIFO and wake on grant or their own ctx cancellation. A
//     cancelled waiter never POSTs (no burned upstream call) and never holds
//     the gate. No configured bound is added: the caller's ctx (server
//     timeouts) bounds the wait, matching the slot-queue cancellation
//     discipline.
//   - Stale leases fail fast: when the lease's instance no longer matches the
//     entry's current session (a rotation landed between Acquire and Chat —
//     expiry, model switch, or a concurrent invalidation), Chat returns the
//     typed 409 session_superseded WITHOUT upstream contact. The engine's
//     existing superseded branch (instance-guarded invalidation, no in-request
//     retry) handles it, and the fresh session is never disturbed. Entries no
//     longer in the pool roster (removed/drained tokens) skip the check so a
//     drained lease keeps its legacy pass-through dispatch.
//   - No new session is admitted per turn, the active session is never
//     replaced by the gate, no error is swallowed or faked, and chat bodies
//     stay fully independent (no singleflight sharing of responses).
//   - CONCURRENT_TURNS (default off, experimental) opens a bypass in
//     Pool.Chat: when the lease still names the entry's current session the
//     chat skips the gate wait and POSTs on the shared instance, so one
//     account serves overlapping turns on the already-open session. The
//     stale-lease fail-fast above still applies first (a rotated lease 409s
//     with zero upstream contact), bodies stay independent, and spend
//     accounting is unchanged. Upstream keeps one session per account for
//     CLI-surface clients, so overlapping turns may still collide upstream
//     with 409 — the knob trades the proxy-side serialization for a live
//     proof attempt, never for retry storms or shared responses.
package pool

import (
	"context"
	"errors"
	"fmt"
	"freebuff-proxy/backend/internal/upstream"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// turnGate is one account's FIFO wire-turn queue. Zero-ready; guarded by mu,
// which is only ever held for queue bookkeeping — never across upstream I/O.
type turnGate struct {
	mu     sync.Mutex
	holder *turnHold
	seq    uint64
	queue  []*turnWaiter
}

// busy reports whether the gate currently has an active wire turn or queued waiters.
func (g *turnGate) busy() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.holder != nil || len(g.queue) > 0
}

// turnHold is one granted wire turn. Identity (not the lease) guards release
// so a double close or a resigned waiter can never free another turn's hold.
type turnHold struct {
	id uint64
}

// turnWaiter is one parked Chat call waiting for the wire.
type turnWaiter struct {
	hold  *turnHold
	grant chan struct{}
}

// turnBody releases its gate hold when the upstream stream is closed. The
// engine always closes the Chat body (deferred in chatCore), so the hold
// cannot leak on the serving path; refusal paths release inline in Pool.Chat.
type turnBody struct {
	io.ReadCloser
	pool  *Pool
	entry *tokenEntry
	hold  *turnHold
	// start is the instant the upstream POST began; firstRead records the
	// lane's TTFB once, on the first bytes of the response.
	start     time.Time
	firstRead atomic.Bool
}

// Read records the account's TTFB on the first successful read, then passes
// the bytes through untouched. The relay is the only consumer, so this adds
// one atomic CAS per stream and nothing per chunk.
func (b *turnBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 && b.entry != nil && b.firstRead.CompareAndSwap(false, true) {
		b.entry.ttfb.record(time.Since(b.start))
	}
	return n, err
}

// ttfbEWMA is a lock-free exponentially weighted mean of time-to-first-byte
// in microseconds. The first sample seeds it (0 means "no sample yet", which
// // is how a cold lane is told apart from an instant one); later samples blend
// at alpha 1/4 so one slow upstream response cannot dominate the ranking.
type ttfbEWMA struct {
	micros atomic.Int64
}

// record folds one sample in. Non-positive samples are ignored: a clock that
// did not advance carries no information.
func (e *ttfbEWMA) record(d time.Duration) {
	us := d.Microseconds()
	if us <= 0 {
		return
	}
	for {
		prev := e.micros.Load()
		next := us
		if prev > 0 {
			next = (prev*3 + us) / 4
		}
		if e.micros.CompareAndSwap(prev, next) {
			return
		}
	}
}

// mean returns the estimate and whether any sample was ever recorded.
func (e *ttfbEWMA) mean() (time.Duration, bool) {
	us := e.micros.Load()
	if us <= 0 {
		return 0, false
	}
	return time.Duration(us) * time.Microsecond, true
}

// Close closes the upstream stream, then hands the wire to the next waiter.
// Idempotent: only the current holder releases, so a double Close is a no-op.
func (b *turnBody) Close() error {
	err := b.ReadCloser.Close()
	b.pool.releaseTurn(b.entry, b.hold)
	return err
}

// acquireTurn takes this account's wire for one chat on instanceID, waiting
// FIFO behind the in-flight turn when one holds it. It returns the typed 409
// session_superseded without upstream contact when the lease went stale, and
// ctx.Err() when the waiter is cancelled before or while parked.
func (p *Pool) acquireTurn(ctx context.Context, entry *tokenEntry, instanceID string) (*turnHold, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if entry == nil {
		return nil, fmt.Errorf("pool: turn gate: nil entry")
	}
	if stale := p.turnStale(entry, instanceID); stale != nil {
		return nil, stale
	}
	gate := &entry.turn
	gate.mu.Lock()
	if gate.holder == nil {
		gate.seq++
		hold := &turnHold{id: gate.seq}
		gate.holder = hold
		gate.mu.Unlock()
		return hold, nil
	}
	gate.seq++
	waiter := &turnWaiter{hold: &turnHold{id: gate.seq}, grant: make(chan struct{})}
	gate.queue = append(gate.queue, waiter)
	gate.mu.Unlock()

	select {
	case <-waiter.grant:
	case <-ctx.Done():
		gate.mu.Lock()
		if gate.holder == waiter.hold {
			// Granted concurrently with the cancellation: we own the wire,
			// so hand it on instead of leaking a held gate.
			gate.mu.Unlock()
			p.releaseTurn(entry, waiter.hold)
			return nil, ctx.Err()
		}
		for i, queued := range gate.queue {
			if queued == waiter {
				gate.queue = append(gate.queue[:i], gate.queue[i+1:]...)
				break
			}
		}
		gate.mu.Unlock()
		return nil, ctx.Err()
	}

	// Granted. A dead context must not burn an upstream call on a caller
	// that already went away, and a rotation that landed while parked must
	// not burn a doomed 409 upstream either — resign and hand on in both
	// cases.
	if err := ctx.Err(); err != nil {
		p.releaseTurn(entry, waiter.hold)
		return nil, err
	}
	if stale := p.turnStale(entry, instanceID); stale != nil {
		p.releaseTurn(entry, waiter.hold)
		return nil, stale
	}
	return waiter.hold, nil
}

// releaseTurn hands the wire to the next FIFO waiter, if any. Only the
// current holder releases; any other hold (double close, resigned waiter,
// stale lease) is a no-op.
func (p *Pool) releaseTurn(entry *tokenEntry, hold *turnHold) {
	if entry == nil || hold == nil {
		return
	}
	gate := &entry.turn
	gate.mu.Lock()
	defer gate.mu.Unlock()
	if gate.holder != hold {
		return
	}
	gate.holder = nil
	if len(gate.queue) == 0 {
		return
	}
	next := gate.queue[0]
	gate.queue = gate.queue[1:]
	gate.holder = next.hold
	close(next.grant)
}

// turnStale reports whether a chat on instanceID would address a superseded
// row: the entry's current session names a different instance. Empty
// instanceID means sessionless/disabled (nothing to be stale against), and
// entries already removed from the roster keep legacy pass-through dispatch
// (their drain owns the lifecycle; there is no current session to compare).
// A stale result is the typed terminal 409 — the engine surfaces it and the
// instance-guarded invalidation leaves the fresh session untouched.
func (p *Pool) turnStale(entry *tokenEntry, instanceID string) error {
	if instanceID == "" || entry.session == nil {
		return nil
	}
	if !p.entryCurrent(entry) {
		return nil
	}
	current := entry.session.Snapshot().InstanceID
	if current == instanceID {
		return nil
	}
	return &upstream.SessionSupersededError{
		Status: http.StatusConflict,
		Body:   fmt.Sprintf("proxy: lease session %q superseded before chat (current %q); no upstream contact", instanceID, current),
	}
}

// IsStaleLease reports whether err is the pre-chat zero-contact stale lease
// refusal: the turn gate's typed 409 session_superseded emitted when a
// rotation landed between Acquire and Chat (expiry, model switch, or a
// concurrent invalidation). The marker is the proxy-authored Body wording
// ("superseded before chat ... no upstream contact") — zero upstream contact
// happened, so a single fresh re-acquire + chat retry cannot double-spend
// and cannot storm. Upstream-issued 409s (post-chat, vendor JSON bodies)
// never carry the marker and return false here: they must NEVER retry (the
// takeover holder is live; re-acquiring would ping-pong). Nil and non-
// superseded errors return false.
func IsStaleLease(err error) bool {
	var sse *upstream.SessionSupersededError
	if !errors.As(err, &sse) {
		return false
	}
	body := strings.ToLower(sse.Body)
	return strings.Contains(body, "superseded before chat") && strings.Contains(body, "no upstream contact")
}

// entryCurrent reports whether entry is still in the pool roster. Pointer
// identity (never the display index) so a concurrent remove+add can never
// mis-attribute.
func (p *Pool) entryCurrent(entry *tokenEntry) bool {
	toks := p.roster.Load()
	if toks == nil {
		return false
	}
	for _, tok := range *toks {
		if tok == entry {
			return true
		}
	}
	return false
}
