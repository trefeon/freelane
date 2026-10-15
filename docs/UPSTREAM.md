# UPSTREAM — vendor surface, wire order, pin procedure, port ledger

> **Removal notice (2026-10-16):** the drift/parity tooling this note
> references (`check-upstream.sh`, `review-wire-drift.sh`, `repin-all.sh`,
> `vendor-version.txt`) was deleted with the Freebuff-removal workstream
> (`docs/decisions/freebuff-removal.md`); this note itself is scheduled for
> removal together with the wire client (slice S3).

Single upstream note. Pin currency lives in `scripts/vendor-version.txt` +
`snapshots.json` + the drift bot — prose here names procedures and
outstanding ports, never current numbers. (Folded here on purge day
2026-10-06: the former CLI reference §15 cross-reference table and the
former port-queue ledger/queue/accepted-gaps; per-revision deltas live in
git history.)

## 1. Pin procedure (drift bot + re-pin chain)

Two pins move together, never alone: `scripts/vendor-version.txt`
(wrapper version) + `backend/internal/wirefacts/testdata/wire/snapshots.json`
(`upstream_sha`/`vendor_version`). Procedure:

1. **Classify FIRST** with `scripts/review-wire-drift.sh` (default TSV mode)
   and `scripts/review-wire-drift.sh --exact` (export-level JSON) BEFORE
   refreshing any baseline — classifying after a refresh reports all-SAME
   and hides FUNCTIONAL rows. `repin-all.sh` aborts on FUNCTIONAL/UNKNOWN
   rows so the Go-side port lands first.
2. Refresh snapshots (`repin-all.sh` steps 2-3: `git show` + LF normalize,
   stamp both pins), regen (`go run ./backend/cmd/wiregen -upstream <sha>`),
   verify (`check-upstream.sh <sha>`, wirefacts tests,
   `TestFallbackParityWithPinnedUpstream`).
3. Merge drift PRs strictly serially **wire → registry → dashboard → re-pin**,
   one green merge before the next. Merge order stays wire → registry →
   dashboard → re-pin; the re-pin PR merges last.
4. `FREEBUFF_REFERENCE_DIR` must point at a fresh upstream clone
   (`upstream/freebuff` at `origin/main`); every drift script refuses a
   pre-existing gitignored default without it (stale-clone fail-fast).
5. LF-normalize `snapshots.json` comparisons (CRLF checkouts fake drift).

The `upstream-drift` workflow (12h cron + dispatch + manual) runs
version_gate → drift classification → per-version PR jobs (registry sync,
wire port, notice re-pin, dashboard embed, auto re-pin), never auto-merge.
 Bot PRs opened with `GITHUB_TOKEN` do not trigger CI — run checks manually.

## 2. Wire order (one chat, genuine CLI shape)

Per-turn order (verified against vendor tip; CLI-only details in history):

1. **Admission**: `POST /api/v1/freebuff/session/admission`, **no body**.
   Headers: `Authorization: Bearer`, `x-freebuff-model`, wall spend limit
   (`x-freebuff-wallet-spend-limit: 0`), `x-freebuff-instance-id:
   cli:<uuid>`, multi-session/purchase-continuity `1`, desktop attempt id,
   `x-fb-timezone` (IANA zone, per request). Bills the hour from the
   Freebucks balance; re-admission on the same `holderInstanceId` inside
   the 1h window costs 0. Chat headers carry exactly `Authorization` +
   `ai-sdk/openai-compatible/<VERSION>/codebuff` UA (+ optional acting-user
   id); ids ride `codebuff_metadata` (`client_id` 13×base36, `run_id`,
   `cost_mode: free`, `llm_step_number` string, `surface: cli`).
2. **agent-runs START**: `POST /api/v1/agent-runs`
   `{action, agentId: base3-free-<model-slug>, ancestorRunIds}` → `{runId}`.
