# Universal Gateway Plan — consumed-vs-open ledger

Base: `origin/main @ abc2a409` (rebased from `04564290` on 2026-10-06).
Consolidates four read-only slice reports (TransIR, 7× GoSteals scouts,
ClientMatrix, FrontWins) + live repo facts into one phased master plan.
No code changed by this doc.

**Single-tracker rule:** this file is the single tracker for all open items
across the universal-gateway doc set. [`UNIVERSAL-TOOLS-PLAN.md`](UNIVERSAL-TOOLS-PLAN.md)
Phase 4 is retired here BY REFERENCE (cross-link, no duplicate state); the
TOOLS-PLAN keeps no Phase-4 checkbox of its own.

**Status ledger (2026-10-06):** roughly 60% of the plan's weight is consumed —
the biggest bets all landed: #82 IR core + diagnostics (`78169700`), #83
probes + R1/R2 (`97cf5673`), #85 streaming parity + OMP/pi surfaces (`d0fa2e84`),
plus the pool breaker/keypool/routing-policies code (`pool/breaker.go`,
`pool/keypool.go`, `pool/gateway.go`). Each consumed item below was verified
against code symbols at `abc2a409` before marking — nothing is trusted blindly.
The remaining open items keep their full bodies in §4–§8.

Pins: vendor `0.2.12`, upstream `8d42f6d5257bb323282c7975f3203a382be1bcea`
(`VendorVersion`/`UpstreamSHA` in `backend/internal/wirefacts/wirefacts_gen.go`,
agreeing with `scripts/vendor-version.txt` and `testdata/wire/snapshots.json`).

Citation contract: code symbols + head `abc2a409`, never bare line numbers.
`reference/` paths are gitignored vendored material — claims resting only on
them are labeled ASSUMED. Slices: TransIR deep-read (`reference/new-api/relaykit/...`,
`reference/llmrelay-relay/internal/...`, `reference/one-api/relay/...`,
`reference/roo-code/src/api/...`, `reference/vercel-ai/packages/provider/src/...`,
`reference/llm-api-translator/translator-proxy.mjs`,
`reference/litellm/litellm/llms/anthropic/...` — all ASSUMED); GoSteals NewApiRelay,
OneApiRelay, LlmrelayCore, JdanzigGw, InstaworkProxy, OpenzitiGw, OurBackend;
ClientMatrix (surfaces in `backend/internal/server/openai.go`,
`anthropic.go`, `middleware_auth.go`); FrontWins (Svelte SPA vs new-api React
admin).

## 1. Vision

freebuff-proxy becomes a **universal gateway**: any OMP-family or third-party
agent client speaks one of three surfaces — chat completions, Responses,
Anthropic Messages — and the proxy translates to exactly one upstream wire
(the freebuff CLI defs) without ever changing wire bytes. Families are
onboarded as **decoder + renderer pairs over a canonical IR**, never as
pipeline surgery. Every translation loss is a machine-readable diagnostic,
not a silent drop. Pool health (acquire → session → upstream → settle) is
observable per turn via trace phases, and the dashboard renders any client
state honestly.

Non-vision: we do NOT become a multi-upstream router (one wire target), a
model host, a BYOK lane, or a Google-API shim (gemini-cli stays out per
`docs/UNIVERSAL-TOOLS-AUDIT.md` §9 and `docs/UNIVERSAL-CLIENTS.md` recipe table).

## 2. Non-negotiable invariants

These hold before, during, and after every phase. The IR changes decision
structure, never wire bytes.

1. **Floor-only gate.** The wire stays exactly today's 16 canonical CLI defs
   + pins (`topUpCliTools` in `backend/internal/upstream/clitools.go`,
   `floorOnlyOMP` in `backend/internal/convert/tools_floor.go`, fixture
   `convert/testdata/cli-tools.json`). Foreign riders trip the
   503; floor-only passes 200 (`docs/OMP-TRANSLATION.md` §1). `topUpCliTools`
   remains an assertion, and `floorOnlyOMP` remains the OMP gate.
2. **First-wins ordered ownership.** `ToUpstream`'s ordered ownership pass
   (in `backend/internal/convert/toolmap_request.go`) is the answer to
   "who owns this wire name". litellm's order-independent reservation
   (ASSUMED: `transformation.py` in `reference/litellm`)
   is NOT adopted for ownership — only its "only rewrites enter the maps"
   property is asserted.
3. **64-char grammar.** Tool-name grammar stays 64 chars (grammar gate in
   `toolmap_request.go`); litellm's 128-char rule is explicitly rejected (ASSUMED).
