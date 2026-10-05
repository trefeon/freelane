package pool

// Issue #122: the spend ledger's day/week/month buckets roll at Pacific
// wall-clock boundaries (America/Los_Angeles), DST-correct — 07:00 UTC
// during PDT (summer) and 08:00 UTC during PST (winter) — mirroring the
// CLI's getZonedDayBounds / getZonedWeekBounds
// (upstream/freebuff/common/src/util/zoned-time.ts:78-92, weekStartsOn =
// Monday) and the upstream wire periods pacific_day / pacific_week with
// resetTimeZone America/Los_Angeles. July dates exercise PDT, January
// dates exercise PST.

import (
	"bytes"
	"context"
	"freebuff-proxy/backend/internal/session"
	"freebuff-proxy/backend/internal/testutil"
	"freebuff-proxy/backend/internal/upstream"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestBucketStartPacificDay(t *testing.T) {
	// July 2026 = PDT (UTC-7): the Pacific day starts at 07:00 UTC.
	// 06:59 UTC is still the PREVIOUS Pacific day (23:59 PDT).
	pdt := time.Date(2026, time.July, 15, 12, 0, 0, 0, time.UTC)
	if got := bucketStart(pdt, "day"); got != time.Date(2026, time.July, 15, 7, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("bucketStart(July noon, day) = %v, want July 15 07:00 UTC (PDT)", time.Unix(got, 0).UTC())
	}
	before := time.Date(2026, time.July, 15, 6, 59, 0, 0, time.UTC)
	if got := bucketStart(before, "day"); got != time.Date(2026, time.July, 14, 7, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("bucketStart(July 06:59 UTC, day) = %v, want July 14 07:00 UTC (PDT day not yet rolled)", time.Unix(got, 0).UTC())
	}

	// January 2026 = PST (UTC-8): the Pacific day starts at 08:00 UTC.
	pst := time.Date(2026, time.January, 15, 12, 0, 0, 0, time.UTC)
	if got := bucketStart(pst, "day"); got != time.Date(2026, time.January, 15, 8, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("bucketStart(January noon, day) = %v, want January 15 08:00 UTC (PST)", time.Unix(got, 0).UTC())
	}
	beforePST := time.Date(2026, time.January, 15, 7, 59, 0, 0, time.UTC)
	if got := bucketStart(beforePST, "day"); got != time.Date(2026, time.January, 14, 8, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("bucketStart(January 07:59 UTC, day) = %v, want January 14 08:00 UTC (PST day not yet rolled)", time.Unix(got, 0).UTC())
	}
}

// TestSpendLedgerPacificDayRollover pins the day-bucket rollover across the
// Pacific-midnight boundary in both PDT (July) and PST (January): spend
// before the boundary lands in the previous Pacific day, spend at/after it
// starts a fresh bucket.
func TestSpendLedgerPacificDayRollover(t *testing.T) {
	for _, tc := range []struct {
		name        string
		midnightUTC time.Time // 00:00 Pacific on the roll day
		prevDayUTC  time.Time // 00:00 Pacific on the day before
	}{
		{
			name:        "PDT July",
			midnightUTC: time.Date(2026, time.July, 16, 7, 0, 0, 0, time.UTC),
			prevDayUTC:  time.Date(2026, time.July, 15, 7, 0, 0, 0, time.UTC),
		},
		{
			name:        "PST January",
			midnightUTC: time.Date(2026, time.January, 16, 8, 0, 0, 0, time.UTC),
			prevDayUTC:  time.Date(2026, time.January, 15, 8, 0, 0, 0, time.UTC),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ledger := newSpendLedger()
			// One minute before the Pacific-midnight boundary: still the
			// previous Pacific day.
			before := tc.midnightUTC.Add(-time.Minute)
			ledger.add(100, before)
			v := ledgerView(ledger)
			if v.Day != 100 {
				t.Fatalf("day after first add = %d, want 100", v.Day)
			}
			if v.DayStart.Unix() != tc.prevDayUTC.Unix() {
				t.Errorf("DayStart before boundary = %v, want %v (previous Pacific day)", v.DayStart, tc.prevDayUTC)
			}

			// At the boundary the bucket rolls: the new day starts fresh.
			ledger.add(50, tc.midnightUTC)
			v = ledgerView(ledger)
			if v.Day != 50 {
				t.Errorf("day after rollover = %d, want 50 (bucket reset at Pacific midnight)", v.Day)
			}
			if v.DayStart.Unix() != tc.midnightUTC.Unix() {
				t.Errorf("DayStart after boundary = %v, want %v", v.DayStart, tc.midnightUTC)
			}
		})
	}
}

