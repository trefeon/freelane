// Cooldown policy table (single reference; call sites unchanged):
//
//	pool failure backoff   pool_lifecycle.go sessionPollBackoffDelay — mirrors
//	                       session pollBackoff below; schedules the wait, the
//	                       session layer only counts it.
//	session poll backoff   session/session_poll.go pollBackoffBase 20s,
//	                       pollBackoffMax 5m, Retry-After floor + jitter —
//	                       vendor failedPollDelayMs shape (hardcoded, no knobs).
//	model unavailable      session/model_refusal.go MODEL_UNAVAILABLE_CACHE_TTL
//	                       (default 1h) or the parsed availability window's
//	                       next opening, whichever is sooner.
//	released purchase      session/session_claim.go claimReleasedTTL 5m —
//	                       fail-fast memory for gone purchases.
//	country block          runs/cooldown.go countryBlockCooldown 15m
//	                       (COOLDOWN_COUNTRY_BLOCK_MS); pool persists only the
//	                       terminal ban/country hints (cooldownHintKind* below),
//	                       never 429/ip_capped/limited_ip/burst windows.
//	ban lift floor         runs.banLiftFloor == banLiftFloor here (60s):
//	                       already-past resumes_at still gates once so the
//	                       first post-lift admission probes before POSTing.
//	terminal hints         poolCooldownKey rows: ban/country-block only,
//	                       SHA-256 token hash keys, UntilMs 0 = permanent
//	                       (operator UnlockToken lifts).
package pool

import (
	"encoding/json"
	"errors"
	"fmt"
	"freebuff-proxy/backend/internal/notify"
	"freebuff-proxy/backend/internal/runs"
	"freebuff-proxy/backend/internal/upstream"
	"time"
)

// banLiftFloor mirrors runs.banLiftFloor: short quarantine lift for an
// already-past resumes_at so the quarantine gate still fires once and the
// first post-lift admission probes before POSTing.
const banLiftFloor = 60 * time.Second

// CooldownToken puts token in a cooldown window of duration d (auth-reject
// recovery). Out-of-range tokens are ignored.
func (p *Pool) CooldownToken(token int, d time.Duration) {
	toks := p.roster.Load()
	if token < 0 || token >= len(*toks) {
		return
	}
	(*toks)[token].runs.Cooldown(d)
}

// CooldownTokenRateLimit applies a rate-limit cooldown to token
// (remembered so Acquire surfaces 429 + Retry-After during the window).
// Out-of-range tokens are ignored. When the refusal is spend_limited
// (issue #122), the event is also counted on the token's spend ledger —
// the $ ceiling is server-enforced, so the ledger only records the event.
func (p *Pool) CooldownTokenRateLimit(token int, rle *upstream.RateLimitError) {
	toks := p.roster.Load()
	if token < 0 || token >= len(*toks) || rle == nil {
		return
	}
	(*toks)[token].runs.CooldownRateLimit(rle)
	// Smart probe (smart_probe.go): a 429 refusal marks refresh interest —
	// the remembered reset instant schedules the re-probe once the
	// cooldown window lifts.
	p.markProbeDirty((*toks)[token])
	if rle.Status == "spend_limited" {
		p.recordSpendLimited(token)
	}
	p.recordMismatchEscalation(token+1, rle)
}

// CooldownTokenBan applies a ban cooldown to token (remembered so
// Acquire surfaces 403 banned + resumes-at during the window) and fires the
// token_banned webhook alert (issue #48, throttled per event type).
func (p *Pool) CooldownTokenBan(token int, be *upstream.BanError) {
	toks := p.roster.Load()
	if token < 0 || token >= len(*toks) || be == nil {
		return
	}
	tok := (*toks)[token]
	tok.runs.CooldownBan(be)
	p.notifyBan(token+1, "")
	// Quarantine while the ban is still live after CooldownBan (hard,
	// future resumes_at, or the 60s floor for a past resumes_at): the floor
	// keeps the quarantine gate live so the first post-lift admission
	// probes before POSTing.
	if tok.runs.BanError() != nil {
		p.quarantineToken(tok, "banned", be)
	}
	// Terminal-hint mirror (hint only, never authoritative): a live ban
	// persists, an already-lifted one clears instead.
	p.storeBanHint(tok)
}

