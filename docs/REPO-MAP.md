# REPO-MAP — full structure guide

Where everything lives and how a request flows. Commands live in `AGENTS.md` §3
(not repeated here); decisions in `docs/decisions/`; upstream surface, wire
order, pin procedure and port ledger in `docs/UPSTREAM.md`. All paths
repo-relative, verified against main.

## What this is

Go 1.26 gateway (`backend/`) translating OpenAI-compatible (`/v1/chat/completions`,
`/v1/responses`, `/v1/models`) and Anthropic (`/v1/messages`)
surfaces to the upstream wire (`https://www.codebuff.com`), plus a Svelte 5
dashboard (`frontend/`) embedded via `go:embed` and served at `/admin`.
Health probe: `GET /healthz` → 200.
Chat-only by design: `POST /v1/embeddings` answers `400 unsupported_endpoint`.

**Pool-only.** `Config.EffectiveMode()` always returns `"pooled"`
(`backend/internal/config/config.go`); `API_KEYS` gates pool access
(401 otherwise). There are no bridge/hybrid/relay paths
(pinned by `TestPooledDefault` in `config_pooled_test.go`).

## Backend (`backend/`)

Boot: `cmd/freelane/main.go` → `cli.Serve` (`internal/cli/cli_serve.go`:
config load + DB overlay → store open → registry + pool + builtin lane table
wiring → HTTP serve).
Codegen tools: `cmd/openapi-emit` (dashboard `openapi.json`),
`cmd/wiregen` (catalog/wirecodes/notices/toolmap emission).

Request layers, top-down: `server` → `pool` → `session`+`runs` → `upstream`
→ `convert`. A registered keyless lane is a SIBLING of that chain, not a
layer in it: `server` → `lanewire` (no pool, no session, no run — ADR
`keyless-lanes.md`). The built-in table registers the Kilo Gateway lane, so a
`kilo/<id>` request fires this branch and an id no lane owns falls through to
the pool path unchanged. Dependency layering is enforced by
`TestBackendDependencyMatrix` in `backend/internal/archtest/arch_test.go`.