func TestBucketStartPacificWeek(t *testing.T) {
	// July 13 2026 is a Monday; in PDT (UTC-7) the Pacific week starts at
	// 07:00 UTC that day.
	thu := time.Date(2026, time.July, 16, 12, 0, 0, 0, time.UTC) // Thursday
	if got := bucketStart(thu, "week"); got != time.Date(2026, time.July, 13, 7, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("bucketStart(July Thursday, week) = %v, want Monday July 13 07:00 UTC (PDT)", time.Unix(got, 0).UTC())
	}
	// January 12 2026 is a Monday; in PST (UTC-8) the week starts at
	// 08:00 UTC.
	janThu := time.Date(2026, time.January, 15, 12, 0, 0, 0, time.UTC)
	if got := bucketStart(janThu, "week"); got != time.Date(2026, time.January, 12, 8, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("bucketStart(January Thursday, week) = %v, want Monday January 12 08:00 UTC (PST)", time.Unix(got, 0).UTC())
	}
	// A Sunday is the LAST day of the Pacific week.
	sun := time.Date(2026, time.July, 19, 23, 0, 0, 0, time.UTC)
	if got := bucketStart(sun, "week"); got != time.Date(2026, time.July, 13, 7, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("bucketStart(July Sunday, week) = %v, want Monday July 13 07:00 UTC", time.Unix(got, 0).UTC())
	}
}

func TestBucketStartPacificMonth(t *testing.T) {
	// Month has no CLI equivalent; it uses the Pacific calendar month for
	// consistency with the day/week buckets (issue #122).
	mid := time.Date(2026, time.July, 16, 12, 0, 0, 0, time.UTC)
	if got := bucketStart(mid, "month"); got != time.Date(2026, time.July, 1, 7, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("bucketStart(July, month) = %v, want July 1 07:00 UTC (PDT)", time.Unix(got, 0).UTC())
	}
	jan := time.Date(2026, time.January, 16, 12, 0, 0, 0, time.UTC)
	if got := bucketStart(jan, "month"); got != time.Date(2026, time.January, 1, 8, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("bucketStart(January, month) = %v, want January 1 08:00 UTC (PST)", time.Unix(got, 0).UTC())
	}
}