// CooldownTokenCountryBlocked applies a country-block cooldown to token
// (remembered so Acquire surfaces the region-block error during the window
// instead of re-hitting upstream). Time-bound park only, never a terminal
// quarantine: short region/egress transients ride out the window and the
// cooldown expiry revives the token automatically.
func (p *Pool) CooldownTokenCountryBlocked(token int, cbe *upstream.CountryBlockedError) {
	toks := p.roster.Load()
	if token < 0 || token >= len(*toks) || cbe == nil {
		return
	}
	(*toks)[token].runs.CooldownCountryBlocked(cbe)
	// Terminal-hint mirror (hint only): the live window persists so a
	// restart skips one doomed probe; expiry re-probes.
	p.storeCountryHint((*toks)[token], (*toks)[token].runs.CooldownUntil())
}

// indexOfEntry resolves entry's CURRENT 0-based roster position (-1 when
// retired): display indices and positional mismatch keys stay correct
// across dashboard reorders. Cooldown/quarantine state itself lives on the
// entry, so the wrong position can never punish the wrong account.
func (p *Pool) indexOfEntry(entry *tokenEntry) int {
	if entry == nil {
		return -1
	}
	toks := p.roster.Load()
	for i, t := range *toks {
		if t == entry {
			return i
		}
	}
	return -1
}

// CooldownLease puts the lease's own entry in a cooldown window of
// duration d (swap-safe — see InvalidateLeaseSession).
func (p *Pool) CooldownLease(lease *Lease, d time.Duration) {
	if lease == nil || lease.entry == nil {
		return
	}
	lease.entry.runs.Cooldown(d)
}

// CooldownLeaseRateLimit applies a rate-limit cooldown to the lease's own
// entry (swap-safe). Spend counting hits the entry ledger directly;
// mismatch escalation keeps the entry's CURRENT 1-based position.
func (p *Pool) CooldownLeaseRateLimit(lease *Lease, rle *upstream.RateLimitError) {
	if lease == nil || lease.entry == nil || rle == nil {
		return
	}
	lease.entry.runs.CooldownRateLimit(rle)
	if rle.Status == "spend_limited" {
		lease.entry.ledger.recordSpendLimited()
	}
	if idx := p.indexOfEntry(lease.entry); idx >= 0 {
		p.recordMismatchEscalation(idx+1, rle)
	}
}

// CooldownLeaseBan applies a ban cooldown to the lease's own entry and
// fires the token_banned webhook alert (swap-safe). Quarantine takes the
// entry directly; the display index is resolved live.
func (p *Pool) CooldownLeaseBan(lease *Lease, be *upstream.BanError) {
	if lease == nil || lease.entry == nil || be == nil {
		return
	}
	tok := lease.entry
	tok.runs.CooldownBan(be)
	if idx := p.indexOfEntry(tok); idx >= 0 {
		p.notifyBan(idx+1, "")
	}
	if tok.runs.BanError() != nil {
		p.quarantineToken(tok, "banned", be)
	}
	// Terminal-hint mirror (hint only, never authoritative).
	p.storeBanHint(tok)
}

// CooldownLeaseCountryBlocked applies a country-block cooldown to the
// lease's own entry (swap-safe — see CooldownLeaseBan). Time-bound park
// only, never a terminal quarantine (see CooldownTokenCountryBlocked).
func (p *Pool) CooldownLeaseCountryBlocked(lease *Lease, cbe *upstream.CountryBlockedError) {
	if lease == nil || lease.entry == nil || cbe == nil {
		return
	}
	lease.entry.runs.CooldownCountryBlocked(cbe)
	// Terminal-hint mirror (hint only).
	p.storeCountryHint(lease.entry, lease.entry.runs.CooldownUntil())
}

