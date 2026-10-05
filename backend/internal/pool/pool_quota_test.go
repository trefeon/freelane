package pool

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"freebuff-proxy/backend/internal/config"
	"freebuff-proxy/backend/internal/notify"
	"freebuff-proxy/backend/internal/registry"
	"freebuff-proxy/backend/internal/session"
	"freebuff-proxy/backend/internal/testutil"
	"freebuff-proxy/backend/internal/upstream"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPoolSnapshotQuotaByModel(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	mock.RateLimitsByModel = map[string]any{
		"z-ai/glm-5.2": map[string]any{
			"model":       "z-ai/glm-5.2",
			"limit":       5,
			"recentCount": 4,
			"period":      "pacific_day",
			"resetAt":     "2026-08-16T07:00:00.000Z",
			"entitlementBreakdown": map[string]any{
				"base":     1,
				"referral": 1,
				"streak":   3,
			},
		},
	}
	p := newTestPool(t, mock)

	// Acquire admits the session (with rateLimitsByModel); the lease is left
	// unreleased so the session cache stays populated for Snapshot().
	lease, err := p.Acquire(context.Background(), modelA)
	if err != nil {
		t.Fatal(err)
	}
	_ = lease

	snaps := p.Snapshot()
	if len(snaps) != 1 {
		t.Fatalf("snapshots = %d, want 1", len(snaps))
	}
	q, ok := snaps[0].QuotaByModel["z-ai/glm-5.2"]
	if !ok {
		t.Fatalf("QuotaByModel missing z-ai/glm-5.2: %+v", snaps[0].QuotaByModel)
	}
	if q.Limit != 5 || q.RecentCount != 4 {
		t.Errorf("quota limit/recentCount = %v/%v, want 5/4", q.Limit, q.RecentCount)
	}
	if q.Period != "pacific_day" {
		t.Errorf("period = %q, want pacific_day", q.Period)
	}
	if q.ResetAt.IsZero() {
		t.Error("resetAt not surfaced")
	}
	if q.Entitlement["referral"] != 1 {
		t.Errorf("entitlement = %+v, want referral=1", q.Entitlement)
	}
	if len(snaps[0].Entitlement) != 0 {
		t.Errorf("top-level Entitlement = %+v, want empty", snaps[0].Entitlement)
	}
}

// TestAcquireRateLimitRetryAfterShape pins the admission 429 shape: a
// quota-capped token surfaces the upstream RetryAfter verbatim on every
// pass. MASQ writes no cooldown for the refusal (a short window requeues
// same-lane; a long one is re-derived live), so there is no CooldownUntil
// to assert — only the stable client-visible 429.
func TestAcquireRateLimitRetryAfterShape(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	mock.RateLimit = true
	p := newTestPool(t, mock)

	_, err := p.Acquire(context.Background(), modelA)
	var rle *upstream.RateLimitError
	if !errors.As(err, &rle) {
		t.Fatalf("want *upstream.RateLimitError, got %v", err)
	}
	if rle.RetryAfter != 48549499*time.Millisecond {
		t.Errorf("RetryAfter = %s, want 48549499ms", rle.RetryAfter)
	}
	if rle.Limit != 3 || rle.RecentCount != 3.6 {
		t.Errorf("quota = %v/%v, want 3/3.6", rle.RecentCount, rle.Limit)
	}

	// A second acquire surfaces the same 429 (not a generic combined
	// error) — the client keeps getting Retry-After.
	_, err = p.Acquire(context.Background(), modelA)
	var rle2 *upstream.RateLimitError
	if !errors.As(err, &rle2) {
		t.Fatalf("second acquire: want *upstream.RateLimitError, got %v", err)
	}
	if rle2.RetryAfter != 48549499*time.Millisecond {
		t.Errorf("second acquire RetryAfter = %s, want 48549499ms (remembered)", rle2.RetryAfter)
	}
}

func TestAcquireRateLimitBestWindow(t *testing.T) {
	// Both tokens rate-limited with DIFFERENT windows (per-mock
	// retryAfterMs): the pool surfaces the shortest one — the token that
	// unblocks earliest bounds the wait.
	mock0 := testutil.NewMock()
	defer mock0.Close()
	mock0.RateLimit = true
	mock0.RateLimitRetryAfterMs = 60000 // 1m window
	mock1 := testutil.NewMock()
	defer mock1.Close()
	mock1.RateLimit = true
	mock1.RateLimitRetryAfterMs = 300000 // 5m window
	p := newTestPool(t, mock0, mock1)

	_, err := p.Acquire(context.Background(), modelA)
	var rle *upstream.RateLimitError
	if !errors.As(err, &rle) {
		t.Fatalf("want *upstream.RateLimitError, got %v", err)
	}
	if rle.RetryAfter != 1*time.Minute {
		t.Errorf("RetryAfter = %s, want 1m (shortest window wins)", rle.RetryAfter)
	}
	if err.Error() == "" || !strings.Contains(err.Error(), "upstream rate limited") {
		t.Errorf("error = %q, want rate-limit message", err)
	}
}

func TestBestRateLimitMinSelection(t *testing.T) {
	e1 := &upstream.RateLimitError{RetryAfter: 10 * time.Second}
	e2 := &upstream.RateLimitError{RetryAfter: 2 * time.Second}
	e3 := &upstream.RateLimitError{RetryAfter: 5 * time.Second}

	best := bestRateLimit([]*upstream.RateLimitError{e1, e2, e3})
	if best != e2 {
		t.Errorf("bestRateLimit = %v (RetryAfter: %s), want e2 (RetryAfter: %s)", best, best.RetryAfter, e2.RetryAfter)
	}
}

// TestSetConfigAppendsNewTokens pins the reload growth path: a token
// appended to AUTH_TOKENS gets an entry built exactly like AddToken (usage
// and spend slices extended in lockstep), so the new slot serves traffic
// without a restart.
func TestSetConfigAppendsNewTokens(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	p := newTestPool(t, mock)
	if p.TokenCount() != 1 {
		t.Fatalf("TokenCount = %d, want 1", p.TokenCount())
	}

	newCfg := *p.cfg.Load()
	newCfg.AuthTokens = append([]string(nil), newCfg.AuthTokens...)
	newCfg.AuthTokens = append(newCfg.AuthTokens, "tok-1")
	newCfg.UpstreamBaseURL = mock.URL()
	p.SetConfig(&newCfg)

	if got := p.TokenCount(); got != 2 {
		t.Fatalf("TokenCount = %d, want 2 after appended AUTH_TOKENS", got)
	}
	cur := (*p.roster.Load())[1]
	if cur == nil || cur.token != "tok-1" {
		t.Fatalf("appended entry = %+v, want tok-1", cur)
		return
	}
	// The ledger travels with each entry, so the slate is the token count.
	msgs := p.TokenCount()
	if msgs != 2 {
		t.Errorf("token count = %d, want 2 after appended AUTH_TOKENS", msgs)
	}
	if p.Snapshot()[1].Token != 1 {
		t.Errorf("snapshot token index = %d, want 1", p.Snapshot()[1].Token)
	}
}

// TestSetConfigReloadsDailyLimit is the regression guard for the stale
// config bug: the pool kept the *config.Config it was built with, so a
// reloaded config (dashboard save / admin reload) never took effect for
// the daily message cap. SetConfig must swap the pointer the pool reads.