// TestSpendLedgerPacificWeekMonthRollover pins the week/month buckets at the
// LEDGER level (not just bucketStart): spend before the Monday-00:00-Pacific
// boundary lands in the previous Pacific week, spend at/after it starts a
// fresh week bucket; same for the 1st-00:00-Pacific month boundary. July
// 2026 = PDT (07:00 UTC boundaries); Monday July 13 is the week's start,
// July 1 the month's start.
func TestSpendLedgerPacificWeekMonthRollover(t *testing.T) {
	ledger := newSpendLedger()

	// Week: 06:59 UTC Monday July 13 is still Sunday July 12 23:59 PDT, so
	// the spend lands in the July 6 Pacific week.
	weekBoundary := time.Date(2026, time.July, 13, 7, 0, 0, 0, time.UTC)
	ledger.add(100, weekBoundary.Add(-time.Minute))
	v := ledgerView(ledger)
	if v.Week != 100 {
		t.Fatalf("week after first add = %d, want 100", v.Week)
	}
	if v.WeekStart.Unix() != time.Date(2026, time.July, 6, 7, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("WeekStart before Monday boundary = %v, want Monday July 6 07:00 UTC", v.WeekStart)
	}
	// At the Monday-00:00-Pacific boundary the week rolls.
	ledger.add(50, weekBoundary)
	v = ledgerView(ledger)
	if v.Week != 50 {
		t.Errorf("week after rollover = %d, want 50 (bucket reset at Monday 00:00 Pacific)", v.Week)
	}
	if v.WeekStart.Unix() != weekBoundary.Unix() {
		t.Errorf("WeekStart after boundary = %v, want %v", v.WeekStart, weekBoundary)
	}

	// Month: 06:59 UTC July 1 is still June 30 23:59 PDT, so the spend lands
	// in the June Pacific month; at 07:00 UTC July 1 the month rolls. Fresh
	// ledger: spends arrive chronologically in production, and rollBucket is
	// forward-only (a backward add would land in the already-open July
	// bucket, which is the correct monotonic behavior).
	mLedger := newSpendLedger()
	monthBoundary := time.Date(2026, time.July, 1, 7, 0, 0, 0, time.UTC)
	mLedger.add(200, monthBoundary.Add(-time.Minute))
	v = ledgerView(mLedger)
	if v.Month != 200 {
		t.Fatalf("month after first add = %d, want 200", v.Month)
	}
	if v.MonthStart.Unix() != time.Date(2026, time.June, 1, 7, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("MonthStart before July 1 boundary = %v, want June 1 07:00 UTC", v.MonthStart)
	}
	mLedger.add(75, monthBoundary)
	v = ledgerView(mLedger)
	if v.Month != 75 {
		t.Errorf("month after rollover = %d, want 75 (bucket reset at 1st 00:00 Pacific)", v.Month)
	}
	if v.MonthStart.Unix() != monthBoundary.Unix() {
		t.Errorf("MonthStart after boundary = %v, want %v", v.MonthStart, monthBoundary)
	}
}

// TestBucketStartFallback pins the tzdata-less fallback (the exact US DST
// rule pacificDayStart documents, extended to week/month): Pacific is UTC-7
// (07:00 UTC midnight) March-November and UTC-8 (08:00 UTC) otherwise, and
// bucketStart always returns a start <= now.
func TestBucketStartFallback(t *testing.T) {
	july := time.Date(2026, time.July, 15, 12, 0, 0, 0, time.UTC)
	if got := bucketStartFallback(july, "day"); got != time.Date(2026, time.July, 15, 7, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("fallback July day = %v, want July 15 07:00 UTC", time.Unix(got, 0).UTC())
	}
	jan := time.Date(2026, time.January, 15, 12, 0, 0, 0, time.UTC)
	if got := bucketStartFallback(jan, "day"); got != time.Date(2026, time.January, 15, 8, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("fallback January day = %v, want January 15 08:00 UTC", time.Unix(got, 0).UTC())
	}
	// Pre-midnight instant: 06:00 UTC July 15 is still Pacific July 14.
	pre := time.Date(2026, time.July, 15, 6, 0, 0, 0, time.UTC)
	if got := bucketStartFallback(pre, "day"); got != time.Date(2026, time.July, 14, 7, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("fallback pre-midnight day = %v, want July 14 07:00 UTC", time.Unix(got, 0).UTC())
	}
	// Week/month fallback follows the same exact-rule boundaries: July
	// Thursday -> Monday July 13 07:00 UTC; July mid-month -> July 1 07:00
	// UTC; January -> 08:00 UTC.
	thu := time.Date(2026, time.July, 16, 12, 0, 0, 0, time.UTC)
	if got := bucketStartFallback(thu, "week"); got != time.Date(2026, time.July, 13, 7, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("fallback July week = %v, want Monday July 13 07:00 UTC", time.Unix(got, 0).UTC())
	}
	janThu := time.Date(2026, time.January, 15, 12, 0, 0, 0, time.UTC)
	if got := bucketStartFallback(janThu, "week"); got != time.Date(2026, time.January, 12, 8, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("fallback January week = %v, want Monday January 12 08:00 UTC", time.Unix(got, 0).UTC())
	}
	if got := bucketStartFallback(thu, "month"); got != time.Date(2026, time.July, 1, 7, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("fallback July month = %v, want July 1 07:00 UTC", time.Unix(got, 0).UTC())
	}
	if got := bucketStartFallback(janThu, "month"); got != time.Date(2026, time.January, 1, 8, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("fallback January month = %v, want January 1 08:00 UTC", time.Unix(got, 0).UTC())
	}
	// Pre-midnight week instant: Sunday July 19 23:00 UTC still belongs to
	// the July 13 Pacific week.
	sun := time.Date(2026, time.July, 19, 23, 0, 0, 0, time.UTC)
	if got := bucketStartFallback(sun, "week"); got != time.Date(2026, time.July, 13, 7, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("fallback Sunday week = %v, want Monday July 13 07:00 UTC", time.Unix(got, 0).UTC())
	}
}

