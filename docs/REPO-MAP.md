# REPO-MAP — full structure guide

Where everything lives and how a request flows. Commands live in `AGENTS.md`
§3 (not repeated here); decisions in `docs/decisions/`; lane operations in
`docs/LANES.md`; the dated upstream survey in `docs/FREE-ENDPOINTS.md`. All
paths repo-relative, verified against the keyless-only tree (removal slices
S1–S5 landed). The shipped gateway is `backend/` + `frontend/`; the
in-progress rewrite tree is `app/` (below).

## What this is

Go 1.26 gateway (`backend/`) serving **keyless upstream lanes** through
OpenAI-compatible (`/v1/chat/completions`, `/v1/responses`, `/v1/models`,
+ retrieve) and Anthropic (`/v1/messages`, `/v1/messages/count_tokens`)
surfaces, plus a Svelte 5 dashboard (`frontend/`) embedded via `go:embed`
and served at `/admin`. Health probe: `GET /healthz` → 200. Chat-only by
design: `POST /v1/embeddings` answers `400 unsupported_endpoint`.

This tree is **M1** of the project roadmap (`docs/ROADMAP.md`): free models
over keyless lanes. The freeflow relay layer (M2 — relay users can borrow)
and the tréfeon payment gateway (M3) are planned milestones, not present
here.

**One transport.** A request is served by the lane its model id names
(`backend/internal/lanes`) through the lane transport
(`backend/internal/lanewire`) — or it is refused. There is no pool, no
session admission, no run, no credential: the account-authenticated side was
excised (removal ADR under `docs/decisions/`, 2026-10-16). Nothing in this
tree may reintroduce one.

## Backend (`backend/`)

Boot: `cmd/freelane/main.go` → `cli.Serve` (`internal/cli/cli_serve.go`:
config load + settings overlay → store open → `lanes.Builtins()` lane table →
`server.New` → HTTP serve, graceful drain). Codegen: `cmd/openapi-emit`
(admin `openapi.json` from `dashboard.AdminAPIPaths` + the manifest).

Request layers, top-down: `server` → `lanes` (facts) + `lanewire`
(transport) → `convert` (normalization). Dependency layering is enforced by
`TestBackendDependencyMatrix` in `backend/internal/archtest/arch_test.go` —
an allowlist; an unknown edge fails loudly.