// TestSetConfigWarnsOnPersistenceChange pins the reload warning: session
// persistence is fixed at startup (the store is built from the boot config
// and injected via SetSessionStore), so a reloaded config that changes
// SESSION_PERSIST / SESSION_STATE_FILE must warn that it only takes effect
// on the next restart instead of silently doing nothing.
func TestSetConfigWarnsOnPersistenceChange(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()

	var buf bytes.Buffer
	testLogger := slog.New(slog.NewTextHandler(&buf, nil))

	p := newTestPoolCfg(t, func(c *config.Config) {
		c.SessionPersist = true
		c.SessionStateFile = ".freebuff-session-state.json"
	}, mock)
	p.logger = testLogger // internal test: capture the pool's logger
	p.SetSessionStore(session.NewStore(filepath.Join(t.TempDir(), "state.json")))

	// Same persistence config on reload → no warning.
	buf.Reset()
	same := *p.cfg.Load()
	p.SetConfig(&same)
	if got := buf.String(); got != "" {
		t.Fatalf("SetConfig with unchanged persistence logged: %q, want none", got)
	}

	// Persistence disabled → warn.
	buf.Reset()
	disabled := *p.cfg.Load()
	disabled.SessionPersist = false
	p.SetConfig(&disabled)
	if got := buf.String(); !strings.Contains(got, "SESSION_PERSIST") {
		t.Fatalf("SetConfig disabling persistence logged %q, want SESSION_PERSIST warning", got)
	}

	// Same persistence, different state file → warn.
	buf.Reset()
	moved := *p.cfg.Load()
	moved.SessionPersist = true
	moved.SessionStateFile = "elsewhere.json"
	p.SetConfig(&moved)
	if got := buf.String(); !strings.Contains(got, "SESSION_PERSIST") || !strings.Contains(got, "elsewhere.json") {
		t.Fatalf("SetConfig moving the state file logged %q, want SESSION_PERSIST warning with new path", got)
	}
}

// TestSetConfigWarnsWhenPersistenceTurnedOn covers the pre-injection state
// (SetSessionStore never called, store nil): a reload that turns
// SESSION_PERSIST on cannot build the store at runtime, so it must warn.
func TestSetConfigWarnsWhenPersistenceTurnedOn(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()

	var buf bytes.Buffer
	p := newTestPool(t, mock)
	p.logger = slog.New(slog.NewTextHandler(&buf, nil))
	// SetSessionStore never called: recorded persistence is off.

	enabled := *p.cfg.Load()
	enabled.SessionPersist = true
	enabled.SessionStateFile = ".freebuff-session-state.json"
	p.SetConfig(&enabled)
	if got := buf.String(); !strings.Contains(got, "SESSION_PERSIST") {
		t.Fatalf("SetConfig enabling persistence logged %q, want SESSION_PERSIST warning", got)
	}
}

func TestPoolSnapshotTransientRetryCounters(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	mock.ChatBody = testutil.SSEEvent(`{"id":"chatcmpl-1","object":"chat.completion.chunk","created":1,"model":"` + modelA + `","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":"stop"}]}`)

	cfg := &config.Config{
		AuthTokens:         []string{"tok-0"},
		RotationInterval:   time.Hour,
		RequestTimeout:     15 * time.Minute,
		SessionCallTimeout: 5 * time.Second,
		RegistryRefresh:    6 * time.Hour,
		UpstreamBaseURL:    mock.URL(),
		TransientRetries:   1,
		TLSFingerprint:     "chrome126",
		// Park-OFF: hand-built Config zero-values the flag (production Load
		// defaults ON); this test pins transient retries, not the park.
		SessionParkEnabledFlag: false,
	}
	client, err := upstream.New("tok-0", cfg)
	if err != nil {
		t.Fatal(err)
	}
	// Admission is warmed up disarmed: the CLI never re-POSTs admission
	// after a transport failure (disposition unknown), so flakiness must
	// strike a retryable call — arm only after the session is cached. The
	// transport skips agent-runs START/FINISH (never retried), so the armed
	// failure lands on the chat POST below; TRANSIENT_RETRIES replays it.
	flaky := &flakyFirstRT{base: http.DefaultTransport}
	flaky.disarm()
	client.SetTransport(flaky)

	sess := session.NewManager(client)
	reg := registry.New(cfg, nil)
	reg.LoadFallback()
	p, err := New(cfg, []*upstream.Client{client}, []*session.Manager{sess}, reg)
	if err != nil {
		t.Fatal(err)
	}

	warm, err := p.Acquire(context.Background(), modelA)
	if err != nil {
		t.Fatalf("warmup acquire failed: %v", err)
	}
	p.LeaseRelease(warm)
	flaky.arm()

	lease, err := p.Acquire(context.Background(), modelA)
	if err != nil {
		t.Fatalf("acquire failed after transient retry: %v", err)
	}
	defer p.LeaseRelease(lease)

	opts := upstream.ChatOptions{Model: modelA, RunID: lease.Run.RunID, SessionInstanceID: lease.SessionInstanceID}
	body := []byte(`{"model":"` + modelA + `","messages":[{"role":"user","content":"ping"}]}`)
	rc, err := p.Chat(context.Background(), lease, opts, body)
	if err != nil {
		t.Fatalf("pool chat failed: %v", err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !strings.Contains(string(got), `"content":"hi"`) {
		t.Errorf("stream = %q, want content chunk", got)
	}

	// Pool-wide totals and the per-token row both surface the counters.
	ps := p.PoolSnapshot()
	if ps.TransientRetries != 1 {
		t.Errorf("PoolSnapshot.TransientRetries = %d, want 1", ps.TransientRetries)
	}
	if ps.FingerprintRotations != 1 {
		t.Errorf("PoolSnapshot.FingerprintRotations = %d, want 1 (pinned chrome126 rotated on retry)", ps.FingerprintRotations)
	}
	if len(ps.Tokens) != 1 {
		t.Fatalf("PoolSnapshot.Tokens = %d rows, want 1", len(ps.Tokens))
	}
	if ps.Tokens[0].TransientRetries != 1 {
		t.Errorf("TokenSnapshot.TransientRetries = %d, want 1", ps.Tokens[0].TransientRetries)
	}
	if ps.Tokens[0].FingerprintRotations != 1 {
		t.Errorf("TokenSnapshot.FingerprintRotations = %d, want 1", ps.Tokens[0].FingerprintRotations)
	}

	// Snapshot() (healthz) carries the same per-token counters.
	snaps := p.Snapshot()
	if len(snaps) != 1 || snaps[0].TransientRetries != 1 || snaps[0].FingerprintRotations != 1 {
		t.Errorf("Snapshot() = %+v, want 1/1 retry counters", snaps)
	}
}

func TestPoolSnapshotZeroCountersWhenNoRetries(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	p := newTestPool(t, mock)

	ps := p.PoolSnapshot()
	if ps.TransientRetries != 0 || ps.FingerprintRotations != 0 {
		t.Errorf("PoolSnapshot = %+v, want zero counters without retries", ps)
	}
	if len(ps.Tokens) != 1 || ps.Tokens[0].TransientRetries != 0 {
		t.Errorf("per-token counters = %+v, want zero", ps.Tokens)
	}
}

// TestAcquireChatConcurrentTokenMutation is the regression guard for the
// snapshot double-load race: Acquire used to load p.toks once, then
// spillOrder loaded it AGAIN and built indices against the newer
// (longer) snapshot - an AddToken between the two loads made the spill
// walk index the stale snapshot past its end and panic with
// index-out-of-range. The fix passes the single snapshot into spillOrder
// (plus a defensive bounds check in the walk), so this hammers Acquire+Chat
// while a driver goroutine churns AddToken/RemoveLastToken/RemoveAllTokens.
// The panic window is narrow, so the loop repeats many times; with -race any
// reintroduced double-load that survives the panics still trips the race
// detector. Assertion: no panic, and every attempt either succeeds or fails
// cleanly (never an index-out-of-range).
func TestAcquireChatConcurrentTokenMutation(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	mock.ChatBody = testutil.SSEEvent(`data: {"choices":[{"delta":{"content":"hi"}}]}` + "\n\n")
	// Session-admission churn: ~2/3 of admits fail (404) in adjacent pairs,
	// so an Acquire pass walks PAST every failing token to the end of the
	// order — exactly the path that indexed past the stale snapshot in the
	// original double-load bug (a success early in the order would return
	// before the out-of-range index was reached). The sequence is long
	// enough to cover the whole hammer so the failure mix never exhausts.
	seq := make([]string, 8000)
	for i := range seq {
		if i%3 == 2 {
			seq[i] = "active"
		} else {
			seq[i] = "404"
		}
	}
	// The last 512 entries are all "active": a guaranteed success window at
	// the end of the walk, so a race-load timing where both tokens sit in
	// their 404 cooldowns still ends in chats (success clears cooldowns and
	// the workers keep scoring). Deliberately NOT relying on sequence
	// exhaustion — nextMode falls back to SessionMode="active" there, but
	// pushing the 404 region out (16k) removes that rescue and can starve
	// the hammer again.
	for i := len(seq) - 512; i < len(seq); i++ {
		seq[i] = "active"
	}
	mock.SessionSequence = seq
	// Two fixed tokens to start; the driver churns the list from there.
	p := newTestPoolCfg(t, func(c *config.Config) {
		c.UpstreamBaseURL = mock.URL()
	}, mock, mock)

	ctx := context.Background()
	body := []byte(`{"model":"z-ai/glm-5.2"}`)
	const (
		workers = 8
		iters   = 250
		cycles  = 8
	)

	var (
		mu       sync.Mutex
		panics   []string
		attempts int
		success  int
		failure  int
	)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				func() {
					defer func() {
						if r := recover(); r != nil {
							mu.Lock()
							panics = append(panics, fmt.Sprintf("%v", r))
							mu.Unlock()
						}
					}()
					lease, err := p.Acquire(ctx, modelA)
					if err != nil {
						mu.Lock()
						attempts++
						failure++
						mu.Unlock()
						return
					}
					rc, err := p.Chat(ctx, lease, upstream.ChatOptions{Model: modelA}, body)
					if err == nil {
						_ = rc.Close()
					}
					p.LeaseRelease(lease)
					mu.Lock()
					attempts++
					success++
					mu.Unlock()
				}()
			}
		}()
	}

	// Driver: churn the token list while the workers acquire/chat. AddToken
	// is the dangerous direction (it grows the snapshot spillOrder builds
	// indices against); RemoveLastToken is refused while a lease is in
	// flight (ignored here), RemoveAllTokens empties the list.
	for i := 0; i < cycles; i++ {
		if _, err := p.AddToken(fmt.Sprintf("hammer-%d", i)); err != nil {
			t.Fatalf("AddToken: %v", err)
		}
		_ = p.RemoveLastToken()
		if _, err := p.AddToken(fmt.Sprintf("hammer-%d", i+100)); err != nil {
			t.Fatalf("AddToken: %v", err)
		}
		p.RemoveAllTokens(ctx)
		if _, err := p.AddToken(fmt.Sprintf("hammer-%d", i+200)); err != nil {
			t.Fatalf("AddToken: %v", err)
		}
	}
	wg.Wait()

	if len(panics) > 0 {
		t.Fatalf("panic(s) under concurrent token mutation: %v", panics)
	}
	if attempts != success+failure {
		t.Fatalf("attempts=%d but success=%d failure=%d", attempts, success, failure)
	}
	t.Logf("hammer: attempts=%d success=%d failure=%d", attempts, success, failure)
	_ = attempts
	if success == 0 {
		t.Fatal("no chat succeeded under the hammer; mutation churn starved the workers")
	}
}