// TestRecordSpendLimited pins issue #122's event counter: an upstream
// spend_limited refusal is counted per token on the ledger, while a plain
// rate_limited refusal is not (the $ ceiling is server-enforced; the ledger
// only records the event).
func TestRecordSpendLimited(t *testing.T) {
	p := newTestPool(t, testutil.NewMock())
	lease, err := p.Acquire(context.Background(), modelA)
	if err != nil {
		t.Fatal(err)
	}
	p.CooldownTokenRateLimit(lease.Token, &upstream.RateLimitError{Status: "spend_limited", RetryAfter: time.Minute})
	p.CooldownTokenRateLimit(lease.Token, &upstream.RateLimitError{Status: "rate_limited", RetryAfter: time.Minute})
	p.CooldownTokenRateLimit(lease.Token, &upstream.RateLimitError{Status: "spend_limited", RetryAfter: time.Minute})
	p.LeaseRelease(lease)

	snaps := p.Snapshot()
	if len(snaps) != 1 {
		t.Fatalf("tokens = %d, want 1", len(snaps))
	}
	if snaps[0].SpendLimited != 2 {
		t.Errorf("SpendLimited = %d, want 2 (only spend_limited refusals counted)", snaps[0].SpendLimited)
	}
}

// TestSpendBucketUpdateLogs verifies the spend-bucket update log: a spend record emits one Debug
// line per period bucket with bucket, spend_delta, and the wire-style
// period name.
func TestSpendBucketUpdateLogs(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	p := newTestPool(t, mock)
	var sink bytes.Buffer
	p.logger = slog.New(slog.NewTextHandler(&sink, &slog.HandlerOptions{Level: slog.LevelDebug}))
	p.recordSpend(0, 100)

	logs := sink.String()
	for _, want := range []string{
		"pool: spend bucket updated",
		"bucket=day", "spend_delta=100", "period=pacific_day",
		"bucket=week", "period=pacific_week",
		"bucket=month", "period=pacific_month",
	} {
		if !strings.Contains(logs, want) {
			t.Errorf("spend bucket Debug missing %q: %s", want, logs)
		}
	}
}