| Package | Purpose — key files, owned state |
|---|---|
| `config` | Load/validate; `config.go` struct, `keycatalog.go` dashboard catalog + defaults (`SESSION_CALL_TIMEOUT` default `"30s"`), `config_load.go` dotenv→static→live→SSE→store chain (`US_CONSISTENCY` preset in `consistency.go`: `EffectiveSessionTimezone`, `USConsistencyZone`) |
| `server` | HTTP surface: `server_init.go` (`New`, `SetEgressTracker`), `Handler` in `server_routes.go`; chat entry `openai.go`; acquire→relay core `engine.go` (single-attempt path `engine_attempt.go`); Anthropic layer `anthropic*.go`; dashboard JSON `admin*.go` |
| `pool` | Multi-token front door: `Acquire` (`acquire_route.go`), `AddToken` (`pool.go`); lease lifecycle split out in `lifecycle.go` (`LeaseRelease`, `LeaseAbandon`); routing `acquire_route.go` (smart scan/walk/park vs legacy loop); liveness cadence `pool_lifecycle.go` (`Start`, `maintainLoop`, `sessionPollTick`) with 30s±20% smart-probe cadence; quarantine/cooldown on terminal states |
| `session` | Per-token lifecycle: `NewManager` / `EnsureSessionForModel` (`session_manager.go`), admission (`session_admission.go`, incl. `model_unavailable` fallback + window cache `model_unavailable.go`), poll (`session_poll.go`, purchase arms), `sessions_persist` DB rows |
| `runs` | Per-agent run lifecycle: `NewRunManager` / `NewRunManagerOpts` (`runs.go`: lazy START, retired 6h rotation, FINISH drain) |
| `upstream` | Single-token wire client. `client.go` (transport/TLS/redirect/egress; admission POSTs never transport-retried: `isSessionAdmissionRequest`), `client_chat.go` (request build, `ChatCompletions`), `chat.go` (envelope `injectEnvelope`), `session.go` (admission/poll/DELETE, header consts, streak logic), `session_parse.go`, `classify.go` (`classifyError`, `parseCountryBlock`) + `errors.go` (typed errors), `wirecodes_gen.go` (marker vocab), `notices_gen.go`, `ads.go` + `ads_chat.go`, `auth_login.go` + `auth_github.go`, `login/fingerprint.go`, `tokenhealth.go` (`TokenHealth`, `NoteAdmissionTerminal`), `ratelimit.go`, `availability*.go`, `consistency.go` (ads-device side of `US_CONSISTENCY`), `dump.go`, `catalog.go` |
| `convert` | Pure OpenAI normalization (`convert.go`, `convert_request.go`), tool-name translation (`NewToolMapper` / `ToolMapper.ToUpstream` in `toolmap_request.go`, rules in `docs/decisions/tool-name-translation.md`), OMP floor-only wire (`floorOnlyOMP` in `tools_floor.go`, wired through the convert pipeline `ir_pipeline.go`) + response arg reshape (`tools_reshape.go`) |
| `clicreds` | CLI credential discovery: `DiscoverToken`, `ConfigDir` (`clicreds.go`; `~/.config/manicode/credentials.json`) — see `reverse/cli/` + `docs/UPSTREAM.md` §4 |
| `egress` | Locality rule + probe: `SessionTimezone`, `BoringZone`, `ValidZone`, `CountryTimezone` (`locality.go`); `NewTracker` (`tracker.go`); `Probe`, `NewCache` (`probe.go`) |
| `telemetry` | Logging + secret hygiene: `NewLogger`, `RedactSecrets`, `RedactHeaders` (`telemetry.go`) |
| `tokenhealth` | Admission-visibility probes: `CheckTokenHealth`, `TokenHealth`, `ClassifyEmailDomain`, `MaskEmail` (`tokenhealth.go`; admission feedback lands here via `Client.NoteAdmissionTerminal` in `upstream/tokenhealth.go`) |
| `stealth` | TLS egress fingerprints: `Dialer` (`tls.go`); `DefaultProfile`, `Lookup` (`profiles.go`); `SanitizeHeaders` (`headers.go`) |
| `ratelimit` | Client-side per-IP limiting: `New`, `Limiter.Allow` (`limiter.go`) |
| `reasoningcache` | Reasoning LRU/TTL: `New`, `CanonicalToolKey` (`cache.go`) |
| `notify` | Webhook sender: `New`, `Sender`, `Event`, `RedactURL` (`notify.go`) |
| `logring` | Bounded in-memory log ring: `NewHandler`, `Ring` (`logring.go`) |
| `phasetiming` | Per-request phase timers: `New`, `WithContext`, `FromContext`, `Phases.Since` (`phasetiming.go`) |
| `updatecheck` | Release-version checks: `New`, `UpdateAvailable`, `CompareVersions` (`updatecheck.go`) |
| `archtest` | Layering enforcement: `TestBackendDependencyMatrix` (`arch_test.go`) |
| `registry` | Model→agent mapping (`New` in `registry.go`), upstream TS refresh |
| `modelcat` | Generated picker mirror: `ModelInfo` (`catalog_gen.go`: `Served`, `Tiers`, `Premium`, `PlanRequired`) |
| `wirefacts` | Pinned upstream snapshots (`testdata/wire/`), codegen contract (`wirefacts_gen.go`: `UpstreamSHA`, `VendorVersion`, `LlmProvidersVersion`, `BunVersion`, `WireFiles`, `RegistryPins`) |
| `lanes` | Keyless lane table (ADR `keyless-lanes.md`): `Lane`, `ModelDef`, `Registry`, `LaneOf` with strict alias-first precedence. Leaf, stdlib only; the built-in table (`builtin.go`) registers the Kilo Gateway lane (`kilo.go`) |
| `lanewire` | Per-lane transport (ADR `keyless-lanes.md`): header assembly (never an `Authorization`), request build + model rewrite, `Classify` refusal taxonomy, SSE first-frame guard, `testmock` |
| `dashboard` | View models over pool/registry/upstream (`dashboard_cards.go`), `data/openapi.json`, committed bundle `dist/` (CI freshness-diffed) |
| `cli` | Serve/boot wiring (`Serve` in `cli_serve.go`) + subcommands: `doctor/`, `port/`, `refreshtoken/`, `service/`, `setup/`, `update/`, `validate/` |