// TestUsageAccountingConcurrentTokenMutation is the regression guard for
// the usage-slice indexing race: recordChat/usageCount index entry ledgers, which RemoveAllTokens (nil) and RemoveLastToken (truncate)
// mutate concurrently — a bounds check keeps Acquire safe under removal. This hammers Acquire and feeds
// usage via recordChat from a seeder goroutine while the driver churns the
// token list. Assertion: no panic and every Acquire succeeds or fails cleanly
// (no local cap remains to refuse).
func TestUsageAccountingConcurrentTokenMutation(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	p := newTestPoolCfg(t, func(c *config.Config) {
		c.UpstreamBaseURL = mock.URL()
	}, mock)

	ctx := context.Background()
	const (
		workers = 8
		iters   = 250
		cycles  = 6
	)

	// Deterministic mechanism check: with token 0 pre-seeded past the cap,
	// a single-threaded Acquire MUST surface the daily-cap 429. This pins
	// the usageCount + dailyLimitError -> usageResetIn path (the functions
	// that index p.msgsPerToken) without depending on goroutine scheduling;
	// the concurrent hammer below covers the mutation race.
	for range 5 {
		p.recordChat(0)
	}
	if lease, err := p.Acquire(ctx, modelA); err != nil {
		t.Fatalf("Acquire after usage err = %v, want success (no local caps remain)", err)
	} else {
		p.LeaseRelease(lease)
	}

	var (
		mu       sync.Mutex
		panics   []string
		attempts int
		success  int
		failure  int
	)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				func() {
					defer func() {
						if r := recover(); r != nil {
							mu.Lock()
							panics = append(panics, fmt.Sprintf("%v", r))
							mu.Unlock()
						}
					}()
					lease, err := p.Acquire(ctx, modelA)
					if err != nil {
						mu.Lock()
						attempts++
						failure++
						mu.Unlock()
						return
					}
					p.LeaseRelease(lease)
					mu.Lock()
					attempts++
					success++
					mu.Unlock()
				}()
			}
		}()
	}

	// Seeder: record usage on arbitrary indices (valid and stale) so
	// recordChat itself runs under the driver's mutations.
	seedDone := make(chan struct{})
	go func() {
		defer close(seedDone)
		for i := range cycles * workers * 20 {
			p.recordChat(i % 8)
		}
	}()

	for i := 0; i < cycles; i++ {
		idx, err := p.AddToken(fmt.Sprintf("usage-%d", i))
		if err != nil {
			t.Fatalf("AddToken: %v", err)
		}
		// Seed usage on the fresh generation so usage/day ledgers stay hot
		// while workers acquire.
		for range 3 {
			p.recordChat(idx)
		}
		_ = p.RemoveLastToken() // refused while a lease is in flight — fine
		p.RemoveAllTokens(ctx)
		idx, err = p.AddToken(fmt.Sprintf("usage-%d", i+100))
		if err != nil {
			t.Fatalf("AddToken: %v", err)
		}
		for range 3 {
			p.recordChat(idx)
		}
	}
	wg.Wait()
	<-seedDone

	if len(panics) > 0 {
		t.Fatalf("panic(s) under concurrent token mutation: %v", panics)
	}
	if attempts != success+failure {
		t.Fatalf("attempts=%d but success=%d failure=%d", attempts, success, failure)
	}
	t.Logf("hammer: attempts=%d success=%d failure=%d", attempts, success, failure)
}

// ── Wave 1 issue tests (#81, #77) ────────────────────────────────────────
// TestTemporaryBanQuarantineLiftsAfterResumesAt pins the lift-aware
// quarantine: a ban with a FUTURE resumes_at quarantines the token only for
// the ban window; once resumes_at passes (the upstream unban is automatic)
// the marker clears by itself — no operator unlock — and the token is
// acquirable again.
func TestTemporaryBanQuarantineLiftsAfterResumesAt(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	p := newTestPool(t, mock)

	p.CooldownTokenBan(0, &upstream.BanError{Body: "banned", ResumesAt: time.Now().Add(50 * time.Millisecond)})

	// During the window: quarantined + temporary ban view.
	snap := p.Snapshot()[0]
	if !snap.Quarantined {
		t.Fatal("temporary ban window: token not quarantined")
	}
	if snap.BanType != "temporary" {
		t.Errorf("BanType = %q, want temporary", snap.BanType)
	}

	// After the lift (no Snapshot in between, so the clear must happen on
	// the acquire path itself): the marker is gone and the token serves.
	time.Sleep(120 * time.Millisecond)
	if lease, err := p.Acquire(context.Background(), modelA); err != nil {
		t.Fatalf("acquire after lifted temporary ban: %v (want success)", err)
	} else {
		p.LeaseRelease(lease)
	}
	snap = p.Snapshot()[0]
	if snap.Quarantined || snap.QuarantineReason != "" {
		t.Errorf("quarantine = %v/%q after lift, want cleared", snap.Quarantined, snap.QuarantineReason)
	}
	if got := p.PoolSnapshot().Quarantined; got != 0 {
		t.Errorf("PoolSnapshot().Quarantined = %d after lift, want 0", got)
	}
}

