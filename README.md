# freelane

Keyless free-AI gateway and free LLM router with **no account, no sign-up and no API key**: it serves
models from **keyless upstream lanes** — anonymous, credential-free upstreams
— through OpenAI-compatible (`/v1/chat/completions`, `/v1/responses`,
`/v1/models`), Anthropic-compatible (`POST /v1/messages`,
`POST /v1/messages/count_tokens`) surfaces, plus an embedded dashboard at
`/admin`. (Runnable artifacts — module, binary, compose service, image — are
all `freelane`.)

It is **M1** of the freelane project — the free-models milestone. The roadmap
(`docs/ROADMAP.md`) covers what comes later: the freeflow relay layer users
can borrow, and payments through the tréfeon payment gateway.

## What it is

- **Keyless gateway, not a model host.** A client sends a model id; the id
  resolves to the lane that owns it (`kilo/<upstream-id>` namespacing) and the
  lane transport speaks that upstream's wire, then relays the answer back in
  the client's own wire shape. One transport, one catalog — there is no other
  route. Request layers: `server` → `lanes`/`lanewire`
  (`backend/internal/archtest/arch_test.go` enforces the layering).
- **No credential anywhere on the path.** A lane declares `Auth: none`; the
  transport has no field a credential could be stored in and refuses a static
  `Authorization` header. `API_KEYS` is an *optional* gate on *your own*
  clients: when set, only requests bearing one of those keys are served
  (`401 invalid_api_key` otherwise); empty means open.
- **Catalog = the lane table** (`backend/internal/lanes`). `GET /v1/models`
  renders exactly what is served, including the measured spec-lock numbers
  (context the model demonstrably recalled, output cap the provider accepts,
  tool/vision/effort support) — never a guessed entitlement. A model no lane
  owns is `404 model_not_found`; `GET /v1/models/{id}` resolves any listed id.
- **Dashboard** at `/admin` (Svelte 5 SPA, `frontend/`; the committed bundle
  `backend/internal/dashboard/dist/` is what the binary serves). Health probe:
  `GET /healthz` → 200 (`{status, uptime_seconds, models, lanes}`), and
  `GET /metrics` exports Prometheus text (uptime, catalog/lane counts, local
  rate-limit rejections, log-ring counters). Both are unauthenticated by
  design.

A clean rewrite is in progress under `app/` (M0 in progress: provider/
channel framework, normalization/relay core, and conformance harnesses have
landed; lane config, store, and auth are still to come). It is not wired
into the release binary yet; `backend/` remains the shipped gateway. See
`docs/REPO-MAP.md`.

## Roadmap

freelane is the free-AI gateway. Today that means keyless free models
(**M1**, partially shipped — five keyless lanes serve the measured catalog;
more lanes land one per iteration). Next milestones, planned and **not
implemented in this tree**:

- **M2 — free AI gateway + relay.** Adopting the sibling **freeflow**
  project: a relay layer where users can **borrow relay** capacity.
- **M3 — payments.** Adopting the tréfeon payment gateway (**pg** — not
  complete yet) for paid capacity on top of the free tier.

`docs/ROADMAP.md` is the canonical statement of each milestone's state.

## Quickstart

```sh
cp .env.example .env   # then edit: ADMIN_TOKEN, LISTEN_ADDR, ...
task build             # frontend bundle + gateway binary (bin/freelane)
task dev               # go run ./backend/cmd/freelane
```

`task` targets are defined in `Taskfile.yml` (a `Makefile` mirror exists).
With plain Go: `go build ./backend/...` — the gateway main package is
`backend/cmd/freelane`; operator one-offs (`-setup`, `-update`,
`-install-service`) live in `backend/cmd/freelane-ops`.

Run from GHCR (release image, no local build):

```sh
cp .env.example .env   # then edit: ADMIN_TOKEN, LISTEN_ADDR, ...
VERSION=<release-tag> docker compose pull
VERSION=<release-tag> docker compose up -d
```

Pin `VERSION` to a release tag — **never run a bare `docker compose up`**, a
`VERSION`-less up interpolates the stale `:latest` image
(`image: ghcr.io/trefeon/freelane:${VERSION:-latest}` in
`docker-compose.yml`). Or build locally: `docker compose up -d --build`.

Then:

- `GET http://localhost:3457/healthz` → 200
- `GET http://localhost:3457/v1/models` → the served lane catalog
  (needs your `API_KEYS` key only when you set `API_KEYS`)
- `http://localhost:3457/admin` → dashboard (login gate, factory password
  `123456` — rotate it before exposing the port)