// notifyBan fires the token_banned webhook (issue #48). tokenIndex is the
// 1-based pooled token index. model is the requested model
// when the caller knows it ("" otherwise). Throttled by the sender.
func (p *Pool) notifyBan(tokenIndex int, model string) {
	p.notifyMu.Lock()
	defer p.notifyMu.Unlock()
	n := p.notify
	if n == nil {
		return
	}
	n.Send(notify.Event{
		Event: "token_banned", TokenIndex: tokenIndex, Model: model,
		Message: "a FreeBuff token was classified banned upstream (403)",
	})
}

// classifyTarget selects the mode-specific recovery policy in
// classifyAndCooldown (issue #260): pooled quarantines a live-banned
// account. Country blocks and 401 invalids are time-bound parks, never
// quarantine.

// classifiedError carries the classification result of one upstream error:
// the mode-agnostic recovery policy is applied first (Cooldown*), and the
// site-specific recovery (pooled quarantine, webhook
// notify index/model, spend_limited ledger, quota fallback, bucket
// aggregation) reads the flags at the calling site.
type classifiedError struct {
	authRejected   bool
	rateLimited    *upstream.RateLimitError
	ipCapped       *upstream.IpCappedError
	banned         *upstream.BanError
	countryBlocked *upstream.CountryBlockedError
	limitedIp      *upstream.LimitedIpError
	spendLimited   bool
}

// classifyAndCooldown runs the shared upstream-error classification cascade
// against one entry's run manager (issue #260): asType(err) sets the
// matching classifiedError flag for the caller. Only a terminal ban writes
// token state (runs.CooldownBan, so the ban is remembered and the caller
// can quarantine); every other refusal only classifies — 429s carry their
// upstream RetryAfter to the caller for surfacing, never a cooldown write.
func (p *Pool) classifyAndCooldown(runsMgr *runs.RunManager, err error) *classifiedError {
	c := &classifiedError{}
	if err == nil {
		return c
	}
	if errors.Is(err, upstream.ErrAuthRejected) {
		c.authRejected = true
	}
	if rle := asRateLimit(err); rle != nil {
		c.rateLimited = rle
		c.spendLimited = rle.Status == "spend_limited"
	}
	if ice := asIpCapped(err); ice != nil {
		c.ipCapped = ice
	}
	if be := asBan(err); be != nil {
		c.banned = be
		runsMgr.CooldownBan(be)
	}
	if cbe := asCountryBlocked(err); cbe != nil {
		c.countryBlocked = cbe
	}
	if lie := asLimitedIp(err); lie != nil {
		c.limitedIp = lie
	}
	return c
}

// appendBan adds be to dst unless an equivalent error is present.
func appendBan(dst []*upstream.BanError, be *upstream.BanError) []*upstream.BanError {
	for _, existing := range dst {
		if existing.Error() == be.Error() {
			return dst
		}
	}
	return append(dst, be)
}

// mismatchEscalation is the issue #140 escalation guard's state for one
// token: free_mode_invalid_agent_model 403s inside stormWindow mean the
// registry is serving an id upstream retired — exactly how the v0.11.3-era
// PREFER_MAX_MODELS over-upgrade escalated accounts to `banned`. N hits in
// the window fire ONE operator webhook (the sender throttles repeats); the
// per-hit bounded cooldown already stops the request-path amplification.
type mismatchEscalation struct {
	hits      []time.Time // refusal timestamps, oldest first
	lastStorm time.Time   // zero = no webhook fired yet in this storm
}

const (
	mismatchWindow    = 60 * time.Second
	mismatchThreshold = 3
)

