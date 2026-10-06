# CLI wire protocol, as the CLI drives it (source: `freebuff/` @ `e2b911eca`, 2026-09-18 — pin-era snapshot; line numbers may have drifted, pins authoritative)

CLI layer only. Transport internals are SDK-owned; the CLI calls
`client.run(runConfig)` and never emits wire START/FINISH itself.

## Session lifecycle

- Boot: `AuthedSurface` (`cli/src/app.tsx`) runs `useFreebuffSession`
  (`cli/src/hooks/use-freebuff-session.ts`) once per authed session. First
  tick is a GET probe. Active probe + dead local row → silent POST takeover;
  live row → local-only `takeover_prompt`, confirmed via
  `takeOverFreebuffSession = restartFreebuffSession('rejoin')`.
- Join: `startFreebuffSession(model, walletSpendLimit?)` + explicit-pick marker →
  `POST` to the admission path (`FREEBUFF_SESSION_ADMISSION_PATH`) with model
  header. GET/DELETE stay on `/api/v1/freebuff/session`. POST on a server that
  predates admission answers 404/405 → `session_admission_unsupported`.
  None→active admission rings the bell.
- Turns: GET poll; compact GET (compact header `= '1'`) while active via
  `mergeCompactActiveSession`. `getFreebuffInstanceId()` non-null iff
  `holdsLiveFreebuffSlot` iff chat may send. `sendMessage` re-gates: no slot
  → `markFreebuffSessionEnded()` + message requeued at head.
- Finish/cancel: `/end-session` → `returnToFreebuffLanding` =
  `restartFreebuffSession('landing')` (local none, metadata-only GET, no
  auto-POST). `refreshFreebuffSession()` = rejoin POST.
- Failover: `model_locked`/`model_unavailable` on a POST attempt posts a system
  line then re-POSTs the fallback (never a GET). Withdrawn rows use
  `freebuffWithdrawnModelMessage`; limited-offer rows branch on
  `limitedOfferReason`: `'used'` → "You've used your one … trial session.
  Switching to another model.", otherwise "…'s trial is currently
  unavailable. Switching to another model."
- New non-terminal statuses: `first_tab_discount_changed` (explicit pick
  cleared, local none, re-pick prompt) and `consent_required` (wallet-spend
  confirm prompt). `freebucks: null` on a response means refresh unavailable —
  clear the old balance; `undefined` still means no meter supplied.
- Gate mapping (`handleFreebuffGateError`,
  `cli/src/hooks/helpers/send-message.ts`): `expired` / `waiting_room_required` /
  `model_mismatch` → ended (chat stays mounted under grace); `superseded` →
  terminal (polling stops); country-blocked → flag + best-effort DELETE.
- DELETE/exit: `releaseSlot` (`cli/src/state/freebuff-session-store.ts`,
  coalesced per token+instance, expects ended, records refund) from unmount
  cleanup (only with a live slot), `exitCliCleanly` (release + sponsored
  settle, 1s-capped flush), deliberate `model_locked` repick
  (GET → DELETE → POST). History renders inside `AuthedSurface` so browsing
  never unmounts the session owner.
- Run boundary: `client.run(runConfig)` bracketed by
  `timerController.start/stop` (`SendMessageTimerEvent`,
  `cli/src/utils/send-message-timer.ts`); sponsored runs set `runStarted` to
  speed their poller. Completion flushes the last batched text first, then
  `saveChatState` persists the committed message list — only when the run was
  not aborted and its chat is still current (`!aborted && runChatIsCurrent()`).

## Per-request metadata (key names only)

- `freebuff_instance_id` (`use-send-message.ts`, only when `IS_FREEBUFF` and
  an id is held; omitted for BYOK runs).
- `freebuff_reasoning_effort` (same block, from
  `getSelectedFreebuffReasoningEffort`; null omitted; `/reasoning` applies to
  the next message, no restart; names pinned in
  `__tests__/unit/freebuff-reasoning.test.ts`).
- `freebuff_sponsored_proposal_id` for unattended runs
  (`sponsored-run.ts`).
- Plumbing: `extraCodebuffMetadata?: Record<string,string>` via
  `createRunConfig` (`cli/src/utils/create-run-config.ts`) into
  `client.run()` options.
