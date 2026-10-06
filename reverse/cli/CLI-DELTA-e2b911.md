# CLI delta: `78a7ab4` → `e2b911eca` (HISTORICAL / FROZEN 2026-09-18 — static RE, no live capture)

> HISTORICAL / FROZEN 2026-09-18: this note records a dated vendor-tree delta
> (`78a7ab4` → `e2b911eca`). It is not maintained — wire-relevant deltas now
> surface through `review-wire-drift.sh --exact` and land via the port flow
> (`docs/UPSTREAM.md` §1). Pin values live in `scripts/vendor-version.txt` +
> `backend/internal/wirefacts/testdata/wire/snapshots.json` [`upstream_sha`].

## 1. Version table

| Slot | Value |
|---|---|
| Vendor HEAD (local clone) | `e2b911eca949054b11f590227010527be467369e` |
| `scripts/vendor-version.txt` | `0.0.178` |
| Live npm `freebuff` | `0.0.178` (== pin, zero drift per task brief) |
| In-tree `freebuff/cli/release/package.json` | `0.0.177` (bumped to live by `release.ts` → `freebuff-release.yml` at publish time; in-tree always trails by design) |
| Previous map base | `78a7ab4` (2026-09-10; stamp on all four `reverse/cli/CLI-*.md` maps) |
| Diff footprint on the 33 target files | 21 files changed, +888 / −250 |

Vendor log messages between the pins are all `Sync public snapshot from
freebuff-private`, so the deltas below are derived from file diffs, not commit messages.

## 2. CLI-affecting deltas since `78a7ab4` (8)

1. **Fable 5 → Fable 5.1 trace campaign.** `FREEBUFF_FABLE_5_MODEL_ID` →
   `FREEBUFF_FABLE_5_1_MODEL_ID` (`anthropic/claude-fable-5.1`); still NOT in
   `FREEBUFF_MODELS`, still gated by `FREEBUFF_LIMITED_OFFER_MODEL_IDS` +
   `limitedModelOffers` advertisement. `base2-free-fable` gains `noFollowups: true`
   (new `createBase2` option threading through toolset + instructions prompt) and an
   explicit `stepPrompt` (live runs ended on follow-up cards with no written answer).
   `code-reviewer-fable` mapping already present (Fable shipped a reviewer this time).
2. **Fable routing exception in base2.** New `FABLE_PROVIDER_OPTIONS`
   (`agents/constants.ts`: `only: ['anthropic']`, `data_collection: 'deny'` — the
   Bedrock route is BYOK-only) applied in `getBase2ProviderOptions` and on the new
   `agents/tmux-cli-fable.ts` helper; `createBase2` swaps `tmux-cli` →
   `tmux-cli-fable` when `model === FREEBUFF_FABLE_5_1_MODEL_ID` (a same-model
   helper, otherwise the session gate 403s it mid-run as `session_model_mismatch`).
   `freebuff-agent-selection.ts` comment now names Fable 5.1 the deliberate base2
   exception (CLI default harness stays `base3`).