// recordMismatchEscalation counts one free_mode_invalid_agent_model hit for
// token and fires agent_model_mismatch_escalation once per window when the
// count crosses the threshold.
// tokenIndex is the 1-based pooled token index — the same convention as
// notifyBan and the RemoveTokenAt/RemoveLastToken reindex.
func (p *Pool) recordMismatchEscalation(tokenIndex int, rle *upstream.RateLimitError) {
	fire, model := p.roster.recordMismatch(tokenIndex, rle)
	if !fire {
		return
	}
	p.notifyMu.Lock()
	n := p.notify
	p.notifyMu.Unlock()
	if n == nil {
		return
	}
	n.Send(notify.Event{
		Event: "agent_model_mismatch_escalation", TokenIndex: tokenIndex,
		Model:   model,
		Message: "3+ free_mode_invalid_agent_model refusals in 60s on one token — the registry is likely serving a model upstream retired; refresh/restart or check MODELS_ALLOW before upstream escalates to ban",
	})
}

// UnlockToken clears any cooldown/rate-limit/ban lock on token so Acquire
// can use it again (dashboard unlock action). The dashboard unlock is the
// operator's explicit action to restore a token after appealing the account
// upstream, so it also clears any terminal-quarantine marker.
func (p *Pool) UnlockToken(token int) error {
	toks := p.roster.Load()
	if token < 0 || token >= len(*toks) {
		return fmt.Errorf("pool: token %d out of range", token)
	}
	(*toks)[token].runs.ClearCooldowns()
	(*toks)[token].quarantine.Store(nil)
	(*toks)[token].quarantineLiftedAt.Store(time.Now().UnixNano())
	// The operator restored the account: drop its terminal hint too, or a
	// restart would keep skipping one healthy probe per walk.
	p.clearCooldownHintFor((*toks)[token])
	return nil
}

// quarantineToken marks the fixed pooled token entry permanently
// ineligible for leasing: its account reached a terminal state (a live ban)
// that the pool must never revive. Country blocks and 401 invalids are
// time-bound parks, never quarantine (see CooldownTokenCountryBlocked and
// the acquire paths). The marker survives across Acquire calls (the
// failover loop skips it every pass, so no re-admission attempts) and is
// cleared by ban-expiry lift, by UnlockToken, or by the entry rebuild an
// AUTH_TOKENS change triggers (SetConfig replaces the whole entry).
//
// The caller passes the ENTRY it holds, not an index: an index could be
// reused by a concurrent RemoveLastToken+AddToken, and quarantining by
// index would mark the fresh healthy token instead of the dead one. Logs
// exactly one slog.Warn per token: CompareAndSwap guards the single fire,
// so a token that re-hits the same terminal refusal while already
// quarantined does not re-log.
func (p *Pool) quarantineToken(tok *tokenEntry, reason string, err error) {
	if tok == nil {
		return
	}
	rec := &quarantineState{reason: reason, err: err}
	if err != nil {
		rec.detail = err.Error()
		// Lift-aware quarantine: a ban carrying a FUTURE resumes_at is a
		// time-limited upstream state — the account auto-lifts at that
		// instant (CooldownBan keeps the ban memory only until then, and
		// banView renders it as "temporary"). Record the lift on the marker
		// so it expires with the window and the pool re-admits after the
		// unban, exactly as the "quarantine only while the ban is still
		// live" caller comments state. Hard bans (no resumes_at) stay
		// permanent (liftAt zero). The "country_blocked" and "invalid"
		// reasons below are legacy: no caller produces them anymore.
		var be *upstream.BanError
		if reason == "banned" && errors.As(err, &be) && !be.ResumesAt.IsZero() {
			if be.ResumesAt.After(time.Now()) {
				rec.liftAt = be.ResumesAt
			} else {
				// Past resumes_at: floor-memory quarantine — the runs
				// layer keeps 60s of ban memory so this gate fires, and
				// the marker lifts with it. Without a lift the past ban
				// would quarantine forever.
				rec.liftAt = time.Now().Add(banLiftFloor)
			}
		}
	}
	if tok.quarantine.CompareAndSwap(nil, rec) {
		// Ban forensics: upstream never states a cause (the 403 body is
		// just {"status":"banned"}), so attach the entry's own history —
		// served count, last success, consecutive poll failures, and the
		// account email when known. "served 800, last OK 2h ago" vs
		// "served 0, never OK" separates a mid-life ban from a dead arrival.
		lastOK := "never"
		if ns := tok.lastOKAt.Load(); ns > 0 {
			lastOK = time.Unix(0, ns).UTC().Format(time.RFC3339)
		}
		attrs := []any{
			"token_label", tokenEntryLabel(tok), "state", reason, "reason", rec.detail,
			"served_total", tok.servedTotal.Load(), "last_ok", lastOK,
			"poll_failures", tok.pollFailures.Load(),
		}
		if li := p.indexOfEntry(tok); li >= 0 {
			attrs = append([]any{"token", li + 1}, attrs...)
		}
		if email := tok.Email(); email != "" {
			attrs = append(attrs, "email", email)
		}
		p.logger.Warn("pool: token quarantined (terminal account state)", attrs...)
	}
}

