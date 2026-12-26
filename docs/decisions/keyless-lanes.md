# Keyless lanes: a sibling transport for free upstreams

Status: shipped · 2026-10-14 · iteration 0 of the keyless free-AI-gateway loop.
Lands the skeleton only: ADR, `internal/lanes`, `internal/lanewire`, archtest
rows, and server wiring that registers **zero** lanes.

**Current state addendum (2026-12-26).** The text below is the historical
iteration-0 skeleton decision. The pooled side was excised on 2026-10-16
(`freebuff-removal.md`), five keyless lanes are now registered (`kilo`, `ovh`,
`flm`, `apiaifree`, `pollinations`), and `lanewire.Classify` treats a `402`
carrying `Retry-After` as throttling. See the 2026-10-17 amendment and the
2026-12-26 iteration log below.

Non-goals: no lane is registered here; no upstream is synthesised, replayed or
bypassed; `Config.EffectiveMode()` is untouched and still returns `"pooled"`;
no knob, no generated file and no dashboard change.

## Context

- The gateway is single-upstream: `server → pool → session+runs → upstream →
  convert`, where `upstream` spoke the codebuff.com wire for one pooled token
  (`upstream.Client` @0ffba19c, deleted with the pooled side).
- A keyless upstream is a different transport with a different catalog source
  and **no pool**: no token, no session admission, no agent run, no credit
  meter. Bolting it onto `upstream` would mean every pooled invariant
  (envelope injection, session lifecycle, spend ledger) grew a "but not on a
  lane" branch.
- The binding runbook requires iteration 0 to land before any lane, because
  without it there is nowhere for a lane to live
  (`devdocs/plans/2026-10-14-keyless-free-gateway-loop.md` §3).

## Decision

### Lane vs pool vs model

Three distinct nouns, kept distinct:

- **model** — a thing that can answer a turn. It is named by an id a client
  sends.
- **lane** — how a model is reached. A keyless upstream with a fixed base URL,
  fixed paths, `AuthMode` `none` and its own measured spec lock
  (`lanes.Lane`, `lanes.ModelDef`).
- **pool** — the account-authenticated route, and the only thing
  `EffectiveMode` describes.

A lane is **not a mode**. Pool-only routing stays exactly as
`pool-only-removal.md` left it; a lane is selected by the model id the client
sent, not by a configuration switch, so no bridge/hybrid resurrection is
possible and no mode knob exists to resurrect one.

### Id namespacing — lane-prefixed, alias resolved FIRST  (needs owner sign-off)

Recommendation: the canonical client id is `<lane>/<upstream-id>`
(`kilo/z-ai/glm-4.6:free`); a lane may also publish a short alias
(`kilo-glm`); a bare upstream id resolves only while exactly one lane owns it.

Evidence: two lanes may legitimately carry the same upstream model (Kilo and
OVH both serve `gpt-oss-120b`), so a bare id cannot be canonical.
`lanes.Register` refuses to let two lanes own the same bare id, which is what
keeps the bare branch of `Registry.LaneOf` total.

The alias is canonicalised **before** any prefix strip. The reverse order
forwards the short id verbatim and 404s every alias while the whole suite
stays green — runbook anti-pattern #8.

`Registry.validateModel` also refuses a model id the gateway's own resolver
would rewrite before the lane lookup runs (`lanes.ResolveModel` in
`backend/internal/lanes/resolve.go` strips a `:`/`()` effort tag and a
`[1m]`/`[200k]` marker; validateModel reads the same two tables, so the
refusal cannot drift from the resolver). A lane id carrying one is
unreachable by construction, so it fails registration instead. `:free` is not
in that set and is legal.

### A lane is an ALTERNATIVE, never a fallback  (needs owner sign-off)

Recommendation: a lane is reached **only** when the requested model id
resolves to it. There is no automatic pool→lane or lane→pool fallback.

Evidence:

- A silent fallback changes which model answered a turn — different family,
  different prompt handling, different tool-call shape — without the client
  asking. The runbook's worst failure is a turn that looks completed and is
  not.
