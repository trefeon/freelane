# REPO-MAP — full structure guide

Where everything lives and how a request flows. Commands live in `AGENTS.md` §3
(not repeated here); decisions in `docs/decisions/`; upstream surface, wire
order, pin procedure and port ledger in `docs/UPSTREAM.md`. All paths
repo-relative, verified against main.

## What this is

Go 1.26 gateway (`backend/`) translating OpenAI-compatible (`/v1/chat/completions`,
`/v1/responses`, `/v1/models`) and Anthropic (`/v1/messages`)
surfaces onto OpenAI-shaped **keyless lanes** (ADR `keyless-lanes.md`; the
built-in table registers the Kilo Gateway), plus a Svelte 5 dashboard
(`frontend/`) embedded via `go:embed` and served at `/admin`.
Health probe: `GET /healthz` → 200.
Chat-only by design: `POST /v1/embeddings` answers `400 unsupported_endpoint`.

**Lane-only.** The pooled Freebuff transport was excised wholesale
(2026-10-16, `docs/decisions/freebuff-removal.md`): there are no accounts, no
tokens, no sessions and no runs. A request is served by the lane its model id
names — after `lanes.ResolveModel` strips the client's effort/context suffix —
and an id no lane owns is `404 model_not_found`. `API_KEYS` gates `/v1`
access (401 otherwise); `MODELS_ALLOW` gates lanes too.

## Backend (`backend/`)

Boot: `cmd/freelane/main.go` → `cli.Serve` (`internal/cli/cli_serve.go`:
config load + DB overlay → store open → builtin lane table (`lanes.Builtins`)
→ HTTP serve).
Codegen tools: `cmd/openapi-emit` (dashboard `openapi.json`).

Request layers, top-down: `server` → `lanewire` → the lane's origin. There is
no intermediate state layer anymore: no pool, no session, no run (ADR
`freebuff-removal.md`). Dependency layering is enforced by
`TestBackendDependencyMatrix` in `backend/internal/archtest/arch_test.go`.

| Package | Purpose — key files, owned state |
|---|---|
| `config` | Load/validate; `config.go` struct, `keycatalog.go` dashboard catalog + defaults, `config_load.go` dotenv→JSON→env→DB-overlay chain, `settings_overlay.go` overlay rows |
| `server` | HTTP surface: `server_init.go` (`New`, options), `Handler` in `server_routes.go`; chat entry `openai.go`; lane dispatch core `engine.go` (`chatCore`) + `lane.go` (laneChat, refusal mapping); Anthropic layer `anthropic*.go`; Responses layer `responses*.go`; models catalog `models.go` (`laneEntries`, lane rows, Codex shape); `health.go` (`/healthz`, `/metrics`) |
| `convert` | Pure OpenAI normalization (`convert.go`, `convert_request.go`), tool-name translation (`NewToolMapper` / `ToolMapper.ToUpstream` in `toolmap_request.go`, rules in `docs/decisions/tool-name-translation.md`), OMP floor-only wire (`floorOnlyOMP` in `tools_floor.go`, wired through the convert pipeline `ir_pipeline.go`) + response arg reshape (`tools_reshape.go`), per-model reasoning ladder facts (`effort.go`) |
| `lanes` | Keyless lane table + model-id resolver (ADR `keyless-lanes.md`): `Lane`, `ModelDef`, `Registry`, `LaneOf` with strict alias-first precedence, `ResolveModel` + the shared suffix tables `validateModel` refuses against (`resolve.go`, `registry.go`). Leaf, stdlib only; the built-in table (`builtin.go`) registers the Kilo Gateway lane (`kilo.go`) |
| `lanewire` | Per-lane transport (ADR `keyless-lanes.md`): header assembly (never an `Authorization`), request build + model rewrite, `Classify` refusal taxonomy, SSE first-frame guard, `testmock` |
| `telemetry` | Logging + secret hygiene: `NewLogger`, `RedactSecrets`, `RedactHeaders` (`telemetry.go`) |
| `ratelimit` | Client-side per-IP limiting: `New`, `Limiter.Allow` (`limiter.go`) |
| `reasoningcache` | Reasoning LRU/TTL: `New`, `CanonicalToolKey` (`cache.go`) |
| `notify` | Webhook sender: `New`, `Sender`, `Event`, `RedactURL` (`notify.go`) |
| `logring` | Bounded in-memory log ring: `NewHandler`, `Ring` (`logring.go`) |
| `phasetiming` | Per-request phase timers: `New`, `WithContext`, `FromContext`, `Phases.Since` (`phasetiming.go`) |
| `updatecheck` | Release-version checks: `New`, `UpdateAvailable`, `CompareVersions` (`updatecheck.go`) |
| `store` | History backend (ADR-0016): SQLite schema/migrations, settings overlay, request/log history |
| `attrib` | Shared commit-attribution strip (stdlib-only leaf) |
| `tokenestimate` | Local token estimation codec (`o200k_base`) for `/v1/messages/count_tokens` |
| `testutil` | Test doubles: `MockLane` (scriptable keyless-lane upstream), env scrubbing |
| `archtest` | Layering enforcement: `TestBackendDependencyMatrix` (`arch_test.go`) |
| `admin` | `/admin` surface (`config`/`dashboard`/`ratelimit`/`store` cells): auth, settings/env editors, logs, pages, restart, playground |
| `dashboard` | Embedded admin UI shell: view models, history queries, usage ring, logs console, `data/openapi.json`, committed bundle `dist/` (CI freshness-diffed) |
| `cli` | Serve/boot wiring (`Serve` in `cli_serve.go`) + subcommands: `doctor/`, `port/`, `service/`, `setup/`, `update/` |