| Package | Purpose — key files, owned state |
|---|---|
| `lanes` | The keyless lane table (ADR `keyless-lanes.md`): `Lane`, `ModelDef`, `Registry`, `LaneOf` with strict alias-first precedence; `builtin.go` registers the shipped lanes (`kilo.go` = Kilo Gateway, `ovh.go` = OVHcloud AI Endpoints, `flm.go` = FLM, `apiaifree.go` = APIsFreeLLM, `pollinations.go` = Pollinations Classic); `resolve.go` owns `ResolveModel` (strips `:`/`()` effort tags and `[1m]`/`[200k]` markers before any lookup). **Leaf, stdlib only** — it owns facts and knows nothing about the wire or the server. |
| `lanewire` | Per-lane transport: `Client` (header assembly — never an `Authorization`; redirect downgrade refusal), `New` (rejects a static `Authorization` header), `ChatCompletions` (request build + model rewrite to the lane's own upstream id), `Classify` + typed `*lanewire.Error` (the refusal taxonomy), the SSE first-frame guard, `testmock` (mock lane server). |
| `convert` | Pure client-body normalization: `convert.go`/`convert_request.go` (request sanitize), the request IR (`ir_*.go` — Decode → Own → Emit with legalization diagnostics), SSE chunk handling (`sse.go`, `sse_typed.go` — `SanitizeChunkMapped` returns bytes + the decoded map so each relay decodes once), effort ladders (`effort.go`), wire-name legalization/restore (`toolmap_request.go`, `ir_legalize.go`), schema normalization (`schemacache_store.go`), XML tool-call extraction (`accumulator.go`, `sse_typed.go`), accumulator, response-side helpers. Every surface reuses this layer end to end; stdlib-only since the S2 removal slice. |
| `server` | The HTTP surface. `server_routes.go` (`Handler`: route table, request-id mint + access log, outermost per-IP rate limit, CORS, gzip); `server_init.go` (`New`, `WithLanes`/`WithHistory`/`WithVersion`); `openai.go` + `openai_stream.go` + `openai_chunk_pipeline.go` (chat completions, JSON + SSE relay, embeddings refusal); `responses.go` + `responses_stream.go`; `anthropic.go` + `anthropic_count.go`/`anthropic_json.go`/`anthropic_stream.go`/`anthropic_errors.go`; `models.go` (`/v1/models` list + retrieve, `MODELS_ALLOW` gate, Codex strict envelope for `client_version` probes, `defaultModel`); `lane.go` (lane dispatch: `forceStreaming`, refusal → client status mapping, `X-Freelane-Served-Model`); `engine.go`/`engine_sse.go` (the shared normalize→lane→relay core `chatCore` + keepalive); `middleware_auth.go` (`requireAuth`, Bearer/`x-api-key`), `middleware_cors.go`, `middleware_logs.go`; `health.go` (`/healthz`, `/metrics`); `strict_tools.go`, `surface.go`, `error_taxonomy.go`, `usage_record.go`. |
| `admin` | The `/admin` surface moved out of `server`: `RegisterAdminRoutes` mounts every `dashboard.AdminRoutes` row with its auth level (`none`/`dashboard`/`sensitive`/`adminToken`) and the CSRF gate on mutating rows; `admin_env.go` (raw `.env` view), `admin_settings.go`/`admin_dualwrite.go` (settings overlay writes), `admin_pages.go`, `admin_auth.go`, `restart.go`. |
| `dashboard` | View models + the admin contract: `admin_manifest.json` (the single enumeration of admin routes, embedded; SPA map parity-checked), `data/openapi.json` (emitted by `cmd/openapi-emit`; regen via `go generate ./backend/internal/dashboard/`), `admin_wire.go` (`AdminAPIPaths`), logs/traces/usage/rollup renderers, SSE events, committed `dist/` bundle. |
| `config` | Load/validate; `config.go` struct + `config_keys.go` raw JSON shape; `keycatalog.go` (the dashboard settings-form catalog + defaults); `config_load.go` (dotenv → static → live → SSE hash → store refresh chain; settings overlay at `settings_overlay.go`). A knob absent from the catalog is honored by the loader but invisible in the dashboard. |
| `store` | Dashboard backend (one pure-Go SQLite file, schema v5): log entries, request records, page state, the settings overlay (including secrets — file mode 0600), plus legacy pooled-era tables kept until the DB-disposition decision. `DB_PATH` (default `./data/freelane.db`). Leaf by construction. |
| `cli` | Serve/boot wiring (`cli_serve.go`, incl. the first-boot env→DB overlay import) + subcommands: `doctor/` (env + config + DB path checks), `port/`, `service/` (install/uninstall/status), `setup/` (client config helper), `update/` (self-update). |
| `archtest` | `TestBackendDependencyMatrix` + `TestKnownForbiddenEdges`: the layer allowlist. |
| `logring` | Bounded in-memory log ring feeding the dashboard log viewer + `/metrics` counters. |
| `phasetiming` | Per-request phase timers (context-carried; records upstream TTFB and total). |
| `ratelimit` | Client-side per-IP token bucket (`New`, `Limiter.Allow`). |
| `reasoningcache` | Reasoning LRU/TTL keyed by canonical tool key. |
| `telemetry` | Logging construction + secret hygiene (`RedactSecrets`, `RedactHeaders`). |
| `testutil` | Test helpers: env scrubbing, `MockLane` (mock lane server), poll helpers. |
| `tokenestimate` | Token estimator used by `count_tokens`. |
| `updatecheck` | Release-version checks for the dashboard badge. |

### Chat path, end to end

`POST /v1/chat/completions` (`server/openai.go`, served via `Server.Handler`)
→ wrapper (request id, rate limit, access line) → `requireAuth` (401
`invalid_api_key` only when `API_KEYS` is set) → handler: body caps + JSON
validation, `lanes.ResolveModel` on the requested id, `modelAllowed`
(404 `model_not_found` when no lane owns it; 400 `model_unavailable` when
`MODELS_ALLOW` excludes a served id) → `convert.NormalizeRequestMappedOpts`
→ `chatCore` (`engine.go`) → `lanes.LaneOf` resolves the lane + model →
`laneChat` (`lane.go`): `forceStreaming` (the relay always drains an SSE
body, so the lane is always asked with `stream:true`) → `lanewire`
`ChatCompletions` (model rewritten to the lane's own upstream id, no
credential header) → the endpoint's relay rewrites each frame into the
client's wire format (`openai_stream.go` / `responses_stream.go` /
`anthropic_stream.go`), with SSE keepalives on write silence → usage record
+ chat trace line. A refusal is classified once (`lanewire.Classify`) and
mapped to the client's status (`lane.go:writeLaneError`).

`POST /v1/messages` converts the Anthropic request to chat params first
(`anthropic.go`); `POST /v1/responses` runs its own event stream. All three
share `chatCore`, `forceStreaming` and the relay plumbing.

## Rewrite tree (`app/`)