4. **Rename / reshape / restore contract.** Rename
   (`ToUpstream` + `RenameRequestToolChoice`) →
   substitute (`SubstituteCanonicalDefinitions` in `tools_normalize.go`) + floor (`floorOnlyOMP`) →
   reshape (reshape rules in `tools_reshape.go`) → restore
   (`RestoreName`/`FromUpstreamChunk` in `toolmap_response.go`, map-first). Pipeline order
   `NewToolMapper → normalize → ToUpstream → SubstituteCanonicalDefinitions →
   floorOnlyOMP → RenameMessagesToolCalls → RenameRequestToolChoice`
   (request passes in `backend/internal/convert/ir_pipeline.go`,
   `docs/OMP-TRANSLATION.md` §2).
5. **One request, one mapper.** `NewToolMapper`
   (in `toolmap_request.go`) per request; `relayStats.toolMap` threading
   untouched (`docs/decisions/tool-name-translation.md` rules).
6. **Client-side delegation.** Harness spawner names (`task`, `hub`,
   `spawn_agent`) never enter wire claims; they restore by identity
   (`docs/decisions/tool-name-translation.md` pi/delegation amendment). The IR records this as
   `Kind`/`ExecBy` data, not folklore.
7. **Single-decode streaming.** `SanitizeChunkMapped` per chunk
   (in `backend/internal/convert/sse.go`, pinned by `TestSanitizeChunkMapped`)
   with `float64` invariant; withhold buffers (`reshapeBuffer`/`reshapeFlush`
   on chat, `WithholdStreamArgs`/`FinalizeStreamedCall` + `server/stream_parity.go`
   on Anthropic/Responses) stay the only streaming state
   owners per surface (roo precedent, ASSUMED).
8. **Pool-health honesty.** `Pool.Acquire` spill-order lanes (`spillOrder` in
   `pool/acquire_route.go`) with FIFO park/QUEUE_WAIT scale-out and ban-first tail;
   `session.Manager` owns create/poll/invalidate + claim UUID + `EndSession` refund receipts; `store`
   stays SQLite history/settings/sessions/`pool_state` under one `writeMu`.
   Spend stays record-only (relay usage → pool ledger); settle stays
   `DELETE freebucksRefund` replay. No shadow billing ledgers.

### OMP-family prompt-vocabulary vs schema risk (standing note)

The OMP floor-capability reminder is a **prompt-vocabulary** nudge injected in
the chat envelope (`appendOMPFloorReminder` in `backend/internal/upstream/chat.go`,
`docs/OMP-TRANSLATION.md` §3c), while the gate enforces **schema**
(canonical defs). These can drift apart: the model may emit a tool the prompt
named but the schema forbids (or vice versa). Every phase that touches floor
wording or canonical defs MUST update both together and keep the
Anthropic/Responses reminder equivalent (Phase 3 item 3.1) in sync. Schema is
authoritative; prompt is advisory — never gate on prompt compliance.

## 3. Consumed ledger (verified against symbols at `abc2a409`)

