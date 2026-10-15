# Tiers — full vs limited accounts, and what the proxy spoofs per tier

> **Removal notice (2026-10-16):** the pin files this note cites were
> deleted with the Freebuff-removal workstream
> (`docs/decisions/freebuff-removal.md`); this note is scheduled for removal
> with the wire client (slice S3).

Pins at HEAD `abc2a409`: vendor `0.2.12` (`scripts/vendor-version.txt`, single-value
file); `upstream_sha 8d42f6d5257bb323282c7975f3203a382be1bcea`,
`vendor_version 0.2.12`, `llm_providers_version 1.0.0`, `bun_version 1.3.14`
(`backend/internal/wirefacts/testdata/wire/snapshots.json` fields); codegen mirrors
in `backend/internal/wirefacts/wirefacts_gen.go`
(`UpstreamSHA`, `VendorVersion`, `LlmProvidersVersion`, `BunVersion`).
Prior header pins (`0.0.204` / `775383b3`) are STALE — do not trust any doc still
carrying them.

Two different "tiers" exist: account tier (`accessTier: full|limited`, decided
server-side by egress IP) and model tiers (served rows). This doc covers both +
the proxy handling.

Citation rule: code facts cite SYMBOLS + HEAD SHA, never bare line numbers.
Vendor-clone facts cite SYMBOL names and carry either the clone SHA + date or an
ASSUMED fence — the in-repo pinned snapshot
(`backend/internal/registry/testdata/upstream/freebuff-models.ts`, ~5424 lines) is a
snapshot, not a live oracle, and every `:NNNN` ref into a vendor TS file rots within
a bump. Zero `:NNNN` TS refs below by design.

## 1. How the server decides your tier

Egress IP → country → tier, server-side; the proxy never decides. The proxy keeps
the verdict verbatim from admission/probe (`pool.TokenSnapshot.AccessTier`,
`pool.TokenSnapshot.SubscriptionTierID` — raw plan id, never parsed into a name).

Country lists below are vendor-clone observations (clone `2f0ded02c`, 2026-09-17 —
predates the 09-30 MiMo switch and the current pins, so names/ids are clone-dated):
`FREE_MODE_TIER_ONE_COUNTRIES` = US; `FREE_MODE_TIER_TWO_COUNTRIES` = CA GB AU NZ IE
NO SE DK FI NL AT LU IS; `FREE_MODE_TIER_THREE_COUNTRIES` = DE FR ES IT PT BE CH LI
MT KR; `FREE_MODE_ALLOWED_COUNTRIES` = union of the three. Everyone else, **and any
VPN**, is limited. SG + IL left full access 2026-09-15 per the clone
(`FREE_MODE_PLAN_GRANDFATHERED_COUNTRIES` = SG, IL — subscribers keep bought plan
pools); the uniform-limited-since-2026-09-18 claim is a dated page observation that
postdates the clone — do not treat the clone's grandfathering as current, and do not
treat the 09-18 claim as code fact. Any proxy copy naming SG as Tier-1 is stale.

## 2. What full gets that limited doesn't

Upstream default vs gateway default — never conflate these (post-09-30 split):

- Upstream default is MiMo: `modelcat.DefaultModelID` = `mimo/mimo-v2.5` (mirrors
  upstream `DEFAULT_FREEBUFF_MODEL_ID` = `FREEBUFF_MODELS[0]`; paused-model refusals
  recommend it; `TestCatalogFactsPinned` pins the `FREEBUFF_MODELS[0]` link).
- Unavailable picks coerce to MiMo: `modelcat.FallbackModelID` = `mimo/mimo-v2.5`
  (mirrors upstream `FALLBACK_FREEBUFF_MODEL_ID`, the row guaranteed on every tier).
- Limited-tier admission row is MiMo: `modelcat.LimitedModelID` = `mimo/mimo-v2.5`
  (pinned to FALLBACK deliberately, not to upstream `LIMITED_FREEBUFF_MODEL_ID`).
- The gateway keeps GLM deliberately: `modelcat.GatewayDefaultModelID` =
  `z-ai/glm-5.3-flash` (pinned by `TestGatewayDefaultPinned`; upstream moved its own
  picker default to MiMo 2.6 Flash at vendor `8d42f6d52`, carried here as
  `DefaultModelID` data). Blank picks and priced-out fallback chains resolve via
  `server/models.go` (`GatewayDefaultModelID` first, then first served row) and
  `session/session.go` (live meter, else `GatewayDefaultModelID`). Only an explicit
  owner decision moves it — never a registry sync. Pre-09-30 proxy copy naming
  GLM-as-upstream-default or DeepSeek-V4-Flash-as-coercion-target predates this split.