// clearLiftedQuarantine clears the quarantine marker of a token whose
// time-limited terminal state (temporary ban) has lifted: the upstream
// unban is automatic at resumes_at, so the account is serviceable again and
// the pool must not keep treating it as terminal. A hard ban keeps its
// marker — only an operator action (UnlockToken) or an AUTH_TOKENS slot
// replacement clears it.
// Returns true when a marker was cleared. CompareAndSwap-guarded:
// concurrent callers race harmlessly and exactly one logs the lift.
func (p *Pool) clearLiftedQuarantine(tok *tokenEntry) bool {
	if tok == nil {
		return false
	}
	q := tok.quarantine.Load()
	if q == nil || q.liftAt.IsZero() || time.Now().Before(q.liftAt) {
		return false
	}
	if tok.quarantine.CompareAndSwap(q, nil) {
		attrs := []any{"token_label", tokenEntryLabel(tok), "state", q.reason}
		if li := p.indexOfEntry(tok); li >= 0 {
			attrs = append([]any{"token", li + 1}, attrs...)
		}
		p.logger.Info("pool: quarantine lifted (temporary ban expired)", attrs...)
		// The upstream unban lifted the terminal state: the ban hint is
		// stale, drop it so the token re-admits immediately.
		p.clearCooldownHintFor(tok)
		// Arm the probe-first admission: the next admit consumes this and
		// GET-probes before POSTing.
		tok.quarantineLiftedAt.Store(time.Now().UnixNano())
		return true
	}
	return false
}

// LockToken administratively excludes token from Acquire without clearing
// its cooldown state (dashboard lock action).
func (p *Pool) LockToken(token int) error {
	toks := p.roster.Load()
	if token < 0 || token >= len(*toks) {
		return fmt.Errorf("pool: token %d out of range", token)
	}
	(*toks)[token].locked.Store(true)
	return nil
}

// UnlockLockToken clears the administrative lock on token so Acquire can
// use it again (dashboard unlock-lock action).
func (p *Pool) UnlockLockToken(token int) error {
	toks := p.roster.Load()
	if token < 0 || token >= len(*toks) {
		return fmt.Errorf("pool: token %d out of range", token)
	}
	(*toks)[token].locked.Store(false)
	return nil
}

const (
	// Terminal hint kinds — the only kinds ever stored. 429s (including
	// spend_limited / freebucks windows), ip_capped, limited_ip and burst
	// timers are NEVER persisted: ip_capped is a per-IP wall and persisting
	// it per-token spreads one IP's limit to all accounts.
	cooldownHintKindBan            = "banned"
	cooldownHintKindCountryBlocked = "country_blocked"
)