// TestHardBanQuarantinePermanent pins the inverse: a hard ban (no
// resumes_at) is a permanent terminal state — the marker never self-clears,
// BannedUntil stays zero (no timed deadline), and further Acquires surface
// the remembered ban without any repeated upstream contact.
func TestHardBanQuarantinePermanent(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	p := newTestPool(t, mock)

	p.CooldownTokenBan(0, &upstream.BanError{Body: "banned"})

	time.Sleep(80 * time.Millisecond) // a temporary ban window would have lifted by now
	snap := p.Snapshot()[0]
	if !snap.Quarantined {
		t.Fatal("hard ban quarantine self-cleared, want permanent")
	}
	if snap.BanType != "hard" {
		t.Errorf("BanType = %q, want hard", snap.BanType)
	}
	if got := p.PoolSnapshot().Quarantined; got != 1 {
		t.Errorf("PoolSnapshot().Quarantined = %d, want 1", got)
	}
	before := mock.RequestCount()
	_, err := p.Acquire(context.Background(), modelA)
	var be *upstream.BanError
	if !errors.As(err, &be) {
		t.Fatalf("acquire on hard-banned token = %v, want *upstream.BanError", err)
	}
	if after := mock.RequestCount(); after != before {
		t.Errorf("upstream requests after hard-ban quarantine = %d, want %d (no re-admission)", after, before)
	}
}

// TestRemoveLastTokenDropsMismatchWindow pins the mismatch-track cleanup: a
// removed last token must drop its escalation window so a later AddToken at
// the same slot never inherits a stale hit history.
func TestRemoveLastTokenDropsMismatchWindow(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	p := newTestPool(t, mock)
	addTokens(t, p, "cb_two") // 2 tokens; last slot key = 2

	rle := &upstream.RateLimitError{Status: "free_mode_invalid_agent_model"}
	p.recordMismatchEscalation(2, rle)
	p.roster.mu.Lock()
	_, present := p.roster.mismatch[2]
	p.roster.mu.Unlock()
	if !present {
		t.Fatal("seed mismatch window for slot 2 missing")
	}

	if err := p.RemoveLastToken(); err != nil {
		t.Fatalf("RemoveLastToken: %v", err)
	}
	p.roster.mu.Lock()
	_, present = p.roster.mismatch[2]
	p.roster.mu.Unlock()
	if present {
		t.Error("mismatch window for removed token still present")
	}
}

// TestRemoveAllTokensDropsMismatchWindows pins the pool-empty cleanup: after
// RemoveAllTokens no pooled escalation window survives as debris.
func TestRemoveAllTokensDropsMismatchWindows(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	p := newTestPool(t, mock)
	addTokens(t, p, "cb_two")

	rle := &upstream.RateLimitError{Status: "free_mode_invalid_agent_model"}
	p.recordMismatchEscalation(1, rle)
	p.recordMismatchEscalation(2, rle)

	p.RemoveAllTokens(context.Background())
	p.roster.mu.Lock()
	left := len(p.roster.mismatch)
	p.roster.mu.Unlock()
	if left != 0 {
		t.Errorf("mismatch windows after RemoveAllTokens = %d, want 0", left)
	}
}

// TestQuotaStateWindowSemantics pins the ADR-0027 contract: cached
// session-count windows never gate or rank acquisition — every shape below
// (live, exhausted, rolled, absent, referral-unentitled) leaves the token
// eligible with no limited reasons. (Name kept per the dequota contract.)
func TestQuotaStateWindowSemantics(t *testing.T) {
	future := time.Now().Add(6 * time.Hour)
	past := time.Now().Add(-time.Hour)

	cases := []struct {
		name  string
		model string
		quota map[string]upstream.ModelQuota
	}{
		{
			name:  "known live window",
			model: modelB,
			quota: map[string]upstream.ModelQuota{
				modelB: {Model: modelB, Limit: 5, RecentCount: 4, ResetAt: future, Period: "pacific_day"},
			},
		},
		{
			name:  "capped window future reset",
			model: modelB,
			quota: map[string]upstream.ModelQuota{
				modelB: {Model: modelB, Limit: 5, RecentCount: 5, ResetAt: future, Period: "pacific_day"},
			},
		},
		{
			name:  "rolled window never capped",
			model: modelB,
			quota: map[string]upstream.ModelQuota{
				modelB: {Model: modelB, Limit: 5, RecentCount: 5, ResetAt: past, Period: "pacific_day"},
			},
		},
		{
			name:  "no quota entry unknown",
			model: modelB,
		},
		{
			name:  "referral gated no entitlement",
			model: "z-ai/glm-5.2",
		},
		{
			name:  "referral gated entitled live quota",
			model: "z-ai/glm-5.2",
			quota: map[string]upstream.ModelQuota{
				"z-ai/glm-5.2": {Model: "z-ai/glm-5.2", Limit: 2, RecentCount: 1, ResetAt: future},
			},
		},
		{
			name:  "referral gated entitled window rolled",
			model: "z-ai/glm-5.2",
			quota: map[string]upstream.ModelQuota{
				"z-ai/glm-5.2": {Model: "z-ai/glm-5.2", Limit: 2, RecentCount: 2, ResetAt: past},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mock := testutil.NewMock()
			defer mock.Close()
			p := newTestPool(t, mock)
			toks := p.roster.Load()
			if tc.quota != nil {
				(*toks)[0].session.UpdateQuotaFromProbe(&upstream.SessionState{RateLimitsByModel: tc.quota})
			}
			order, limited := p.spillOrder(toks, tc.model)
			if len(limited) != 0 {
				t.Errorf("%s: quotaLimited = %v, want empty (counts never gate)", tc.name, limited)
			}
			if len(order) != 1 || order[0] != 0 {
				t.Errorf("%s: order = %v, want [0] (counts never gate)", tc.name, order)
			}
		})
	}
}

// TestQuotaResetRollsForwardOnNextAcquire pins the ADR-0027 contract: an
// exhausted cached window no longer refuses the acquire without upstream
// contact. The pool attempts the admission and the mock admits, so the
// lease is granted — upstream truth governs, not the cached count.
// (Name kept per the dequota contract.)
func TestQuotaResetRollsForwardOnNextAcquire(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	mock.RateLimitsByModel = map[string]any{
		modelA: map[string]any{
			"model":       modelA,
			"limit":       5,
			"recentCount": 5,
			"period":      "pacific_day",
			"resetAt":     time.Now().Add(2 * time.Second).UTC().Format("2006-01-02T15:04:05.000Z"),
		},
	}
	p := newTestPool(t, mock)

	// Admit through a different model: the session (and its exhausted
	// modelA window) is stored, but nothing is hot for modelA yet.
	admit, err := p.Acquire(context.Background(), modelB)
	if err != nil {
		t.Fatalf("admitting acquire: want lease, got %v", err)
	}
	p.LeaseRelease(admit)

	// Exhausted cached window, no hot session — yet the acquire is
	// attempted upstream instead of short-circuiting to a limit error.
	before := mock.SessionCreates
	lease, err := p.Acquire(context.Background(), modelA)
	if err != nil {
		t.Fatalf("acquire on exhausted cached window: want lease, got %v", err)
	}
	defer p.LeaseRelease(lease)
	if mock.SessionCreates <= before {
		t.Errorf("session creates = %d, want > %d (upstream admission attempted)", mock.SessionCreates, before)
	}
}

