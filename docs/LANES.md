# LANES — the keyless lane catalog and how to grow it

A **lane** is a keyless upstream: a fixed base URL, OpenAI-shaped paths, no
credential (nothing the client or the gateway sends is an auth claim), and a
table of models whose specs were **measured live**, never copied from a
listing. The gateway serves exactly the registered lane table — a model id
resolves to the lane that owns it, or the request is refused. This page is
the operator/agent guide; the architecture decision is
`docs/decisions/keyless-lanes.md`, and the binding probe runbook is
`devdocs/plans/2026-10-14-keyless-free-gateway-loop.md` (local dev trail).

Ship state: five lanes, **Kilo Gateway**
(`backend/internal/lanes/kilo.go`), **OVHcloud AI Endpoints**
(`backend/internal/lanes/ovh.go`), **FLM** (`backend/internal/lanes/flm.go`),
**APIsFreeLLM** (`backend/internal/lanes/apiaifree.go`), and **Pollinations
Classic** (`backend/internal/lanes/pollinations.go`), registered by
`lanes.Builtins()` on the boot path. Each lane's per-model evidence — probe
dates, statuses, measured numbers, open re-probes — lives in its ledger
(`devdocs/plans/keyless-lanes/{kilo,ovh,flm,apiaifree,pollinations}.md`). No
live figures are restated in this document: `/v1/models` and the ledgers are
the sources of truth. The dated survey of the upstream landscape (including
rejected and held candidates) is `docs/FREE-ENDPOINTS.md`.

Lanes are **M1** of the project roadmap (`docs/ROADMAP.md`) — the free-models
milestone. The freeflow relay layer (M2) and the tréfeon payment gateway (M3)
are later milestones with no code in this tree; nothing here should be read
as describing them.

## The lane table model

`backend/internal/lanes` is a leaf package (stdlib only). Everything a lane
needs known *before* any transport exists lives on `Lane`:

| Field | Meaning |
|---|---|
| `ID` | lane id, no namespace separator; it becomes the id prefix |
| `BaseURL` | fixed endpoint; `https`, or `http` **only** for a literal loopback address (`localhost` is a DNS answer, never loopback) |
| `ChatPath` / `ResponsesPath` / `MessagesPath` | rooted per-shape paths; chat is mandatory, the other two are optional (empty = shape not served) |
| `Auth` | `AuthNone` is the only legal value — a lane that needs a credential is not a lane |
| `DirectOnly` | the lane can never ride a relay/proxy egress; its refusal copy must therefore never advise changing egress |
| `ProbeEvery` | the declared health-probe cadence (no background prober is wired yet) |
| `Models` | `[]ModelDef` — the spec lock, below |

`ModelDef` is **measured spec**, each number named for the unit it was
measured in: `ID` (the id the lane itself expects, provider decoration
verbatim), `Alias` (optional short client id, canonicalised before any prefix
strip), `ContextTokens` (prompt tokens the model still *recalled* a planted
marker from — not the advertised window), `MaxOutputTokens` (the
acceptance-bisect boundary, floored at the provider's own max-completion
claim so a client never requests an output the provider refuses), `Efforts`
(the ladder that actually works, rung by rung), `Tools`, `Streaming`,
`Reasoning`, `Vision` (probe-verified), `Shapes` (which of
chat/responses/messages this model answers — shapes are separate provider
contracts).

Registration (`Registry.Register`) refuses, never partially: a malformed
lane (missing id, credential mode, unrooted path, no chat path, no models,
non-positive cadence), a duplicate lane id, a model id the gateway's own
resolver would rewrite before a lane lookup could see it
(`lanes.ResolveModel` strips `:`/`()` effort tags and `[1m]`/`[200k]`
markers — registration reads the same tables, so the refusal cannot drift),
or a bare upstream id another lane already owns.

**Id resolution** (`Registry.LaneOf`) is strict, in order:

1. the alias map — canonicalised **first**, never after a prefix strip
   (the reverse order forwards an alias verbatim and 404s every short alias
   while the whole suite stays green);