- A `429` is the normal state of a free lane (OVH: 2 RPM anonymous), and a
  5xx is the normal state of an overloaded one. Treating either as "try the
  other route" turns one quota wall into two requests and doubles the
  blast radius.
- The failure recovery a fallback would buy already exists one layer up:
  the client retries, or the operator points `MODELS_ALLOW` at the lane.

If a fallback is ever wanted, the criterion is that the lane serves **the same
underlying model** as the pool route, never a different family. That is a new
decision, not a flag.

### `model_unavailable` mid-conversation

The gateway never re-routes a turn that has already started. A refusal
mid-turn surfaces with the status that is actually true (see below) and the
client re-issues. A conversation's tool-call history is bound to the wire
shape that produced it; swapping transport between turns of one agentic loop
invites tool-name and schema drift exactly where the wire-name layer
(`tool-name-translation.md`, reduced by the Freebuff-removal S2 slice) has
already had to fight it.

### Refusal taxonomy (the statuses the client sees)

`lanewire.Classify` yields exactly one verdict, ordered so no two can both
match — the rules the runbook §6 earns:

| Observation | Verdict | Client sees |
|---|---|---|
| 429, a 402 carrying `Retry-After`, or quota wording below 500 | `ErrRateLimited` | 429 + the lane's own `Retry-After` (clamped to 5m) |
| 401 / 403 / 407 | `ErrCredentialRequired` | 502 `lane_credential_required` |
| 400 / 404 / 422, region wording | `ErrRegionBlocked` | 403 `region_blocked` |
| 400 / 404 / 422, moderation wording | `ErrContentRefused` | 400 `content_filtered` |
| 400 / 404 / 422 otherwise | `ErrModelUnavailable` | 400 `model_unavailable` |
| any 5xx, transport failure, no status, error frame inside a 200 stream | `ErrUpstream` | 502 `lane_error` |
| other 4xx | `ErrRequestRefused` | 502 `lane_error` |

Four rules inside that table are load-bearing:

1. **5xx short-circuits every body match.** A reverse proxy answers `503` with
   the reason phrase "Service Unavailable"; matching that text took a working
   model out of a picker.
2. **A credential demand is a 502, never a 401.** A 401 sends the client
   hunting for its own key; the fault is that the lane stopped being keyless,
   which only the operator can fix.
3. **An error frame inside a 200 stream is `ErrUpstream`.** The turn produced
   no content, so it is not evidence about the model.
4. **A 402 carrying `Retry-After` is throttling, not a refused request
   shape.** Pollinations Classic signals its pacing-window refusal as
   `402 FREE_LIMIT` with `Retry-After`; the classifier maps that to
   `ErrRateLimited`. A `402` without `Retry-After` (and without quota
   wording) still falls through to `ErrRequestRefused`.

### Zen scope: OUT  (needs owner sign-off to change)

`https://opencode.ai/zen/v1` serves an anonymous catalog but answers
`403 FreeTierError` — *"OpenCode's free tier can only be used from within
OpenCode"* — from every request shape probed on 2026-10-14 (no tools; the
`bash/glob/grep/read` quartet; a six-tool sextet with `stream:true`;
`Authorization: Bearer public`; `stream:false`; `/responses`), while an
identical body against a Kilo `:free` model returned `200`. That is a
terms-of-service client-contract gate, not a missing header.

**No code in this repo may synthesise, replay or bypass it.** Doing so
requires the owner's written sign-off appended to this file; absent that line,
Zen stays out of scope and a future iteration records it as rejected rather
than re-probing it.

### Archtest rows added

`backend/internal/archtest/arch_test.go` @0ffba19c is an allowlist: an unknown
edge or package fails loudly, by design. Four rows:

| Row | Imports | Why |
|---|---|---|
| `internal/lanes` | none | Lane facts (endpoint, spec lock, aliases). A leaf like `modelcat`: it owns facts and knows nothing about the wire, the pool or the server. Zero lanes registered is the shipped state. |
| `internal/lanewire` | `internal/lanes` | The transport reads the lane table it speaks. Downward, acyclic; it never imports `convert`, `pool` or `upstream`. |
| `internal/lanewire/testmock` | `internal/lanewire` | Mock lane server, mirroring the retired pool-side test mock. Test-only simulation kept out of the production client. |
| `internal/server` | +`internal/lanes`, `+internal/lanewire` | Dispatch and catalog rows. The dispatcher is the only place that knows a lane can exist. |

