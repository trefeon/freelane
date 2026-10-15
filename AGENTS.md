# AGENTS.md — freelane operating guide

Machine-readable rules for agents working in this repo. Human overview lives in
`README.md`; visual grammar in `DESIGN.md`; architecture decisions in
`docs/decisions/`; multi-agent workflow in the repo's local dev notes
(`devdocs/` core notes tracked by exception, allowlisted and on main;
machine-local overrides stay gitignored).

## 1. Identity

- Go 1.26 (`go.mod`) gateway for the upstream wire protocol. OpenAI-compatible surfaces
  (`/v1/chat/completions`, `/v1/models` — see `backend/cmd/freelane/e2e_test.go`,
  `backend/internal/cli/cli_serve.go`) plus an Anthropic translation layer
  (`backend/internal/server/anthropic*.go`).
- Svelte 5 dashboard (`frontend/`, `freelane-dashboard`) embedded via
  `go:embed` (`backend/internal/dashboard/assets_embed.go`) and served at `/admin`.
  Health probe: `GET /healthz` → 200.
- Mode: pool-only. `Config.EffectiveMode` (`backend/internal/config/config.go`,
  @abc2a409) always returns `"pooled"` — no bridge/hybrid modes exist.
  `AUTH_TOKENS` holds the pool token(s) serving every client; `API_KEYS` is an
  optional client-credential gate, not a routing mode (see README "Modes" and
  the decision record `docs/decisions/pool-only-removal.md`).
- Upstream credits meter (wire fields: `freebucks*`): the wire `prices` map is
  the sole cost source; charge-once at session start; 1h sessions; `DELETE`
  refund. The daily refill follows the reset the session payload advertises
  (`resetTimeZone`/`resetAt` — the account's own local midnight; Pacific
  midnight only on servers that omit the zone), while the proxy's own counters
  bucket on the Pacific day (`pool/spend.go:bucketStart`).
  Per-model cost and any off-peak offer are server-sent per session on
  `FreebucksInfo.Prices` / `FreebucksInfo.OffPeak`
  (`backend/internal/upstream/session_types_freebucks.go`, @abc2a409:
  `FreebuffOffPeakPrice` carries one model id's daily `[StartHourUtc,
  EndHourUtc)` window with `Price` against `RegularPrice`; `Prices` is what
  admission charges, and an admitted charge never changes). No per-model
  figure is pinned here — the wire maps, never this note, are the source of
  truth. Peak-hour doubling, when the server declares it, arrives as a 429 the
  classifier reads under `WireCodePeakHours`
  (`backend/internal/upstream/classify.go`, @abc2a409).

## 2. Topology

- `backend/` — Go gateway (`cmd/`, `internal/`). `internal/` packages include
  `server`, `pool`, `upstream`, `session`, `store`, `config`, `dashboard`,
  `modelcat`, `registry`, `wirefacts`, `convert`.
- Client tool-name layer: `backend/internal/convert` renames foreign client
  tool names to official signature names on the request leg and restores the
  client's own names on every response path, including the name-uniqueness
  virtualization (`mcp__*`) and the wire-grammar legalization
  (`^[A-Za-z0-9_-]{1,64}$`). Rules, rejected alternatives and invariants:
  `docs/decisions/tool-name-translation.md`.
- `frontend/` — Svelte 5 SPA. Committed bundle
  `backend/internal/dashboard/dist` is what the binary serves.
- The upstream vendor clone and the drift/parity tooling were removed
  2026-10-16 with the Freebuff-removal workstream
  (`docs/decisions/freebuff-removal.md`); the pinned wire snapshots go with
  the wire client in slice S3.
- `scripts/` — install/update and ops helpers (`install.sh`,
  `install.ps1`, `install.cmd`, `backup-state.sh`, `verify-state.sh`,
  `collect-debug.sh`).
- `.github/workflows/` — `ci.yml` (jobs `changes`, `test`, `frontend`,
  `lint`), `e2e.yml` (SPA e2e on main/tags/dispatch),
  `dependency-review.yml`, `release.yml`,
  `verify-tag.yml` (tag-gate, called by `release.yml`).
  CodeQL is off (no GHAS on this repo): no `codeql.yml` until the owner
  enables scanning.

## 3. Commands

### Fast Audit by Domain (< 5 seconds)

```sh
# Frontend Dashboard: typecheck in ~3s (zero screenshot / e2e overhead)
npm --prefix frontend run check
# Targeted single-spec Playwright test (when validating a specific UI flow)
npx --prefix frontend playwright test e2e/<target>.spec.ts