// TestSpendLedgerRollingTotalStaysIncremental pins the issue-#656 fix: the
// 24h rolling total is maintained incrementally (rollingTotal) instead of
// rescanned on every read — the read path runs per token from Pool.Snapshot
// on every dashboard SSE tick, /healthz, /metrics and /v1/models request,
// so the old full-window sum was O(chats in 24h) per read. The invariant
// under test is rollingTotal == sum(rolling[].tokens) across interleaved
// add (append + prune) and rolling24h (prune-only) calls, plus an
// allocation guard for the settled read.
func TestSpendLedgerRollingTotalStaysIncremental(t *testing.T) {
	sum := func(l *spendLedger) int64 {
		var s int64
		for _, e := range l.rolling {
			s += e.tokens
		}
		return s
	}
	ledger := newSpendLedger()
	base := time.Date(2026, time.July, 15, 12, 0, 0, 0, time.UTC)
	for i := range 200 {
		at := base.Add(time.Duration(i) * 20 * time.Minute)
		if i%3 != 0 {
			ledger.add(int64(i+1), at) // adds interleave with prune-only reads
		}
		if got := ledger.rolling24h(at); got != sum(ledger) {
			t.Fatalf("step %d: rolling24h = %d, sum(rolling) = %d", i, got, sum(ledger))
		}
	}
	// The window really is a window: after the last read no entry older than
	// 24h may survive, and the total tracked every drop.
	cutoff := base.Add(199 * 20 * time.Minute).Add(-24 * time.Hour)
	for _, e := range ledger.rolling {
		if e.at.Before(cutoff) {
			t.Fatalf("entry at %v survived the 24h prune (cutoff %v)", e.at, cutoff)
		}
	}
	// A settled ledger reads without walking the window or allocating.
	allocs := testing.AllocsPerRun(100, func() { _ = ledger.rolling24h(base) })
	if allocs != 0 {
		t.Errorf("rolling24h allocs/run = %v, want 0", allocs)
	}
}