The keyless guarantee is structural, not a policy: `lanewire.Client` has no
field a credential could be stored in, `New` rejects a static `Authorization`
header, and the per-request header map drops one if a caller tries.

## Change surface

- **New** `backend/internal/lanes/` — the lane table: `Lane`, `ModelDef`,
  `Registry`, `LaneOf` with strict precedence, validation, nil-safe reads.
- **New** `backend/internal/lanewire/` — `Client` (header assembly, redirect
  downgrade refusal), `ChatCompletions` (request build, model rewrite),
  `Classify` + typed `*lanewire.Error`, the SSE first-frame guard, and
  `testmock`.
- **Server** — `lanes` field + `WithLanes` option (default: the empty
  registry); a lane branch in `chatCore` (`backend/internal/server/engine.go`)
  after the client-credential gate and before any pool work; lane awareness in
  `modelAllowed`, `isUnknownModelID`, `servedModels` and `handleModels`; the
  relay path in `backend/internal/server/lane.go`.
- **Arch** — the four matrix rows above.
- **Untouched** — `config` (no knob, so no `keycatalog.go` entry is owed),
  `convert` (the lane is OpenAI-shaped; the existing IR is reused end to
  end), every `_gen.go`, `frontend/`, `dist/`.

## Consequences

- **Nothing changes for an operator today.** The shipped lane table is empty:
  every lookup misses, the dispatcher falls through to the pool path unchanged,
  and `/v1/models` is byte-identical to its pre-lane response
  (`TestModelsSurfaceIsUnchangedWithNoLanesRegistered`).
- `MODELS_ALLOW` still gates lanes. An operator allowlist that exempted a
  whole transport would be a silent bypass
  (`TestModelsAllowGatesLanes`).
- The Codex strict `ModelInfo` envelope does not carry lane rows: it has no
  field for a lane and the row shape is built from `modelcat`. A Codex client
  sees pool ids until the iteration that first registers a lane adds the
  mapping. Recorded here rather than left implicit.
- A lane turn records usage and stamps `X-Freelane-Served-Model`, but touches
  no pool state: no lease, no run, no spend. Inventing lane equivalents would
  make an operator's credit meter lie.
- `GET /v1/models/{lane-id}` resolves, because a listed id that 404s on
  retrieve is a broken picker.

## Files it touches

- `backend/internal/lanes/{lane.go,registry.go,lanes_test.go}` (new).
- `backend/internal/lanewire/{client.go,chat.go,classify.go,errors.go,sse.go,client_test.go,classify_test.go,testmock/mock.go}` (new).
- `backend/internal/server/{lane.go,lane_test.go,engine.go,models.go,server_init.go}`.
- `backend/internal/archtest/arch_test.go`.
- `docs/decisions/keyless-lanes.md`, `docs/decisions/README.md`,
  `docs/REPO-MAP.md`.

## Verification

- `env -u ADMIN_TOKEN go test ./backend/internal/archtest/... ./backend/internal/lanes/... ./backend/internal/lanewire/...`
- `env -u ADMIN_TOKEN go test ./backend/internal/server/`
- `test -z "$(gofmt -l backend)" && go vet ./backend/...`
- Behaviour pinned: alias-before-strip precedence, bare-id ownership
  rejection, resolver-rewritten id rejection, the empty-state catalog
  contract, lane routing with no `Authorization` on the wire, pool fallthrough
  for unmatched ids, `MODELS_ALLOW` gating lanes, and the refusal status map.

## Open items for the owner

1. **Id namespacing** (lane-prefixed canonical + alias-first) — confirm or
   overrule.
2. **Lane as alternative, not fallback** — confirm or overrule.
3. **Zen scope** — out of scope absent a written sign-off appended here.
4. **Codex lane rows** — leave until a lane exists, or add the strict-envelope
   mapping now.

## Iteration log

