# Free LLM upstream survey (2026-12-26)

This page records the anonymous, keyless upstream research behind freelane's
M1 lane table. It is a **dated survey**, not a live catalog: the served ids
and measured spec locks come from `GET /v1/models` and
`backend/internal/lanes/*.go`, and per-lane probe evidence lives in the local
ledgers (`devdocs/plans/keyless-lanes/<lane>.md`).

## Method

Every candidate was probed from this workstation's egress with **no
`Authorization` header** (no account, no key, no cookies). A candidate earns
a keyless lane only when all three anonymous probes pass:

1. `GET /models` returns a catalog the gateway can parse.
2. Non-streaming chat returns HTTP 200 with a real completion.
3. Streaming chat (`stream: true`) returns HTTP 200 with a real SSE stream.

Each model proposed for the table then has to pass the spec-lock probes:
native `tool_calls` emission in both JSON and SSE legs, planted-marker prompt
recall (context), acceptance testing for the output cap (floored at the
provider's own claim), and refusal-shape checks. Numbers are recorded in the
units measured; a 200 on an oversized prompt alone proves tolerance, not
recall. Probes were run serially and paced to respect each lane's own quota
window; no 429s were seen on the FLM/APIsFreeLLM runs.

## Integrated keyless lanes (snapshot at 2026-12-26)

| Lane | Upstream | Base URL | Shape scope | Notes |
|---|---|---|---|---|
| `kilo` | Kilo Gateway | `https://ai-gateway.kilo.ai/api/v1` | chat + responses (per model) | Canonical host refreshed; four ids that left the free catalog were removed; one new free id added chat-only. Routers remain excluded. |
| `ovh` | OVHcloud AI Endpoints | `https://oai.endpoints.kepler.ai.cloud.ovh.net/v1` | chat only | Existing lane; upstream refuses the array-input `/responses` shape. |
| `flm` | FLM | `https://flm.stonech.at/v1` | chat only | One `auto`-routed model; community relay (do not send sensitive prompts); rate limits and spec lock live in `/v1/models` and the lane file. |
| `apiaifree` | APIsFreeLLM | `https://api.apiaifree.com/v1` | chat only | One model; tools were not documented upstream but passed live probes in both legs; upstream adds prompt overhead and emits no usage chunk on SSE. |
| `pollinations` | Pollinations Classic | `https://text.pollinations.ai/v1` | chat only | One model; anonymous Classic API caps prompt **characters** and paces replies per network (cached per URL). A quota refusal arrives as `402 FREE_LIMIT` + `Retry-After`, which the gateway maps to a throttled `429`. |

All five lanes are `Auth: none` and `DirectOnly: true`. A lane is always an
alternative, never a fallback: `/v1/models` is the complete catalog and a
request is served by the lane its model id names, or refused.

## Held or rejected candidates

| Candidate | Endpoint | Verdict | Evidence |
|---|---|---|---|
| Free.ai | `https://api.free.ai/v1` | **Held** | Live anonymous POSTs passed non-stream, SSE, tools and a context probe on 2026-12-26, but the published API contract requires a Bearer key and the anonymous website pool is undocumented and intermittent. Not admitted under the keyless-only ADR until a documented credential-free contract exists. |
| OpenCode Zen | `https://opencode.ai/zen/v1` | **Blocked** | Client-contract access gate; out of scope as a keyless lane without the owner's written sign-off. The 2026-10-17 ADR amendment permits client-fingerprint paths only for the adopted provider/channel paths, not this keyless lane. |
| AI Horde | `https://oai.aihorde.net/v1` | Rejected | Volunteer queue; chat returned 500 with no live workers. |
| Cline `cline-free/*` | `https://api.cline.bot` | Rejected | 401 — needs a Cline account despite community lists. |
| Groq, Mistral, Hetzner, Grokified, Inference.net | — | Rejected | Anonymous `GET /v1/models` answers, but chat is 401; not keyless. |
| LLM7, UncloseAI, local runtimes | — | Queued | Reported keyless, but not probed from this workstation in this round; no claims. |
| Kilo extra free ids | `https://ai-gateway.kilo.ai/api/v1` | Not registered yet | Router ids (changing answering model) and a tool-only model stay out; three ids answered 429 temporarily rate-limited upstream; two passed liveness only and await full spec-lock. |
| Free.ai, Pollinations and Kilo media/embedding routes | — | Out of scope | The gateway serves chat completions only (`/v1/embeddings` is refused by design). |

## Credentialed free tiers are a separate track

Free tiers that require an account or API key (Groq, Google AI Studio,
Cerebras, Mistral, OpenRouter, GitHub Models, Cloudflare Workers AI, Hugging
Face, and similar) were **not** eligible for a keyless lane: a lane declares
`Auth: none` and the transport has no field to store or send a credential.
Operator/user-supplied keys belong to the BYO-key registry work admitted by
the 2026-10-17 amendment in `docs/decisions/keyless-lanes.md`, not to the
keyless lane table. Nothing in this survey adds or stores any credential.

## Sources checked

Primary sources accessed anonymously during the survey:

- FLM: `https://flm.stonech.at/v1/models` and `/v1/limits`; live chat probes.
- APIsFreeLLM: `https://api.apiaifree.com/v1/models`; live chat probes.
- Pollinations: `https://text.pollinations.ai/models`, the Classic API docs
  (`pollinations/pollinations` `APIDOCS.md`), and live paced probes on
  `/v1/chat/completions`.
- Kilo Gateway: `https://ai-gateway.kilo.ai/api/v1/models` and the Kilo
  gateway docs; live anonymous probes on both the new and legacy hosts.
- Free.ai: `https://api.free.ai/v1/models` and the free.ai API docs.
- Community corroboration (models.dev and public free-LLM trackers) was used
  only to flag candidates; it never replaced a live probe.

Raw request/response artifacts and per-lane ledgers are kept with the local
run records under `devdocs/plans/keyless-lanes/` (gitignored) rather than
committed to the public tree.