// poolCooldownBlob is one token's terminal-cooldown hint. UntilMs is Unix
// millis UTC; 0 means a permanent terminal state (hard ban, no resumes_at)
// that only an operator action (UnlockToken) or a key delete lifts.
type poolCooldownBlob struct {
	Kind    string `json:"kind"`
	UntilMs int64  `json:"until_ms"`
}

// poolCooldownKey returns the pool_state key for one token's cooldown hint.
func poolCooldownKey(tokenHash string) string { return poolCooldownPrefix + tokenHash }

// cooldownHintFresh reports whether tokenHash carries a live terminal hint:
// missing reads as eligible, expired reads as absent (lazily dropped).
// Memory-only: the request hot path never touches the store.
func (p *Pool) cooldownHintFresh(tokenHash string, now time.Time) bool {
	p.cooldownHintMu.Lock()
	defer p.cooldownHintMu.Unlock()
	if len(p.cooldownHints) == 0 {
		return false
	}
	b, ok := p.cooldownHints[tokenHash]
	if !ok {
		return false
	}
	if b.UntilMs > 0 && b.UntilMs <= now.UnixMilli() {
		delete(p.cooldownHints, tokenHash)
		return false
	}
	return true
}

// storeCooldownHint records blob for tokenHash in memory; the spill loop
// persists it behind via the dirty-flag flush (nil store = memory only).
// Unknown kinds are refused. No store I/O happens here: the request hot
// path never blocks on disk.
func (p *Pool) storeCooldownHint(tokenHash string, blob poolCooldownBlob) {
	if tokenHash == "" {
		return
	}
	if blob.Kind != cooldownHintKindBan && blob.Kind != cooldownHintKindCountryBlocked {
		return
	}
	p.cooldownHintMu.Lock()
	if p.cooldownHints == nil {
		p.cooldownHints = make(map[string]poolCooldownBlob)
	}
	p.cooldownHints[tokenHash] = blob
	p.cooldownHintMu.Unlock()
	p.markPersistDirty()
}

// clearCooldownHint drops tokenHash's hint from memory; the spill flush
// converges the row behind (orphan prune). Memory pops first so the common
// case (no hint) arms nothing. No store I/O happens here.
func (p *Pool) clearCooldownHint(tokenHash string) {
	if tokenHash == "" {
		return
	}
	p.cooldownHintMu.Lock()
	_, had := p.cooldownHints[tokenHash]
	delete(p.cooldownHints, tokenHash)
	p.cooldownHintMu.Unlock()
	if !had {
		return
	}
	p.markPersistDirty()
}

// clearCooldownHintFor drops the hint for a pooled entry (nil-safe).
func (p *Pool) clearCooldownHintFor(entry *tokenEntry) {
	if entry == nil || entry.token == "" {
		return
	}
	p.clearCooldownHint(poolTokenHash(entry.token))
}

// storeBanHint mirrors a pooled entry's live ban memory into the hint: a
// live ban stores (hard bans persist with UntilMs 0 = permanent); no live
// ban clears instead (an expired temporary ban is already lifted upstream,
// so keeping a hint would park a healthy token).
func (p *Pool) storeBanHint(entry *tokenEntry) {
	if entry == nil || entry.token == "" || entry.runs == nil {
		return
	}
	be := entry.runs.BanError()
	if be == nil {
		p.clearCooldownHint(poolTokenHash(entry.token))
		return
	}
	var untilMs int64
	if !be.ResumesAt.IsZero() {
		untilMs = be.ResumesAt.UnixMilli()
	}
	p.storeCooldownHint(poolTokenHash(entry.token), poolCooldownBlob{Kind: cooldownHintKindBan, UntilMs: untilMs})
}

// storeCountryHint mirrors a pooled entry's country-block window into the
// hint. A zero until stores nothing: the runs write was a no-op under a
// live ban, and the ban hint already owns the token.
func (p *Pool) storeCountryHint(entry *tokenEntry, until time.Time) {
	if entry == nil || entry.token == "" || until.IsZero() {
		return
	}
	p.storeCooldownHint(poolTokenHash(entry.token), poolCooldownBlob{Kind: cooldownHintKindCountryBlocked, UntilMs: until.UnixMilli()})
}