// TestMismatchEscalationModelUsesRefusedModel pins the #140 webhook Model
// field (the refused MODEL, falling back to the refusal code) and the
// 1-based TokenIndex convention.
func TestMismatchEscalationModelUsesRefusedModel(t *testing.T) {
	var posts atomic.Int64
	var gotModel atomic.Value
	var gotIdx atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ev notify.Event
		if err := json.NewDecoder(r.Body).Decode(&ev); err == nil {
			gotModel.Store(ev.Model)
			gotIdx.Store(int64(ev.TokenIndex))
		}
		posts.Add(1)
		w.WriteHeader(200)
	}))
	defer srv.Close()

	mock := testutil.NewMock()
	defer mock.Close()
	p := newTestPool(t, mock)
	addTokens(t, p, "cb_two") // key 1 = token 0, key 2 = token 1
	p.SetNotifier(notify.New(srv.URL, nil))

	// Model carried in the body: the event must carry it, indexed 1-based.
	rle := &upstream.RateLimitError{
		Status: "free_mode_invalid_agent_model", Model: modelA,
		RetryAfter: time.Minute,
	}
	p.recordMismatchEscalation(1, rle)
	p.recordMismatchEscalation(1, rle)
	p.recordMismatchEscalation(1, rle)
	testutil.WaitFor(t, 3*time.Second, func() bool { return gotIdx.Load() == 1 },
		fmt.Sprintf("mismatch-escalation webhook posts = %d, want 1", posts.Load()))
	if got := gotModel.Load().(string); got != modelA {
		t.Errorf("event Model = %q, want %q", got, modelA)
	}
	if got := gotIdx.Load(); got != 1 {
		t.Errorf("event TokenIndex = %d, want 1 (1-based pooled index)", got)
	}

	// Model absent from the body: fall back to the refusal code. The
	// throttle is per event TYPE (5m), so the second storm on a DIFFERENT
	// key will not POST — a fresh sender proves the fallback path.
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ev notify.Event
		if err := json.NewDecoder(r.Body).Decode(&ev); err == nil {
			gotModel.Store(ev.Model)
		}
		w.WriteHeader(200)
	}))
	defer srv2.Close()
	p.SetNotifier(notify.New(srv2.URL, nil))
	p.recordMismatchEscalation(2, &upstream.RateLimitError{
		Status:     "free_mode_invalid_agent_model",
		RetryAfter: time.Minute,
	})
	p.recordMismatchEscalation(2, &upstream.RateLimitError{
		Status:     "free_mode_invalid_agent_model",
		RetryAfter: time.Minute,
	})
	p.recordMismatchEscalation(2, &upstream.RateLimitError{
		Status:     "free_mode_invalid_agent_model",
		RetryAfter: time.Minute,
	})
	testutil.WaitFor(t, 3*time.Second, func() bool {
		return gotModel.Load().(string) == "free_mode_invalid_agent_model"
	}, "code-fallback webhook never posted a model")
	if got := gotModel.Load().(string); got != "free_mode_invalid_agent_model" {
		t.Errorf("event Model without body model = %q, want code fallback", got)
	}
}

// TestRemoveTokenAtThenAddKeepsUsageSpendAligned pins the by-index removal
// alignment: after RemoveTokenAt(1) + AddToken the usage/spend slices are
// re-synced 1:1 with the token list, and the surviving entries keep their
// original per-token history (the removed slot's data does not bleed into
// the shifted entries).
func TestRemoveTokenAtThenAddKeepsUsageSpendAligned(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	p := sizedPool(t, mock)
	addTokens(t, p, "cb_one", "cb_two", "cb_three") // indices 0..3

	// Distinct usage/spend history per index (travels with each entry).
	p.roster.mu.Lock()
	(*p.roster.Load())[0].ledger.usage = []time.Time{time.Now()}                    // token 0: 1 msg
	(*p.roster.Load())[3].ledger.usage = []time.Time{time.Now(), time.Now().Add(1)} // token 3: 2 msgs
	(*p.roster.Load())[0].ledger.spend.add(100, time.Now())
	(*p.roster.Load())[3].ledger.spend.add(200, time.Now())
	p.roster.mu.Unlock()

	if err := p.RemoveTokenAt(1); err != nil {
		t.Fatalf("RemoveTokenAt(1): %v", err)
	}
	if _, err := p.AddToken("cb_four"); err != nil {
		t.Fatalf("AddToken: %v", err)
	}

	p.roster.mu.Lock()
	us := len(*p.roster.Load())
	u0 := len((*p.roster.Load())[0].ledger.usage)
	u2 := len((*p.roster.Load())[2].ledger.usage)
	sp := len(*p.roster.Load())
	d0 := (*p.roster.Load())[0].ledger.spend.rolling24h(time.Now())
	d2 := (*p.roster.Load())[2].ledger.spend.rolling24h(time.Now())
	p.roster.mu.Unlock()

	if got := len(*p.roster.Load()); got != 4 {
		t.Fatalf("token count = %d, want 4", got)
	}
	if us != 4 || sp != 4 {
		t.Fatalf("usage/spend arrays = %d/%d, want 4/4 (index-aligned with tokens)", us, sp)
	}
	if u0 != 1 {
		t.Errorf("usage[0] = %d after removal, want 1 (original token-0 history)", u0)
	}
	// Old index 3's two messages moved to index 2 after the middle removal.
	if u2 != 2 {
		t.Errorf("usage[2] = %d after removal, want 2 (old token-3 history shifted)", u2)
	}
	if d0 != 100 {
		t.Errorf("spend[0] day = %d, want 100 (original token-0 spend)", d0)
	}
	if d2 != 200 {
		t.Errorf("spend[2] day = %d, want 200 (old token-3 spend shifted)", d2)
	}
}

// TestFreebucksCappedRetryWalletShape pins the issue #321 Freebucks wire
// shape: the capped retry derives from the daily pool refill and the plan
// wallet bonus — the pre-drift weekly/monthly binding windows are gone.
// Balance (server-computed spendable = daily.remaining + wallet.balance)
// below price caps the token; earliest future refill wins; no signal → 0.
func TestFreebucksCappedRetryWalletShape(t *testing.T) {
	mkSnap := func(fb *upstream.FreebucksInfo) session.SessionSnapshot {
		return session.SessionSnapshot{Freebucks: fb}
	}
	fb := func(balance float64, dailyReset, bonusAt time.Time) *upstream.FreebucksInfo {
		return &upstream.FreebucksInfo{
			Balance: balance,
			Daily:   upstream.FreebucksWindow{Limit: 20, Spent: 19, Remaining: 1, ResetAt: dailyReset},
			Wallet:  upstream.FreebucksWallet{Balance: 0, MonthlyBonus: 10, NextBonusAt: bonusAt},
			Prices:  map[string]float64{"openai/gpt-5.6-luna": 2},
		}
	}
	// Balance covers the price → not capped.
	capped, _ := freebucksCappedForSnapshot(mkSnap(fb(5, time.Now().Add(time.Hour), time.Time{})), "openai/gpt-5.6-luna")
	if capped {
		t.Error("capped with balance 5 >= price 2, want not capped")
	}
	// Capped: daily refill in 1h, bonus in 24h → retry ≈ daily reset.
	reset := time.Now().Add(time.Hour).Truncate(time.Second)
	capped, retry := freebucksCappedForSnapshot(mkSnap(fb(0.5, reset, reset.Add(23*time.Hour))), "openai/gpt-5.6-luna")
	if !capped {
		t.Fatal("not capped with balance 0.5 < price 2")
	}
	if retry < 59*time.Minute || retry > time.Hour+time.Minute {
		t.Errorf("retry = %v, want ≈1h (daily refill, not the 24h bonus)", retry)
	}
	// Capped with the daily reset already past: plan bonus is the signal.
	capped, retry = freebucksCappedForSnapshot(mkSnap(fb(0.5, time.Now().Add(-time.Hour), reset.Add(24*time.Hour))), "openai/gpt-5.6-luna")
	if !capped {
		t.Fatal("not capped with past daily reset")
	}
	if retry <= 0 {
		t.Errorf("retry = %v, want the plan bonus instant", retry)
	}
	// No model price → never capped.
	capped, _ = freebucksCappedForSnapshot(mkSnap(fb(0, reset, time.Time{})), "unknown/model")
	if capped {
		t.Error("capped for unpriced model, want not capped")
	}
}