# Backend Gateway: test specific package without full-suite 10m race runner
go test -v ./backend/internal/<pkg>/...    # e.g. ./backend/internal/pool/...
go vet ./backend/internal/<pkg>/...

# Client tool-name corpus: the convert sweep runs from the committed fixture
# (the corpus generator was retired 2026-10-05; see
# `docs/decisions/tool-name-translation.md`)
go test ./backend/internal/convert/ -run Corpus -v

# Config validation
go test ./backend/internal/config/...

# Test tiers (seconds → minutes; CI stays authority for -race/golangci/e2e)
task verify:quick                            # gofmt + vet + svelte-check, seconds
task test:fast                               # all backend pkgs except pool+server+cmd
go test -short ./backend/internal/<pkg>/...  # skip heavy keepers (pool ladder/pin, conformance, mock-e2e)
task test:pool | task test:server | task test:e2e   # heavy lanes, run alone serially
npm --prefix frontend run test:unit          # node unit suites, no browser
```

### Full Verification (Pre-Merge / Nightly)

```sh
# Hermetic backend tests (CI equivalent: go test -race -timeout 10m ./backend/...)
env -u AUTH_TOKENS -u ADMIN_TOKEN go test ./backend/...

# Build / vet / lint
go build ./backend/...
go vet ./backend/...
golangci-lint run ./backend/...