2. `<lane>/<upstream-id>` — the canonical client id, because two lanes may
   legitimately serve the same upstream model;
3. a bare upstream id — reachable only while exactly one lane owns it.

## Adding a lane

One lane per PR, serial; never batch two lanes into one merge. The full
procedure is the runbook — the short form:

1. **Claim the queue row** (`devdocs/plans/keyless-lanes/QUEUE.md`) before
   starting, so two agents never take the same lane.
2. **Probe before writing any code** (next section). An open `/models`
   endpoint proves nothing about keyless inference.
3. **Spec-lock every model** you intend to register; record every result in
   one ledger row per probe (`devdocs/plans/keyless-lanes/<lane>.md`):
   lane, model id, date, request shape, HTTP status, the discriminator that
   mattered, and the numbers **in the units you measured them in**.
4. **Land the code**: `backend/internal/lanes/<lane>.go` (a `Kilo()`-style
   lane constructor) + a registration line in `builtin.go`, plus tests for
   the behaviour contracts (alias precedence, refusal mapping, no-credential
   transport). No config knob is owed — lanes are code, not settings — and
   no catalog entry follows. A map of the seams (transport, dispatch,
   catalog surfacing) is in `docs/REPO-MAP.md`.
5. **Verify live**: start the gateway and hit it for real — `/v1/models`
   lists the new ids, a namespaced id streams with tools, a short alias
   resolves, and one model of every pre-existing lane still answers
   (regression). A mocked test is a test of your assumptions, not of the
   upstream.

## Spec-lock probe doctrine

A lane is keyless only if **all three** probes pass anonymously — no
`Authorization` header at all — from the egress the gateway will actually
use: `GET /models` 200 with a parse you understand, chat streaming 200 with
a real SSE stream, chat non-stream 200 with a JSON body. Then, per model:

- **A real tool call, not narration.** Send a genuine tool definition and a
  prompt that must call it. A model that describes the call in prose is
  rejected for an agentic lane.
- **Every shape separately.** A model can answer chat and refuse `/responses`
  — never judge from one shape.
- **Effort, one rung at a time.** A level that refuses maps to an explicit
  verdict, never to an omitted key.
- **Vision, only if claimed.** A solid-colour PNG as a data URL, two
  colours; a 200 alone does not mean the model saw it.
- **Context by recall, never by acceptance.** Plant a unique marker in
  synthetic filler and bisect: a 200 on an oversized prompt proves the
  gateway tolerated it, not that the model read it.
- **Output cap by binary search, floored conservatively.** Providers accept
  absurd caps; across twin providers of one model the accepted range spans
  orders of magnitude. Take the smallest cap the probes support — too low
  never breaks a turn, too high lets a client request an output the provider
  refuses.
- **Space the probes** (~1.5 s on a shared lane; a 2-RPM lane wants ~35 s)
  and **probe through the gateway** once it exists: the question is what the
  gateway emits after its own translation, not what the upstream does
  directly.

Never trust: a published model table, a search-engine summary, or an
anonymous catalog as evidence of keyless inference. Retirement is
evidence-logged: a removed id carries date + status + body, distinguishing
*decommissioned* from *chat-incompatible*. Keep the asymmetry: a stale row
costs one retryable turn; a model dropped on a hiccup costs an invisible
reprobe cycle — fail open.