3. **Campaign economics: daily window → one-per-campaign + global cap.**
   `FREEBUFF_LIMITED_OFFER_SESSION_PERIOD / _RESET_TIMEZONE / _WINDOW_HOURS`
   deleted; `FREEBUFF_LIMITED_OFFER_SESSION_LIMIT = 1` stays; new
   `FREEBUFF_LIMITED_OFFER_MAX_SESSIONS = 500` (hard ceiling even if env says
   larger). `FreebuffLimitedModelOffer.userResetAt: string` → `string | null`
   (null = one-per-campaign, no reset); new
   `limitedOfferReason?: 'used' | 'closed' | 'exhausted'` on the refused window.
   Selector copy splits on it (`used` → "used your one trial", else "currently
   unavailable") and drops the reset countdown when `userResetAt` is null.
4. **Wallet-consent + first-tab-discount admission flow (new wire).**
   `callFreebuffSession` POST moves to `FREEBUFF_SESSION_ADMISSION_PATH`
   (`/api/v1/freebuff/session/admission`; GET/DELETE stay on
   `/api/v1/freebuff/session`) and always sends `x-freebuff-wallet-spend-limit`
   (default `"0"`), `x-freebuff-first-tab-discount: 1|0`, and
   `freebucksTimeZoneHeaders()` on every call. POST 404/405 now throws
   `session_admission_unsupported` (fail closed on old servers). New typed 409
   bodies `first_tab_discount_changed` / `consent_required` (+ `walletConsent`
   block) handled in `use-freebuff-session` via `FreebuffPriceSelection` +
   120-second `pendingWalletConsent`; `startFreebuffSession(model,
   walletSpendLimit?)` signature widens. `freebucksOf` is now
   null-vs-undefined (null = unavailable, undefined = absent) wrapped in
   `firstTabQuoteForSession`; `freebucksRowIntent` moved to
   `@codebuff/common/util/freebuff-model-selection` (re-export; import-only now).
5. **BYOK escape hatch (`/byok`, aliases `provider`).** New `commands/byok.ts` +
   slash-catalog entry in `FREEBUFF_ONLY_COMMAND_IDS` + registry wiring. Under a
   selected connection: session hook disabled (`useFreebuffSession({enabled})`),
   auth query/state skipped, `costMode: 'normal'` (never free-mode admission),
   NO `freebuff_instance_id` / `freebuff_reasoning_effort` metadata, run-state
   resume pinned to `{id, revision}` (cross-connection resume throws), ads and
   sponsored proposal polling off. Wire relevance: defines exactly which requests
   MUST NOT carry free-mode markers.
6. **Agent-dir trust gate + `--trust-agents`.** `index.tsx` resolves repo
   `.agents` dirs through `resolveTrustedAgentDirs` (TTY prompt, persisted store,
   `CODEBUFF_TRUST_AGENT_DIRS` env opt-in, `--trust-agents` CI flag in `cli-args.ts`)
   before `initializeAgentRegistry({agentDirs})`; `~/.agents` always loads.
   Local policy, no wire — recorded so harnesses don't misread skipped dirs as a bug.
7. **Credential/config hardening.** `auth.ts`: `CREDENTIALS_FILE_MODE 0o600`,
   `CONFIG_DIR_MODE 0o700`, `tightenCredentialsFileMode` on read + after every
   write (heals umask-wide installs; skipped on win32). `config-dir.ts`:
   `FREEBUFF_CONFIG_DIR` absolute-path override (throws on relative). Token
   resolution order unchanged (credentials-before-env).
8. **Catalog + country-wire churn.** DeepSeek V4 Flash 07/31 → V4.1 Flash naming;
   new `freebuffUpdateRequiredAvailabilityLabel` /
   `freebuffPurchasesPausedAvailabilityLabel`; new country-block reason
   `recent_limited_country` (account seen from a not-allowed country inside the
   access-floor window — passes own-network check, fails account history).
   Unchanged and re-verified: 20s session fetch timeout, 30s±20% poll cadence,
   20s→300s equal-jitter backoff, Retry-After [0,300k]+20%, 1s exit flush,
   5s/5min login poll, POST-retry {408,429,503} / GET-retry {408,429,5xx}.

## 3. Per-file classification

`PORT-WIRE` = port envelope/lifecycle/gates/reasoning/quotas/errors, never
presentation. `PORT-PARTIAL` = port the named wire fragment; presentation stays.
`WONT-PORT` = presentation/bootstrap/packaging/spec.

| File | Class | Rationale |
|---|---|---|
| `cli/src/utils/freebuff-session-api.ts` | PORT-WIRE | REST shape, session headers, retry classifier, 20s timeout |
| `cli/src/utils/polling-backoff.ts` | PORT-WIRE | 20s→300s equal-jitter backoff + ±20% cadence math (unchanged) |
| `cli/src/utils/exit-cleanly.ts` | PORT-WIRE | Abort → DELETE (`releaseSlot`) → sponsored settle → 1s-capped flush |
| `cli/src/utils/error-handling.ts` | PORT-WIRE | Gate/error-code → user-copy mapping incl. `free_mode_unavailable`, turn-spend verbatim |
| `cli/src/hooks/use-freebuff-session.ts` | PORT-WIRE | GET-probe → POST-claim → GET-poll machine, rejoin/landing restarts, DELETE guards, wallet-consent + BYOK-enabled |
| `cli/src/hooks/use-send-message.ts` | PORT-WIRE | Omit-when-null `freebuff_*` metadata attach, `costMode: free`, BYOK bypass + connection-pinned resume |
| `cli/src/utils/freebuff-agent-selection.ts` | PORT-WIRE | Picker-model → root-agent-id mapping incl. Fable base2 exception |
| `cli/src/utils/freebucks.ts` | PORT-WIRE | Block-presence-is-the-gate idiom, price allowlist, intent enum; picker copy excluded |
| `cli/src/utils/auth.ts` | PORT-WIRE | `default`-key credential schema, credentials-before-env token order, 0600/0700 perms |
| `cli/src/utils/codebuff-api.ts` | PORT-WIRE | Login/status/logout endpoints, Bearer+cookie headers, 30s timeout, 3-retry 1s/10s policy |
| `cli/src/login/login-flow.ts` | PORT-WIRE | 5s/5min device-code poll, 401-tolerant, `via` funnel tag |
| `common/src/constants/freebuff-models.ts` | PORT-WIRE | Header-name consts, admission path, caps (LIMIT 1, MAX 500), offer-model ids; catalog content via snapshots |
| `common/src/types/freebuff-session.ts` | PORT-WIRE | `FREEBUFF_GATE_CODES` contract, session statuses, offer/wallet/consent/country-block types |
| `agents/base2/base2.ts` | PORT-WIRE | Fable provider-options + tmux-helper exception branch, `noFollowups` toolset threading |
| `agents/base2/base2-free-fable.ts` | PORT-WIRE | Campaign root definition (model pin, noFollowups, stepPrompt) |
| `agents/constants.ts` | PORT-WIRE | `FABLE_PROVIDER_OPTIONS` (public Anthropic, training denied) |
| `agents/tmux-cli-fable.ts` | PORT-WIRE | Same-model tmux helper so Fable sessions pass the model-match gate |
| `cli/src/utils/freebuff-premium-reset.ts` | PORT-PARTIAL | Server-`resetAt`-first rule + countdown format; surrounding quota UI stays |
| `cli/src/utils/config-dir.ts` | PORT-PARTIAL | `~/.config/manicode[-env]` + `FREEBUFF_CONFIG_DIR` override convention only |
| `cli/src/utils/freebuff-instance-owner.ts` | PORT-PARTIAL | `{instanceId, pid}` + `kill(pid,0)` liveness informing takeover semantics; file itself stays |
| `cli/src/login/plain-login.ts` | PORT-PARTIAL | Headless `login` command sequence (URL → poll → save); console copy stays |
| `cli/src/components/freebuff-model-selector.tsx` | PORT-PARTIAL | Intent-gate-before-POST order, section/quota-copy shapes; TUI picker stays |
| `cli/src/data/slash-commands.ts` | PORT-PARTIAL | `IS_FREEBUFF` filter pattern + Freebuff-only set (`byok,plan,end-session,dashboard,reasoning`); menu text stays |
| `cli/src/commands/command-registry.ts` | PORT-PARTIAL | `/reasoning` no-restart metadata semantics, `/end-session` landing reset, `/byok` wiring; router UX stays |
| `cli/src/entry.ts` | WONT-PORT | Process bootstrap (broker check → `./index`) |
| `cli/src/index.tsx` | WONT-PORT | TUI boot + trust-gate startup policy; no wire |
| `cli/src/app.tsx` | WONT-PORT | Screen routing (`landing/chat/superseded`); owns one session-hook instance |
| `cli/src/chat.tsx` | WONT-PORT | Chat surface + ads/sponsored-proposal UI; session ops delegated to hooks |
| `cli/src/cli-args.ts` | WONT-PORT | Commander flag parsing incl. `--trust-agents`; no wire |
| `freebuff/cli/build.ts` | WONT-PORT | `FREEBUFF_MODE=true` bun build wrapper recipe |
| `freebuff/cli/release/package.json` | WONT-PORT | npm `freebuff` layout (`bin`, os/cpu, `tar` dep); version trails live by design |
| `freebuff/cli/release.ts` | WONT-PORT | `freebuff-release.yml` curl-dispatch release ops |
| `freebuff/SPEC.md` | WONT-PORT | Product contract doc (flag/branding/commands/ads); reference, not behavior |

Counts: PORT-WIRE 17, PORT-PARTIAL 7, WONT-PORT 9 (33 files).

## 4. Wire-shape reference (at `e2b911eca`)

### 4.1 Session REST (`freebuff-session-api.ts`)

- Base: `env.NEXT_PUBLIC_CODEBUFF_APP_URL || 'https://codebuff.com'`, trailing `/` stripped.
- `POST <base>/api/v1/freebuff/session/admission` (`FREEBUFF_SESSION_ADMISSION_PATH`);
  `GET`/`DELETE <base>/api/v1/freebuff/session`.
- Timeout 20_000 ms per request (`SESSION_FETCH_TIMEOUT_MS`, `AbortSignal.any` with caller signal).
- Headers: `Authorization: Bearer <token>` (always); `...freebucksTimeZoneHeaders()`
  (always); `x-freebuff-first-tab-discount: 1|0` (always); `x-freebuff-instance-id`
  (GET/DELETE only, when held); `x-freebuff-compact-session: 1` (GET + compact);
  `x-freebuff-model` (POST, when picking); `x-freebuff-wallet-spend-limit`
  (POST always, `String(limit ?? 0)`).
- POST 404/405 → throw `FreebuffSessionRequestError('…', status, undefined,
  'session_admission_unsupported')` (fail closed on pre-admission servers).
- Typed bodies returned, NOT thrown: 404 → `{status:'none'}`; 403 with
  `country_blocked|banned`; 409 POST with
  `model_locked|model_unavailable|first_tab_discount_changed|consent_required`;
  429 POST with `rate_limited|spend_limited|ip_capped`. All else non-2xx throws
  with `{statusCode, retryAfterMs: parseRetryAfterMs(headers.get('retry-after')),
  errorCode: body.error?}`.
- `parseRetryAfterMs`: numeric seconds → `ceil(s*1000)`; else HTTP-date minus now,
  floored at 0; falsy → undefined.
- Compact poll: same `active` status + instanceId + model → carry
  `rateLimit`, `rateLimitsByModel`, `subscription`, `freebucks` (explicit
  `!== undefined` so a null meter is preserved, not re-filled); else null = refetch full.
- `holdsLiveFreebuffSlot` ⇔ `active`, or `ended` WITH an instanceId (grace window may still send).

### 4.2 Retry classifier (`classifyFreebuffSessionRequestFailure`)

- POST: `retry` ⇔ status ∈ {408, 429, 503} (edge/admission-shed, pre-commit);
  other 4xx → `stop`; else `unknown`. (POST is never blindly repeated: a response-less
  POST may already have rotated the instance.)
- GET: non-`FreebuffSessionRequestError` → `retry`; else `retry` ⇔ 408, 429, or ≥500;
  else `stop`.
- `codebuff-api.ts` general policy (login/me/usage): 3 retries, 1s→10s backoff,
  retryable {408, 429, 500, 502, 503, 504}, 30s default timeout, Bearer + 
...[truncated 7373 chars]