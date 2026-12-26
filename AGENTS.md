# AGENTS.md — freelane operating guide

Machine-readable rules for agents working in this repo. Human overview lives in
`README.md`; the project's direction in `docs/ROADMAP.md`; structure in
`docs/REPO-MAP.md`; visual grammar in `DESIGN.md`;
architecture decisions in `docs/decisions/`; the local-gate reality in
`docs/CI.md`; lane operations in `docs/LANES.md`; the dated upstream survey in
`docs/FREE-ENDPOINTS.md`; the dev trail (plans, ledgers, machine-local
overrides) in the gitignored `devdocs/` directory.

## 1. Identity

- **The project (owner-set vision, 2026-10-16).** freelane is the free-AI
  gateway: free models with no account and no key — **M1**, the free-models
  milestone, partially shipped in this tree. The roadmap
  (`docs/ROADMAP.md`) adds the sibling projects later: **freeflow**'s free
  AI gateway + relay, where users can **borrow relay** (M2), and the
  tréfeon payment gateway (**pg**, in progress) for payments (M3). Keep
  SHIPPED and PLANNED strictly separate in every doc: never scaffold an
  unimplemented milestone, never describe one in the present tense.
- Go 1.26.9 (`go.mod`) **keyless free-AI gateway**: the models it serves come
  from anonymous, credential-free upstream **lanes**; no account, no sign-up,
  no API key is needed by the client. The pooled account side is excised — the
  decision record is the removal ADR under `docs/decisions/` (2026-10-16,
  keyless-only end state). Do not resurrect it.
- Surfaces: `POST /v1/chat/completions`, `POST /v1/responses`,
  `POST /v1/messages` (+ `/v1/messages/count_tokens`), `GET /v1/models` (+
  retrieve), `GET /healthz`, `GET /metrics`; the embedded Svelte 5 dashboard at
  `/admin` (`frontend/`, served bundle `backend/internal/dashboard/dist`,
  committed by design). `POST /v1/embeddings` answers `400
  unsupported_endpoint` on purpose — this gateway is chat-only.
- A **lane** is a transport, not a mode: `backend/internal/lanes` owns the
  lane facts (base URL, paths, `Auth: none`, per-model measured spec lock,
  aliases), `backend/internal/lanewire` speaks one lane's wire. A model id
  resolves to the lane that owns it (`<lane>/<upstream-id>` canonical) or the
  request is refused — there is no other route and no fallback between
  routes. There is no mode knob to resurrect one.
- Operator gate: `API_KEYS` (optional client auth for `/v1/*`; empty = open)
  and `MODELS_ALLOW` (empty = every served id). Both gate lanes too — an
  allowlist that exempted a transport would be a silent bypass.
- The architecture is pinned by `docs/decisions/keyless-lanes.md`
  (lane-vs-model, id namespacing, alternative-not-fallback, the refusal
  taxonomy); per-lane evidence lives in the ledger
  `devdocs/plans/keyless-lanes/<lane>.md` (local dev trail).

## 2. Topology

- `backend/` — Go gateway (`cmd/`, `internal/`).
  - `cmd/freelane` (serve), `cmd/freelane-ops` (setup/update/service
    one-offs), `cmd/openapi-emit` (admin `openapi.json` codegen).
  - `internal/lanes` — the lane table. **Leaf package, stdlib only**; it also
    owns the model-id resolver (`lanes.ResolveModel` strips effort/context
    suffixes) so registration refusals cannot drift from the resolver.
    `builtin.go` registers the five shipped lanes: `kilo.go`, `ovh.go`,
    `flm.go`, `apiaifree.go`, `pollinations.go`.
  - `internal/lanewire` — per-lane transport: header assembly (never an
    `Authorization`), request build + model rewrite, `Classify` refusal
    taxonomy, SSE first-frame guard, `testmock`.
  - `internal/server` — the HTTP surface: `server_routes.go` (`Handler`,
    access log, CORS, gzip), `openai.go` / `responses.go` / `anthropic*.go`
    (per-protocol handlers + relays), `models.go` (`/v1/models` + retrieve +
    the served-model gate), `lane.go` (dispatch, forced streaming, refusal
    mapping), `engine.go` (the shared normalize→lane→relay core), `health.go`.
  - `internal/admin` — the `/admin` surface (route registration, CSRF, env
    file view, restart), mounted by `server`.
  - `internal/dashboard` — view models, the embedded `admin_manifest.json`
    (the single enumeration of admin routes), `data/openapi.json`, committed
    `dist/`.
  - `internal/convert` — pure client-body normalization (the IR every
    surface reuses end to end).
  - `internal/config` — load/validate; `keycatalog.go` is the operator
    surface (dashboard settings form schema).
  - `internal/store` — the dashboard SQLite store (schema v5: log entries,
    request records, page state, the settings overlay; mode 0600).
  - `internal/cli` — serve/boot wiring (`cli_serve.go`, first-boot env→overlay
    import) and operator subcommands (`doctor`, `port`, `service`, `setup`,
    `update`).
  - `internal/archtest` — the dependency matrix (below).
  - Utilities: `logring` (bounded log
    ring), `phasetiming`, `ratelimit`, `reasoningcache`, `telemetry` (log
    construction + redaction), `testutil` (test env/mock lane/poll helpers),
    `tokenestimate`, `updatecheck`.