| | Full | Limited |
|---|---|---|
| Catalog | Everything served (`modelcat.ServedIDs`) | Explicit allowlist only (`modelcat.LimitedTierModelIDs` / `IsLimitedTierModel`: GLM 5.3 Flash, DeepSeek V4 Flash, MiMo 2.6 Flash under the `mimo/mimo-v2.5` wire id, Solar Mini 4, Solar Pro 4, Space Bunny Alpha) |
| Out-of-tier pick | Served if recognized | Coerced to `FallbackModelID` (MiMo), never refused — unless paused (coerced to `PausedReplacement` = `DefaultModelID`) or unknown (refused) |
| Concurrency | Multi-tab 3 (free) / 8 (subscriber); slot-bound 1 / 3 | Slot-bound 1, multi-tab **0** — one seat, and EVERY model is slot-bound without a plan (vendor-clone `freebuffDesktopConcurrencyLimits` / `getFreebuffDesktopConcurrency` / `FREEBUFF_DESKTOP_CONCURRENCY_LIMITS`, clone `2f0ded02c` 2026-09-17) |
| Slot-bound models | Vendor-clone `FREEBUFF_DESKTOP_SLOT_BOUND_MODEL_IDS` (clone-dated: names the GPT-5.6-era Luna + Gemini 3.8 + Muse Spark rows) | All of the above, plus everything else (limited-no-plan rule) |
| Premium pool | `modelcat.SharedPremiumModels` = GPT-6 Luna + MiMo 2.6 Pro | ASSUMED (no in-repo oracle): 6 limited sessions, same 24h window |
| Reward sessions | GLM 5.3 Flash is unmetered at full — no reward needed (`TestCatalogFactsPinned` pins GLM unmetered) | ASSUMED (no in-repo oracle): reward buys GLM 5.3 Flash; Fable 5.1 offer 1 session/user, 500 global cap |
| Plan-only rows | Open (MiMo 2.6 Pro + GPT-6 Luna open to every full-access account since 2026-09-25) | `modelcat.SubscriptionProModelIDs` (`IsSubscriptionPro`, suffix-tolerant): Gemini 3.8 Flash + Muse Spark 1.2/1.3 + GPT-6.1 Sol (US-or-paid upstream; proxy has no viewer country so plan-gated on every surface); pickers draw them LOCKED |
| Hero/default | Upstream hero MiMo 2.6 Flash; gateway serves GLM (split above) | Same split applies |
| Ads | Same always-on posture (subscription removes NO ads on freebuff builds) | Same |
| Standing/signup | Same 9 signup-block reasons, same standing scale | Same |

## 3. What the proxy does per tier (spoof checklist)

- **Tier detection:** verbatim from admission/probe (`pool.TokenSnapshot.AccessTier`,
  `SubscriptionTierID` kept unparsed). Pool-effective tier is optimistic-any
  (`server/models.go currentAccessTier`: one `full` token opens full rows) — matches
  "any token satisfying a branch admits the row".
- **Catalog gating:** `modelcat` tiers (`HasTier` over `TierFull`/`TierPaid`), tier rows
  listed WITH reasons (`plan_required` / `offer_unavailable`, pinned by
  `tier_gate_test.go` and `server_models_test.go` 12 = 8 served + 4 tier rows) so
  pickers render honestly; admission stays strict.
- **Limited annotation:** `/v1/models` stamps the live tier and demotes full rows for
  limited pools (`server_models_test.go` limited-annotation pins).
- **Identity switch:** the tier offer path flips session identity mode (CLI-adoption
  wiring in `session/session_admission.go adoptOrCreate`, `SetCLIAdoption`) — the only
  tier-driven wire change; everything else is tier-agnostic (same headers, same UA,
  same cadence on both tiers).
- **Slot discipline:** single-seat bound respected on limited (slot-bound 1);
  `superseded` terminal, never re-fight.