// activeSessionHandler serves the minimal active-session shape for admits
// (mirroring the mock's default create) while delegating DELETEs to fn.
func activeSessionHandler(fn func(w http.ResponseWriter, r *http.Request)) func(w http.ResponseWriter, r *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			fn(w, r)
			return
		}
		expiresAt := time.Now().Add(30 * time.Minute).UTC().Format("2006-01-02T15:04:05.000Z07:00")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"active","instanceId":"inst-abc-123","expiresAt":"`+expiresAt+`"}`)
	}
}

// TestRefreshTokenRefundSettlesSameInstance pins the on-view refresh trigger:
// a parked pending refund replays its DELETE with the SAME instance id, the
// settled receipt records last_refund (and clears pending) on the pool
// snapshot the dashboard token card reads, and a repeat call with nothing
// parked is a no-op without upstream traffic.
func TestRefreshTokenRefundSettlesSameInstance(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	p := newTestPool(t, mock)
	ctx := context.Background()

	var deletes atomic.Int64
	var mu sync.Mutex
	carried := []string{}
	mock.SessionHandler = activeSessionHandler(func(w http.ResponseWriter, r *http.Request) {
		n := deletes.Add(1)
		mu.Lock()
		carried = append(carried, r.Header.Get("x-freebuff-instance-id"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			_, _ = io.WriteString(w, `{"status":"ended","instanceId":"inst-abc-123","freebucksRefundPending":true}`)
		} else {
			_, _ = io.WriteString(w, `{"status":"ended","instanceId":"inst-abc-123","freebucksRefund":1.5}`)
		}
	})
	if _, err := p.EnsureTokenSession(ctx, 0, modelB); err != nil {
		t.Fatalf("EnsureTokenSession: %v", err)
	}
	if _, err := p.DropTokenSession(ctx, 0, false); err != nil {
		t.Fatalf("DropTokenSession: %v", err)
	}
	if got := p.Snapshot()[0].PendingRefund; got != "inst-abc-123" {
		t.Fatalf("PendingRefund = %q, want inst-abc-123 (parked release)", got)
	}

	res, err := p.RefreshTokenRefund(ctx, 0)
	if err != nil {
		t.Fatalf("RefreshTokenRefund: %v", err)
	}
	if !res.Settled || res.Amount != 1.5 {
		t.Errorf("result = %+v, want Settled with Amount 1.5", res)
	}
	if deletes.Load() != 2 {
		t.Errorf("deletes = %d, want 2 (release + same-instance replay)", deletes.Load())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(carried) != 2 || carried[0] != "inst-abc-123" || carried[1] != "inst-abc-123" {
		t.Errorf("replay instance ids = %q, want both inst-abc-123 (same-instance replay)", carried)
	}
	psnap := p.Snapshot()[0]
	if psnap.PendingRefund != "" {
		t.Errorf("pool PendingRefund = %q, want cleared after settle", psnap.PendingRefund)
	}
	if psnap.LastRefund == nil || *psnap.LastRefund != 1.5 {
		t.Errorf("pool LastRefund = %+v, want 1.5 (mirrored session snapshot)", psnap.LastRefund)
	}

	before := deletes.Load()
	res, err = p.RefreshTokenRefund(ctx, 0)
	if err != nil {
		t.Fatalf("repeat RefreshTokenRefund: %v", err)
	}
	if res.Settled || res.Pending || res.Dropped {
		t.Errorf("repeat result = %+v, want zero (nothing parked)", res)
	}
	if deletes.Load() != before {
		t.Errorf("deletes grew %d -> %d on a no-op refresh, want no upstream traffic", before, deletes.Load())
	}
}

// TestRefreshTokenRefundDropsOnAccountSwitch pins the current-token match
// guard (CLI refreshRefund): when the account at the slot changes mid-flight
// (AUTH_TOKENS reload rebuilds the entry), the replay ran against the
// retired entry, so the result is dropped and the replacement account shows
// neither a pending nor a settled refund.
func TestRefreshTokenRefundDropsOnAccountSwitch(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	p := newTestPool(t, mock)
	ctx := context.Background()

	var deletes atomic.Int64
	arrived := make(chan struct{}, 8)
	release := make(chan struct{})
	// releaseAll unparks the blocked DELETE handlers. It MUST run on every
	// exit path: a Fatalf below Goexits the test goroutine, and a handler
	// still parked on <-release keeps its connection open, so the deferred
	// mock.Close() blocks until the go test timeout and the failure surfaces
	// as an opaque package timeout instead of the assertion that missed.
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseAll()
	mock.SessionHandler = activeSessionHandler(func(w http.ResponseWriter, _ *http.Request) {
		n := deletes.Add(1)
		arrived <- struct{}{}
		if n >= 2 {
			<-release
		}
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			_, _ = io.WriteString(w, `{"status":"ended","instanceId":"inst-abc-123","freebucksRefundPending":true}`)
		} else {
			_, _ = io.WriteString(w, `{"status":"ended","instanceId":"inst-abc-123","freebucksRefund":1.5}`)
		}
	})
	if _, err := p.EnsureTokenSession(ctx, 0, modelB); err != nil {
		t.Fatalf("EnsureTokenSession: %v", err)
	}
	if _, err := p.DropTokenSession(ctx, 0, false); err != nil {
		t.Fatalf("DropTokenSession: %v", err)
	}

	type outcome struct {
		res RefundRefreshResult
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := p.RefreshTokenRefund(ctx, 0)
		done <- outcome{res, err}
	}()
	// consumed tracks arrivals already attributed to counted DELETEs. Each
	// DELETE sends exactly one arrival, so consuming in order keeps the
	// channel in sync with the counter: a later wait cannot mistake a
	// stale buffered arrival for a new DELETE. (The old form seeded from
	// deletes.Load() but consumed from the channel, so a wait issued
	// after its DELETEs had already arrived could return on stale
	// arrivals — e.g. waitDeletes(3) returning with only 2 DELETEs, which
	// then surfaced as Settled instead of Dropped.)
	var consumed int64
	waitDeletes := func(n int64, what string) {
		t.Helper()
		for ; consumed < n; consumed++ {
			select {
			case <-arrived:
			case <-time.After(5 * time.Second):
				t.Fatalf("timed out waiting for %s DELETE (seen %d, want %d)", what, deletes.Load(), n)
			}
		}
	}
	// The replay DELETE is in flight (blocked on release).
	waitDeletes(2, "replay")

	// Swap the account mid-flight: SetConfig replaces the roster wholesale
	// before draining the retired entry (whose own replay also blocks).
	cur := p.cfg.Load()
	next := *cur
	next.AuthTokens = []string{"tok-replacement"}
	setCfgDone := make(chan struct{})
	go func() {
		defer close(setCfgDone)
		p.SetConfig(&next)
	}()
	// The retired entry's drain replay must also be in flight: the roster
	// swap precedes the drain, so the replay below runs against the old
	// account while the slot already resolves to the replacement.
	waitDeletes(3, "drain")
	releaseAll()

	select {
	case out := <-done:
		if out.err != nil {
			t.Fatalf("RefreshTokenRefund: %v", out.err)
		}
		if !out.res.Dropped {
			t.Errorf("result = %+v, want Dropped (account switched mid-flight)", out.res)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for RefreshTokenRefund after account switch")
	}
	select {
	case <-setCfgDone:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for SetConfig drain after account switch")
	}

	psnap := p.Snapshot()[0]
	if psnap.PendingRefund != "" {
		t.Errorf("replacement PendingRefund = %q, want empty (old receipt dropped)", psnap.PendingRefund)
	}
	if psnap.LastRefund != nil {
		t.Errorf("replacement LastRefund = %+v, want nil (old receipt dropped)", psnap.LastRefund)
	}
}

// TestRefreshTokenRefundSingleFlight pins the per-account cap: concurrent
// refreshes for one slot join the in-flight replay instead of re-DELETEing.
func TestRefreshTokenRefundSingleFlight(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	p := newTestPool(t, mock)
	ctx := context.Background()

	var deletes atomic.Int64
	release := make(chan struct{})
	mock.SessionHandler = activeSessionHandler(func(w http.ResponseWriter, _ *http.Request) {
		n := deletes.Add(1)
		if n >= 2 {
			<-release
		}
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			_, _ = io.WriteString(w, `{"status":"ended","instanceId":"inst-abc-123","freebucksRefundPending":true}`)
		} else {
			_, _ = io.WriteString(w, `{"status":"ended","instanceId":"inst-abc-123","freebucksRefund":1.5}`)
		}
	})
	if _, err := p.EnsureTokenSession(ctx, 0, modelB); err != nil {
		t.Fatalf("EnsureTokenSession: %v", err)
	}
	if _, err := p.DropTokenSession(ctx, 0, false); err != nil {
		t.Fatalf("DropTokenSession: %v", err)
	}

	const callers = 5
	type outcome struct {
		res RefundRefreshResult
		err error
	}
	results := make([]outcome, callers)
	var wg sync.WaitGroup
	started := make(chan struct{})
	for i := range callers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-started
			res, err := p.RefreshTokenRefund(ctx, 0)
			results[i] = outcome{res, err}
		}(i)
	}
	close(started)
	// Let every caller park on the flight, then release the single replay.
	deadline := time.Now().Add(5 * time.Second)
	for deletes.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	close(release)
	wg.Wait()
	if got := deletes.Load(); got != 2 {
		t.Errorf("deletes = %d, want 2 (one shared replay for %d callers)", got, callers)
	}
	for i, out := range results {
		if out.err != nil {
			t.Errorf("caller %d: RefreshTokenRefund: %v", i, out.err)
		} else if !out.res.Settled || out.res.Amount != 1.5 {
			t.Errorf("caller %d: result = %+v, want Settled 1.5 (shared flight)", i, out.res)
		}
	}
}

// TestReplayPendingRefundsSettlesParkedEntry pins the pool boot sweep: a
// refund parked pre-restart (persisted in the session store) replays exactly
// once through the single-flight RefreshTokenRefund path with the same
// instance id and settles.
func TestReplayPendingRefundsSettlesParkedEntry(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	p := newTestPool(t, mock)
	toks := p.roster.Load()
	client := (*toks)[0].client
	store := session.NewStore(filepath.Join(t.TempDir(), "state.json"))

	// Simulate a container restart: fresh store-backed manager, empty
	// memory; the store holds the pre-restart parked entry.
	mgr := session.NewManagerWithStore(client, store)
	(*toks)[0].session = mgr
	store.SaveRefund(client.TokenKey(), "inst-parked-7", time.Now(), nil)

	deletes := 0
	var replayedInstance string
	mock.SessionHandler = func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			http.NotFound(w, r)
			return
		}
		deletes++
		replayedInstance = r.Header.Get("x-freebuff-instance-id")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"ended","instanceId":"inst-parked-7","freebucksRefund":3.5}`)
	}
	replayed, err := p.ReplayPendingRefunds(context.Background())
	if err != nil {
		t.Fatalf("ReplayPendingRefunds: %v", err)
	}
	if replayed != 1 {
		t.Fatalf("replayed = %d, want 1 (one parked entry)", replayed)
	}
	if deletes != 1 {
		t.Fatalf("deletes = %d, want 1 (exactly one same-instance replay)", deletes)
	}
	if replayedInstance != "inst-parked-7" {
		t.Errorf("replayed instance = %q, want parked inst-parked-7", replayedInstance)
	}
	snap := mgr.Snapshot()
	if snap.PendingRefund != "" {
		t.Errorf("PendingRefund = %q, want cleared after settle", snap.PendingRefund)
	}
	if snap.LastRefund == nil || *snap.LastRefund != 3.5 {
		t.Errorf("LastRefund = %+v, want 3.5", snap.LastRefund)
	}
}

