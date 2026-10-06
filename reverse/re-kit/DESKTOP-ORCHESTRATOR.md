# Desktop orchestrator — session/run/wire model

Scope: desktop app bundle (shell + Bun orchestrator + renderer).
Carve: `C:/tmp/fb-re-desktop/` — `app/resources/orchestrator/orchestrator.js`
(~8MB whole-file Bun bundle, `// @bun` line 1 → EOF, NO debugId trailer),
`asar/app/electron/*.cjs`, `orchestrator/ui/assets/index-*.js` (Vite).
Clone: `upstream/freebuff` @ `107d74b5a` (registry snapshot pins
`8d42f6d52`). Shapes only — no credentials.

## 1. Session lifecycle (orchestrator owns it, upstream verifies)

- End journal schema: `{owner, threadId, instanceId, admittedAt?,
  attemptId?, active?}` — admission identity required
  (`admittedAt || attemptId`); live rows need both.
- `sessionEndKey = [owner, instanceId, attemptId ?? admittedAt]`
  (JSON). Key = owner + admission identity, NOT thread alone.
- Admission: `POST {API_HOST}/api/v1/freebuff/session/admission` —
  model/instance/attempt/renewal/takeover headers (§2); 404/405 →
  `FREEBUFF_SESSION_UNSUPPORTED_MESSAGE` (no-purchase path:
  reload/update, nothing charged); 401 → re-sign-in; 5xx →
  busy/unavailable with capped retry-after; transport retries
  `[500,1000]`ms only.
- Poll/heartbeat: `GET {API_HOST}/api/v1/freebuff/session` — plain poll
  asks `x-freebuff-include-unused-rate-limits: 1`, heartbeat leg sends
  `x-freebuff-heartbeat: 1` instead. Timer 45s, only while a session is
  held; request/heartbeat timeouts 15s/10s.
- Renew: `renew(threadId)` mints a fresh renewal id → re-POSTs admission
  with `x-freebuff-session-renewal-id`. Takeover is explicit-only
  (`x-freebuff-takeover-instance-id` names the holder just identified).
- Release: `DELETE` session (or `/attempt` when attemptId) with 5s
  deadline / `[150,350]`ms retries; idle threads auto-release after
  15min; 30min grace. Slot-bound (single-slot) vs multi-tab concurrency
  per model/tier decides whether takeover applies.

## 2. The 14 `x-freebuff-*` headers (orchestrator → upstream unless noted)

| header | sender → receiver | purpose |
|---|---|---|
| `x-freebuff-model` | session-client → upstream | admission model pick |
| `x-freebuff-instance-id` | session-client → upstream | instance binding (claim) |
| `x-freebuff-wallet-spend-limit` | session-client → upstream | per-request spend cap |
| `x-freebuff-acting-user-id` | orchestrator → website API | agent-runs attribution (own id only) |
| `x-freebuff-include-unused-rate-limits` | session-client → upstream | non-heartbeat GET asks unused limits |
| `x-freebuff-multi-session` | session-client → upstream | `"1"` on admission/GET/DELETE |
| `x-freebuff-heartbeat` | session-client → upstream | `"1"` marks the GET heartbeat leg |
| `x-freebuff-takeover-instance-id` | session-client → upstream | names confirmed holder (explicit “Use it here” only) |
| `x-freebuff-desktop-admitted-at` | session-client → upstream | DELETE receipt carries admittedAt |
| `x-freebuff-desktop-attempt-id` | session-client → upstream | attempt UUID (=== instance claim suffix) |
| `x-freebuff-session-renewal-id` | session-client → upstream | `renew()` correlation id |
| `x-freebuff-purchase-continuity` | session-client → upstream | `"1"` on admission |
| `x-freebuff-first-tab-discount` | session-client → upstream | `"1"`/`"0"` admission; boring `"0"` on GET |
| `x-freebuff-launch-id` | shell ↔ orchestrator (LOOPBACK ONLY) | launch binding: `/healthz` check + mutation guard |

Ads legs use SEPARATE `X-Freebuff-*` capitalised headers (dwell/event-id/
render-delay) + `Freebuff-Desktop/<ver>` UA — not part of the 14.

## 3. Shell ↔ orchestrator contract (`asar/app/electron/main.cjs`)

- Spawn: `spawn(bun, [orchestrator.js])`, cwd = resources dir; dev mode
  spawns system `bun` on `src/server/main.ts`. Env passthrough: `PORT`,
  `FREEBUFF_LAUNCH_ID` (+ lifetime port, state path, lock-wait,
  `APP_VERSION`, UI/WASM dirs, bridge port+token, signing state) over
  `...process.env`. One-time shell token via child stdin.
  Correction: `CODEBUFF_CLI_VERSION` (x2 in orchestrator.js harness-env
  allowlist) is orchestrator→harness, NOT shell→orchestrator (zero hits
  in main.cjs).
- Local surface: `Bun.serve` on `127.0.0.1`, ephemeral port (`0`; dev
  API/UI ports differ); readiness = `[orchestrator-ready]` stdout line +
  `/healthz` poll bearing `x-freebuff-launch-id` (pid+port match);
  mutating `/api/*` (except `/api/events`, `/api/ad/*`) requires the
  launch token; renderer served by orchestrator (no separate build);
  `/api/terminal` + WS attach is loopback-local.
