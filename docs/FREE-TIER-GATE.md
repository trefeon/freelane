# Free-Tier Gate (verified live 2026-09-28/29/30; §1 + prices + probe modes re-pinned 2026-10-06 at HEAD `abc2a409`)

> **Removal notice (2026-10-16):** the probe scripts this note references
> (`free-tier-gate-probe.py`, `device-login.py`, `live-pool-smoke.py`) were
> deleted with the Freebuff-removal workstream
> (`docs/decisions/freebuff-removal.md`); this note is scheduled for removal
> with the wire client (slice S3).

How to tell a **proxy bug** apart from an **upstream refusal** on the free
tier. All findings below were verified live against the real freebuff.com /
codebuff.com legs; shapes only, no live tokens or ids.

> Companion probe: `scripts/free-tier-gate-probe.py` (stdlib only). Dry-run by
> default (stops before admission); `--spend` runs the billing leg. Token via
> `FB_AUTH_TOKEN` env or `--token-file` (a path **outside** the repo).
> Mint tokens with `scripts/device-login.py start|poll`; smoke the proxy pool
> with `scripts/live-pool-smoke.py`.

## 1. Token-health decision: `/me` 401 is TERMINAL (no cross-check)

SINGLE DECISION (one rule, recorded here and in code):
`backend/internal/upstream/tokenhealth.go CheckTokenHealth` returns `TokenInvalid`
TERMINAL on `/api/v1/me` 401 **without the session-GET cross-check**. DOCS-ONLY lane:
the doc follows the code. The full decision table, exactly as implemented:

- `GET /api/v1/me` → **401**: `TokenInvalid`, return immediately. No `probeSession`
  cross-check fires — a 401 here is unambiguous token rejection.
- `GET /api/v1/me` → **403**: `TokenBanned`, refined by `probeSession` ONLY to
  distinguish `TokenCountryBlocked` (session 403 `country_blocked`) from plain banned.
  A session-OK there never overrides the terminal `/me` verdict.
- Any other `/me` outcome (200, transport failure, 5xx, parse error): `probeSession`
  (`GET /api/v1/freebuff/session`, zero-cost, no instance id) is the authoritative
  classification — 200 `none`/`active`/`ended`/`queued` → `TokenOK`; 401 → `INVALID`;
  403 `banned`/`account_suspended` → `BANNED`; 403 `country_blocked` →
  `COUNTRY_BLOCKED`; 429 `spend_limited` → `SPEND_LIMITED`, 429
  `rate_limited`/`ip_capped` → `RATE_LIMITED`; 402 → `SPEND_LIMITED`; 5xx / 428 /
  unknown → `UNKNOWN`. The `/me` result then supplies only the mailbox (masked email
  + domain-risk hint).

Operational caveat (fenced 2026-09-30 live observation, not a rule): healthy free CLI
`authToken`s have been observed 401ing on `/me` (`Invalid API key or user not found`)
while 200ing on `GET /api/v1/freebuff/streak` and `GET /api/v1/freebuff/session`.
Under the decision above, `-validate-tokens` reports such tokens `TokenInvalid` by
design — the session-GET double-check is then a MANUAL operator step (run the direct
dry-run leg), never an automatic reclassification. Do not "fix" `CheckTokenHealth`
to cross-check 401s without revisiting this decision here and in code.

## 2. Device-code login chain (freebuff.com leg)

Base: `https://freebuff.com`. Unauthenticated UA:
`ai-sdk/openai-compatible/1.0.0/codebuff`.

1. `POST /api/auth/cli/code` with `{fingerprintId: "enhanced-<b64url>"}` =>
   `{loginUrl, fingerprintHash, expiresAt, expiresInMs}`. `expiresInMs` is
   `3600000` (1h); `expiresAt` is epoch-ms; `fingerprintHash` is hex64.