Defaults that matter (`.env.example`): `LISTEN_ADDR=127.0.0.1:3457` is
loopback-only; compose overrides it to `:3457` inside the container and maps
`3457:3457` — `/healthz` and `/metrics` are deliberately unauthenticated, so
bind `127.0.0.1:3457:3457` on the host if you don't want them public. Per-IP
rate limiting is off by default (`RATE_LIMIT_PER_IP=0`; set it and
`RATE_LIMIT_BURST` to enable). Optional TLS front:
`docker compose --profile https up -d` (Caddy, `DOMAIN=` for Let's Encrypt).

A first request (pick an id from `/v1/models`; `kilo/<id>` is the canonical
form):

```sh
curl http://127.0.0.1:3457/v1/chat/completions \
  -H 'Content-Type: application/json' \
  -d '{"model":"kilo/<model-id-from-/v1/models>","messages":[{"role":"user","content":"hi"}]}'
```

## Models and lanes

- Every served id is a registered lane model. The canonical client id is
  `<lane>/<upstream-id>` (e.g. `kilo/nvidia/nemotron-3.5-lightning:free`); a lane may
  also publish a short alias, and a bare upstream id resolves while exactly
  one lane owns it. Two lanes may legitimately carry the same upstream model,
  so the namespaced id is canonical.
- Reasoning-effort suffixes the client appends (`:high`, `(max)`) and Claude
  Code's `[1m]` context marker are stripped before lookup; a lane model id
  that the gateway's own resolver would rewrite is refused at registration.
- `MODELS_ALLOW` gates lanes too: with it set, only the listed ids are
  advertised and served (404 `model_not_found` for ids no lane owns, 400
  `model_unavailable` for a known id outside the allowlist).
- A lane is an **alternative, never a fallback**: the gateway never
  re-routes a turn to another model or transport. A refusal surfaces with
  the status that is actually true (below).
- Ship state: five lanes — **Kilo Gateway**, **OVHcloud AI Endpoints**,
  **FLM**, **APIsFreeLLM**, and **Pollinations Classic** — registered by
  `lanes.Builtins()` on the boot path
  (`backend/internal/lanes/{kilo,ovh,flm,apiaifree,pollinations}.go`). Adding
  a lane — and the spec-lock probe doctrine every number in the table must
  pass — is in **`docs/LANES.md`**; the dated upstream research is in
  **`docs/FREE-ENDPOINTS.md`**; per-lane evidence ledgers live in the local
  dev trail (`devdocs/plans/keyless-lanes/<lane>.md`).

Lane refusals as the client sees them (`lanewire.Classify`):

| Client sees | Meaning |
|---|---|
| `429` + the lane's own `Retry-After` (clamped to 5m) | the lane is throttled — the normal state of a free lane (a `402` quota wall carrying `Retry-After` maps here too) |
| `502 lane_credential_required` | the lane started demanding a credential; the fault is the gateway's keyless invariant, not your request |
| `403 region_blocked` | the lane refuses this region |
| `400 content_filtered` | the lane's own moderation refused the content |
| `400 model_unavailable` | `MODELS_ALLOW` excludes a known served id, or the lane refused this model's request shape |
| `502 lane_error` | upstream 5xx, transport failure, an error frame inside a 200 stream, or an unclassified upstream 4xx — no content was produced; retry |

Direct-only lanes never advise changing your egress: a lane with
`DirectOnly` has no egress choice, so its refusal copy must not claim one.

## Configuration

`.env.example` documents the safe defaults; `.env.full-example` is the
complete reference (every key); `.env.minimal` is the 6-key starter. The
dashboard settings form schema is `GET /admin/api/config/meta`
(`backend/internal/config/keycatalog.go`). Precedence, low to high:
built-in defaults < JSON `-config` < `.env` < DB overlay (dashboard-saved) <
process env.

| Area | Key knobs (defaults) |
|---|---|
| Access | `LISTEN_ADDR=127.0.0.1:3457`, `ADMIN_TOKEN=123456`, `DASHBOARD_ENABLED=true`, `DASHBOARD_REQUIRE_LOGIN=true`, `DEVTOOLS_ENABLED=false`, `ADMIN_FORCE_SECURE_COOKIES=false`, `CORS_ALLOWED_ORIGIN=*`, `HTTP_READ_TIMEOUT=60s` (restart-only) |
| Client auth / limits | `API_KEYS` (empty = open), `RATE_LIMIT_PER_IP=0`, `RATE_LIMIT_BURST=0` (0 = 2× the rate) |
| Catalog | `MODELS_ALLOW` (empty = all served ids) |
| Translation | `COMPRESS_PROMPT=false`, `CACHE_CONTROL_INJECTION=true`, `REASONING_IN_CONTENT=""` (empty = off; a word becomes the `<tag>`) |
| Observability | `LOG_LEVEL=debug` (catalog default; `.env.example` ships `info`), `LOG_FORMAT=text`, `LOG_ACCESS=true`, `LOG_FILE=""` (restart-only) |
| Store | `DB_PATH` (SQLite file; default `./data/freelane.db`, mode 0600 — it holds settings-overlay secrets) |

First boot imports the effective config into the dashboard DB as `config:`
overlay rows plus a `config:migrated_env_v1` marker — later boots are no-ops
via the marker, and explicit process env still wins at runtime. Any `.env`
knob must propagate dotenv → static → live → SSE hash → store refresh.

## Client compatibility

Point any OpenAI- or Anthropic-shaped agentic client at the gateway as a
custom provider. The table is the short form (the contract, not a set of
maintained recipes):

| Client | Base URL | Auth | Notes |
|---|---|---|---|
| OMP / pi (OpenAI) | `http://HOST:3457/v1` | `Authorization: Bearer <key-or-any>` | proxy key only when `API_KEYS` is set |
| OMP / pi (Anthropic) | `http://HOST:3457` (no `/v1`) | `x-api-key: <key-or-any>` | SDK appends `/v1/messages` |
| claude-code | `ANTHROPIC_BASE_URL=http://HOST:3457` | `ANTHROPIC_API_KEY=<key-or-any>` | |
| codex | `base_url=http://HOST:3457/v1` in `config.toml` | `env_key` → proxy key | `wire_api="responses"`; a Codex `client_version` probe gets the strict model envelope |
| opencode | `provider.<id>.options{baseURL,apiKey}` | options or env | |
| Continue / aider | via `freelane-ops -setup` | — | the helper detects installed clients and offers to write the config (with a backup) |

Rules that hold for every client: OpenAI `baseUrl` includes `/v1`, Anthropic
does not; `model` is any served id (`MODELS_ALLOW` for the operator).
`POST /v1/embeddings` answers `400 unsupported_endpoint` by design — this
gateway serves chat completions only.

Copy-ready provider configs for aider, Cline, Codex, Continue, Goose, Kilo
Code, OpenCode, Pi, Qwen Code, and Roo live in `examples/harnesses/`
(placeholder keys only).

## Dashboard

An embedded Svelte 5 SPA at `/admin`: login, overview, the model catalog,
an Activity view (logs console with history/rollup/export and import,
metrics, traces), the settings/config overlay editor (form schema from
`/admin/api/config/meta`), and a playground. Retired pooled-era page ids
redirect to these views (`frontend/src/lib/nav.js`). Live updates ride SSE
(`GET /admin/api/events`, polling fallback); per-page UI snapshots persist
server-side (`GET`/`PUT /admin/api/pages/{id}`).

The admin HTTP surface is one table — `admin_manifest.json`, embedded and
parsed by `backend/internal/dashboard` — and the SPA endpoint map is checked
against it by a parity test, so a route cannot exist on one side only.

Auth: `ADMIN_TOKEN` (factory default `123456` — a startup warning prompts
rotation). Leave empty only on loopback-only single-user installs. Set
`DASHBOARD_ENABLED=false` to disable all `/admin` routes (404, headless).

## Deploy and update

- Image: `ghcr.io/trefeon/freelane:${VERSION:-latest}`; stable tags also
  publish `1.9` / `1` aliases; prerelease tags publish nothing.
- Compose keeps the live DB on the `db_data` volume
  (`DB_PATH=/app/data/freelane.db` under compose); the bind checkout
  (`.:/app/state`) is env/logs/legacy-migration source only.
- Update sequence (read before every recreate): `docker compose stop` →
  `scripts/backup-state.sh` → `VERSION=<tag> docker compose up -d` →
  `ADMIN_TOKEN=… scripts/verify-state.sh` (healthz 200, wrong-token 401,
  strict no-op boot, manifest counts). Never plain-`cp` a live DB trio; stop
  first or use the backup script.
- Service install / self-update / client setup: `freelane-ops`
  (`-install-service`, `-update`, `-setup`).

## Development

Operating guide: **`AGENTS.md`** (commands, lanes, gates — not repeated
here). The short form:

- Protected `main`: branch → PR → recorded local gates → squash merge.
  Conventional Commits. Never commit secrets, `reference/`, `reverse/`, or
  `devdocs/`.
- **No CI service**: GitHub Actions was removed 2026-10-16
  (`docs/decisions/local-ci.md`); the recorded local run is the merge gate
  (see `docs/CI.md`).
- `task verify` is the fast gate (gofmt + vet + build + fast-tier tests +
  frontend check/lint/format); `task test:fast|lanes|server|e2e` are the
  tiers, `task verify:full` (race + e2e + dist freshness) above it.
- Frontend `dist/` is rebuilt (`npm --prefix frontend run build`) and
  committed whenever `frontend/src` changes — verify the bundle is fresh
  before merging.
- Architecture is enforced: `backend/internal/archtest/arch_test.go` is an
  allowlist; an unknown import edge fails loudly.

## Troubleshooting

`bin/freelane -doctor` covers environment + config + DB-path diagnostics.
For wire forensics, raise `LOG_LEVEL` (the log viewer keeps history) and use
`scripts/chat-tools-probe.py` against a running gateway for a chat +
tool-call round-trip check.

| Symptom | Cause → fix |
|---|---|
| `401 invalid_api_key` on `/v1/*` | `API_KEYS` set but client key missing/wrong → send a listed key (`Bearer` or `x-api-key`); empty `API_KEYS` skips client auth |
| `404 model_not_found` | an id no lane owns (or one the resolver rewrote) → list `/v1/models` |
| `400 model_unavailable` | the id is served, but `MODELS_ALLOW` excludes it (or the lane refused the request shape) |
| `429 rate_limit_exceeded` (local) | `RATE_LIMIT_PER_IP` is set and this IP exceeded it → back off; zero upstream traffic was spent |
| `502 lane_credential_required` | the upstream stopped serving keyless models → operator action (the lane is misconfigured), not a client key |
| `403 region_blocked` / `400 content_filtered` | the lane's own region/moderation verdict — a retry or another model, nothing to fix locally |
| `502 lane_error` | upstream 5xx / transport failure / error frame inside a 200 stream — retry; a `429` is the lane's own throttle, respect its backoff |
| `400 unsupported_endpoint` on `/v1/embeddings` | by design — chat completions only |
| Dashboard login loops / cookie loss | scheme mismatch — cookies adapt to the connection protocol (`X-Forwarded-Proto: https` behind a TLS front, or `ADMIN_FORCE_SECURE_COOKIES`) |

## Repo map

Full structure guide: `docs/REPO-MAP.md`. Condensed:

| Path | Job |
|---|---|
| `backend/cmd/freelane` | gateway entry (`-doctor`, `-version`, `-config`, `-v`) |
| `backend/cmd/freelane-ops` | operator one-offs (`-setup`, `-update`, `-install-service`, `-service-status`, `-version`) |
| `backend/cmd/openapi-emit` | codegen (dashboard `openapi.json` from the admin manifest) |
| `backend/internal/server` | HTTP surface (`server_routes.go`, `openai.go`, `responses.go`, `anthropic*.go`, `lane.go` dispatch, `models.go`) |
| `backend/internal/lanes` | the keyless lane table (leaf package; `kilo.go`, `ovh.go`, `flm.go`, `apiaifree.go`, `pollinations.go` = the five shipped lanes) |
| `backend/internal/lanewire` | per-lane transport (headers, request build, refusal classification, SSE guard) |
| `backend/internal/convert` | client-body normalization (the IR every surface reuses) |
| `backend/internal/store`, `config`, `dashboard` | SQLite (schema v5) + settings overlay; load/validate/catalog; view models + committed `dist/` |
| `frontend/` | Svelte 5 + Tailwind 4 SPA (`src/`, `e2e/`) |
| `app/` | in-progress clean rewrite tree (provider/channel framework, normalization/relay core, conformance harnesses); not the release binary |
| `examples/harnesses/` | copy-ready provider configs for ten agentic clients (placeholder keys only) |
| `scripts/` | install helpers, backup/verify state, `collect-debug.sh`, chat-tools probe |
| `.env.example`, `.env.full-example`, `.env.minimal` | knob docs (placeholders only — real keys never tracked) |
| `Dockerfile`, `docker-compose.yml`, `Caddyfile` | multi-stage build (`VERSION` ldflag); `db_data` volume + bind; optional TLS front |

Docs index: `docs/ROADMAP.md` (the project direction), `docs/REPO-MAP.md`
(structure), `docs/LANES.md` (operators), `docs/FREE-ENDPOINTS.md` (dated
upstream survey), `docs/CI.md` (local gates), `docs/decisions/` (decision
records).

## Security

See [`SECURITY.md`](SECURITY.md) for deployment security defaults and private vulnerability reporting.

## License

See `LICENSE`.