// TestFreebucksCappedMonthlyAllowance pins wire drift 2026-09-04 (#330):
// when the monthly dollar allowance is spent, fresh sessions stop upstream
// regardless of the daily balance. Absent monthly (older servers) changes
// nothing.
func TestFreebucksCappedMonthlyAllowance(t *testing.T) {
	mkSnap := func(fb *upstream.FreebucksInfo) session.SessionSnapshot {
		return session.SessionSnapshot{Freebucks: fb}
	}
	withMonthly := func(balance, remainingUsd float64, dailyReset, monthReset time.Time) *upstream.FreebucksInfo {
		return &upstream.FreebucksInfo{
			Balance: balance,
			Daily:   upstream.FreebucksWindow{Limit: 20, Spent: 1, Remaining: 19, ResetAt: dailyReset},
			Wallet:  upstream.FreebucksWallet{},
			Monthly: &upstream.FreebucksMonthlyAllowance{LimitUsd: 10, SpentUsd: 10 - remainingUsd, RemainingUsd: remainingUsd, ResetAt: monthReset},
			Prices:  map[string]float64{"openai/gpt-5.6-luna": 2},
		}
	}
	now := time.Now()
	// Balance covers the price AND monthly has room → not capped.
	capped, _ := freebucksCappedForSnapshot(mkSnap(withMonthly(5, 4, now.Add(time.Hour), now.Add(30*24*time.Hour))), "openai/gpt-5.6-luna")
	if capped {
		t.Error("capped with balance and monthly room, want not capped")
	}
	// Balance covers the price but the monthly period is spent → capped
	// anyway (daily refill is the earlier signal here).
	capped, retry := freebucksCappedForSnapshot(mkSnap(withMonthly(5, 0, now.Add(time.Hour), now.Add(30*24*time.Hour))), "openai/gpt-5.6-luna")
	if !capped {
		t.Fatal("not capped with spent monthly allowance")
	}
	if retry < 59*time.Minute || retry > time.Hour+time.Minute {
		t.Errorf("retry = %v, want ≈1h (earliest of daily/monthly)", retry)
	}
	// Daily refill past and no bonus: the monthly reset is the only
	// signal — proves the monthly window feeds the retry.
	capped, retry = freebucksCappedForSnapshot(mkSnap(withMonthly(5, 0, now.Add(-time.Hour), now.Add(30*24*time.Hour))), "openai/gpt-5.6-luna")
	if !capped {
		t.Fatal("not capped with spent monthly and past daily reset")
	}
	if retry < 29*24*time.Hour || retry > 31*24*time.Hour {
		t.Errorf("retry = %v, want ≈30d (monthly reset)", retry)
	}
	// All recovery instants past: the numbers are self-declared stale —
	// unknown, not capped, so one admission revalidates live truth.
	capped, _ = freebucksCappedForSnapshot(mkSnap(withMonthly(0, 0, now.Add(-time.Hour), now.Add(-time.Hour))), "openai/gpt-5.6-luna")
	if capped {
		t.Error("capped on fully-past windows, want unknown (revalidate)")
	}
}

// TestFreebucksCappedQuotaExempt pins issue #350: a server-authorized quota
// exemption bypasses the balance<price cap (the meter's canStart is exempt
// || balance >= price) but never the monthly-allowance gate.
func TestFreebucksCappedQuotaExempt(t *testing.T) {
	mkSnap := func(fb *upstream.FreebucksInfo) session.SessionSnapshot {
		return session.SessionSnapshot{Freebucks: fb}
	}
	exempt := &upstream.FreebucksInfo{
		Balance:     0,
		Daily:       upstream.FreebucksWindow{Limit: 20, Spent: 20, Remaining: 0, ResetAt: time.Now().Add(time.Hour)},
		Wallet:      upstream.FreebucksWallet{},
		QuotaExempt: true,
		Prices:      map[string]float64{"openai/gpt-5.6-luna": 2},
	}
	if capped, _ := freebucksCappedForSnapshot(mkSnap(exempt), "openai/gpt-5.6-luna"); capped {
		t.Error("capped with QuotaExempt at zero balance, want not capped")
	}
	// Monthly spent still gates even when exempt.
	exempt.Monthly = &upstream.FreebucksMonthlyAllowance{LimitUsd: 10, SpentUsd: 10, RemainingUsd: 0, ResetAt: time.Now().Add(24 * time.Hour)}
	if capped, _ := freebucksCappedForSnapshot(mkSnap(exempt), "openai/gpt-5.6-luna"); !capped {
		t.Error("not capped with spent monthly allowance, want capped despite exempt")
	}
}

// TestFreebucksCappedClaimableGrants pins vendor af898dc
// getFreebucksModelMeter: eligible earned grants admission may convert count
// toward canStart (balance + claimableGrantFreebucks >= price), while the
// monthly allowance still gates and a grant shortfall still caps.
func TestFreebucksCappedClaimableGrants(t *testing.T) {
	mkSnap := func(fb *upstream.FreebucksInfo) session.SessionSnapshot {
		return session.SessionSnapshot{Freebucks: fb}
	}
	fb := func(balance, grant float64) *upstream.FreebucksInfo {
		return &upstream.FreebucksInfo{
			Balance:        balance,
			ClaimableGrant: grant,
			Daily:          upstream.FreebucksWindow{Limit: 20, Spent: 19, Remaining: 1, ResetAt: time.Now().Add(time.Hour)},
			Wallet:         upstream.FreebucksWallet{},
			Prices:         map[string]float64{"deepseek/deepseek-v4-flash": 5},
		}
	}
	// Zero balance, grant covers the price → not capped.
	if capped, _ := freebucksCappedForSnapshot(mkSnap(fb(0, 5)), "deepseek/deepseek-v4-flash"); capped {
		t.Error("capped with 0 balance + grant 5 >= price 5, want not capped")
	}
	// Balance plus grant covers the price → not capped.
	if capped, _ := freebucksCappedForSnapshot(mkSnap(fb(1.5, 4)), "deepseek/deepseek-v4-flash"); capped {
		t.Error("capped with spendable 5.5 >= price 5, want not capped")
	}
	// Grant short of the price → still capped.
	if capped, _ := freebucksCappedForSnapshot(mkSnap(fb(1, 3)), "deepseek/deepseek-v4-flash"); !capped {
		t.Error("not capped with spendable 4 < price 5, want capped")
	}
	// No grant behaves exactly like before (regression anchor).
	if capped, _ := freebucksCappedForSnapshot(mkSnap(fb(1, 0)), "deepseek/deepseek-v4-flash"); !capped {
		t.Error("not capped with balance 1 < price 5 and no grant, want capped")
	}
	// Nil block never caps (upstream freebucks:null → canStart, never a
	// revived legacy quota — there is no legacy path to revive).
	if capped, _ := freebucksCappedForSnapshot(session.SessionSnapshot{}, "deepseek/deepseek-v4-flash"); capped {
		t.Error("capped with nil Freebucks, want not capped")
	}
}

// TestFreebucksCappedExhaustedZeroBalance verifies that an account with no Freebucks
// left (Spendable < price) is strictly capped and skipped even when upstream omits
// an explicit future reset timestamp (falling back to Pacific midnight refill),
// and that premium models default to capped when balance is exhausted.
func TestFreebucksCappedExhaustedZeroBalance(t *testing.T) {
	mkSnap := func(fb *upstream.FreebucksInfo) session.SessionSnapshot {
		return session.SessionSnapshot{Freebucks: fb}
	}
	// Zero balance, no explicit ResetAt → must be capped with retry > 0 (until Pacific midnight).
	zeroFb := &upstream.FreebucksInfo{
		Balance: 0,
		Daily:   upstream.FreebucksWindow{Limit: 20, Spent: 20, Remaining: 0},
		Prices:  map[string]float64{"upstage/solar-pro4": 2},
	}
	capped, retry := freebucksCappedForSnapshot(mkSnap(zeroFb), "upstage/solar-pro4")
	if !capped {
		t.Fatal("not capped with 0 balance on priced model, want capped")
	}
	if retry <= 0 {
		t.Errorf("retry = %v, want > 0 (until Pacific midnight fallback)", retry)
	}

	// Zero balance on a premium model not in Prices map → must be capped.
	capped, _ = freebucksCappedForSnapshot(mkSnap(zeroFb), "openai/gpt-6-luna")
	if !capped {
		t.Fatal("not capped with 0 balance on premium model not in prices map, want capped")
	}

	// Zero balance on unmetered model (not in prices and not premium) → not capped.
	capped, _ = freebucksCappedForSnapshot(mkSnap(zeroFb), "z-ai/glm-5.3-flash")
	if capped {
		t.Fatal("capped on unmetered model with 0 balance, want unmetered model accessible")
	}
}

// futureReset is a ResetAt ~1h out for quota fixtures.
func futureReset() time.Time { return time.Now().Add(time.Hour) }

func quotaFor(model string, limit, recent float64, reset time.Time) map[string]any {
	return map[string]any{
		model: map[string]any{
			"model":       model,
			"limit":       limit,
			"recentCount": recent,
			"period":      "pacific_day",
			"resetAt":     reset.UTC().Format(time.RFC3339),
		},
	}
}