**Community corroboration (models.dev, OpenRouter).** The external source of
record is the community catalogs the ecosystem trusts —
[models.dev](https://models.dev) (the opencode catalog) and OpenRouter's
public `/api/v1/models` — and it is **corroboration, never measurement**: it
describes the *model*, while the measured spec lock describes what *this
lane* accepts (they legitimately differ — a host can cap context below the
model's native window, and the conservative number is the one served). Every
ledger records, per model, the catalog figures as matched on the fetch date
(tool: `devdocs/plans/keyless-lanes/sources-probe.mjs`, results under
`sources-out/`), and a divergence is called out rather than averaged: the
probe number stays what the gateway serves. A third catalog earns
"source of record" only when the community treats it as one.

## Refusal taxonomy (what the client sees)

`lanewire.Classify` yields exactly one verdict, ordered so no two can both
match:

| Observation | Verdict | Client sees |
|---|---|---|
| 429, a 402 carrying `Retry-After`, or sub-500 quota wording | `ErrRateLimited` | 429 + the lane's own `Retry-After` (clamped to 5m) |
| 401 / 403 / 407 | `ErrCredentialRequired` | 502 `lane_credential_required` |
| 400 / 404 / 422, region wording | `ErrRegionBlocked` | 403 `region_blocked` |
| 400 / 404 / 422, moderation wording | `ErrContentRefused` | 400 `content_filtered` |
| 400 / 404 / 422 otherwise | `ErrModelUnavailable` | 400 `model_unavailable` |
| any 5xx, transport failure, no status, an error frame inside a 200 stream | `ErrUpstream` | 502 `lane_error` |
| other 4xx | `ErrRequestRefused` | 502 `lane_error` |

The load-bearing rules, each earned:

1. **5xx short-circuits every body match.** A reverse proxy answers `503`
   with the reason phrase "Service Unavailable"; matching that text took a
   working model out of a picker. Every message match is guarded by
   `status < 500`.
2. **A credential demand is a 502, never a 401.** A 401 sends the client
   hunting for its own key; the fault is that the lane stopped being
   keyless, which only the operator can fix.
3. **An error frame inside a 200 stream is `ErrUpstream`.** The turn
   produced no content, so it is not evidence about the model.
4. **A 402 carrying `Retry-After` is throttling, not a refused request
   shape.** Pollinations Classic signals its pacing-window refusal as
   `402 FREE_LIMIT` with `Retry-After`; the classifier maps that to
   `ErrRateLimited`. A `402` without `Retry-After` (and without quota
   wording) still falls through to `ErrRequestRefused`.

Refusal must never ban or rotate: rotate-and-remember on a `429`, never lock
a model out, never treat a 5xx as death. A refusal on a `DirectOnly` lane
must not advise routing your own egress — that advice is wrong for a lane
that has no egress choice. And the gateway never re-routes a turn: a lane is
an alternative, never a fallback, and a conversation's tool-call history
stays bound to the wire shape that produced it.

## Operating a lane catalog

- `MODELS_ALLOW` (comma-separated, empty = all) gates lanes exactly like any
  other served id: only listed ids are advertised in `/v1/models` and served
  (404 `model_not_found` for ids no lane owns; 400 `model_unavailable` for a
  served id outside the list). An operator allowlist that exempted a whole
  transport would be a silent bypass.
- `API_KEYS` gates the client side only; the lane side never sees a
  credential.
- `GET /healthz` reports `{status, uptime_seconds, models, lanes}`;
  `GET /metrics` carries catalog/lane counts and the local rate-limit
  rejection counter.
- `/v1/models` serves the OpenAI list shape; a Codex client (its probe adds
  `client_version=…`) gets the strict `ModelInfo` envelope — both are built
  from the same lane table, and a lane row carries only what is true of it
  (measured spec, shapes, `direct_only`), never a pool entitlement.
- **Probing/troubleshooting tools:** `scripts/chat-tools-probe.py` runs a
  chat + tool-call round trip through a local gateway (needs `FP_API_KEY`
  when `API_KEYS` is set); `freelane -doctor` checks env/config/DB path.

## Out of scope (hard stops)

An upstream that refuses on client-contract / terms-of-service grounds is
**out**, absent the owner's written sign-off recorded in the ADR — do not
synthesise, replay, or bypass an access gate, and do not spend an iteration
rediscovering a known refusal. (Known example: OpenCode Zen answers
`403 FreeTierError` from every request shape probed; an identical body
against a Kilo `:free` model returned 200, so it is a client-contract gate,
not a missing header; the 2026-10-17 provider/channel amendment does not
admit it as a keyless lane.) Do not add a lane that needs an account, a key,
or a relay. Do not probe a lane in parallel bursts — that manufactures timeouts
and fake outages, and burns the quota the catalog depends on.