The clean rewrite lives under `app/` and is **not** the release binary:
`Dockerfile`, `.goreleaser.yml`, and the Taskfile build `backend/`. Landed M0
slices cover the provider/channel framework and the normalization/relay core;
lane config, store, auth, and SaaS modules are still to come.

| Package | Purpose |
|---|---|
| `app/cmd/freelane` | rewrite server frame; currently serves an empty lane registry |
| `app/internal/gateway` | `Server`/`Handler` frame, body-shape sniff/synthesis, relay core + JSON/SSE legs, effort/classification, conformance harnesses for aider/goose/qwen/roo |
| `app/internal/convert` | ported normalization IR, tool-name mapping, SSE/XML accumulator helpers, effort ladders |
| `app/internal/providers` | dsh aggregate provider registry (`registry.json`), catalog, wire |
| `app/internal/channels` | account-framework records, state, store (ported from channel-pack; attribution in `app/NOTICE.md`) |
| `app/internal/testutil` | `MockLane` test helper |

Run its tests directly with `go test ./app/...`; the Taskfile `verify` tiers
do not include it yet.

## Frontend (`frontend/`)

Svelte 5 + Tailwind 4 SPA (`src/App.svelte`, hash+path routing): overview,
models, activity (logs/metrics/traces), settings, playground — the page set
lives in `src/lib/nav.js`, which also redirects the retired page ids. API:
`src/lib/api/paths.js`
(endpoint map, parity-checked against `admin_manifest.json`), `client.js`
(fetch helpers, `fl_csrf` double-submit, 401 → session-expired latch).
Polling stores + SSE `/admin/api/events` (polling fallback). Types:
`src/lib/api/openapi.d.ts` (generated; see `cmd/openapi-emit`). The built
bundle is committed at `backend/internal/dashboard/dist/`; verify freshness
before merge (second build produces zero diff).

## Commands and codegen (`backend/cmd/`)

| Path | Job |
|---|---|
| `cmd/freelane` | serve entry: `-config`, `-v`, `-version`, `-doctor` |
| `cmd/freelane-ops` | operator one-offs: `-setup`, `-update`, `-install-service`, `-uninstall-service`, `-service-status`, `-version` |
| `cmd/openapi-emit` | emits the admin `openapi.json` from the manifest + `AdminAPIPaths`; fails on any mismatch (regen: `go generate ./backend/internal/dashboard/`) |

## Scripts, automation, root

| Path | Job |
|---|---|
| `scripts/install.sh` / `install.ps1` (+ `install.cmd` shim) | Install helpers (release binary or Docker Compose, write `.env` from `.env.example`, print next steps; no service or client-config install) |
| `scripts/backup-state.sh` / `verify-state.sh` | The update gate: hot-backup of the live DB; post-recreate verification (healthz, wrong-token 401, strict no-op boot, manifest counts) |
| `scripts/collect-debug.sh` | Debug bundle (docker logs + healthz + dashboard exports) |
| `scripts/chat-tools-probe.py` | Proxy-side chat + tool-call round-trip probe (stdlib only; needs the gateway running) |
| `examples/harnesses/` | Reference provider configs for ten agentic clients (aider, Cline, Codex, Continue, Goose, Kilo Code, OpenCode, Pi, Qwen Code, Roo; placeholder keys) |
| (removed) `.github/workflows/` | GitHub Actions removed 2026-10-16 (`docs/decisions/local-ci.md`); the gate is local (`docs/CI.md`) |
| `Taskfile.yml` / `Makefile` | Canonical runner (`verify:quick`, `verify`, `verify:full`, `test:fast`, `test:lanes`, `test:server`, `test:e2e`) and its thin mirror |
| `Dockerfile`, `docker-compose.yml`, `Caddyfile` | Multi-stage build (`VERSION` ldflag); `db_data` volume + bind; optional TLS front |
| `.env.example`, `.env.full-example`, `.env.minimal` | Knob documentation (placeholders only — real keys never tracked) |

## Pending work (do not treat as shipped)

- **DB disposition** — the legacy pooled-era tables stay in the schema until
  the DB-disposition decision drops or migrates them.
- **`app/` rewrite** — M0 in progress; lane config, store, auth, and the
  release cutover are not landed. `backend/` remains the shipped gateway.

## State: where each datum lives

Env defaults < JSON `-config` < `.env` < DB settings overlay (dashboard-saved)
< process env (precedence), seeded toward unified-store (mem-authoritative,
DB-persisted, `.env`-seed-only) — see `docs/decisions/data-architecture.md`
(unified-store addendum). Runtime DB: `DB_PATH` else `./data/freelane.db`;
mode 0600 while copied (it holds overlay secrets). Any `.env` knob must
propagate dotenv → static → live → SSE hash → store refresh.