2. The CLI opens `loginUrl` **verbatim**
   (`https://freebuff.com/login?auth_code=...`). Never rewrite it to
   `/onboard` — the onboard rewrite breaks device binding (fixed in
   `scripts/gen-freebuff-token.sh`).
3. Poll `GET /api/auth/cli/status?fingerprintId&fingerprintHash&expiresAt`
   (same UA): **401 while pending**, **200** on approval with
   `{user: {id, name, email, authToken, fingerprintId, fingerprintHash}}`.
4. `user.id` equals the `x-freebuff-acting-user-id` value used on the
   codebuff.com leg.
5. Credential file: `<ConfigDir>/credentials.json`, profile `default`, field
   `authToken`. Code: `backend/internal/clicreds/clicreds.go`;
   scripts: `scripts/device-login.py start|poll`.

## 3. Per-turn free chain (codebuff.com leg)

Base: `https://codebuff.com` (POSTs 307-redirect to `www` preserving `Authorization`; GETs 301-redirect to `www`).

1. **Reachability / Pre-flight**:
   - `GET /api/v1/freebuff/session` (Authoritative free-tier endpoint, returns status `none` or `active`, Freebucks balance, daily allowance, model prices, and `planRequiredModelIds`).
   - `GET /api/v1/freebuff/streak` (Returns daily streak, todayUsed flag, bonus credits).
   - `GET /api/v1/me?fields=id,email,banned,created_at` (User profile info; `id` is the acting user ID).
2. **Session Admission (Billed per hour)**:
   - `POST /api/v1/freebuff/session/admission` with **NO body** and headers:
     - `Authorization: Bearer <authToken>`
     - `User-Agent: Bun/1.3.14`
     - `x-freebuff-model: <model-id>`
     - `x-freebuff-wallet-spend-limit: 0`
     - `x-freebuff-instance-id: cli:<uuid>`
     - `x-freebuff-multi-session: 1`
     - `x-freebuff-purchase-continuity: 1`
     - `x-freebuff-desktop-attempt-id: <uuid-suffix>`
     - `x-fb-timezone: <IANA-timezone>` (e.g. `Asia/Jakarta`)
     - `x-freebuff-first-tab-discount: 0`
   - **Purchase Seat**: Charged once at admission (e.g. 5 Freebucks for GLM/Solar Mini, 15 for DeepSeek, 0 for Space Bunny).
   - **1-Hour Window**: Session remains active for 3600s (`remainingMs: 3600000`). Within this hour, re-admission using the same `holderInstanceId` costs **0 additional Freebucks**.
3. **Model Availability & Tiers**:
   - **Free models (Limited Tier)**: `z-ai/glm-5.3-flash` (5), `upstage/solar-mini4` (5), `mimo/mimo-v2.5` (10, served as MiMo 2.6 Flash), `upstage/solar-pro4` (10), `deepseek/deepseek-v4-flash` (15 peak / 10 off-peak), `stealth/space-bunny-alpha` (0).
   - **RETIRED**: `crof/kimi-k3-eco` — god-only / never served. Upstream snapshot marks `FREEBUFF_KIMI_K3_ECO_MODEL_ID` god-only-on-Web for testing; the proxy carries NO catalog row for it (legacy-id fragment in `strictReasoningFragments` only); `registry_test.go` treats it as honeypot/bait. Do not admit, do not list, do not bill against it.
   - **Paid-only models (`planRequiredModelIds`)**: `openai/gpt-6-luna`, `mimo/mimo-v2.6-pro`, `google/gemini-3.8-flash`, `meta/muse-spark-1.3-contributor`, `meta/muse-spark-1.2-contributor`, `openai/gpt-6.1-sol` (code-supported tier rows: `modelcat.SubscriptionProModelIDs`, `TierFull`+`TierPaid` `plan_required` pins in `tier_gate_test.go` / `server_models_test.go`; upstream grants a US-or-paid exemption the proxy cannot resolve without a viewer country, so Sol stays plan-gated on every proxy surface).
