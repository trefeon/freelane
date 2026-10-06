> DELETE-PENDING — do not remove from the doc index without an explicit user purge order.
> Every phase below is consumed: Phase 1 / Phase 3 / Phase 4 are IMPLEMENTED,
> Phase 2 is SUPERSEDED (floor-only + bidirectional reshape). This file survives
> as build history only; its B2/B3 prescriptions were over-claims corrected in
> place (2026-10-06, HEAD `abc2a409`) to match the code. Deletion requires the
> user to say purge — no lane may delete or de-index it unilaterally.

# Comprehensive Free-Tier Adaptation & Remake Plan

> **Status as of 2026-09-30 — this plan is NOT pending work:**
> - **Phase 1 (gateway invariants): IMPLEMENTED.**
> - **Phase 2: SUPERSEDED** by floor-only + bidirectional reshape (PRs #34/#35/#36, fallback routes #38/#39 + OMP-vocabulary reshape) — the verify-mapping approach described below is replaced, not pending.
> - **Phase 3 (dashboard): IMPLEMENTED.**
> - **Phase 4 (auth wizard): IMPLEMENTED.**
>
Detailed architectural specification and implementation roadmap for adapting the **freebuff-proxy** Go gateway backend and Svelte 5 frontend dashboard to upstream Freebuff free-tier wire protocol requirements.

---

## 1. Ground Truth & Protocol Constraints

From live empirical verification against upstream (`codebuff.com` / `freebuff.com`):

1. **Free-Tier Authentication Model**:
   - Free CLI tokens authenticate through the OAuth device code flow (`/api/auth/cli/code` + `/api/auth/cli/status`).
   - The device login URL must be opened verbatim (`https://freebuff.com/login?auth_code=...`) and must **never** be rewritten to `/onboard`.
   - `/api/v1/me` 401 returns `TokenInvalid` TERMINAL with NO session-GET cross-check — SINGLE DECISION shared with B3 below and FREE-TIER-GATE §1; the old "never mark invalid on `/me` 401" prescription is struck.
   - `GET /api/v1/freebuff/session` is the authoritative probe for every other `/me` outcome (200 / transport failure / 5xx). Caveat (fenced 2026-09-30 live observation, not a rule): healthy free CLI tokens have been observed 401ing on `/me` while 200ing on session/streak — under this decision such tokens report `TokenInvalid` by design; the session-GET double-check is then a MANUAL operator step, never an automatic reclassification.

2. **1-Hour Model Purchase Economics**:
   - Model admission (`POST /api/v1/freebuff/session/admission`) charges Freebucks once per 1-hour window (e.g. 5 Freebucks for GLM 5.3 Flash / Solar Mini 4, 15 for DeepSeek V4.1 Flash, 0 for Space Bunny Alpha).
   - When admitted, the server locks a 1-hour purchase seat (`desktopPurchases`) with `expiresAt` (3600 seconds duration).
   - Within this 1-hour window, subsequent chat turns or session re-admissions for the **same model** using the same `holderInstanceId` cost **0 additional Freebucks**.

3. **Concurrency (`slotLimit: 1`) Enforcement**:
   - In the limited access tier, concurrency is strictly 1 concurrent purchase seat.
   - Attempting to admit a *different* model while another model's 1-hour seat is active returns **HTTP 409 `purchase_capacity`** identifying the current holder instance ID and expiry time.
   - Calling `DELETE /api/v1/freebuff/session` ends the active session (`status: ended`), but upstream holds the model purchase lock until the 1-hour timestamp expires.

4. **Chat Completion Envelope Gate (2026-09-30 truth: gate keys on tool DEFINITIONS ONLY):**
   - Upstream enforces a fingerprint check on `POST /api/v1/chat/completions`. Omitting the official coding agent structure returns **HTTP 503 `The model is temporarily unavailable. Please try again later.`**
   - Requirements to pass:
     - Canonical 16 tools with full schemas (`read_files`, `str_replace`, `write_file`, `run_terminal_command`, `code_search`, `glob`, `list_directory`, `write_todos`, `web_search`, `read_url`, `ask_user`, `suggest_followups`, `gravity_index`, `render_ui`, `skill`, `report_project_profile`).
     - `codebuff_metadata` containing `run_id`, `trace_session_id`, `client_id` (13-char base36), `freebuff_instance_id`, `surface: "cli"`, `cost_mode: "free"`, `llm_step_number`.
     - `provider: {"data_collection": "deny"}` and `stream: true`.
   - ~~Canonical base3 Buffy system prompt head (6 convention bullets + dynamic date)~~ — STRUCK 2026-09-30: system prompt content exonerated by live bisect (OMP tool defs + neutral system → 503; official tool defs + full 77KB OMP system → 200).

5. **Model Catalog Segregation**:
   - Upstream advertises `planRequiredModelIds` in every session response: `openai/gpt-6-luna`, `mimo/mimo-v2.6-pro`, `google/gemini-3.8-flash`, `meta/muse-spark-1.3-contributor`.
   - Free accounts cannot use these models (rejected upstream with plan requirement error).

---

## 2. Backend Gateway Remake (`backend/internal/`)

### B1. Upstream Envelope Floor (`backend/internal/upstream/`) — 2026-09-30 truth, implemented
- **`chat.go` (`injectEnvelope`)**:
  - Automatically guarantee the canonical base3 instructions head (`cliSystemMarkerBase3Instructions`) with dynamic `time.Now()` date format.
  - Apply `topUpCliTools` (`clitools.go`) using the canonical fixture (`testdata/cli-tools.json`) so the wire tools array always contains the 16 official declarations with full schemas.
  - OMP-family: floor-only — canonical floor defs REPLACE client-declared colliding defs; client-declared tools do NOT win on collision (`convert/tools_floor.go`, `convert_request.go:182-187`, `upstream/clitools.go:28-30`).
  - `decide` never rides (stripped by `topUpCliTools`); `end_turn` rides as the pin. Injected tools must not duplicate or displace canonical tool declarations.

### B2. 1-Hour Seat Persistence & Concurrency Management (`backend/internal/session/` & `backend/internal/pool/`) — CORRECTED 2026-10-06 to match code
- **Seat Persistence (`session/store.go`, NOT a SQLite table)**:
  - Over-claim fixed: there is no `session_states` SQLite table. Seats persist as
    `persistedState` JSON (`instance_id`, `model`, `status`, expiry/country/queue
    view) via `SESSION_STATE_FILE` (default `.freebuff-session-state.json`;
    `config.SessionStateFile`, restart-only, on by default via `SESSION_PERSIST`).
  - On gateway boot or token reload, restore existing purchase seat metadata so restarts do not burn fresh Freebucks credits for an active hour. A persisted slot bound to a different model is dropped, never re-adopted (`session_poll.go` pre-flight + post-flight model gates; `TestPersistModelMismatchNotAdopted`).
- **`slotLimit: 1` Model Routing (`session_admission.go` refresh)**:
  - When an incoming client request matches the model currently holding the purchase seat, route directly using the persisted `holderInstanceId` (0-cost resumption).
  - Over-claim fixed: a *different* model does NOT get a client-facing 409 by design.
    On 409 `purchase_capacity` the manager rejoins a still-live holder via
    `adoptHolderSeat` (session GET on `CurrentInstanceID`; live active row adopted on
    the SAME claim — zero new spend, zero new billing) and surfaces the honest 409
    only when the holder is gone or unusable. A live model switch releases the old
    slot first (`releaseHeldSlotForTarget`; `TestLiveModelSwitchReleasesOldSlot`), so
    the old row never holds the account's session until expiry.
- **Session Release (`DELETE`)**:
  - When an operator triggers session release via `/admin/tokens/{idx}/session`, invoke `DELETE /api/v1/freebuff/session` using the active instance ID.
  - If `freebucksRefundPending` is true, schedule bounded background retry until confirmed.

### B3. Token Health & Reachability Probing (`backend/internal/upstream/tokenhealth.go`) — CORRECTED 2026-10-06: SINGLE DECISION shared with FREE-TIER-GATE §1
- **`CheckTokenHealth` follows the code, not the old prescription**:
  - Over-claim fixed: `/api/v1/me` 401 returns `TokenInvalid` TERMINAL with NO
    session-GET cross-check (early return in `CheckTokenHealth`). The old "never mark
    invalid on `/me` 401" prescription contradicted the implementation and is struck.
  - `/me` 403 → `TokenBanned`, refined by `probeSession` only to report
    `TokenCountryBlocked` when the session leg says so; a session-OK never overrides it.
  - Every other `/me` outcome (200 / transport failure / 5xx) → `probeSession`
    (`GET /api/v1/freebuff/session`) is authoritative:
    - `session` returns 200 (`none`, `active`, `ended`, `queued`) -> `TokenOK`.
    - `session` returns 401 -> `TokenInvalid`.
    - `session` returns 403 `banned` / `account_suspended` -> `TokenBanned`.
    - `session` returns 403 `country_blocked` -> `TokenCountryBlocked`.
    - `session` returns 429 `spend_limited` -> `TokenSpendLimited`; 429 `rate_limited` / `ip_capped` -> `TokenRateLimited`; 402 -> `TokenSpendLimited`; 5xx / 428 / unknown -> `TokenUnknown`.
- **Auto-Discovery Synchronization (`clicreds.go`)**:
  - Ensure `AUTO_DISCOVER_TOKEN` loads credentials from `<ConfigDir>/credentials.json`, capturing both `authToken` and `id` (`acting-user-id`).

### B4. Error Taxonomy & Classification (`backend/internal/server/error_taxonomy.go`)
- Map upstream errors to descriptive client error responses:
  - 409 `purchase_capacity` -> `"Free-tier concurrency limit reached (1 active model seat). Seat locked to <model> until <expiresAt>."`
  - 503 `model_unavailable` -> Check envelope integrity before retrying; surface hint if custom harness omitted required tool declarations.
  - 428 `waiting_room_required` -> Signal session manager to perform admission before replaying request.

---

## 3. Frontend Dashboard Remake (`frontend/src/`)

### F1. Freebucks Daily Quota & Reset Counter (`AllowancesPanel.svelte`, `FreebucksQuotaBar.svelte`)
- **Real-Time Freebucks Balance**:
  - Display exact balance from `freebucks.balance` (e.g. `20 / 25 Freebucks`).
  - Progress bar colored by remaining percentage: green (>50%), amber (15-50%), red (<15%).
- **Daily Spend & Local Reset**:
  - Show daily spent amount (e.g. `Spent Today: 5 FB`).
  - Calculate and display a real-time countdown timer to `resetAt`, localized to user's browser timezone.

### F2. Active Purchase Seat Card (`Overview.svelte`, `Tokens.svelte`)
- **Active 1-Hour Seat Status**:
  - Dedicated card displaying the currently active model seat.
  - Model badge (e.g. `GLM 5.3 Flash` or `DeepSeek V4.1 Flash`).
  - Circular countdown timer displaying remaining minutes/seconds of the 3600-second window.
  - Cost indicator: `"Hourly cost: 5 FB (0 FB for subsequent turns in this hour)"`.
- **Seat Management Actions**:
  - "Release Seat" button with confirmation modal that calls `DELETE /admin/tokens/{idx}/session`.

### F3. Model Catalog & Pricing Restrictions (`ModelsPanel.svelte`, `modelOptions.js`)
- **Subscription-Gated Model Flags**:
  - Retrieve `planRequiredModelIds` from backend API (`/v1/models` or `/admin/models`).
  - Badge paid models (`openai/gpt-6-luna`, `mimo/mimo-v2.6-pro`, `google/gemini-3.8-flash`, `meta/muse-spark-1.3-contributor`) with a `PAID SUBSCRIPTION REQUIRED` tag.
  - In model picker dropdowns, disable or visually distinguish subscription-only models.
- **Hourly Cost Tags**:
  - Display exact Freebucks price per model:
    - `Space Bunny Alpha`: `0 FB (FREE)`
    - `GLM 5.3 Flash`: `5 FB/hr`
    - `Solar Mini 4`: `5 FB/hr`
    - `MiMo 2.5`: `10 FB/hr`
    - `Solar Pro 4`: `10 FB/hr`
    - `DeepSeek V4.1 Flash`: `15 FB/hr` (`10 FB/hr Off-Peak`)
- **Off-Peak Pricing Banners**:
  - Show active off-peak status for DeepSeek V4.1 Flash when current time is in the 22:00-06:00 UTC window.

### F4. Native Device-Code Login Wizard (`TokenTable.svelte`, `Login.svelte`)
- **Embedded Browser Auth**:
  - Add "Add Freebuff Account via Device Code" wizard.
  - Calls backend `/admin/tokens/device-login/start`, displaying verbatim link `https://freebuff.com/login?auth_code=...`.
  - One-click "Copy Login URL" button with external open helper.
  - Live animated spinner: `"Waiting for browser authorization (Attempt X/60)..."`
  - Automatically adds the fresh token and user ID to the pool upon authorization without server restarts.

---

## 4. Implementation Phasing & Milestones

```
┌──────────────────────────────────────────────────────────────┐
│ Phase 1: Gateway Core Invariants (Backend) — IMPLEMENTED     │
│ - Canonical 16-tool floor fixture & full base3 prompt head   │
│ - Fix CheckTokenHealth (/api/v1/me 401 bypass)               │
│ - 1-hour purchase seat persistence & 0-cost resumption      │
│ - slotLimit: 1 409 purchase_capacity routing guard           │
└──────────────────────────────┬───────────────────────────────┘
                               │
                               ▼
┌──────────────────────────────────────────────────────────────┐
│ Phase 2: Foreign Client Tool Normalization — SUPERSEDED      │
│ Replaced by floor-only + bidirectional reshape (#34/#35/#36, │
│ fallback routes #38/#39 + OMP-vocabulary reshape). The       │
│ verify-mapping plan below (tool mapping check, end_turn /    │
│ decide injection, loop tests) is NOT pending work.           │
└──────────────────────────────┬───────────────────────────────┘
                               │
                               ▼
┌──────────────────────────────────────────────────────────────┐
│ Phase 3: Dashboard Freebucks & Seat Monitoring — IMPLEMENTED │
│ - Freebucks balance meter & local timezone reset timer       │
│ - Active 1-hour seat card with countdown and release button  │
│ - Model pricing catalog with Freebucks/hr badges             │
│ - planRequiredModelIds disabled / badged in picker           │
└──────────────────────────────┬───────────────────────────────┘
                               │
                               ▼
┌──────────────────────────────────────────────────────────────┐
│ Phase 4: Device Auth Wizard & Production Hardening — DONE    │
│ - In-dashboard device code login wizard with live polling    │
│ - End-to-end verification with tests/free-tier/run_all.py    │
│ - Production deployment and health verification              │
└──────────────────────────────────────────────────────────────┘
```