| Item | Landed as | Verifying symbols |
|---|---|---|
| 0.2 Definition-vs-gate probe matrix | #83 (`97cf5673`): `backend/internal/registry/gateway_probes_test.go` — `TestGatewayProbeOMPFloorIsGateGreen`, `TestGatewayProbeCodexApplyPatchRidesNamesOnly`, `TestGatewayProbeOpenClawClassRenamesToOfficial`, `TestGatewayProbeDottedMCPVirtualizes`, `TestGatewayProbeToolChoiceFollowsTheFloor` | probe helpers `probeWire`/`probeChatBody`/`probeFn` in the same file |
| 1.1 `IRToolSet` core | #82 (`78169700`): `backend/internal/convert/ir.go` (`IRToolSet`, `IRToolDef`, `IRToolChoice`, `IRRequest`, `IRCall`, `IRDiagnostic`), plus `ir_pipeline.go` / `ir_registry.go` / `ir_render.go` | `ToolMapper` compat view keeps `relayStats.toolMap` threading untouched |
| 1.2 Loss diagnostics + policy gate | #82: `IRDiagnostic` + `RejectLoss` + `LossPolicy` (`LossSafe`/`LossStrict`/allow) in `convert/ir.go` | every silent drop class (OMP kept-drops, `decide` strip, scalar drops, riders) emits diagnostics; default allow = today's behavior |
| 1.5 Stream state machine for Anthropic/Responses | #85 (`d0fa2e84`): `ToolMapper.WithholdStreamArgs` + `ToolMapper.FinalizeStreamedCall` in `convert/client_stream_parity.go`, wired via `server/stream_parity.go` (`noteAnthropicWithhold`, `finalizeAnthropicWithheld`, Responses finalize) into `anthropic_stream.go` / `responses_stream.go` | closes the old deferred gap; chat bytes unchanged; parity pinned by `TestFinalizeStreamedCallParity` |
| 2.2 Breaker + executor | `pool/breaker.go` (`Breaker`, `BreakerRegistry`) on the acquire path | consecutive-failure vs rolling-window choice documented at the site |
| 2.3 Multi-key rotation pool | `pool/keypool.go` (`KeyPool` round-robin skipping cooldown) + `Pool.Acquire` / `spillOrder` in `pool/acquire_route.go` | 429 rotates without backoff; exhaustion keeps today's 429/waiting-room semantics |
| 2.5 Routing policies | `pool/gateway.go` (named lane-choice policies: `routeOrder`, `SetRouteStats`/`LaneStat`) | fallback default; cheapest/fastest opt-in with verbatim `Reason`; alias cycles rejected at load |
| 3.1 OMP to perfect | #85 + `server/conformance_pi_omp_test.go` + `convert/client_stream_parity_test.go` (`TestFinalizeStreamedCallParity`, `TestFinalizeStreamedCallFanoutIDs`) | OMP turns green on all three surfaces, streaming and not; strictness pinned (zero riders, byte-canonical defs, `ask` ids, `todo` `string[]`, non-empty `tasks[]`) |
| 3.2 pi to perfect | #85 + same conformance files + `convert/tools_pifamily_test.go` | pi core 8 map to wire names; read keeps offset/limit, ONE batch `edit{edits[]}`, `bash{command,timeout}`; extensions ride virtualized `mcp__<name>` |
| 4.1 R1 URL-shareable table state | #83: `frontend/src/lib/utils/tableUrlState.js` (+ test) | filter/pagination state encoded in `location.hash`, read on mount; hash-only, no server route changes |
| 4.2 R2 Global page-size memory | #83: `frontend/src/lib/utils/pageSize.js` (`PAGE_SIZE_KEY`, `loadPageSize`/`savePageSize`, `DEFAULT_PAGE_SIZE`) (+ test) | one page-size remembered across all tables |

TOOLS-PLAN Phase 4 (response-leg parity) is consumed by the same #85 and is
retired in that file BY REFERENCE to this tracker — no duplicate state.

## 4. Phase 0 — Doc / decision scaffolding (OPEN: 0.1, 0.3, 0.4, 0.5)

Goal: answer the questions that Phases 1–3 depend on, with zero prod risk.
(0.2 consumed — see ledger.)

### 0.1 Freeze the invariants as an ADR (value M / effort S) — OPEN

- Target: `docs/decisions/universal-gateway-invariants.md` (new), link from
  `docs/OMP-TRANSLATION.md` and `docs/decisions/tool-name-translation.md`.
- Content: §2 above verbatim + the four explicit non-changes from TransIR
  (one-mapper, first-wins, 16-def floor, client-side delegation).
- Acceptance: every Phase 1–4 item cites which invariant it preserves; review
  rejects any item that can't.
- Evidence: `NormalizeRequestMappedOpts` / `ir_pipeline.go` request passes,
  `ToUpstream` ordered pass, `floorOnlyOMP`, `cli-tools.json`.

### 0.3 OpenClaw conformance-first spec (value M / effort S) — OPEN

- Target: section in `docs/UNIVERSAL-GATEWAY-PROBES.md`; test lands in Phase 3.
- Content: translate OpenClaw's `compat` table (`supportsStore`,
  `supportsStrictMode`, `requiresStringContent`, `strictMessageKeys`,
  `toolCallArgumentsEncoding`, `requiresOpenAiAnthropicToolPayload` —
  custom-providers doc, Custom-route-key table) into required proxy
  behaviors: `instructions`-embedding when `supportsInstructions=false`,
  strict-keys safety, replay shapes (`requiresAssistantAfterToolResult`,
  `requiresReasoningContentOnAssistantMessages`).
- Acceptance: checklist where each `compat` key maps to ≥1 future assertion.
- Evidence: ClientMatrix §6; `server/conformance_codex_test.go`
  as the pattern to clone (no `conformance_openclaw_*` exists today —
  verified: grep over `backend/internal/server` finds zero OpenClaw test hits).

### 0.4 Prompt-vocabulary vs schema risk register (value M / effort S) — OPEN

- Target: `docs/decisions/universal-gateway-invariants.md` appendix (with 0.1).
- Content: enumerate every place prompt wording names tools
  (`appendOMPFloorReminder`, floor fallbacks, `piFloorRenderers`) beside the schema that gates them; state the
  "schema authoritative, prompt advisory" rule.