# Frontend bundle & full e2e suite
npm --prefix frontend run check && npm --prefix frontend run lint && npm --prefix frontend run format:check
npm --prefix frontend run build             # vite build → refresh backend/internal/dashboard/dist
npm --prefix frontend run test:e2e          # Playwright e2e (frontend/e2e/*.spec.ts, needs built dist)
```

# Windows host: AV blocks test-exe link in %TEMP% (e2e builds outside it),
# -race never links (cgo exit 2 — CI owns race), 0600 asserts skip on Windows.
# Rotating server-suite failures that pass solo are the known pre-existing flake
# (proven on pristine HEAD) — note-and-move-on after 2 reruns. `task verify:full`
# is the CI mirror (race + e2e + dist-diff); `task verify` is the fast gate.
FAST lane (see §4 item 12): gate = `task verify:quick` only. FULL lane: `task verify:full` + dist rebuild + e2e.

Knob chain: any `.env` knob must propagate
dotenv → static → live → SSE hash → store refresh.

## 4. Workflow (protected main)

1. Feature branch off `origin/main` in a `/tmp` worktree (never the shared
   checkout — it carries uncommitted user work) → PR → exact required-check
   contexts green (`dependency-review`, `frontend`, `lint`, `test`; ci.yml jobs
   are `changes`, `test`, `frontend`, `lint` — no `analyze` job, CodeQL off;
   golangci is a step inside `lint`; `main` has no branch protection, so treat
   the job list above as the gate) → squash merge,
   then **always return to `main` and delete merged branches**. Never claim
   green without a fresh `gh pr checks` run (`gh pr checks --watch` live-waits,
   never sleep-poll). `gh pr update-branch` takes NO `--merge` flag on this
   host — retrigger zero-signal bot-push PRs (a `GITHUB_TOKEN` push triggers no
   workflows) positionally via `gh pr update-branch <N>`, re-green, then merge.
   NEVER squash-merge a branch still checked out in a lane worktree (the CLI
   exits 1 and the delete fails): `git worktree remove <path>` first, or merge
   API-only then delete refs manually (`git branch -D` locally, verify the
   remote delete via `git ls-remote --heads`). Post-merge: `git checkout main`,
   `git fetch origin --prune`, `git pull origin main`, `git branch -d <branch>`
   (`-D` when squash-merged, the tip is never an ancestor).

   **Merge gate (read the checks, never infer them).** Run
   `gh pr checks <N>` and read the `test` row's own `pass`/`fail` BEFORE
   `gh pr merge`. `mergeStateStatus: UNKNOWN` is NOT `CLEAN` and MUST NOT be
   read as approval — UNKNOWN just means checks have not settled. Never
   merge because the PR *before* it went green: each PR's run was fired
   against its own base, so an inherited red is stale and a fresh red is
   real. When a merged PR later shows red, identify the FAILING TEST by name
   (`gh run view <id> --log-failed | grep -- '--- FAIL'`) and check whether
   that run's base SHA predates the fix, before calling it collateral.
   `CI: success` on main is NOT "main is green": `e2e` and
   `release` run outside the PR gate and are red independently. Report
   per-workflow, never as a single verdict.

2. Conventional Commits (`feat|fix|chore|docs|…(scope): subject`).
3. Never stage/commit unless asked (FAST lane with standing P1 exempt). Never commit secrets, `reference/`, `reverse/`, or `devdocs/`.
   The dev trail (internal plans, machine-local overrides, repo-metadata
   snapshots) lives in the gitignored `devdocs/` directory and in the reverse-
   engineering lab under gitignored `reverse/` — put dev-only artifacts there,
   never in a tracked file.
4. No local docker. Preview on a review host from a `/tmp` worktree (never the shared
   checkout — it carries uncommitted user work):
   `docker build --network=host` + compose up, then `GET /healthz` → 200.
   GHCR preview: `docker compose pull && VERSION=x docker compose up -d` runs the
   release image; pin `VERSION` to the release tag. Prod is the production VPS.
5. Frontend `dist` is rebuilt and committed before merge when `frontend/src`
   changes (dist-freshness CI diffs the bundle). For fast audits or static
   reviews, skip dist rebuild/e2e and run `npm --prefix frontend run check` (typecheck ~3s).
6. Upstream sync / drift flow: removed 2026-10-16 with the Freebuff-removal
   workstream (`docs/decisions/freebuff-removal.md`). Do not re-add vendor
   pins, drift workflows, or sync scripts; wire work is frozen while the
   wire client is excised.
7. Upstream-first: retired with item 6 — the vendor clone is gone.
8. Subagent worktrees & fast lanes: many subagents share ONE tree (one checkout + branch) when editing the same domain — same feature area, disjoint files or tightly-coupled edits, with hub coordination before touching shared files. Split to one-worktree-per-agent only when domains differ or clobber risk is real. In multi-agent parallel lanes touching frontend/, the integrating lane rebuilds + commits dist LAST; parallel lanes NEVER rebuild dist concurrently (stale-bundle races).
9. Domain-gated CI: CI uses path filtering (`dorny/paths-filter`, one `changes` job feeding job-level `if`s). PRs modifying only frontend bypass backend race tests and Go lint in ~3 seconds; PRs modifying only backend bypass the frontend build in ~3 seconds. SPA e2e is off the PR path (build + dist-freshness diff gates PRs; e2e runs on main/tags/dispatch). Docs PRs bypass all heavy suites. Always keep PR changes tightly scoped to the domain.
10. Rotating server-suite flake triage: a FAIL set that passes solo is the known pre-existing Windows-host flake — solo-rerun the failing tests, then run the full suite on a pristine `/tmp` worktree at HEAD; rotating-set + pristine-FAIL = note-and-move-on, CI Linux is authority (see §5 flake policy).
11. FreeBuff CLI checks: retired with item 6 — the vendor is dead (2026-10-15) and there is no upstream to check.
12. FAST lane — docs/comment-only, ≤3 files, ≤50 added lines, clean tree, no code/config/`dist`: MAY commit direct to main (maintainer-only, and never on a PR from an outside contributor) with pre-push leak scan on touched files (`gitleaks detect --source <file> --no-git`); `verify:quick` suffices. Everything else rides the branch → PR flow in item 1. Unchanged under FAST: §5 hygiene, dist-freshness, no force-push.
13. CI runners are GitHub-hosted (`runs-on: ubuntu-latest`). The repository is public, so Actions minutes are free, and hosted runners are the only kind that execute checks for a fork's pull requests — a self-hosted runner belongs to the maintainer and is never dispatched for outside contributions. Do not retarget a workflow to a self-hosted runner without adding its label set to `.github/actionlint.yaml`. Job graph, path gating, the committed-bundle freshness rule and the local equivalents: `docs/CI.md`.

14. Branch/stash retirement is evidence-gated, never age-gated. This repo
   squash-merges, so ancestry-based signals are BLIND here: a merged PR's tip
   is never an ancestor of `main`, and an unmerged PR looks identical. Never
   classify a branch by `git rev-list --count origin/main..<branch>` or
   `merge-base --is-ancestor`; never cite a `git diff origin/main..<branch>`
   file count as evidence of unmerged content (an old branch's diff against a
   moved `main` is dominated by age drift — hundreds of files, all noise).
   The only sound tests are: (a) GitHub PR state via
   `gh pr view <N> --json state,mergedAt`; (b) what the branch's OWN commit
   changes — `git show --stat <branch>`; and (c) the concrete values it
   carries — e.g. a branch that edits a pin file is classified by
   `git show <branch>:<path>`, not by its age. A branch
   is deletable only when it is merged per (a) OR carries no value newer than
   `main` per (c). Anything holding unpushed work is kept regardless: verify
   with `git stash list` and push the branch AND the stash, because a stash
   and a branch are independent snapshots, not copies.
14. Reverting a PR MUST be audited hunk-by-hunk before it ships. Squash
   commits bundle unrelated PRs, so `git revert <sha>` can unwind more than
   the target change — a revert that looked like one line of session logic
   also stripped `IMMEDIATE_SPILL`/`ROUTING_POLICY` out of `keycatalog.go`,
   which would silently drop those knobs from the dashboard settings form
   (built deterministically from the catalog) while the loader still honored
   them from `.env`. Always `git diff origin/main` the staged revert and
   restore any hunk outside the target PR's scope (`git checkout origin/main
   -- <file>`). Related: the catalog is the operator surface and the loader
   is not — a catalog/loader mismatch can pass every Go test and still break
   the admin UI.

## 5. Budgets and freezes (as observed)

- Autonomy under ~10-step rails; fan out via isolated lanes (see the local dev
  notes `devdocs/AGENTIC-WORKFLOW.md` §1, gitignored).
- Pacing, as shipped: the five per-day/per-minute request caps
  (`MAX_MESSAGES_PER_DAY`, `MAX_REQUESTS_PER_DAY`, `MAX_REQUESTS_PER_MINUTE`,
  `MAX_SPEND_PER_DAY`, `BRIDGE_DAILY_LIMIT`) are superseded and ignored
  (`config_env_test.go:TestDeletedCapsIgnored`); upstream quota/429 is the
  enforcement and slots pace bursts. Per-IP limiting is off by default
  (`RATE_LIMIT_PER_IP=0`, `.env.example`) and `RATE_LIMIT_BURST` defaults to
  2x it. `SAFE_MODE=true` is the anti-ban preset (`.env.example`);
  `COST_MODE=free`.
- Test flake policy: single FAIL with greens before/after (e.g. wall-clock
  quota-boot probe before ~09:05 PDT) is note-and-move-on after 2 reruns;
  reproduce on pristine `main` before blaming the branch.
- `archtest.test.exe` "Access is denied" on Windows is the AV block; hand-verify
  via import grep, CI Linux is the real proof.

- Flake attribution requires a clean-tree control. NEVER attribute a failure
  to the branch under test without first reproducing it on unmodified
  `origin/main` in a separate worktree. A test that flakes on pristine `main`
  is baseline, not regression — proving that costs one worktree and avoids
  both a wasted fix and a false "my change broke it".
- Public repo hygiene (ZERO private leaks — this repo is public):
  - NEVER commit hostnames (review/prod hosts), public or private IPs,
    key-file names containing hostnames, local usernames/paths
    (`C:/Users/…`, `/home/…`, `/tmp/fb-…`), or infra names
    (Tailscale/cloudflared/DNS). Write "a review host" / "production" /
    `http://127.0.0.1:3457` / `api-keys.local` instead. Past comments that
    cited real hosts were scrubbed 2026-09-20 — do not reintroduce them.
  - NEVER commit secrets: real keys live only in untracked `.env`/shell env
    (gitignored); tracked tree holds placeholders only
    (`ADMIN_TOKEN=123456` factory default). Test fixtures use synthetic
    values (`SENTINEL-*`, sequential hex) allowlisted in `.gitleaks.toml`.
  - Pre-push on a public repo: `gitleaks git -v --redact .` (history) +
    `gitleaks dir -v --redact .` (tree); baseline 2026-09-20 = 7 findings,
    all verified false positives, trufflehog 0 verified. New findings must
    be explained before push. History mentions of old hostnames are
    grandfathered — a filter-repo rewrite is NOT approved for those alone.
  - Test live with user-provided keys only; rotate on suspicion.