3. **Chat**: `POST /api/v1/chat/completions` with the 16 canonical CLI tool
   definitions (full schemas) + `end_turn` + `decide` pins (= 18 definitions
   on the wire; `decide` is stripped before egress, post-remake #112). The
   gate keys on **tool definitions only** — skeletons without schemas 503.
   Streams delta reasoning + text, or emits tool calls.
4. **agent-runs FINISH**: same route, full payload in ONE request
   `{action, runId, status, totalSteps, credits, steps}` — non-ok only logs.
5. **DELETE**: `DELETE /api/v1/freebuff/session` (attempt ids go to
   `.../session/attempt`); non-`ended` receipt throws; refund-pending
   re-polls every 3s.

Polls: bare GET probe first, POST only on join/rejoin/takeover; active
cadence 30s ±20%; terminal statuses stop polling; `superseded` is terminal
(never fight). Retries: 3 tries, 1s→8-10s doubling + jitter, statuses
408/429/500/502/503/504; `turn_spend_limit` 429 is terminal for the turn.

0.1.1 assessed 2026-09-28 (25 files, former CLI reference §14.11): **no wire
port needed** — abort/watchdog/banner fixes, compaction heuristics, BYOK
internals; zero new routes/headers/statuses.

Registry re-pin 0.2.12 (`8d42f6d5`, follow-up — do NOT re-queue):
`free-agents.ts` / `freebuff-models.ts` re-pinned (`983370c1`, #96),
`catalog_gen.go` regenerated via wiregen (gateway routing default stays GLM
5.3 Flash pending owner decision); dashboard embed refreshed (`038b0b92`,
#97); watch-list baseline refreshed with deleted files pruned (`d7167417`,
#98).
Wire port 0.2.12 (`8d42f6d5`, `4b6c4aca`, #95 — do NOT re-queue): 11
verbatim snapshots re-pinned (LF-normalized, npm wrapper `0.2.12`, pins moved
via `4b6c4aca`); `freebuff-spend-ceilings.ts` deleted upstream, its four
notices retired in `wirefacts/emit_wire.go`; new session admission flags
(`dailyLimitReached`, `verificationRequired`, `countryVerified`,
`verificationCanChangeAccess`, `verificationReason`, `countryUpsell`,
`subscription.paymentFailedTierId`) parsed as opaque passthrough
(`upstream/session_parse.go`); `run_terminal_command` input shape pinned
unchanged (no convert change).

Recently ported (do NOT re-queue): wire port 0.2.1 (a2fd480):
`streakBonus` / `note` on the daily Freebucks pool (opaque parse in
`upstream/session_types_freebucks.go`, `TestParseFreebucksStreakBonusNote`);
`FREEBUFF_TIER_CHANGE_NOTICE` deleted upstream → retired copy in
`wirefacts/emit_wire.go:wireRetiredNotices`; availability
residential-proxy branch + VPN/Freebucks reword, peak-hours
`isSupportedTimeZone` + zone validation, picker `dealEndingSoon` /
`promotional` chips, agent-runtime `onFinishReason` + compaction rework —
all verified CLI/agent-local with no proxy mirror, snapshots carried. No
proxy behavior change: `streakBonus` / `note` are display-only (admission
and charging still use `limit` as sent) and the retired tier copy is
byte-identical to the previously served value.
Registry port 0.2.1 (a2fd480): `free-agents.ts` /
`freebuff-models.ts` re-pinned (byte-identical testdata mirrors, registry pin
hashes refreshed, `modelcat/catalog_gen.go` regenerated via wiregen). New row
`openai/gpt-6.1-sol` (GPT-6.1 Sol, OpenAI flagship on flex, promotional 100
Freebucks, US-or-paid gated) in every agent map + picker + plan/paywall lists;
Muse Spark 1.3 returns from PAUSED as a plan-gated tier row (tagline `Falls
back when busy`, OpenRouter lane, efforts capped at high); 1.2 leaves every
picker for the same paywall (unserved, tierless, still recognized — the
retired-from-picker row); GPT-6 Luna drops `max` from its ladder, Gemini 3.8
fixes at `high`, GLM 5.3 Flash gains a `dealEndingSoon` notice (Sep 30 → 15/hr).
New picker pill fields (`promotional`, `dealEndingSoon`, `newBadge`) are
presence-validated and skipped by the emitter (client-side marketing, no
admission meaning); the proxy NEW badge still derives from `isNew`.

`complete_compaction` anti-ban signal
(`convert/foreign_signals.go:114-118`); `model_unavailable` refusal + window
cache + fallback + metric (#158: `session/session_admission.go:659`,
`session/model_unavailable.go`, `MODEL_UNAVAILABLE_CACHE_TTL` 1h);
`premium_slot_taken` + purchase arms terminal (#8: `upstream/classify*.go`,
`session/session_poll.go:118-132`); off-peak pricing fixture.

CLI-sweep ports (2026-09-28, do NOT re-queue): P1 SessionState parse gaps
(`desktopPurchases/desktopRefunds/desktopSessionCounts/freeWindows` +
`purchase_capacity` holder, opaque passthrough in `upstream/session_parse.go`);
P2 compact-merge carry (single `session.MergeCompactSnapshot`, pool
delegates, wired into the `session_poll.go` active path with `forceFullPoll`);
P3 refund-pending replay holder (`session_poll.go` compact-GET fold-in);
P4 admission→tokenhealth feedback (`NoteAdmissionTerminal` sticks
BANNED/COUNTRY_BLOCKED/INVALID, folds over OK/UNKNOWN probes only);
P5 wirecode consts (`WireCodeModelUnavailable/PremiumSlotTaken/
PurchaseClaimReleased/PurchaseInUse/PurchaseCapacity` via wiregen regen,
match-site swaps only). P6 notices copy verified SAME (no action).

### Queue (impact × effort)

- **P7 — Setup writers for roo/cline/goose/qwen/kilocode/pi/omp** (S effort,
  L impact): `cli/setup/setup.go` covers only Continue/opencode/aider; the
  rest stay manual. No harness impact beyond setup UX.
- **P8 — Dead-owner takeover resolution** (M effort, M impact): proxy
  surfaces terminal `503 session_superseded`, never resolves (pid-file
  mechanism is single-user WONT). Split: rejoin in-request ONLY on refund
  wording (`engine.go` `isRefundSuperseded` — refund receipt recoverable);
  takeover-worded stays terminal. Open: steer shared-token clients (omp/pi
  multi-session) on takeover instead of a dead screen.
- **P9 — `model_locked` GET→DELETE→POST auto-repick** (M effort, M impact):
  refusal is terminal `409 model_locked` with re-pick copy; no repick — a
  stale row on another model costs a failed turn.
- **P10 — Country-block best-effort DELETE** (S effort, L impact):
  `403 country_blocked` invalidates cache but sends no upstream DELETE; the
  row lingers server-side until natural expiry.

### Accepted gaps (do NOT port — reasoning recorded in code)

- Agentic-offer rail (`POST /api/v1/ads/agentic/offer`,
  `common/src/ads/agentic-offer.ts:50`): needs project-root fs+git
  capability + thread ids + card UI; headless firing mints unreadable
  server-side rows. Reasoned in `upstream/ads_chat.go` header.
- First-party ack transport (`use-gravity-ad.ts:391-461`): gate opens only
  for provider `first_party`; proxy auctions gravity/zeroclick only —
  unreachable. `postAdEvent` fall-through already mirrors the CLI path.
- Auction extras (`sessionId`, `traceContext`, capability, `placementIds`,
  `cliDockArm`) + impression `mode`/`renderDelayMs`: omitted
  honest-values-only per `cli/src/ads/ad-request.ts:99-104` (server
  fallback beats no ad). Pinned by `TestAuctionBodyPinsHonestSignals`,
  `TestImpressionBodyPinsNoRenderSignals`.
- Click leg: never fire (fraud-shaped). Zeroclick pixel: needs
  impressionIds the parse drops.
- `/api/logs` telemetry + PostHog: wrong principal, correctly absent.
- Browser TLS/canvas, Turnstile/captchas: unreproducible by a Go gateway;
  egress discipline is the control.
- `x-freebuff-takeover-instance-id`: never sent — no user-confirmed holder;
  `session_superseded` stays terminal to avoid ping-pong
  (`upstream/session.go` const block).
- Sponsored-run settle timers (`sponsored-run.ts`, `exit-cleanly.ts`):
  CLI-only concept, no harness drives sponsored runs through the proxy.

## 4. Upstream CLI surface note (condensed reference)

The official CLI (npm package `freebuff`) is the reference client for
everything the proxy mirrors. npm ships a thin wrapper (resolves,
downloads, verifies, atomically installs a prebuilt Bun binary, spawns it);
the binary holds all CLI/TUI code. Version truth is the published wrapper
version; runtime resolution is baked `CODEBUFF_CLI_VERSION` → package.json
→ `dev`. The **SHA, not the tag**, identifies a revision (deltas below all
proved "zero drift" does not hold past the audited batch — the drift bot,
not hand edits, rides re-pins).

- **Login**: one bearer token in `<configDir>/credentials.json`
  (`FREEBUFF_CONFIG_DIR` must be absolute when set). Device-code flow:
  `POST /api/auth/cli/code {fingerprintId}` (hardware-derived
  `enhanced-<sha256>`, memoized per process) → open `loginUrl` **verbatim**
  → poll `GET /api/auth/cli/status` (5s / 5min; 401 = pending). No refresh
  exists. There is no `freebuff logout` subcommand (`/logout` in-app only).
- **Lifecycle**: two session wire modes (client-minted `cli:<uuidv4>`
  attempt identity; limited-offer TierOffer path stays on legacy single
  session). Statuses render the pre-chat landing except `superseded` (own
  screen) and `ended` (falls through to chat). Exit path: `/end-session`
  → DELETE with `releaseSlot`, picker at `status: none`.
- **Models/tiers/prices**: the CLI ships no price table — the catalog
  (`common/src/constants/freebuff-models.ts`) owns ids and picker rows;
  every price arrives per session in the `freebucks` wire block
  (`prices[modelId]`, balance, daily, offPeak, listPrices). Quota labels
  (`N of M used/starts`) are server-sent, never locally guessed.
- **Limits ladder** (chat path order): provider-usage → out-of-credits →
  free-mode-unavailable → session gate → 429 rate limit → generic. Gate
  codes need code+status pairs (`waiting_room_required:428`,
  `waiting_room_queued:429`, `session_expired:410`,
  `session_superseded:409`, `session_model_mismatch:409`,
  `session_limit_reached:409`, `model_unavailable:410`).
- **Config/state**: all durable CLI state in one config dir
  (`settings.json`, per-chat transcripts); only `FREEBUFF_CONFIG_DIR` plus
  a few `CODEBUFF_*` runtime vars change paths. Build-time vars are baked
  by `bun build --define`.
- **Policy for this repo**: per-revision CLI deltas are consumed, not
  maintained — UI copy, registry rows and ad machinery move constantly with
  no chat-wire change; wire-relevant deltas surface through
  `review-wire-drift.sh --exact` and land via the port flow (§1), never via
  prose edits here.
