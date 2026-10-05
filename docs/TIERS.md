# Tiers — full vs limited accounts, and what the proxy spoofs per tier

Vendor `0.0.204` / UpstreamSHA `775383b3` (`scripts/vendor-version.txt`, `backend/internal/wirefacts/wirefacts_gen.go:7`). Two different "tiers" exist: account tier
(`accessTier: full|limited`, decided server-side by egress IP) and model
tiers (served rows). This doc covers both + the proxy handling.

## 1. How the server decides your tier

Egress IP → country → tier. Full-access allowlist = Tier 1 (US) + Tier 2
(CA GB AU NZ IE NO SE DK FI NL AT LU IS) + Tier 3 (DE FR ES IT PT BE CH
LI MT KR) (`freebuff-countries.ts:19-62`). Everyone else, **and any VPN**,
is limited (`:12-14`). SG + IL left full access 2026-09-15 and are
uniformly limited since 2026-09-18, plan or no plan (`:37-42`) — any proxy
copy naming SG as Tier-1 is stale (fixed 2026-09-27 in `server/errors.go`,
`error_taxonomy.go`).

## 2. What full gets that limited doesn't

| | Full | Limited |
|---|---|---|
| Catalog | Everything served (`FREEBUFF_MODELS`) | Explicit allowlist only: GLM 5.3 Flash (hero), DeepSeek V4 Flash (coercion target), MiMo 2.5, Solar Mini 4 / Pro 4 where entitled (`freebuff-models.ts:3760-3773`) |
| Out-of-tier pick | Served if recognized | Coerced to DeepSeek V4 Flash, never refused (`:4337-3340`) — unless paused (coerced to fallback) or unknown (refused; the #1801 2.5x-admission retry loop) |
| Concurrency | Multi-tab 3 (free) / 8 (subscriber); slot-bound models 1 / 3 | Slot-bound 1, multi-tab **0** (`freebuff-desktop-sessions.ts:37-47`) — one seat, and EVERY model is slot-bound without a plan (`:61`) |
| Slot-bound models | GPT-6 Luna, Gemini 3.8 Flash, MiMo 2.6 Pro, Muse Spark (`:15-30`) | All of the above, plus everything else (limited-no-plan rule) |
| Premium pool | Base sessions/day + earned; extra session at full (`:1135-1138`) | 6 limited sessions, same 24h window (`:1103`) |
| Reward sessions | GLM 5.3 Flash is unmetered at full (no reward needed) | Reward buys GLM 5.3 Flash (`:3371-3380`); Fable 5.1 offer: 1 session/user, 500 global cap (`:3244-3247`) |
| Plan-only rows | Open (Gemini 3.8 Flash is every-surface Pro-only; Luna/MiMo-2.6-Pro open since 2026-09-25) | Plan-only: Luna + MiMo 2.6 Pro + all catalog Pro rows (`:3966-3971`); pickers draw them LOCKED |
| Hero/default | GLM 5.3 Flash default (unmetered since 2026-09-02) | GLM 5.3 Flash hero, DeepSeek V4 Flash coercion target (`:3722-3735`) |
| Ads | Same always-on posture (subscription removes NO ads on freebuff builds) | Same |
| Standing/signup | Same 9 signup-block reasons, same standing scale | Same |

## 3. What the proxy does per tier (spoof checklist)

- **Tier detection:** verbatim from admission/probe (`pool.go:157-162`
  `AccessTier`, `SubscriptionTierID` kept unparsed; `snapshot.go:237-241`).
  Pool-effective tier is optimistic-any (`server/models.go:371-389`: one
  `full` token opens full rows) — matches "any token satisfying a branch
  admits the row".
- **Catalog gating:** `modelcat` tiers (`TierFull/TierPaid/TierOffer`),
  `isModelAllowedForTier` (limited catalog), tier rows listed WITH reasons
  (`plan_required`/`offer_unavailable`/`trial_used`) so pickers render
  honestly; admission stays strict (`server/models.go:136-260`,
  `tier_gate_test.go`).
- **Limited annotation:** `/v1/models` stamps `current_access_tier`,
  demotes full rows to `region_limited`
  (`server_models_test.go:1401-1469`).
- **Identity switch:** TierOffer flips session identity mode
  (`server/engine_attempt.go:86-106`, `upstream/session.go:107`) — the only
  tier-driven wire change; everything else is tier-agnostic (same headers,
  same UA, same cadence on both tiers).
- **Slot discipline:** single-seat bound respected on limited (slot-bound 1);
  `superseded` terminal, never re-fight.
- **Fallback:** `model_unavailable` → cheapest served unmetered fallback for
  the token's live meter (`session/session_admission.go:659`); withdrawn ids
  stay recognized + coerced (never deleted — the #1801 lesson).

## 4. Spoof rules per tier (what to never get wrong)

1. Never name a web-only or plan-only row from a CLI envelope on a planless
   account — admission refuses planless starts regardless.
2. Never route the full-access default to the reward pool (GLM 5.3 Flash is
   unmetered at full; `freebuff-models.ts:4467-4471`).
3. On limited: one seat, one auction, no multi-tab behavior; coerce (don't
   refuse) out-of-tier picks to the tier default.
4. Keep paused ids resolvable (count tokens, resolve aliases) but never
   served; withdrawn copy names the upstream default (GLM 5.3 Flash).
5. Prices/off-peak: the wire `prices` map is the sole cost source —
   charge-once at session start; pool counters bucket on the Pacific day.

## 5. Free-tier gate — proxy bug vs upstream refusal (folded from FREE-TIER-GATE.md)

Verified live 2026-09-28/29/30 against the real freebuff.com / codebuff.com
legs; shapes only. Companion probe: `scripts/free-tier-gate-probe.py`
(FROZEN — dry-run default, `--spend` bills the hour; every future gate
question goes through `scripts/chat-tools-probe.py` +
`scripts/live-pool-smoke.py`). Mint tokens with `scripts/device-login.py
start|poll`; per-turn wire order lives in `docs/UPSTREAM.md` §2.

### 5.1 `/api/v1/me` is paid-only — never a free-tier health gate

- `GET /api/v1/me?fields=id,email` with a healthy free CLI `authToken`
  returns **401 `Invalid API key or user not found`**; the same token gets
  **200** on `GET /api/v1/freebuff/streak` and `GET
  /api/v1/freebuff/session`. A `401-on-/me => INVALID` classifier mislabels
  healthy free accounts — the authoritative free-tier reachability probe is
  `GET /api/v1/freebuff/session` (200 with session status + balance).
  Code: `backend/internal/upstream/tokenhealth.go`.

### 5.2 Chat envelope gate (the 503 root cause)

Upstream returns **503 `The model is temporarily unavailable`** when the chat
body lacks the official CLI shape. The gate keys on **tool DEFINITIONS
ONLY** (2026-09-30 bisect: OMP-tools+neutral-system 503 vs
official-tools+full-77KB-OMP-system 200). Passing shape: the 16 canonical
CLI tool definitions with FULL schemas + `end_turn` pin; codebuff metadata
(`run_id`, `trace_session_id`, 13-char `client_id`,
`freebuff_instance_id`, `freebuff_multi_session: "1"`, `surface: "cli"`,
`cost_mode: "free"`, string `llm_step_number`); `{"data_collection":
"deny"}`; `stream: true`. OMP/pi requests ride floor-only (16 canonical +
`end_turn`) with response reshape — rules in
`docs/decisions/tool-name-translation.md`.

### 5.3 Concurrency: slotLimit 1, seat billed by the hour

Limited tier is strictly slot-bound 1: a 1-hour purchase seat
(`desktopPurchases`) locks to the admitted model until `expiresAt`;
admitting a *different* model returns **409 `purchase_capacity`**;
re-admitting the same model on its `holderInstanceId` costs 0. Every
admission bills the hour from the daily Freebucks balance — probes default
to dry-run (stop before admission); pass `--spend` explicitly, `--release`
to DELETE afterwards.

### 5.4 Troubleshooting map

| Proxy symptom | Meaning | Action |
|---|---|---|
| 502 `upstream_unavailable` + `upstream auth rejected 401 Invalid API key` on admission | Stale/expired token | `scripts/device-login.py start\|poll` or `scripts/gen-freebuff-token.sh` for a fresh token |
| 503 `waiting_room_queued` wrapping upstream 503 `model temporarily unavailable` | Envelope gate tripped (§5.2) | Check canonical 16-tool FULL schemas + `end_turn` pin + metadata keys |
| 409 `purchase_capacity` | Seat held by another model purchase (§5.3) | Wait until `nextExpiryAt` or keep using the held seat |
| Upstream 428 `waiting_room_required` | Session expired or waiting room required | Admit or re-admit the session |

### 5.5 Probe modes (`scripts/free-tier-gate-probe.py`, frozen)

- `health` (default, free): session GET + streak GET — proves reachability
  before blaming the proxy. `health` 401 = dead token.
- `login` (free): device-code `start|poll` mirror — distinguishes expired
  token from gate regression.
- `admit` (billed, `--spend`): admission + START + minimal chat + FINISH +
  DELETE. `admit` 409 = slot held (§5.3).
- Golden signals: `health` 200 + `admit` 200 + chat 200 with the §5.2 shape
  means the fault is proxy-side.

Opsec: never paste `Bearer`/`authToken` values, user uuids, or emails into
logs, issues, or chat; capture bodies stay redacted.

