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
- The gitignored upstream vendor clone (live checkout) — never commit; the exact path lives in `scripts/check-upstream.sh`. Source of truth for all wire/registry/model work. Keep freshly fetched to `origin/main` before starting; pins live in `backend/internal/wirefacts/testdata/wire/snapshots.json` (`upstream_sha`) + `scripts/vendor-version.txt`, verified by `scripts/check-upstream.sh`.
- `scripts/` — `sync-upstream.sh`, `check-upstream.sh` (canonical parity check),
  `review-wire-drift.sh` (single classifier: default TSV mode plus `--exact`
  export-level MODEL/PRICE/WIRE JSON report), `drift-tui.sh` (picker wireframe
  per tier: rows/order/fields + refresh checklist).
- `.github/workflows/` — `ci.yml` (jobs `changes`, `test`, `frontend`,
  `lint`), `e2e.yml` (SPA e2e on main/tags/dispatch),
  `dependency-review.yml`, `upstream-drift.yml`, `release.yml`,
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

# Upstream Parity / Wire Drift: instant export-level check
bash scripts/review-wire-drift.sh --exact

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
   `CI: success` on main is NOT "main is green": `e2e`, `upstream-drift`,
   and `release` run outside the PR gate and are red independently. Report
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
6. Upstream syncs: classify wire drift BEFORE refreshing the baseline, else
   `review-wire-drift.sh` reports all-SAME against the new anchors and hides
   FUNCTIONAL rows. LF-normalize `snapshots.json` comparisons (CRLF checkouts
   fake drift). Merge drift PRs strictly serially wire → registry → dashboard,
   with green CI between each merge — never batch or overlap drift merges.
   Version-gated bot: the `version_gate` job runs FIRST and only signals —
   `pinned_version` (scripts/vendor-version.txt), `live_version` (npm,
   empty when unknown), `live_known`, `version_changed` (true only when
   live is known AND differs), `skip` (true only on positively-confirmed
   SAME: live known AND equal). Unknown/empty live fails OPEN to a full run
   (skip=false). Full classification + PRs run only on a confirmed wrapper
   bump; per-version PRs are reused by title match on the new version, never
   duplicated. A `repository_dispatch` event (type `freebuff-cli-release`,
   `client_payload.version`) wakes the workflow exactly on release -- reference
   poller `scripts/watch-freebuff-release.sh` runs on cron on the infra box,
   not CI; the payload skips the npm lookup but is validated and must still
   differ from pinned. A `version_dedupe` job stands all downstream jobs down
   when an open PR already carries the live version. The version signal NEVER changes script exit codes — the gate
   lives in workflow `if:` conditions only. Dual pins
   (vendor-version.txt + snapshots.json vendor_version) land atomically in
   the same bump commit before the wiregen SHA gate. Auto re-pin
   (`open-repin-pr`, `scripts/repin-all.sh --bot <live-version>`) fires only
   on a confirmed bump with no open drift/port/notices/dashboard PR and
   (for functional drift) a merged wire-port PR for the version; it advances
   both pins in one commit, embeds the pin-jump classification in the PR body,
   and never auto-merges. Merge order stays wire → registry → dashboard →
   re-pin, one green merge before the next.
7. Upstream-first: start any wire/registry/model work by updating the gitignored upstream vendor clone to latest `origin/main` (`git -C upstream/freebuff fetch origin main`, checkout `origin/main`). Nothing gates or pre-approves this update. If it moved past the recorded pins, classify with `check-upstream.sh` + `review-wire-drift.sh` and carry any port/re-pin through the drift PR flow.
8. Subagent worktrees & fast lanes: many subagents share ONE tree (one checkout + branch) when editing the same domain — same feature area, disjoint files or tightly-coupled edits, with hub coordination before touching shared files. Split to one-worktree-per-agent only when domains differ or clobber risk is real. In multi-agent parallel lanes touching frontend/, the integrating lane rebuilds + commits dist LAST; parallel lanes NEVER rebuild dist concurrently (stale-bundle races).
9. Domain-gated CI: CI uses path filtering (`dorny/paths-filter`, one `changes` job feeding job-level `if`s). PRs modifying only frontend bypass backend race tests and Go lint in ~3 seconds; PRs modifying only backend bypass the frontend build in ~3 seconds. SPA e2e is off the PR path (build + dist-freshness diff gates PRs; e2e runs on main/tags/dispatch). Docs PRs bypass all heavy suites. Always keep PR changes tightly scoped to the domain.
10. Rotating server-suite flake triage: a FAIL set that passes solo is the known pre-existing Windows-host flake — solo-rerun the failing tests, then run the full suite on a pristine `/tmp` worktree at HEAD; rotating-set + pristine-FAIL = note-and-move-on, CI Linux is authority (see §5 flake policy).
11. Always check the latest FreeBuff CLI before starting upstream work:
   run `bash scripts/check-upstream.sh` plus `bash scripts/review-wire-drift.sh --exact`
   FIRST and classify BEFORE refreshing any baseline — refreshing first makes every row
   report SAME and hides FUNCTIONAL rows. `check-upstream.sh` exits 0 all-SAME,
   1 DRIFT/MISSING, 2 environment error (incl. a full-SHA ref the snapshots manifest
   does not pin); the npm wrapper version NEVER flips the exit code (bump alone still
   exits 0, informational line only; unknown live fails open to the full file check).
   Live-version triggers, cheapest first: `repository_dispatch` type
   `freebuff-cli-release` (infra-cron `scripts/watch-freebuff-release.sh`, `*/15`, NOT
   CI — the payload version is validated and must still differ from pinned, never
   trusted blindly) → `workflow_dispatch` (optional `version` input, same fast path
   for manual/dry runs) → 12h schedule (`17 5,17` UTC, npm `freebuff` fallback with
   15s timeout). Gate semantics live in workflow `if:` conditions only, never script
   exits: `pinned_version` (`scripts/vendor-version.txt`), `live_version` (empty when
   unknown), `live_known`, `version_changed` (true only when live is known AND differs),
   `skip` (true only on positively-confirmed SAME: live known AND equal). Unknown/empty
   live fails OPEN (`skip=false`) to a full classification run that opens NO PRs.
   Dual pins advance atomically in ONE commit — `scripts/vendor-version.txt` plus
   `snapshots.json` `upstream_sha`/`vendor_version` — via `repin-all.sh --bot
   <live-version>` (exact stamp, no npm lookup; human path never touches
   `vendor-version.txt`). Serial merge order wire → registry → dashboard → re-pin,
   one green merge before the next (full chain: item 6; trigger/gate reference:
   `docs/VERSION-CHECK.md`).
12. FAST lane — docs/comment-only, ≤3 files, ≤50 added lines, clean tree, no code/config/`dist`: MAY commit direct to main (maintainer-only, and never on a PR from an outside contributor) with pre-push leak scan on touched files (`gitleaks detect --source <file> --no-git`); `verify:quick` suffices. Everything else rides the branch → PR flow in item 1. Unchanged under FAST: §5 hygiene, dist-freshness, serial drift merges, no force-push.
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
   carries — e.g. a wire-pin branch is classified by
   `git show <branch>:scripts/vendor-version.txt`, not by its age. A branch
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