- `frontend/` — Svelte 5 + Tailwind 4 SPA. The committed bundle
  `backend/internal/dashboard/dist` is what the binary serves; rebuild it in
  the same commit as any `frontend/src` change.
- `backend/internal/archtest/arch_test.go` is an **allowlist**: every
  internal package declares the exact packages it may import, and an unknown
  edge or package fails loudly. Extending it is an architecture decision —
  add the row, cite why in a comment.
- `.github/workflows/` — **removed** (2026-10-16): GitHub Actions was deleted
  after the account billing block made hosted jobs unrunnable
  (`docs/decisions/local-ci.md`). Do not re-add workflows, drift bots, vendor
  pins, or sync scripts without the owner's sign-off; the gate is local
  (`docs/CI.md`). Only `ISSUE_TEMPLATE/` and `dependabot.yml` remain under
  `.github/`.
- `scripts/` — install helpers (`install.sh`, `install.ps1`, `install.cmd`),
  `backup-state.sh` + `verify-state.sh` (the update gate), `collect-debug.sh`,
  `chat-tools-probe.py` (proxy-side chat + tool-call probe), `freelane.service`
  (systemd unit).
- `examples/harnesses/` — reference provider configs for ten agentic clients
  (placeholder keys only).
- `app/` — in-progress clean rewrite (M0 in progress: provider/channel
  framework, normalization/relay core, and conformance harnesses have landed;
  lane config, store, and auth are still to come). It is not the release
  binary: `Taskfile.yml`, `Dockerfile`, and `.goreleaser.yml` still build
  `backend/`. Attribution: `app/NOTICE.md`.

## 3. Commands

### Fast audit by domain (seconds)

```sh
# Frontend dashboard: typecheck in ~3s (zero screenshot / e2e overhead)
npm --prefix frontend run check
# Targeted single-spec Playwright test (when validating a specific UI flow)
npm --prefix frontend run test:e2e -- e2e/<target>.spec.ts

# Backend gateway: one package, no full-suite runner
go test -v ./backend/internal/<pkg>/...    # e.g. ./backend/internal/lanes/...
go vet ./backend/internal/<pkg>/...

# Lane path pins (alias precedence, refusal statuses, transport keyless-ness)
task test:lanes                            # lanes + lanewire
# Config validation / catalog coverage
go test ./backend/internal/config/...
# Arch matrix
go test ./backend/internal/archtest/...

# Rewrite tree (outside the Taskfile gate)
go test ./app/...
```

Codegen (never hand-edit the outputs; regenerate in the same commit as the
source change):

```sh
# Admin OpenAPI document from the manifest + AdminAPIPaths
go generate ./backend/internal/dashboard/     # → dashboard/data/openapi.json
# SPA types from that document
npx -y openapi-typescript@7.13.0 backend/internal/dashboard/data/openapi.json -o frontend/src/lib/api/openapi.d.ts
npx -y prettier@3.9.6 --write frontend/src/lib/api/openapi.d.ts
```

`task` is the canonical runner (`Taskfile.yml`), but it is **not installed on
the Windows dev box** — spell raw commands out there. Tiers:

- `task verify:quick` — gofmt + vet + frontend check (seconds).
- `task test:fast` — every backend package except `server` and the
  `cmd/` entrypoints.
- `task test:lanes` — `lanes` + `lanewire`; `task test:server`,
  `task test:e2e` (`backend/cmd/...`) run alone, serially.
- `task verify` — the canonical fast gate (gofmt, vet, build, fast tier,
  frontend check/lint/format:check).
- `task verify:full` — `verify` + `-race` + frontend build + Playwright e2e
  + committed-dist freshness diff.

### Full verification (pre-merge / nightly)