### Chat path, end to end

`POST /v1/chat/completions` (`server/openai.go`, served via `Server.Handler`)
→ sanitize → chat core → acquire→relay (`server/engine.go`: API_KEYS 401
gate; `ErrRunInvalid` rotate-and-retry-once; `Pool.LeaseRelease` /
`Pool.LeaseAbandon` in `pool/lifecycle.go`) → `pool` (`Acquire` in
`acquire_route.go`, `Chat` in `pool.go`) → `session`
(`Manager.EnsureSessionForModel`: admission, single-flight, persist) →
`runs` (lazy START via `NewRunManager`) → `upstream` (`Client.ChatCompletions`
+ envelope `injectEnvelope`) → `convert` relay back (`SanitizeChunkMapped`).
Typed sentinels (`upstream/errors.go`, matrix `classifyError` in
`classify.go`): `ErrSessionInvalid`, `ErrRunInvalid`,
`ErrAuthRejected`, `ErrWaitingRoom`.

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
| `scripts/check-upstream.sh` | Canonical parity check (pins vs live clone) |
| `scripts/review-wire-drift.sh` | Single drift classifier: default TSV mode + `--exact` export-level MODEL/PRICE/WIRE JSON report |
| `scripts/drift-tui.sh` | Picker wireframe signal (classify BEFORE refreshing baseline) |
| `scripts/sync-upstream.sh` | Registry sync (6 files + parity + tests) |
| `scripts/repin-all.sh` | Atomic dual-pin bump (pins move together, never alone) |
| `scripts/watch-freebuff-release.sh` | Release poller (infra cron): wakes `upstream-drift.yml` via `repository_dispatch` on wrapper bump |
| `scripts/deploy-auto-repin.sh` | Hands-free path: pin + pull + backup + verify gate (cron; see `docs/DEPLOY-AUTO-REPIN.md`) |
| `scripts/vendor-version.txt` + `wirefacts` snapshots | Dual pins (see upstream doc) |
| `scripts/install.sh` / `install.ps1` (+`install.cmd` shim) | Install + token helpers (pooled-only, no bridge branches) |
| `.github/workflows/ci.yml` | `changes` + `test` + `frontend` (build + dist freshness) + `lint` jobs, path-filtered |
| `e2e.yml` / `dependency-review.yml` | SPA e2e (main/tags/dispatch), dependency review |
| `upstream-drift.yml` | 12h cron: version_gate → drift → registry/port/notices/dashboard PRs, serial, never auto-merge |
| `release.yml` | `v*` tags → shared verify → GoReleaser + SLSA → GHCR |
| `Taskfile.yml` | Canonical runner (`verify`, `test:fast`, `test:pool/server/e2e`) |
| `Dockerfile`, `docker-compose.yml` | Multi-stage build (`VERSION` ldflag), `db_data` volume + bind |
| `.env.example` | Knob documentation (placeholders only; real keys never tracked) |

## State: where each datum lives

Env defaults < JSON < `.env` < DB overlay < process env (precedence), moving
toward unified-store (mem-authoritative, DB-persisted, `.env`-seed-only) —
see `docs/decisions/data-architecture.md` (unified-store addendum). Runtime DB:
`DB_PATH` else `./data/freebuff.db`; prod volume `db_data`
(`/var/lib/docker/volumes/freelane_db_data/_data`, root-owned —
online snapshots via `sqlite3 .backup`, host reads only after clean stop
checkpoints WAL). Timeouts/knobs propagate dotenv → static → live → SSE
hash → store refresh (any `.env` knob must walk the whole chain).