4. **Agent-runs START**:
   - `POST /api/v1/agent-runs` with body `{"action": "START", "agentId": "base3-free-<model-slug>", "ancestorRunIds": []}`
   - Header `x-freebuff-acting-user-id: <user.id>` + `Authorization: Bearer <authToken>`.
   - Returns `{"runId": "<uuid>"}`.
5. **Chat Completion**:
   - `POST /api/v1/chat/completions` with ai-sdk UA (`ai-sdk/openai-compatible/0.0.0-test/codebuff ai-sdk/provider-utils/3.0.25 runtime/browser`).
   - Must carry full CLI envelope per §4 below.
   - Streams delta reasoning (`reasoning_content`) and text content (`content`), or emits tool calls.
6. **Agent-runs FINISH**:
   - `POST /api/v1/agent-runs` with body `{"action": "FINISH", "runId": "<runId>", "status": "completed", "totalSteps": 1, "directCredits": 0, "totalCredits": 0, "steps": []}`.
7. **Session DELETE**:
   - `DELETE /api/v1/freebuff/session` with `x-freebuff-instance-id: cli:<uuid>`. Returns `{"status": "ended", "freebucksRefund": 0}`.
   - Note: Concurrency slot remains bound to the purchased model until the 1-hour expiry time (`expiresAt`).

## 4. Chat envelope gate (the 503 root cause)

Upstream returns **503 `The model is temporarily unavailable. Please try again later.`** when the chat body lacks the official CLI shape.
The gate keys on **tool DEFINITIONS ONLY** — system prompt content is
exonerated by the 2026-09-30 live bisect (OMP-tools+neutral-system 503 vs
official-tools+full-77KB-OMP-system 200).

Passing shape requirements:

1. **Official tools array**: Must include the 16 canonical CLI tool definitions with FULL schemas (`read_files`, `str_replace`, `write_file`, `run_terminal_command`, `code_search`, `glob`, `list_directory`, `write_todos`, `web_search`, `read_url`, `ask_user`, `suggest_followups`, `gravity_index`, `render_ui`, `skill`, `report_project_profile`) + `end_turn` pin (upstream topUp drops `decide`). Minimal skeletons without schemas fail with 503. Historical note (2026-09-28/29): a stub 46-char system marker alone failed with 503, but the 2026-09-30 bisect proved the load-bearing variable was the tool definitions, not the system head — do not treat the system head as a requirement.
2. **Codebuff metadata**: Must include:
   - `run_id`: matching `agent-runs` START `runId`
   - `trace_session_id`: UUID
   - `client_id`: 13-character base36 string
   - `freebuff_instance_id`: matching admitted `instanceId` (`cli:<uuid>`)
   - `freebuff_multi_session`: `"1"`
   - `surface`: `"cli"`
   - `cost_mode`: `"free"`
   - `llm_step_number`: String (e.g. `"1"`)
3. **Provider configuration**: `{"data_collection": "deny"}`.
4. **Streaming**: `stream: true`.

OMP-family note: OMP/pi-family requests ride floor-only (16 canonical + `end_turn`) with response reshape — see `backend/internal/convert/tools_floor.go`, `backend/internal/convert/tools_reshape.go`.

## 5. Concurrency: slotLimit 1 (slot-bound)

- In limited access tier, concurrency is strictly **`slotLimit: 1`**.
- When a model session is admitted, a 1-hour purchase seat (`desktopPurchases`) is locked to that model until `expiresAt`.
- Requesting admission for a *different* model during that hour returns **409 `purchase_capacity`** with the holder instance ID and expiry timestamp. The gateway rejoins a still-live holder on the SAME claim (zero new spend — `session/session_admission.go adoptHolderSeat`); the honest 409 surfaces only when the holder is gone.
- Re-admitting the *same* purchased model with its `holderInstanceId` costs **0 Freebucks** and cleanly resumes the seat.

## 6. Proxy troubleshooting map