- **Iteration 1 — 2026-10-15 — Kilo Gateway registered.** First live lane:
  7 free models, spec-locked by live anonymous probe (context by recall,
  output cap by acceptance bisect floored at the provider's own claim, effort
  rungs, vision PNG probes). Ledger:
  `devdocs/plans/keyless-lanes/kilo.md`; raw probe JSONs beside it.
  No architectural change: the empty-table state is simply no longer the
  shipped one. Code: `backend/internal/lanes/kilo.go` + `builtin.go`, boot
  wiring in `cli/cli_serve.go`. Known gaps carried forward: Codex
  strict-envelope lane rows (open item 4); the two router ids Kilo ships
  (`kilo-auto/free`, `openrouter/free`) — deferred because the answering model
  behind a router is not fixed; and four ids that answered but were blocked
  from spec-locking the same day by provider overload / provider rate limits
  (`nemotron-3-ultra-550b`, `laguna-s-2.1`, `laguna-xs-2.1`,
  `step-5-preview`, plus daily-limit-blocked `inkling-small`) — each re-enters
  via a follow-up probe.

- **Iteration 2 — 2026-10-16 — OVHcloud AI Endpoints registered.** Second
  lane, same skeleton, one structural difference: the upstream answers
  `/responses` with **422** for every id (array `input` refused), so this is
  the first **chat-only** lane — `ResponsesPath` empty, every model
  `Shapes: [chat]`. Seven models entered (gpt-oss-120b, gpt-oss-20b,
  Qwen3.5-397B-A17B, Qwen3.6-27B, Qwen3.8-27B, Meta-Llama-3_3-70B-Instruct,
  Mistral-Small-3.2-24B-Instruct-2506), each with a real tool call. Rejected:
  `Qwen2.5-VL-72B-Instruct` — 400 *"feature 'tool calls' is not currently
  supported"* in both `auto` and `tool_choice: required` modes, despite a
  working vision probe (models.dev independently lists `tools:false` for the
  same row). Output caps for five ids are **conservative floors**: a
  mid-bisect `429` is throttling, not a refusal, so the last accepted rung
  ships and a clean-window re-probe is owed. Effort ladders were probed where
  the parameter is accepted (`gpt-oss-120b` → low..high, `minimal`/`xhigh`
  400; `Qwen3.5-397B-A17B` → minimal..xhigh, all 200). Every ledger row now
  records the community-catalog figures (models.dev + OpenRouter, fetch tool
  `sources-probe.mjs`) as **corroboration — never a substitute for a probe**;
  the measured number stays what the gateway serves. Ledger:
  `devdocs/plans/keyless-lanes/ovh.md`. Same day, the iteration-1 open ids
  were re-probed with **no promotions** (laguna-s/xs and inkling-small still
  throttled, ultra-550b times out) and one demotion recorded:
  `stepfun/step-5-preview-free` **left the free set** (401
  `PAID_MODEL_AUTH_REQUIRED`).

## Amendment — 2026-10-17 — provider classes re-admitted (owner sign-off)

The owner's written instruction of 2026-10-17 ("full adopt all provider")
directs adopting the complete provider surface of the reference
implementation (`dsh-our-free-model`, MIT): the 76-provider aggregate registry
(BYO-key), the 13 account channels, and the framework around them. This
appends the sign-off the Zen paragraph above requires, for the adopted
provider/channel paths, and re-admits credentialed classes under these
bounds:

- **Keyless lanes** remain the anonymous core, unchanged.
- **Aggregate providers** are credential-scoped to the operator or the
  requesting user (a row is callable only with a non-empty key; 4 of 76 are
  catalog-only). Keys are NEVER stored cleartext; the reference's 0600
  cleartext settings file is explicitly **not** the pattern to copy.
- **Account channels** are operator/user-owned vendor accounts: every channel
  is inert until an operator completes its login flow; nothing auto-creates
  accounts; the ZCode-style interactive captcha is never auto-solved (a
  headful browser with a human is the only supported path, or the claim is
  unsupported).