```sh
# Hermetic backend tests (the release gate: go test -race -timeout 10m ./backend/... on Linux)
env -u ADMIN_TOKEN go test ./backend/...

# Build / vet / lint
go build ./backend/... && go vet ./backend/...
golangci-lint run ./backend/...

# Frontend bundle & e2e
npm --prefix frontend run check && npm --prefix frontend run lint && npm --prefix frontend run format:check
npm --prefix frontend run build            # vite build → refresh backend/internal/dashboard/dist
npm --prefix frontend run test:e2e         # Playwright, needs the built dist
git diff --exit-code -- backend/internal/dashboard/dist
```

Windows host traps (measured, repeatable): `-race` never links here (cgo exit
2 — a Linux host owns race); `archtest.test.exe` "Access is denied" is the AV
block; rotating `server`-suite failures that pass solo are the known
pre-existing flake — solo-rerun, then confirm on a pristine worktree before
attributing anything.

**FAST lane** — docs/comment-only, ≤3 files, ≤50 added lines, clean tree, no
code/config/`dist` changes: gate = `task verify:quick` only.
**FULL lane** — everything else: `task verify:full` (plus dist rebuild + e2e
when frontend changed) before the PR.

## 4. Workflow (protected main)

1. Feature branch off `origin/main` in a `/tmp` worktree (never the shared
   checkout — it carries uncommitted user work; confirm with
   `git worktree list` first) → PR → recorded local gates → squash merge,
   then return to `main`, `git fetch origin --prune`, pull, and delete the
   branch AND its worktree. Never squash-merge a branch still checked out in
   a lane worktree (remove the worktree first or merge API-only and delete
   refs by hand).
   **Merged branches and worktrees clean up automatically — never leave
   either behind.** After every merge (and before creating a new worktree,
   which is when leftovers actually hurt) run the sweep:
   `scripts/git-cleanup-merged.sh` (dry run) or `… --apply` / `task
   cleanup:branches[:apply]`. Retire evidence = the branch has a `MERGED`
   PR (`gh pr view` state, never `merge-base` alone — this repo
   squash-merges) or its tip is contained in `origin/main`. A branch with
   unpushed commits, a dirty worktree, or no merge evidence is NEVER
   auto-removed; detached worktrees whose HEAD is in `origin/main` are
   reclaimed. Retirement is evidence-gated, never age-gated.
2. Read the state, never infer it: `gh pr view <N> --json state,mergeStateStatus`
   (`UNKNOWN` is not `CLEAN`) and `gh pr checks <N>` whenever workflows exist
   again. Never merge because the PR before it went green.
3. **No CI service (2026-10-16).** GitHub Actions was removed
   (`docs/decisions/local-ci.md`) — there is nothing to wait for on a PR.
   The merge gate is the **recorded local run**: run the full lane
   (`docs/CI.md`), state the commands and results in the PR body, and merge
   on those. `gh pr checks` will show nothing; do not re-add workflows
   without the owner's sign-off.
4. Conventional Commits (`feat|fix|chore|docs|…(scope): subject`). **Never
   add `Co-Authored-By:` or any agent attribution trailer.**
5. Never stage/commit unless asked (FAST lane with a standing P1 exempt).
   Never commit secrets, `reference/`, `reverse/`, or `devdocs/`.
6. No local docker. Preview from a `/tmp` worktree on a review host
   (`docker build` + compose up, `GET /healthz` → 200) or pull the release
   image (`docker compose pull && VERSION=<tag> docker compose up -d`).
7. Frontend `dist` is rebuilt and committed before merge when `frontend/src`
   changes. For fast audits or static reviews, skip the rebuild and run
   `npm --prefix frontend run check`.
8. Reverting a PR MUST be audited hunk-by-hunk before it ships: squash
   commits bundle unrelated changes, so `git revert <sha>` can unwind more
   than the target. Diff the staged revert against `origin/main` and restore
   every out-of-scope hunk.
9. Multi-agent lanes: many agents share ONE tree (one checkout + branch) when
   editing the same domain — disjoint files, hub coordination before touching
   shared files. Split to one-worktree-per-agent only when domains differ or
   clobber risk is real. Parallel lanes NEVER rebuild `dist` concurrently;
   the integrating lane rebuilds and commits it LAST.
10. No CI service: GitHub Actions was removed (`docs/decisions/local-ci.md`).
    The merge gate is the recorded local run — `task verify` at minimum, plus
    `task verify:full` when the change warrants; record what actually ran in
    the PR body. Keep PRs tightly scoped to their domain.
