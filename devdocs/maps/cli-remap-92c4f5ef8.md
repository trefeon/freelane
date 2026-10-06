# Freebuff CLI + proxy map (SHA 92c4f5ef8)

Upstream reference prefix upstream/freebuff/. Proxy prefixes backend/, frontend/.

## Session (authoritative server, CLI zustand mirror)

Probe with GET on mount, claim with POST, poll with GET every 30 seconds
(POLL_INTERVAL_ACTIVE_MS, use-freebuff-session.ts:55), DELETE on unmount.
Zero session-row persistence on disk; only credentials, model preference,
instance owner, and referral cache persist, in memory. Wire headers unchanged
at 92c4f5ef8: x-freebuff-instance-id, x-freebuff-model,
x-freebuff-compact-session. Admit-stamp refund: server re-stamps
session_units, next send re-admits the same instance id (freebuff-models.ts
lines 2532-2537). Backoff: POST retries only on 408/429/503, GET on
408/429/5xx, base 20s cap 300s equal-jitter, formula
max(backoff, retryAfter*1.2jitter). Gate: waiting_room_required 428
endsTheSession, session_expired 410 true, session_superseded 409 true,
session_model_mismatch 409 true, session_limit_reached 409 false,
waiting_room_queued 429 false, model_unavailable 410 false. One session per
user for the CLI; multi-session is Desktop-only via
x-freebuff-multi-session. A second admit on the same account kills the
in-flight turn with session_superseded.

## Subagent concurrency

loopAgentSteps: runProgrammaticStep (generator cached per runId) then
runAgentStep, 1 LLM call, stepsRemaining-1. Tool calls run sequentially;
spawn_agents fans out with unbounded Promise.allSettled (spawn-agents.ts:72).
Child: own runId, ancestorRunIds+1, history truncated at the spawn
toolCallId, credits aggregated to the parent. Pruning uses the same algorithm
on two paths (parity test): inline context-pruner every STEP plus mechanical
maybeCompactHistory. Emergency trim at 190k*factor 0.5, keeps 5 terminal
commands. Figures: MAX_AGENT_STEPS 200, MAX_AGENT_STEP_ROWS 1000,
DEFAULT_CONTEXT_WINDOW 131072, pruner 400k default / 250k kimi-k2.7,
compaction DEFAULT 60min/140k and DEEPSEEK_FLASH 15min/40k.

## TUI (server snapshot pass-through)

Sources: FreebuffSessionResponse plus streak/usage/subscription/ads queries.
Components: freebuff-model-selector.tsx, freebuff-landing-screen.tsx,
status-bar.tsx, freebuff-active-session-summary.tsx,
freebuff-referral-banner.tsx, freebucks-intro-card.tsx. Usage,
subscription-limit, and out-of-credits banners show only in Codebuff mode
(null when IS_FREEBUFF). The only display logic: HIDDEN_AGENT_IDS
context-pruner plus default-collapsed set_output.

## Multi-account proxy

One tokenEntry per AUTH_TOKENS slot (own client, session.Manager,
runs.RunManager, AccountLedger). Acquire: roster snapshot, AgentForModel,
round robin, per-model leader gate, hot-first ordering with smallest
remainder drained first, capped non-hot exclusion, least_used burst when
tripped. Prefilter RPM/RPD/quarantine/cooldown/daily cap/createGate 128
global and 32 per model, atomic tryAdmitRequest. Failure buckets: ban,
country-blocked, model-IP-limited, rate-limit, ip-capped, waiting-room,
daily cap. TurnSpendLimitError is TERMINAL with no retry. A third ip_capped
hit locks until Pacific midnight. Bridge: one entry per sha256 token, no
failover, 32-entry LRU cache, idle eviction after 72 hours, 256 survivors.

## Streak

Definition: consecutive Pacific days from freebuff_daily_usage
(calculateFreebuffStreak). Wire GET /api/v1/freebuff/streak with no retry.
Reward 7+: +1 daily session +1 reward per 7 days, cap 4 tiers (streak 28),
kill switch FREEBUFF_STREAK_REWARDS_ENABLED. Limit = base + referral +
streak + promo. Proxy: GetStreak per token plus 1/hour memory cache plus
backfill tick plus dashboard display plus unmetered maturity touch plus
waiting-room stub (flag false). Missing: derived rewards, 365-day activity
map, bonus-note copy, disk persistence. GET streak is read-only; session
usage advances the day count.

## Proxy vs upstream cross-check (action deltas)

Proxy catalog 12 rows versus SUPPORTED 13: add
meta/muse-spark-1.2-contributor as recognized-but-paused/drain at sync.
Upstream picker shows 5 versus ServedIDs 6 (add muse-spark-1.3, keep
coherent). Registry comment says five while the array holds six: fix it.
None of the 19 proxy requirement files are exported by the public SDK;
snapshot plus codegen remain the route.