- **Client-fingerprint paths** (e.g. the Zen keyless row's declared
  `x-opencode-client` header, vendor-shaped UAs, IDE header families) are
  permitted by this sign-off; each such path carries its ban-risk note in the
  port map (`devdocs/plans/2026-10-17-dsh-port-map.md`) and the channel
  inventory (`devdocs/plans/dsh-port/channels.md`).

Still excised, unchanged: a freelane-operated pooled account fleet that
serves anonymous clients. Probing and spec-locking rules are unchanged.
Zen's blanket ban is superseded **only** for the adopted registry/channel
paths above; it stands for any other gate-bypass idea.

## Iteration log — 2026-12-26 — keyless catalog refresh and expansion

- **Kilo Gateway refreshed (maintenance).** The canonical base is now
  `https://ai-gateway.kilo.ai/api/v1` (same live catalog as the legacy
  `api.kilo.ai/api/gateway` path). Four ids registered on 2026-10-15 are no
  longer in the free catalog and answer `404 model_not_found` on an
  anonymous POST, so they were **removed** rather than left as dead
  `/v1/models` rows (ledger has the exact ids and bodies). The three
  surviving Nvidia ids were re-verified anonymous 200; their output lock for
  `nvidia/nemotron-3.5-lightning:free` follows the provider's lowered
  max-completion claim. `upstage/solar-mini-4-5-free` was spec-locked live
  (streaming, native tool call, planted-marker recall, max-token acceptance)
  and added as **chat-only** (no `/responses` probe yet). Router ids and the
  tool-only `scaledown/toolcall:free` stay out; three new free ids answered
  `429` temporarily rate-limited upstream; two more answered liveness 200
  and await full spec-lock. Ledger:
  `devdocs/plans/keyless-lanes/kilo.md`.
- **Iteration 3 — FLM registered.** One keyless `auto` model on
  `https://flm.stonech.at/v1`: anonymous GET `/models`, non-stream chat,
  SSE streaming and native tool calls all 200; context recall planted-marker
  bisected; `max_tokens` acceptance tested; chat-only. A community relay
  — its docs carry the warning not to send sensitive prompts. Ledger:
  `devdocs/plans/keyless-lanes/flm.md`; code: `lanes/flm.go`.
- **Iteration 4 — APIsFreeLLM registered.** One keyless `free-ai` model on
  `https://api.apiaifree.com/v1`: anonymous GET `/models`, non-stream chat,
  SSE streaming and native tool calls all 200; context recall bisected to the
  upstream's input+answer window; output acceptance tested; chat-only. The
  upstream's public docs do not mention tools, so the flag rests on the live
  probe alone. Ledger: `devdocs/plans/keyless-lanes/apiaifree.md`; code:
  `lanes/apiaifree.go`.
- **Iteration 5 — Pollinations Classic registered.** One keyless
  `openai-fast` model on `https://text.pollinations.ai/v1`: anonymous
  non-stream chat, POST SSE streaming and native tool calls 200; prompt
  recall and the character-based prompt ceiling measured; reply cap measured
  by a long-output probe; chat-only. The Classic API paces anonymous callers
  and answers `402 FREE_LIMIT` with `Retry-After` beyond the window, so
  `lanewire.Classify` now maps a `402` carrying `Retry-After` to the same
  throttled verdict as a `429` (a `402` without one stays a refused request
  shape). Ledger: `devdocs/plans/keyless-lanes/pollinations.md`; code:
  `lanes/pollinations.go`.
- **Held / rejected in this round.** Free.ai is **held**: live anonymous
  POSTs passed chat/SSE/tools on 2026-12-26, but its published API contract
  requires a Bearer key and the anonymous website pool is undocumented and
  intermittent; it does not satisfy the credential-free contract of this
  ADR. OpenCode Zen remains blocked on the client-contract gate; AI Horde
  and Cline remain rejected; LLM7/UncloseAI/local runtimes remain unprobed
  queue rows. Dated survey: `docs/FREE-ENDPOINTS.md`.
- **No structural change.** Lane transport, resolution, refusal taxonomy
  (apart from the `402`+`Retry-After` quota rule) and `/v1/models` did not
  change; every new lane is a separate alternative, never a fallback.