- Acceptance: any floor-wording PR must tick the register.
- Evidence: `appendOMPFloorReminder` in `backend/internal/upstream/chat.go`,
  `topUpCliTools`, `docs/OMP-TRANSLATION.md` §3c.

### 0.5 Surface-provenance convention (value S / effort S) — OPEN

- Target: one paragraph in the invariants ADR.
- Content: adopt llmrelay's `LegacyMaxTokens`/`Inbound` provenance idea
  (ASSUMED: `openai_request.go` in `reference/llmrelay-relay`):
  record which spelling/dialect each field came from so emitters round-trip
  faithfully (kills repeat `wire_time_unify`-class bugs).
- Acceptance: convention stated; enforced when the IR lands (Phase 1).
- Evidence: our `wire_time_unify` history.

## 5. Phase 1 — Translation IR remake (OPEN: 1.3, 1.4, 1.6, 1.7, 1.8)

Goal: relaykit-style registries + canonical Tool Set adapted to the floor
contract. Same bytes out; every loss becomes a diagnostic; every family
renders from one call list. (1.1, 1.2, 1.5 consumed — see ledger.)

Design (from TransIR §2, ASSUMED relaykit precedent): `SurfaceFormat`
(chat|anthropic|responses), `IRToolDef`
(ClientName/WireName/Kind/ExecBy/Params/Origin),
`IRToolChoice`, `IRToolSet` (Defs/Choice/Parallel/Forward/Reverse),
`IRPart`/`IRMessage`, `IRReasoning`, `IRDiagnostic`, `LossPolicy`
(allow|safe|strict), `IRRequest`, `IRCall` — all in `convert/ir.go` (landed).
Request leg:
Decode → Detect (unchanged `detectFamilyBody`,
OMP-first in `detectClientFamily`) → Own (move `ToUpstream` ownership off
JSON onto the IR) → Substitute+Floor (emit `Origin` + diagnostics) → Emit
(single emitter; `topUpCliTools` becomes an assertion) → Gate (`RejectLoss`,
default allow = byte-identical). Response leg:
Assemble → IRCalls → Render → Restore → Encode; `FromUpstreamChunk`
parses wire calls into `IRCall`, family
renderers map `[]IRCall` to client dispatches (1:1, 1:N fan-out, text
fallback), `Reverse`-map restore, surface encode.

### 1.3 Decode → Own → Substitute+Floor → Emit restructure (value H / effort M) — OPEN

- Target: `NormalizeRequestMappedOpts` in `convert/convert_request.go`,
  `toolmap_request.go`, `tools_normalize.go`, `tools_floor.go`.
- Precedent: llmrelay "two codecs per dialect" (ASSUMED); one
  decoder per surface (chat/anthropic/responses); single IR→wire emitter.
- Acceptance: family detection unchanged (`detectFamilyBody`,
  `isOMPToolset`, `isPiToolset`/`hasPiEditFingerprint`/`detectClientFamily`);
  ownership logic moved off JSON onto the IR;
  `topUpCliTools` asserts emit output ⋃ floor.

### 1.4 Family renderers over `[]IRCall` (value H / effort M) — OPEN

- Target: reshape rules in `tools_reshape.go`, `tools_textfallback.go`, `piFloorRenderers`.
- Precedent: vercel part renderers; roo `processAiSdkStreamPart`; relaykit "add a
  From/To spec"; llmrelay "add two codecs" (all ASSUMED).
- Acceptance: one `[]IRCall`, three renderers — OMP (fan-out
  `read_files{paths}`→1×`read`, `str_replace{replacements}`→N×`edit`,
  offset/limit dropped, `find`/`glob` shape-aware + text fallback for the 4
  unroutable floor names) and pi (per-path `read` keeping offset/limit, ONE
  batch `edit{edits[]}`, `bash{command,timeout}`) behave byte-identically;
  Advisor (Codex/Hermes/OpenClaw shapes) arrives as
  `detectAdvisorToolset` + `advisorReshapeWires` + renderer, zero new wire
  names, gate green.
- Evidence: `docs/OMP-TRANSLATION.md` §§3–3a, 6.

### 1.6 Portable reasoning Intent (value H/M / effort M) — OPEN