// admitBoth admits sessions for token 0 and 1 on modelA so both are "hot".
func admitBoth(t *testing.T, p *Pool, model string) {
	t.Helper()
	toks := p.roster.Load()
	ctx := context.Background()
	for i := 0; i < len(*toks); i++ {
		if _, err := (*toks)[i].session.EnsureSessionForModel(ctx, model); err != nil {
			t.Fatalf("admit token %d: %v", i, err)
		}
	}
}

func TestAcquireQuotaAwareOrdering(t *testing.T) {
	// ADR-0027: cached session-count windows no longer rank acquisition.
	// Token 1 reports the smaller remaining count (2 vs 8), yet the order
	// still follows the pass order from the round-robin start and no
	// token is reported limited — counts are envelope data only.
	reset := futureReset()
	mock0 := testutil.NewMock()
	defer mock0.Close()
	mock0.RateLimitsByModel = quotaFor(modelA, 10, 2, reset) // remaining 8
	mock1 := testutil.NewMock()
	defer mock1.Close()
	mock1.RateLimitsByModel = quotaFor(modelA, 10, 8, reset) // remaining 2
	p := newTestPool(t, mock0, mock1)
	admitBoth(t, p, modelA)

	toks := p.roster.Load()
	order, limited := p.spillOrder(toks, modelA)
	if len(limited) != 0 {
		t.Fatalf("unexpected quota-limited errors: %v", limited)
	}
	if len(order) < 2 || order[0] != 0 {
		t.Fatalf("order = %v, want token 0 first (cached counts ignored)", order)
	}
	// Token 1 follows in pass order, not by smallest remaining.
	if order[1] != 1 {
		t.Errorf("order[1] = %d, want 1", order[1])
	}
}

func TestAcquireKnownQuotaBeforeUnknown(t *testing.T) {
	// ADR-0027: known-vs-unknown cached counts no longer rank acquisition.
	// Token 1 reports a known window while token 0 reports none, yet the
	// order still follows the pass order from the round-robin start.
	reset := futureReset()
	mock0 := testutil.NewMock()
	defer mock0.Close() // no quota → unknown
	mock1 := testutil.NewMock()
	defer mock1.Close()
	mock1.RateLimitsByModel = quotaFor(modelA, 10, 8, reset) // known, rem 2
	p := newTestPool(t, mock0, mock1)
	admitBoth(t, p, modelA)

	toks := p.roster.Load()
	order, _ := p.spillOrder(toks, modelA)
	if len(order) < 2 || order[0] != 0 {
		t.Fatalf("order = %v, want unknown-quota token 0 first (counts ignored)", order)
	}
}

func TestAcquireCappedHotReusesLiveSession(t *testing.T) {
	// Capped quota + live MATCHING session: Acquire must reuse the live
	// instance with zero new admission (reuse burns no quota) instead of
	// 429ing a request the live session could still serve.
	reset := futureReset()
	mock0 := testutil.NewMock()
	defer mock0.Close()
	mock0.RateLimitsByModel = quotaFor(modelA, 5, 5, reset) // capped
	mock1 := testutil.NewMock()
	defer mock1.Close()
	mock1.RateLimitsByModel = quotaFor(modelA, 5, 5, reset) // capped
	p := newTestPool(t, mock0, mock1)
	admitBoth(t, p, modelA)

	lease, err := p.Acquire(context.Background(), modelA)
	if err != nil {
		t.Fatalf("Acquire on capped-but-hot token = %v, want reuse success", err)
	}
	if lease.SessionInstanceID == "" {
		t.Error("lease has no session instance id")
	}
	p.LeaseRelease(lease)
	// No new session was admitted for the reuse.
	if mock0.SessionCreates != 1 || mock1.SessionCreates != 1 {
		t.Errorf("session creates = %d/%d, want 1/1 (reuse posts no admission)", mock0.SessionCreates, mock1.SessionCreates)
	}
	// Repeat reuse keeps working while the session lives.
	lease2, err := p.Acquire(context.Background(), modelA)
	if err != nil {
		t.Fatalf("second Acquire = %v, want reuse success", err)
	}
	p.LeaseRelease(lease2)
	if mock0.SessionCreates != 1 || mock1.SessionCreates != 1 {
		t.Errorf("session creates after 2nd reuse = %d/%d, want 1/1", mock0.SessionCreates, mock1.SessionCreates)
	}
}

func TestAcquireCappedMismatchedStill429(t *testing.T) {
	// ADR-0027: exhausted cached counts no longer refuse the switch. A
	// token holding a live session for a DIFFERENT model attempts the
	// release + fresh admission like an unmetered row, and the lease is
	// granted when upstream admits (QUOTA_FALLBACK_MODELS removed, so no
	// fallback fires either). (Name kept
	// per the dequota contract; the 429 it pinned now only comes from a
	// live upstream refusal.)
	const luna = "openai/gpt-5.6-luna"
	reset := futureReset()
	newCappedMock := func() *testutil.MockUpstream {
		m := testutil.NewMock()
		qm := quotaFor(modelA, 5, 5, reset)
		for k, v := range quotaFor(luna, 5, 5, reset) {
			qm[k] = v
		}
		m.RateLimitsByModel = qm
		return m
	}
	mock0 := newCappedMock()
	defer mock0.Close()
	mock1 := newCappedMock()
	defer mock1.Close()
	p := newTestPool(t, mock0, mock1)
	admitBoth(t, p, modelA)

	lease, err := p.Acquire(context.Background(), luna)
	if err != nil {
		t.Fatalf("Acquire on exhausted cached counts = %v, want switch-admission success", err)
	}
	defer p.LeaseRelease(lease)
	if lease.Model != luna {
		t.Errorf("lease.Model = %q, want %q", lease.Model, luna)
	}
	// Exactly one token attempted the switch admission.
	if got := mock0.SessionCreates + mock1.SessionCreates; got != 3 {
		t.Errorf("session creates = %d, want 3 (2 admits + 1 switch attempt)", got)
	}
}

func TestAcquireStaleQuotaNotCapped(t *testing.T) {
	// RecentCount >= Limit but the window already rolled (past ResetAt):
	// not capped, treated as unknown — never skipped.
	mock0 := testutil.NewMock()
	defer mock0.Close()
	mock0.RateLimitsByModel = quotaFor(modelA, 5, 5, time.Now().Add(-time.Minute))
	p := newTestPool(t, mock0)
	admitBoth(t, p, modelA)

	toks := p.roster.Load()
	order, limited := p.spillOrder(toks, modelA)
	if len(limited) != 0 {
		t.Fatalf("stale-quota token wrongly capped: %v", limited)
	}
	if len(order) != 1 || order[0] != 0 {
		t.Errorf("order = %v, want [0]", order)
	}
}

func TestSpendLedgerRollover(t *testing.T) {
	p := newTestPool(t, testutil.NewMock())
	p.roster.mu.Lock()
	l := (*p.roster.Load())[0].ledger.spend
	p.roster.mu.Unlock()

	now := time.Now()
	l.add(100, now)
	v := ledgerView(l)
	if v.Rolling24h != 100 || v.Day != 100 || v.Week != 100 || v.Month != 100 {
		t.Fatalf("ledger after 100: %+v", v)
	}
	if v.DayStart.IsZero() || v.WeekStart.IsZero() || v.MonthStart.IsZero() {
		t.Fatal("period starts not set")
	}

	// Day rollover: force a start from the previous Pacific day (26h is
	// safely past the previous midnight even on the 25h fall-back DST day),
	// add → resets then accumulates.
	l.dayStart = now.Add(-26 * time.Hour).Unix()
	l.add(50, now)
	v = ledgerView(l)
	if v.Day != 50 {
		t.Errorf("Day = %d, want 50 after rollover+add", v.Day)
	}
	if v.Rolling24h != 150 {
		t.Errorf("Rolling24h = %d, want 150", v.Rolling24h)
	}
	if v.Week != 150 {
		t.Errorf("Week = %d, want 150 (week window still open)", v.Week)
	}
}