- **Fallback:** `model_unavailable` → cheapest served unmetered fallback for the
  token's live meter (`modelcat.CheapestFreeIn`; `session` refresh fallback +
  `modelUnavailableShortCircuit` cache); withdrawn ids stay recognized + coerced via
  `WithdrawnModelMessage` naming the upstream default (MiMo 2.6 Flash) — never deleted.

## 4. Spoof rules per tier (what to never get wrong)

1. Never name a web-only or plan-only row from a CLI envelope on a planless
   account — admission refuses planless starts regardless.
2. Never route the full-access default to the reward pool (GLM 5.3 Flash is
   unmetered at full).
3. On limited: one seat, one auction, no multi-tab behavior; coerce (don't
   refuse) out-of-tier picks to the tier default.
4. Keep paused ids resolvable (count tokens, resolve aliases) but never
   served; withdrawn copy names the upstream default (MiMo 2.6 Flash).
5. Prices/off-peak: the wire `prices` map is the sole cost source —
   charge-once at session start; pool counters bucket on the Pacific day.

## 5. Advertised allowances (freebuff.com homepage + plans page, fetched 2026-10-06)

MARKETING OBSERVATIONS, dated 2026-10-06 — the wire `prices` map stays the sole cost
source (§4.5). Hour totals assume the whole daily allowance on one model; they don't
add up. Corrected against the live fetch in this rewrite: DeepSeek V4.1 Flash full
reads **10h** on the live page (a prior 2026-10-06 scrape draft said 15h — stale).

Verbatim live page figures (full access, 150 Freebucks/day, refill midnight Pacific,
no carryover): Solar Pro 4 ∞, Space Bunny Alpha ∞, Solar Mini 4 30h, MiMo 2.6 Flash
15h, GLM 5.3 Flash 15h, DeepSeek V4.1 Flash 10h, GPT-6 Luna 7h, MiMo 2.6 Pro 5h,
DeepSeek V4.1 Flash Fast 3h. Plan-gated rows: Gemini 3.8 Flash + Muse Spark 1.3
paid-only. GPT-6.1 Sol free in the US (one session/day/account), paid-plan elsewhere.
"Access depends on your country and VPN. Session usage limits apply."

Hour-math vs wire rates (allowance ÷ rate, floored):

| Model | Wire rate (live-billed) | 150 FB ⇒ | Page says | Verdict |
|---|---|---|---|---|
| Solar Mini 4 | 5/hr | 30h | 30h | match |
| MiMo 2.6 Flash | 10/hr | 15h | 15h | match |
| GLM 5.3 Flash | 5/hr | **30h** | 15h | PAGE/WIRE MISMATCH — page implies 10/hr; live admission bills 5/hr; wire wins, drift-watch |
| DeepSeek V4.1 Flash | 15 peak / 10 off-peak | 10h peak / 15h off-peak | 10h | match at peak rate |
| MiMo 2.6 Pro | 30/hr (page-implied) | 5h | 5h | match (rate not in wire map — page-only) |
| GPT-6 Luna | ~21/hr (page-implied) | 7h | 7h | match (rate not in wire map — page-only) |
| DeepSeek Fast | 50/hr (page-implied) | 3h | 3h | match (rate not in wire map — page-only) |
| Solar Pro 4 / Bunny | 0 / unmetered | ∞ | ∞ | match |

Corroboration: the paid plans page (same fetch) prices Starter at $2.60/day with
GLM 26h = MiMo 26h parity — marketing prices GLM and MiMo identically, while the
free-tier wire bills GLM at 5/hr against MiMo's 10/hr. The mismatch is marketing-side
until a vendor bump says otherwise; never "fix" the wire to the page.

Limited access: the public page carries NO limited-access figures ("Usage varies by
country and VPN. Sign in to see your account's allowance"). A prior 2026-10-06 scrape
claimed 25 Freebucks/day with Solar Mini 4 5h / MiMo 2.6 Flash 2h / GLM 5.3 Flash 2h /
DeepSeek 2h — kept here as dated scrape observations, NOT page-verified. Against wire
rates a 25 FB allowance derives to Solar Mini 5h, MiMo 2h (floor of 2.5), GLM **5h**
(scrape said 2h — same GLM mismatch as full), DeepSeek 1h peak / 2h off-peak.

Drift-watch: page names "DeepSeek V4.1 Flash" / "V4.1 Flash Fast" while the pinned
catalog still carries `deepseek-v4-flash` ids — confirm rename vs new variant at the
next vendor bump instead of assuming either.