| Proxy symptom | Meaning | Action |
|---|---|---|
| 502 `upstream_unavailable` + `upstream auth rejected 401 Invalid API key` on admission | Proxy sent a stale/expired token | Run `scripts/device-login.py start|poll` or `scripts/gen-freebuff-token.sh` to get a fresh token. |
| 503 `waiting_room_queued` wrapping upstream 503 `model temporarily unavailable` | Envelope gate tripped (§4 — tool definitions only, per 2026-09-30 bisect) | Check: canonical 16-tool schemas with FULL schemas + `end_turn` pin, metadata keys present. |
| 409 `purchase_capacity` | Slot held by another model purchase (§5) | Wait until `nextExpiryAt` or continue using the currently purchased model seat. |
| Upstream 428 `waiting_room_required` | Session expired or waiting room required | Call session admission to admit or re-admit the session. |


For exact request shapes use `scripts/free-tier-gate-probe.py --mode direct|proxy|both` (dry-run default; `--spend` for the admission leg) — no inline curl here.

## Probe modes (`scripts/free-tier-gate-probe.py`)

Real modes are `--mode direct|proxy|both` (`argparse` `choices`, default `direct`);
`--spend` runs the billing leg (BILLS THE HOUR), `--release` DELETEs the admitted
session afterwards. A prior doc revision named `health`/`login`/`admit` modes — those
do not exist in the script and must not be cited.

- `direct` (default, free dry-run): session GET + streak GET + `/me` GET without the
  `/me`-as-gate (§1 — reachability verdict comes from the session leg). Use this to
  prove the account and route are reachable before blaming the proxy. With `--spend`:
  admission + agent-runs START + minimal chat + FINISH (+ DELETE with `--release`).
  Spends one hour of Freebucks credit; run once per model under test, then release
  the slot.
- `proxy` (free): gateway `/healthz` slots, then one non-streamed chat turn through
  the local gateway (`--base`, default `http://127.0.0.1:3457`; key from `--api-key`
  or `FP_API_KEY`). Needs no upstream token.
- `both`: proxy leg first, then direct dry-run side-by-side. Use it to isolate proxy
  bugs from upstream refusals.
- Golden signals: `direct` dry-run 200s + `proxy` chat 200 with the §4 shape means
  the free tier is fine and the fault is proxy-side; dry-run 401 means the token is
  dead; exit 3 (HELD) means the slot is held (§5); exit 4 (GATE) means the upstream
  503 envelope gate refused the chat.

## 7. Opsec + cost notes

- Every admission **bills the hour** from the daily Freebucks balance, so
  the probe **defaults to dry-run** (stops before admission); pass
  `--spend` explicitly for the billing leg.
- Never paste `Bearer`/`authToken` values, user uuids, or emails into logs,
  issues, or chat. Mask tokens (`****1234`) in debug output only.
- Capture bodies (e.g. `flows.log`) stay **redacted**.

## Links

- Translation: [OMP-TRANSLATION](OMP-TRANSLATION.md) (OMP/pi-family
  floor-only wire + response reshape — the layer that satisfies this gate)
- Capture method: `scripts/chat-tools-probe.py` (chat-shape probe) +
  `DEBUG_DUMP=true` request/response dumps under `dump/`
  (see [EGRESS](EGRESS.md) § "Flipping the proxy"). The former
  LIVE-CAPTURE/MITM-CAPTURE/CLI-WIRE-TRACE guides were purge-deleted;
  do not cite them.
- Upstream surface: [UPSTREAM](UPSTREAM.md) (§2 wire order, §4 CLI surface
  note) + `reverse/cli/`
- Code: `backend/internal/clicreds/clicreds.go`,
  `backend/internal/upstream/chat.go` (`injectEnvelope`),
  `backend/internal/upstream/tokenhealth.go` (`CheckTokenHealth`, `probeMe`,
  `probeSession`), `backend/internal/upstream/session.go`
- Scripts: `scripts/device-login.py`, `scripts/free-tier-gate-probe.py`