- Session headers: Bearer + instance header (GET/DELETE) + model header
  (POST) + compact header (GET) + timezone headers
  (`freebucksTimeZoneHeaders`) + first-tab header (`'1'`/`'0'`) + wallet
  spend-limit header (stringified, `0` when absent) in
  `callFreebuffSession` (`cli/src/utils/freebuff-session-api.ts`).
- BYOK bypass: a selected BYOK connection (`/byok select`) runs directly —
  no Freebuff admission, `costMode: 'normal'`, no `freebuff_*` metadata, and
  every Freebuff error branch (`isByokRun`) skipped. A persisted run never
  resumes after switching to Freebuff or another BYOK revision.

## Timers and retry (exact values)

| Knob | Value | File |
|---|---|---|
| Session fetch timeout | 20_000 ms | `freebuff-session-api.ts` (`SESSION_FETCH_TIMEOUT_MS`) |
| Active poll cadence | 30_000 ms ±20% jitter; clamp `max(1_000, min(cadence, remaining+1_000))`; ended+id → cadence; terminal → null | `use-freebuff-session.ts`, `polling-backoff.ts` |
| Failure backoff | base 20_000, max 300_000, equal jitter; Retry-After bounded [0,300k]+20% | `polling-backoff.ts` |
| POST retry | 408/429/503 only; other 4xx stop | `freebuff-session-api.ts` |
| GET retry | 408/429/5xx | `freebuff-session-api.ts` |
| Pending-refund poll | 3_000 ms | session store |
| Exit cleanup cap | 1_000 ms | `exit-cleanly.ts` (`EXIT_CLEANUP_TIMEOUT_MS`) |
| Login poll | 5_000 ms interval, 5 min timeout | `login-flow.ts` |
| Proposal offer / run / idle gate | 60_000 / 8_000 / 30_000 ms | `use-sponsored-proposal.ts` |
| API default retry | 3 tries, 1_000/10_000 ms | `codebuff-api.ts` (`DEFAULT_RETRY_CONFIG`) |
| UI flush | 100 ms | `message-updater.ts` |

No CLI-side retry of failed agent runs.

## Error mapping (evaluation order)

provider-billing → provider-usage message; 402 → out-of-credits message +
mode; 403 `free_mode_unavailable` → unavailable message (+ anonymous-network
variant) + country flag; 410/`waiting_room_required`/`model_mismatch` →
banner (+ dropped-message notice when applicable) + ended;
`waiting_room_queued` (legacy 429) → still-setting-up + rejoin; 409
`superseded` → took-over copy + terminal; 429 `free_mode_rate_limited` →
verbatim; turn-spend-breaker → verbatim; other 429 → rate-limit message +
detail; fallback `output.message ?? 'No output from agent run'`.
Poll failure → `{type, message, retry{attempt, retryAtMs} | null,
outcomeUnknown}` with per-kind TakeoverPrompt copy
(`freebuff-landing-screen.tsx`).

## Steal map

| Vendor file | Porter copies |
|---|---|
| `cli/src/utils/freebuff-session-api.ts` | Admission-path POST, header set, retry classifier, 20s timeout, legacy-server 404/405 |
| `cli/src/utils/polling-backoff.ts` | 20s/300s equal-jitter + cadence jitter |
| `cli/src/hooks/use-freebuff-session.ts` | GET-probe / POST / GET-poll machine, restart modes, DELETE guards, failover copy, new consent/discount statuses |
| `cli/src/state/freebuff-session-store.ts` | `releaseSlot` coalescing, refund receipt, failure shape |
| `cli/src/hooks/use-send-message.ts` + `create-run-config.ts` | Omit-when-null metadata attach, BYOK bypass, post-completion `saveChatState` under `!aborted && runChatIsCurrent()` |
| `cli/src/hooks/helpers/send-message.ts` + `error-handling.ts` | Gate mapping + user copy |
| `cli/src/utils/send-message-timer.ts` + `active-run.ts` | Run events, stop-reason matrix |
| `cli/src/utils/exit-cleanly.ts` | Abort → DELETE → settle → 1s flush |
| `cli/src/commands/` | `/reasoning` (no restart), `/end-session` (landing reset), steering split |