// TestReplayPendingRefundsIdleNoop pins the steady state: with nothing
// parked the sweep issues no upstream traffic.
func TestReplayPendingRefundsIdleNoop(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	p := newTestPool(t, mock)
	mock.SessionHandler = func(w http.ResponseWriter, r *http.Request) {
		t.Error("unexpected upstream call during idle sweep")
		http.NotFound(w, r)
	}
	replayed, err := p.ReplayPendingRefunds(context.Background())
	if err != nil {
		t.Fatalf("ReplayPendingRefunds: %v", err)
	}
	if replayed != 0 {
		t.Errorf("replayed = %d, want 0 (nothing parked)", replayed)
	}
}

// TestReplayPendingRefundsPartialError pins the sweep's warn-and-continue
// rule: when one slot's replay fails the entry stays parked (persisted) for
// the next trigger, the remaining slots still settle, and the sweep reports
// how many replays ran plus the first error.
func TestReplayPendingRefundsPartialError(t *testing.T) {
	mockFail := testutil.NewMock()
	defer mockFail.Close()
	mockOK := testutil.NewMock()
	defer mockOK.Close()
	p := newTestPool(t, mockFail, mockOK)
	toks := p.roster.Load()
	if len(*toks) != 2 {
		t.Fatalf("roster slots = %d, want 2", len(*toks))
	}
	store := session.NewStore(filepath.Join(t.TempDir(), "state.json"))
	keys := make([]string, 2)
	for i := range *toks {
		client := (*toks)[i].client
		(*toks)[i].session = session.NewManagerWithStore(client, store)
		keys[i] = client.TokenKey()
	}
	store.SaveRefund(keys[0], "inst-parked-fail", time.Now(), nil)
	store.SaveRefund(keys[1], "inst-parked-ok", time.Now(), nil)

	mockFail.SessionHandler = func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":"boom"}`)
	}
	mockOK.SessionHandler = func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"ended","instanceId":"inst-parked-ok","freebucksRefund":1.0}`)
	}
	replayed, err := p.ReplayPendingRefunds(context.Background())
	if err == nil {
		t.Error("ReplayPendingRefunds err = nil, want the failed slot's error")
	}
	if replayed != 1 {
		t.Errorf("replayed = %d, want 1 (failed slot stays parked, ok slot settles)", replayed)
	}
	if got := (*toks)[0].session.Snapshot().PendingRefund; got != "inst-parked-fail" {
		t.Errorf("slot 0 PendingRefund = %q, want still parked inst-parked-fail", got)
	}
	if pending, _, _ := store.LoadRefund(keys[0]); pending != "inst-parked-fail" {
		t.Errorf("stored slot 0 PendingRefund = %q, want still parked", pending)
	}
	if got := (*toks)[1].session.Snapshot().PendingRefund; got != "" {
		t.Errorf("slot 1 PendingRefund = %q, want cleared after settle", got)
	}
}