11. Branch/stash retirement is evidence-gated, never age-gated. This repo
    squash-merges, so ancestry signals are blind: use `gh pr view <N> --json
    state,mergedAt` and what the branch's OWN commits change
    (`git show --stat <branch>`), never `merge-base` or file counts against a
    moved `main`. A branch with unpushed work is kept; verify with
    `git stash list` and push both the branch and the stash — they are
    independent snapshots.
12. Upstream/vendor work: there is no vendor clone, no pin, and no drift flow
    anymore. Wire facts come from the lane's own live probe protocol
    (`docs/LANES.md`); a table, a README, or a search summary is never
    evidence.

## 5. Lanes (the product)

**How to add a lane** (one lane per PR, serial — never batch two):

1. Pick a candidate from the queue (`devdocs/plans/keyless-lanes/QUEUE.md`,
   claim it before starting) and read the binding runbook
   `devdocs/plans/2026-10-14-keyless-free-gateway-loop.md`.
2. **Probe before any code** (runbook §5): anonymous — no `Authorization` at
   all — `GET /models` 200, chat streaming 200, chat non-stream 200. An open
   catalog proves nothing about keyless inference.
3. **Spec-lock every model** you intend to register: a real `tool_call` (not
   narration), every wire shape separately, effort levels one rung at a
   time, vision by probe if claimed, context **by recall** (planted-marker
   bisect — a 200 on an oversized prompt proves tolerance, not reading), and
   the output cap by acceptance bisect floored at the provider's own claim.
   Space probes (a tight lane is ~2 RPM) and probe through the gateway once
   it exists.
4. Land: `backend/internal/lanes/<lane>.go` + register it in `builtin.go`,
   tests for the behaviour contracts, and a ledger row (date, shape, status,
   the discriminator that mattered, the numbers **in the units you measured
   them in**) in `devdocs/plans/keyless-lanes/<lane>.md`. A new package
   needs an archtest row; a lane needs no config knob (so no catalog entry is
   owed).
5. A mocked test is not evidence: start the gateway and hit it for real —
   `/v1/models`, a namespaced id streamed with tools, one model per
   pre-existing lane (regression), and a turn whose returned tool name
   matches what the client offered.

**Non-negotiables.** A lane is an alternative, never a fallback: the gateway
never re-routes a turn (a silent fallback changes which model answered). A
credential-demanding upstream is not a lane — `Auth: none` is the only legal
mode and the transport has no field to store a credential in. Never
synthesise, replay, or bypass a client-contract access gate; an upstream that
refuses on terms-of-service grounds stays out of scope absent the owner's
written sign-off recorded in the ADR. Refusals must never ban or rotate a
model out; a `429` is not death. Never hand-write a measured spec number
without a probe that earned it.

## 6. Conventions and hygiene

- **Repo topology and leak hygiene (zero leaks — public repository).**
  The canonical public repository is `trefeon/freelane` (renamed from
  `trefeon/freebucks-proxy` so existing links redirect automatically).
  The hygiene rules apply regardless (the repo is public): never
  commit hostnames, public or private IPs, local usernames/paths
  (`C:/Users/…`, `/home/…`, `/tmp/…`), or infra names
  (Tailscale/cloudflared/DNS). Write "a review host" / "production" /
  `http://127.0.0.1:3457` instead. Never commit secrets: real keys live only
  in untracked `.env`/shell env (gitignored); the tracked tree holds
  placeholders only (`ADMIN_TOKEN=123456` factory default).
- Pre-push leak scan: `gitleaks git -v --redact .` (history) +
  `gitleaks dir -v --redact .` (tree) + `trufflehog git file://. --only-verified --no-update`.
  New findings must be explained before push. Test live with user-provided keys
  only; rotate on suspicion.
- Budgets and pacing, as shipped: per-client-IP limiting is off by default
  (`RATE_LIMIT_PER_IP=0`) and `RATE_LIMIT_BURST` defaults to 2× it. A free
  lane's `429` (with its own `Retry-After`, clamped to 5m) is the pacing
  signal, and a `402` quota wall carrying `Retry-After` maps to the same
  verdict — back off, never retry-storm.
- Test-flake policy: reproduce a failure on unmodified `origin/main` in a
  separate worktree before blaming the branch; a single FAIL with greens
  around it is note-and-move-on after two reruns (after which a Linux host
  is the authority).
- Autonomy: keep iterations ≤~10 steps; fan out via isolated lanes for
  genuinely independent work; never leave a half-wired lane, a half-deleted
  slice, or a doc describing a transport that no longer exists.