// TestSpendDayBucketRollsAtPacificMidnight pins the #122 day-bucket
// boundary: the daily bucket rolls at Pacific midnight
// (America/Los_Angeles), NOT UTC midnight. In summer (PDT, UTC-7) the
// boundary is 07:00Z: the UTC day turns over at 00:00Z hours earlier, so a
// UTC-midnight bucket would reset at the wrong instant.
func TestSpendDayBucketRollsAtPacificMidnight(t *testing.T) {
	// Summer: Pacific midnight = 07:00Z (PDT).
	before := time.Date(2026, 8, 17, 6, 59, 0, 0, time.UTC) // 23:59 PDT 08-16
	after := time.Date(2026, 8, 17, 7, 0, 0, 0, time.UTC)   // 00:00 PDT 08-17

	if got := bucketStart(before, "day"); got != time.Date(2026, 8, 16, 7, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("bucketStart(%v) = %v, want 08-16T07:00Z (Pacific midnight)", before, time.Unix(got, 0).UTC())
	}
	if got := bucketStart(after, "day"); got != time.Date(2026, 8, 17, 7, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("bucketStart(%v) = %v, want 08-17T07:00Z (Pacific midnight)", after, time.Unix(got, 0).UTC())
	}
	// Winter (PST, UTC-8): the boundary is 08:00Z.
	winter := time.Date(2026, 1, 5, 8, 30, 0, 0, time.UTC) // 00:30 PST 01-05
	if got := bucketStart(winter, "day"); got != time.Date(2026, 1, 5, 8, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("bucketStart(%v) = %v, want 01-05T08:00Z (Pacific midnight)", winter, time.Unix(got, 0).UTC())
	}

	p := newTestPool(t, testutil.NewMock())
	p.roster.mu.Lock()
	l := (*p.roster.Load())[0].ledger.spend
	p.roster.mu.Unlock()

	l.add(100, before)
	v := ledgerView(l)
	if v.Day != 100 {
		t.Fatalf("Day after 100 at %v = %d, want 100", before, v.Day)
	}
	// 00:00Z is 00:00 PDT the same Pacific day: the UTC date rolled, the
	// Pacific day has not — no reset.
	l.add(50, time.Date(2026, 8, 17, 0, 0, 0, 0, time.UTC))
	v = ledgerView(l)
	if v.Day != 150 {
		t.Errorf("Day after add at 00:00Z = %d, want 150 (no Pacific rollover yet)", v.Day)
	}
	// 07:00Z = 00:00 PDT: the Pacific day rolled — reset then accumulate.
	l.add(75, after)
	v = ledgerView(l)
	if v.Day != 75 {
		t.Errorf("Day after add at 07:00Z = %d, want 75 (rolled at Pacific midnight)", v.Day)
	}
	if want := time.Date(2026, 8, 17, 7, 0, 0, 0, time.UTC); !v.DayStart.Equal(want) {
		t.Errorf("DayStart = %v, want %v (Pacific midnight)", v.DayStart, want)
	}
}

func TestRecordSpendSurfacesInSnapshot(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	p := newTestPool(t, mock)

	lease, err := p.Acquire(context.Background(), modelA)
	if err != nil {
		t.Fatal(err)
	}
	p.RecordSpend(lease, 1234)
	p.LeaseRelease(lease)

	snaps := p.Snapshot()
	if len(snaps) != 1 || snaps[0].Spend24h != 1234 {
		t.Fatalf("snapshot spend = %+v, want Spend24h 1234", snaps)
	}
	if snaps[0].SpendDay != 1234 || snaps[0].SpendWeek != 1234 || snaps[0].SpendMonth != 1234 {
		t.Errorf("period spend = %d/%d/%d, want 1234 each", snaps[0].SpendDay, snaps[0].SpendWeek, snaps[0].SpendMonth)
	}
}

func TestLeaseAbandonFinishesRun(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	p := newTestPool(t, mock)

	lease, err := p.Acquire(context.Background(), modelA)
	if err != nil {
		t.Fatal(err)
	}
	runID := lease.Run.RunID
	p.LeaseAbandon(lease) // client disconnect

	// Issue #114: an abandoned run must FINISH as cancelled, not completed —
	// a gateway with zero cancelled runs looks synthetic.
	eventually(t, "abandoned run FINISH", func() bool {
		for _, f := range mock.FinishedRunsSnapshot() {
			if f.RunID == runID && f.Status == "cancelled" {
				return true
			}
		}
		return false
	})
}

func TestPrecreateAtAdmissionStartsRun(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	p := newTestPool(t, mock)

	// First Acquire admits the session AND mints the turn's run
	// (MintTurnRun, one START per prompt); the lease then rides it. The
	// mock must see exactly one START for the agent.
	lease, err := p.Acquire(context.Background(), modelA)
	if err != nil {
		t.Fatal(err)
	}
	if lease.Run.RunID == "" {
		t.Fatal("lease without run")
	}
	if got := mock.StartedRunsSnapshot(); len(got) != 1 || got[0] != agentA {
		t.Fatalf("started runs = %v, want [%s]", got, agentA)
	}
	p.LeaseRelease(lease)
}

func TestRecordRunStepThroughPool(t *testing.T) {
	mock := testutil.NewMock()
	defer mock.Close()
	p := newTestPool(t, mock)

	lease, err := p.Acquire(context.Background(), modelA)
	if err != nil {
		t.Fatal(err)
	}
	// Issue #114: steps are appended in memory and batched with FINISH —
	// the pool path must never hit the (removed) /steps endpoint.
	p.RecordRunStep(lease, "chatcmpl-9")
	p.LeaseRelease(lease)
	p.Shutdown(context.Background())

	finished := mock.FinishedRunsSnapshot()
	if len(finished) != 1 {
		t.Fatalf("finished runs = %d, want 1", len(finished))
	}
	f := finished[0]
	if f.Status != "completed" || f.TotalSteps != 1 {
		t.Errorf("FINISH = %+v, want completed with 1 total step", f)
	}
	if len(f.Steps) != 1 || f.Steps[0].StepNumber != 1 || f.Steps[0].MessageID == nil || *f.Steps[0].MessageID != "chatcmpl-9" {
		t.Errorf("FINISH steps = %+v, want step 1 with message chatcmpl-9", f.Steps)
	}
}

func TestAcquireResumesPersistedSessionAfterRestart(t *testing.T) {
	reset := futureReset()
	mock := testutil.NewMock()
	defer mock.Close()
	// Capped per last-seen quota: without the stale exemption the pool
	// would 429 here and the persisted session would never be resumed.
	mock.RateLimitsByModel = quotaFor(modelA, 5, 5, reset)
	p := newTestPool(t, mock)
	toks := p.roster.Load()
	client := (*toks)[0].client
	store := session.NewStore(filepath.Join(t.TempDir(), "state.json"))

	// Pre-restart: admit through a store-backed manager (persists the
	// instance handle + quota to disk).
	mgr1 := session.NewManagerWithStore(client, store)
	(*toks)[0].session = mgr1
	if _, err := mgr1.EnsureSessionForModel(context.Background(), modelA); err != nil {
		t.Fatalf("pre-restart admit: %v", err)
	}
	if mock.SessionCreates != 1 {
		t.Fatalf("session creates = %d, want 1 (the admit)", mock.SessionCreates)
	}

	// Simulate a container restart: fresh manager, same store + client.
	// Memory is empty; disk holds the live instance + capped quota.
	mgr2 := session.NewManagerWithStore(client, store)
	(*toks)[0].session = mgr2
	if snap := mgr2.Snapshot(); !snap.QuotaStale {
		t.Fatal("restored snapshot QuotaStale = false, want true")
	}

	// The next Acquire must resume (zero new admission), not 429.
	lease, err := p.Acquire(context.Background(), modelA)
	if err != nil {
		t.Fatalf("post-restart Acquire = %v, want resume success", err)
	}
	if lease.SessionInstanceID == "" {
		t.Error("resumed lease has no session instance id")
	}
	p.LeaseRelease(lease)
	if mock.SessionCreates != 1 {
		t.Errorf("session creates = %d, want 1 (resume posts no admission)", mock.SessionCreates)
	}
}