### Chat path, end to end

`POST /v1/chat/completions` (`server/openai.go`, served via `Server.Handler`)
→ sanitize (convert) → `chatCore` (`server/engine.go`: API_KEYS 401 gate,
model resolution + `MODELS_ALLOW`, lane lookup) → `laneChat`
(`server/lane.go`) → `lanewire.Client.ChatCompletions` (forced `stream:true`,
no `Authorization`) → the lane's OpenAI-shaped origin → the surface relay
translates the SSE stream back to the client's wire. A refusal maps through
`lanewire.Classify`'s taxonomy (`writeLaneError`): throttled → 429 with the
lane's backoff, credential demand → 502 (`lane_credential_required`), region
→ 403, else → 502 `lane_error`. An id no lane owns never leaves the process:
`404 model_not_found`.

## Frontend (`frontend/`)

Svelte 5 + Tailwind 4 SPA (`src/App.svelte`, hash+path routing via
: `src/lib/nav.js`: overview/tokens(Accounts)/plans(Models)/activity(Logs)/
ads/settings + hidden `devtools`/`review` views). API: `src/lib/api/paths.js`
(endpoint map), `client.js` (fetch helpers, `fb_csrf` double-submit,
401→session-expired latch in `stores/session.js`). Polling: refcounted
`stores/query.js` (FULL_EVERY_POLLS=30/5min, visibility-aware) +
`stores/tokens.js` (10s hot `?view=live` merge) + SSE
`/admin/api/events` (`utils/events.js`, polling fallback). ~40 components
in `src/lib/components/` (TokenCard/Table/Drawer, Maturity/Allowances,
LiveConsole, SessionSpawn, BatchTest, …); utils in `src/lib/utils/`.
Types: `src/lib/api/openapi.d.ts` (generated — see `cmd/openapi-emit`).

Note (Freebuff-removal S3): the SPA is deliberately untouched — some views
(tokens/accounts, plans, ads) still render rows whose admin endpoints were
removed with the pooled side, so those pages degrade against a 404. The
committed `dist/` bundle was NOT rebuilt; `src/lib/api/openapi.d.ts` was
regenerated from the surviving manifest.

## Reverse (`reverse/`)

Single reverse-engineering context (gitignored vendor clone stays out; no bundle
committed): `cli/` (CLI method + reference notes), `mitm/` (traffic-capture
method), `decompile/` (binary-carve method), `re-kit/` (pinned findings),
`rig/` (lab rig: repro/probes/smoke). Sibling pointers: `docs/UPSTREAM.md`
(surface + wire order), `docs/TIERS.md`, `docs/EGRESS.md`,
`docs/UPSTREAM-CARVE.md` (carve method narrative), `docs/VERSION-CHECK.md`.

## Scripts, workflows, root

| Path | Job |
|---|---|
| (removed) drift/parity scripts | `check-upstream.sh`, `review-wire-drift.sh`, `drift-tui.sh`, `sync-upstream.sh`, `repin-all.sh`, `watch-freebuff-release.sh`, `deploy-auto-repin.sh`, `vendor-version.txt`, `wire-baseline.tsv` — deleted 2026-10-16 with the Freebuff-removal workstream (`docs/decisions/freebuff-removal.md`) |
| `scripts/install.sh` / `install.ps1` (+`install.cmd` shim) | Install + service helpers (still carry the pooled-era `AUTH_TOKENS` step — stale, flagged for a follow-up slice; `docs/decisions/freebuff-removal.md`) |
| `.github/workflows/ci.yml` | `changes` + `test` + `frontend` (build + dist freshness) + `lint` jobs, path-filtered |
| `e2e.yml` / `dependency-review.yml` | SPA e2e (main/tags/dispatch), dependency review |
| `release.yml` | `v*` tags → shared verify → GoReleaser + SLSA → GHCR |
| `Taskfile.yml` | Canonical runner (`verify`, `test:fast`, `test:lanes/server/e2e`) |
| `Dockerfile`, `docker-compose.yml` | Multi-stage build (`VERSION` ldflag), `db_data` volume + bind |
| `.env.example` | Knob documentation (placeholders only; real keys never tracked) |

## State: where each datum lives

Env defaults < JSON < `.env` < DB overlay < process env (precedence), moving
toward unified-store (mem-authoritative, DB-persisted, `.env`-seed-only) —
see `docs/decisions/data-architecture.md` (unified-store addendum). Runtime DB:
`DB_PATH` else `./data/freelane.db`; prod volume `db_data`
(`/var/lib/docker/volumes/freelane_db_data/_data`, root-owned —
online snapshots via `sqlite3 .backup`, host reads only after clean stop
checkpoints WAL). Timeouts/knobs propagate dotenv → static → live → SSE
hash → store refresh (any `.env` knob must walk the whole chain).