- Resilience: ≤3 crash respawns (fresh launch-id each), 60s-uptime
  budget refresh; std/alt (`baseline`) Bun binary probe-picked.

## 4. Agent-runs: desktop vs CLI — IDENTICAL shape

- `POST {website}/api/v1/agent-runs`, `Authorization: Bearer <apiKey>` +
  optional `x-freebuff-acting-user-id`; bodies `{action:START, agentId,
  ancestorRunIds}` / `{action:FINISH, runId, status, totalSteps,
  directCredits, totalCredits, errorMessage≤5000, steps}`. CLI 0.2.19
  minified twin — same fields, same optional-header idiom, same
  5000-char error cap.
- Desktop thread agents: `freebuff-desktop-thread[-local|-worktree][-v3]`,
  `freebuff-desktop-autorun`; `clientInfo {name: freebuff-desktop}`.

## 5. Gateway parity verdict — default: NO CHANGE (desktop hits upstream directly)

| surface | desktop/CLI wire | gateway mirror | verdict |
|---|---|---|---|
| admission POST | model/instance/spend/multi/continuity/attempt/first-tab/renewal/takeover | `session.go` (deliberately OMITS takeover + renewal, pinned tests) | SHARED — no change |
| agent-runs START/FINISH | Bearer + optional acting-user-id; identical desktop↔CLI | `client_chat.go` + bearer-only test | SHARED — no change |
| session GET poll + 45s heartbeat | heartbeat vs include-unused-limits legs | `session.go` GetSessionWithOpts | SHARED concept — no change |
| session journal (owner/attempt/admittedAt, renew, idle/grace, slot-bound) | local journal + recovery | NONE (per-token claim IDs only) | DESKTOP-ONLY — no change |
| launch-id binding, terminal + WS, SSE events | loopback only | NONE (gateway loopback is its own admin gate) | DESKTOP-ONLY — no change |
| ads legs | capitalised headers + Desktop UA, mode=desktop | `ads_chat.go` mirrors cli server-side | SHARED pattern, different surface — no change |
| model-catalog plane + device-keys | CLI 0.2.12+ ONLY, ABSENT from desktop admission | `catalog.go` (protocol 1, client=cli) | CLI-ONLY — no change |

## 6. Drift-watch (procedure + paths, never numbers as fact)

1. `bundledWebsiteUrl`/`configuredApiHost` default: re-grep `PROD_API_HOST`,
   `FREEBUFF_WEB_URL_PROD` in the orchestrator bundle.
2. Admission path + header set: re-extract the admission-path const and the
   14-header const block; any 15th header = note update.
3. Pins: app `package.json` version, `Chrome/*` UA string, electron-updater
   channel, `scripts/fetch-bun.ts` Bun rev, `FREEBUFF_DESKTOP_*_AGENT_ID`s.
4. Update feed: `freebuff.com/api/desktop/download/{windows,windows-baseline,\
   windows-arm64,mac-arm64,mac-intel,linux,linux-arm64}` (rea, shell
   updater.cjs) — drift-watch CLOSED.

## 7. rea deep pass (beyond §§1-6; all NO gateway change)

- Shell lifetime token fans out over a Worker thread to socket IPC
  endpoints (update busy/pause/resume, mcp tokens, /healthz, /mint,
  /secret) — 587 nodes / 910 edges / 22 terminal paths (rea HIT;
  endpoint list partly test-polluted by shipped `.test.ts`).
- Concurrency table: free{slot-bound:1, multi-tab:3} /
  subscriber{3,8}, limited-tier multi-tab:0, per-model slot-bound list
  (SHARED source, DESKTOP-enforced client-side; gateway passes through).
- Heartbeat GET omits timezone; admission POST always sends it; GET sends
  first-tab `0` (DESKTOP-ONLY nuance, already mirrored).
- Refund leg `GET ?refundClaim=` + SessionEndRecovery + preflight
  user-info check (SOURCE-PRESENT desktop services; CLI has none;
  DESKTOP-ONLY — gateway refund is DELETE-receipt based).
- Extended error taxonomy: first_tab_discount_changed, consent_required
  wallet-spend confirm, purchase_capacity slotLimit/concurrency,
  superseded refund-vs-takeover split (SHARED — gateway maps already).
- `request_elevation` (user-approved, no sudo wrapper) + elevation-hook
  sudo/doas/pkexec detector + `windows-command.exe` owner-model exec
  (DESKTOP-ONLY loopback-local).
- `x-freebuff-compact-session`: CLI=1, desktop=0 — CLI-ONLY poll leg.
  Consent wording micro-drift desktop-vs-CLI is cosmetic, upstream-owned.
- rea limits hit: asar `analyze` FAILs (serializer cap — pruned shell dir
  graphs OK); orchestrator.js outside shell-graph scope (5/7 seeds
  static-only); no Hopper/Ghidra; evidence secret-scan clean.
  Evidence: `C:/tmp/fb-re-rea/desktop/`.