- Target: `backend/internal/convert/effort.go` (augment, don't delete ladders).
- Precedent: relaykit `Intent` with `From*`/`ApplyTo*` per format,
  `normalizeIntent`, `MergeExplicitAndSuffix` model-wins,
  `MergeExplicit` budget+effort coexist, `EffectiveEffort`/`EffortFromBudget`,
  `ClientError` 4xx class; litellm per-model capability gates (all ASSUMED).
- Acceptance: budget+effort coexist through pivots; model-name-wins merge;
  per-model effort ladders move behind capability checks; 4xx-class bad
  controls stay client errors.
- Evidence: `backend/internal/convert/effort.go`;
  thinking-replay conformance in `server/conformance_cline_test.go`.

### 1.7 Golden snapshots + round-trip / cross-dialect suites (value M / effort M) — OPEN

- Target: `backend/internal/convert/toolmap_corpus_test.go` (extend) +
  `testdata/`.
- Precedent: golden snapshots with `-update` + volatile normalization;
  llmrelay `roundtrip_test.go`, `cross_dialect_test.go`, `recorded_test.go`,
  `anthropic_stream_test.go`, `anthropic_roundtrip_test.go` + `testdata/`
  (all ASSUMED).
- Acceptance: IR→wire→IR per surface + chat→IR→anthropic/responses suites;
  byte-drift detection for all three surfaces (we have one-directional
  client→wire today).

### 1.8 Drop-vs-raise contract + warnings + filters + provenance (value M / effort S) — OPEN

- Target: convert options + Anthropic/Responses encoders + trace surfaces.
- Precedent: litellm `drop_params` gate + `UnsupportedParamsError`;
  vercel `stream-start` warnings + error taxonomy; roo `filterNonAnthropicBlocks`;
  llmrelay `LegacyMaxTokens`/`Inbound` (all ASSUMED).
- Acceptance: drops get a caller-visible form (start with warning diagnostics
  inside 1.2); per-surface allowlist block filter strips internal blocks
  (reasoning/thought signatures) before encode; IR records field provenance
  per 0.5.
- Evidence: scalar-drop rules in `tools_reshape.go`,
  `decide` drop in `clitools.go`, convert `Options`.

## 6. Phase 2 — Backend wins (OPEN: 2.1, 2.4, 2.6, 2.7, 2.8)

Goal: steal the best gateway package patterns into our
`backend/internal/{server,pool,session,store,upstream,registry,modelcat,config,dashboard}`
seams. Our survey: stdlib-mux server (gzip>access+ratelimit>cors>mux),
handlers converge on `chatCore` single-attempt + relay; `Pool.Acquire`
spill-order lanes; `session.Manager`; SQLite `store` under one `writeMu`;
typed-refusal `upstream.Client`; `registry` model→agent; `modelcat` Served
gate; `config` `KeyDef` catalog; `dashboard` `AdminRoutes`+manifest
(OurBackend scout, ASSUMED). (2.2, 2.3, 2.5 consumed — see ledger.)

### 2.1 Adapter unify: one surface per family (value H / effort M) — OPEN

- Target: `backend/internal/server/` (chat/anthropic/responses relays),
  `backend/internal/upstream/`.
- Precedent: one-api `Adaptor` per channel — take interface discipline, NOT
  the N×direct-mapping sprawl (no IR there; TransIR verdict: anti-pattern);
  llmrelay dumb-adapter/smart-executor split (adapters stay dumb, executor
  injects key via context) (ASSUMED).
- Acceptance: each client family has one surface (Init/Convert/Do/DoResponse
  shape); cross-family behavior composes through the Phase-1 IR, never
  family-to-family mappings.
- Evidence: `registerOpenAIRoutes` in `server/openai.go`,
  `registerAnthropicRoutes` in `server/anthropic.go`.

### 2.4 Billing settle/refund machine (value H / effort M) — OPEN

- Target: `backend/internal/pool/` ledger writes, `backend/internal/store/`,
  `backend/internal/session/` (`EndSession` receipts).
- Precedent: new-api pre-consume → settle/refund with idempotent guards;
  one-api reserve-then-settle with rich-user skip; instawork reserve/reconcile/
  release closing the check-then-charge race with `reservedAt`
  window-attribution (all ASSUMED).
- Acceptance: EITHER adopt reserve→settle/refund with idempotent guards (settle
  no-op after settle; refund no-op after settle) OR record an ADR keeping
  record-only spend + `DELETE freebucksRefund` replay and stating why
  (invariant §2.8 demands no shadow ledgers either way).
- Evidence: `backend/internal/pool/` ledger; `backend/internal/session/`
  `EndSession`.

### 2.6 Store layering: async log + GROUP BY stats (value M / effort M) — OPEN

- Target: `backend/internal/store/`, `backend/internal/dashboard/`.
- Precedent: llmrelay async SQLite log → SQL `GROUP BY` stats +
  `SpendByDay`/`LatencyStats`/`RecentDecisions` dashboard queries + Go percentiles;
  instawork single Delta→Lua flush shared via embedded recorder binding (ASSUMED).
- Acceptance: hot path never blocks on stats writes (async + drop counter);
  dashboard cards read pre-aggregated queries, not full scans; unpriced rows
  flagged, not zero-filled.
- Evidence: `backend/internal/store/` (one `writeMu` today);
  `sessionQuotaFor` in `backend/internal/dashboard/dashboard_cards.go`.

### 2.7 Admin rollups (value M / effort S) — OPEN

- Target: `backend/internal/dashboard/`.
- Precedent: instawork `adminrollup` store (per-day totals+dims hashes, TTLs,
  TopN caps, snapmerge); every stats pkg = in-process RWMutex
  maps + 50-entry recent ring + UTC-day rollover; jdanzig memory stores behind
  swappable interfaces (ASSUMED).
- Acceptance: per-day/per-hour rollups with TopN caps back the activity views;
  interfaces stay swappable (memory today, same seams later).
- Evidence: `backend/internal/dashboard/` cards + manifest.

### 2.8 Middleware-order audit + transport guards (value M / effort S) — OPEN

- Target: `backend/internal/server/` mux + middleware chain.
- Precedent: instawork order (AbortLogging → … → provider Proxy); jdanzig
  header-override-after-setup so user wins; jdanzig mode-switched `DoResponse`;
  openziti gateway-binding model normalization + SSE terminal-event enforcement;
  one-api zero-copy OpenAI passthrough + shared request helper + channel-scoped
  ratio keys with global fallback + fail-open defaults (all ASSUMED).
- Acceptance: documented chain order with auth→model→cost→limit→parse→stream
  rationale; user headers win over defaults; terminal SSE events enforced;
  zero-copy fast path where no mapping applies.
- Evidence: `backend/internal/server/` handler chain (gzip>access+ratelimit>
  cors>mux today).

## 7. Phase 3 — Client surfaces (OPEN: 3.3, 3.4, 3.5, 3.6)

Priority (ClientMatrix): OMP + pi to perfect first (P0 — consumed, see ledger),
then Codex CLI + ChatGPT-desktop-via-Codex-config (P1), OpenClaw (P2), Hermes/agent clients
(P3), Claude Code opportunistic (P4). Transport/auth/tool-format evidence per
client is in ClientMatrix §§1–6; only gaps + acceptance repeat here.

### 3.3 Codex CLI (value H / effort M) — P1, OPEN

- Gaps: (1) no-auth story — `requireAuth` 401s bare requests
  (in `backend/internal/server/middleware_auth.go`) but tokenless custom
  providers send NO auth header (ASSUMED: `reference/agents/codex/WIRE-NOTES.md`);
  (2) `apply_patch` freeform-`input` vs `str_replace` shape unhandled
  (rides names-only per `TestGatewayProbeCodexApplyPatchRidesNamesOnly` — reshape rule still open);
  (3) Codex defs gate risk bisected names-only only (needs 0.2-follow-up probe for shapes).
- Target: auth config guidance or explicit allowlist; Codex arg-shape rules
  (Phase-2 queue); `docs/UNIVERSAL-CLIENTS.md` codex recipe
  (`base_url=HOST:3457/v1`, `wire_api=responses`).
- Acceptance: conformance stays green
  (`server/conformance_codex_test.go`:
  `type` on every SSE JSON, output-item ordering, `response.completed` with
  `response.id` + usage triple, EOF-without-completed = error, `store:false` +
  `include:["reasoning.encrypted_content"]` + `reasoning.effort` round-trip,
  item order + `call_id` pairing); tokenless story documented or allowlisted.
- Evidence: `POST /v1/responses` in `server/openai.go`
  (`registerOpenAIRoutes`); Codex Turn-1 pin in `conformance_codex_test.go`;
  Codex probe in `gateway_probes_test.go`.

### 3.4 ChatGPT desktop via Codex config (value M / effort S) — P1, OPEN

- Fact: no custom base-URL field in-app; routable surface is the shared Codex
  config (`openai_base_url` / `[model_providers.<id>]`,
  `learn.chatgpt.com` advanced-config docs — ASSUMED). "Compat" == Codex-provider
  compat (§3.3) in `~/.codex/config.toml`.
- Target: docs recipe only (no in-app shim possible).
- Acceptance: (1) recipe verified live against custom-provider path (ASSUMED live half);
  (2) WS transport question closed — if the route selects
  `openCodexWebSocketTransport` (ASSUMED: OMP `WIRE-NOTES.md`) we serve SSE only;
  confirm `supports_websockets=false` default negotiates SSE.
- Evidence: ClientMatrix §4; `docs/UNIVERSAL-CLIENTS.md` chatgpt-desktop row
  (proxy half VERIFIED: no WS serving code; negotiation is client-side, ASSUMED).

### 3.5 OpenClaw (value M / effort M) — P2, OPEN

- Gaps: no OpenClaw conformance exists (conformance covers codex/goose/cline/
  continue only — verified: zero OpenClaw test hits in `backend/internal/server`);
  Responses-route item-ordering needs extension for the
  OpenClaw field set; OpenClaw-native arg shapes sit in the Phase-2 queue.
- Target: `backend/internal/server/conformance_openclaw_test.go` (new, from 0.3
  spec) asserting `instructions`-embedding + strict-keys safety on all three
  surfaces; transport fits 1:1 (`openai-completions|openai-responses|
  anthropic-messages` — custom-providers doc, ASSUMED).
- Acceptance: its `compat` table is the test plan — each declared key pinned;
  Bearer auth (`middleware_auth.go`); trailing usage on chat streams +
  Responses `response.completed` usage (Codex §3 guarantees reused).
- Evidence: `registerOpenAIRoutes` + `handleModels` (`/v1/models` served).

### 3.6 Hermes + Claude Code opportunistic (value M / effort S-M) — P3/P4, OPEN

- Hermes (P3): generic names-only chat path already serves
  (`docs/decisions/tool-name-translation.md` invariants); remaining:
  `/v1/models` auto-detect live check, Hermes-native arg rules by corpus frequency
  (audit §4 triage (a)), reasoning-effort passthrough per endpoint. Tolerant client
  (falls back/wraps/degrades — ASSUMED harness behavior).
- Claude Code via `ANTHROPIC_BASE_URL` (P4, only after P0+P1 green): must
  guarantee every streamed `tool_use` has an `id`, history round-trips
  byte-clean, thinking-signature replay accepted (cf. thinking-replay
  conformance in `server/conformance_cline_test.go`); evidence it
  tolerates third-party gateways poorly (ASSUMED: `reference/agents/claude-code/CHANGELOG.md`).
  P4 has started: `conformance_phase3_clients_test.go` carries a cc-key
  Claude-shaped test — live-session proof still owed. Verify with
  a live session, not just conformance.
- Evidence: `registerOpenAIRoutes` routes; `docs/UNIVERSAL-CLIENTS.md`
  claude-code row (server-side `cc_*` strip is decision-pending, ASSUMED).

## 8. Phase 4 — Frontend steals R1–R5 (OPEN: 4.3, 4.4, 4.5)

All against the Svelte 5 SPA (hash-routed, embedded dist). Keeps (no action):
query-store layer (`frontend/src/lib/stores/query.js`) over new-api's
plain QueryClient (ASSUMED); server-persisted page state (`stores/pageState.js`) over localStorage-only
(ASSUMED); session-dead latch
(`stores/session.js`) over 401-redirect
(ASSUMED); dist flow stays exactly
`frontend/vite.config.js` → `backend/internal/dashboard/assets_embed.go`
(`ServeSPA`) → `Taskfile.yml` → `verify:full` freshness gate.
(R1/R2 consumed — see ledger. R3–R5 frontend refs below were not re-verified
against symbols in this pass — re-check before implementing.)

### 4.3 R3 Stale-status cold render (value M / effort S) — OPEN

- Steal: new-api `status-query.ts` (`STATUS_QUERY_KEY`, `readCachedStatus`/`writeCachedStatus`, first paint
  from cache while fetching) (ASSUMED).
- Target: `query.js` `remember()`/`ensure()` + `Overview.svelte`
  (today: `data=$state(null)`/blank skeleton until first 15s poll;
  `App.svelte` `{#key activeTab}` remounts re-skeleton per tab).
- Acceptance: seed overview/tokens from last pageState snapshot (or tiny
  localStorage cache), render immediately with a `stale` badge, replace on
  first poll.

### 4.4 R5 Mutation-toast discipline (value M / effort S) — OPEN

- Steal: new-api `query-client.ts` MutationCache/QueryCache `onError` with
  `meta.errorToast` opt-out (ASSUMED).
- Target: one `silent` flag on `fetchAPI`/`postAPI` error path
  (`frontend/src/lib/api/client.js`) or a `toast.js` `notifyOnce`
  helper, adopted uniformly (today: per-component `notifyError` with
  `lastErrorMsg` dedupe — no shared convention; 1s auto-poll double-reports toast + inline).
- Acceptance: panels showing inline errors suppress the global toast
  per-mutation; no double-reporting on auto-poll.

### 4.5 R4 Density + split LiveConsole opportunistically (value M / effort S+M) — OPEN

- Steal: per-category column-visibility key +
  compact-mode / media-query hooks + mobile-card fallback
  vs their per-feature split (ASSUMED).
- Target: (a) compact-density toggle on LiveConsole/TokenTable persisted in
  pageState (small, do soon); (b) split 1550-line `LiveConsole.svelte`
  (table+console+filters+pagination) into filter-bar/pagination/row components
  (larger — do only when touching that file anyway; ours already has
  `TokenCard.svelte` desktop `<tr>` + `TokenCardMobile` separation).
- Acceptance: (a) density toggle survives nav; (b) no big-bang rewrite.
- Note R6 (notification-read persistence): nothing to do —
  `AnnouncementsBanner` + `pageStateNotice` + per-account toast guard
  (`Overview.svelte`) already cover server-side what new-api's
  notification store does in localStorage (ASSUMED comparison).

## 9. What NOT to do

1. **new-api is AGPL-3.0: study, never copy.** Relaykit patterns
   (registries, `toolconv.Set`, diagnostics, stream state, Intent) are
   re-expressed in our types and our floor contract. No new-api file, struct
   layout, or code block enters this tree. one-api/llmrelay/jdanzig/instawork/
   openziti carry their own licenses — same rule: patterns in, code not.
2. **Roo-Code repo is archived.** `reference/roo-code/src/api/...` is a
   frozen snapshot (ASSUMED): take the canonical chunk union
   and single-parser ownership as design precedent only. Do not
   chase its provider-per-file fan-out (~30 handlers) and do not treat it as a
   living API contract.
3. **`reference/responses-proxy/` is empty** (only `.git` at read time — ASSUMED) — no
   findings cited, none planned. Re-evaluate only if populated.
4. **No second upstream dialect.** relaykit multi-hop `StepConverters` /
   `ConvertRequestVia` is rejected (ASSUMED): one wire
   target means hops add failure modes for no benefit. Revisit only if a
   second upstream dialect appears.
5. **Withdrawn / refused models are upstream verdicts, not proxy bugs.**
   `fable-5.1` trial-off (400), `gpt-6.1-sol` promo spent (429 reset 04:00Z),
   `glm-5.3-flash` 502 `upstream_unavailable` on empty stream, `bunny`
   superseded seat (409 mid-bench, retry re-admits) — no proxy fix exists or is
   planned (ASSUMED: no in-repo oracle for upstream verdicts). Only fresh official-client seats restore refunded purchases
   (pool-wide wipe stands at 8/9 models released — ASSUMED live state).
6. **one-api Adaptor sprawl is the anti-pattern.** ~40 channel dirs with no IR
   is the exact N×direct-mapping trap Phase 1 avoids (ASSUMED). Interface discipline
   only.
7. **No RBAC import.** new-api auth-store roles / super-admin gating
   stays out (ASSUMED) — our
   single-admin-token model is intentionally simpler.
8. **No new wire tools, no BYOK lanes, no gemini shim** (reaffirmed §1).
9. **Speed truth stays wall tok/s.** Report wall tok/s out/(TTFT+decode), not
   drain; OMP tok/s mixes TTFT+render on short outputs. Baselines in memory
   are volatile — re-measure when asked (ASSUMED operational note).

## 10. Sequencing

1. **Nearest-term lane (docs + zero-risk UI):** Phase 0 probes (0.3) +
   R3/R4/R5 (4.3, 4.4, 4.5). Unblocks Phase 1 renderers and Phase 3 arg rules with
   evidence; no wire risk. (0.2 + R1/R2 already consumed.)
2. **Biggest bet:** Phase 1 IR core + diagnostics + stream
   parity — CONSUMED (§3 ledger). Remaining 1.3/1.4/1.6–1.8 compose through it.
3. **Then:** P0 clients (consumed) → backend hardening in pool order
   (2.2 breaker → 2.3 rotation → 2.4 billing decision → 2.5 policies → 2.6/2.7
   store+rollups → 2.8 middleware; 2.2/2.3/2.5 consumed) → P1/P2 clients (3.3–3.5) → R3–R5
   (4.3–4.5) → opportunistic P3/P4 (3.6).
4. **Gating:** each phase's acceptance is observable (bytes, verdicts, or
   green suites) — no phase starts on its successor's speculation. Backend
   serves committed `dist` — rebuild after any `frontend/src` edit
   (`Taskfile.yml`, `verify:full` freshness gate).