// countryBlockWindow is the hint window for a walk-observed country block:
// the configured country-block cooldown, 15m when unset (mirrors the runs
// default). The hint only needs to cover the live window approximately —
// expiry just re-probes live.
func (p *Pool) countryBlockWindow() time.Duration {
	if cfg := p.cfg.Load(); cfg != nil && cfg.CooldownCountryBlock > 0 {
		return cfg.CooldownCountryBlock
	}
	return 15 * time.Minute
}

// cooldownHintSkippable reports whether fresh hints may skip doomed probes
// on this walk: true unless every ordered token carries a fresh hint — then
// hints are ignored and the walk attempts upstream live, so a hint alone
// never fails Acquire.
func (p *Pool) cooldownHintSkippable(toks *[]*tokenEntry, order []int, now time.Time) bool {
	saw := false
	for _, idx := range order {
		if idx < 0 || idx >= len(*toks) || (*toks)[idx] == nil {
			continue
		}
		saw = true
		if !p.cooldownHintFresh(poolTokenHash((*toks)[idx].token), now) {
			return true
		}
	}
	return !saw
}

// parseCooldownHint validates one stored hint blob: unknown kinds and
// negative timestamps are corrupt (false).
func parseCooldownHint(raw []byte) (poolCooldownBlob, bool) {
	var b poolCooldownBlob
	if err := json.Unmarshal(raw, &b); err != nil {
		return poolCooldownBlob{}, false
	}
	if b.Kind != cooldownHintKindBan && b.Kind != cooldownHintKindCountryBlocked {
		return poolCooldownBlob{}, false
	}
	if b.UntilMs < 0 {
		return poolCooldownBlob{}, false
	}
	return b, true
}

// restoreCooldownHints loads pool/cooldown/* rows into the memory mirror,
// dropping expired/corrupt rows (best-effort delete) so a restart never
// resurrects a lapsed window. Missing rows stay eligible.
func (p *Pool) restoreCooldownHints(st PoolPersist, now time.Time) {
	rows, err := st.ListPoolState(poolCooldownPrefix)
	if err != nil {
		p.logger.Warn("pool: cooldown hint restore failed (starting fresh)", "error", err)
		return
	}
	nowMs := now.UnixMilli()
	p.cooldownHintMu.Lock()
	defer p.cooldownHintMu.Unlock()
	if p.cooldownHints == nil {
		p.cooldownHints = make(map[string]poolCooldownBlob)
	}
	for key, raw := range rows {
		hash := key[len(poolCooldownPrefix):]
		b, ok := parseCooldownHint(raw)
		if !ok || hash == "" {
			_ = st.DeletePoolState(key)
			continue
		}
		if b.UntilMs > 0 && b.UntilMs <= nowMs {
			delete(p.cooldownHints, hash)
			_ = st.DeletePoolState(key)
			continue
		}
		p.cooldownHints[hash] = b
	}
}

// snapshotCooldownHints copies the live hint mirror for the flush, pruning
// expired entries in place. The copy keeps the lock hold short: no store
// I/O happens under it.
func (p *Pool) snapshotCooldownHints(now time.Time) (staged []poolKV, live map[string]bool) {
	live = make(map[string]bool)
	nowMs := now.UnixMilli()
	p.cooldownHintMu.Lock()
	defer p.cooldownHintMu.Unlock()
	for hash, b := range p.cooldownHints {
		if b.UntilMs > 0 && b.UntilMs <= nowMs {
			delete(p.cooldownHints, hash)
			continue
		}
		key := poolCooldownKey(hash)
		live[key] = true
		staged = append(staged, poolKV{key: key, val: mustMarshalPool(b)})
	}
	return staged, live
}
