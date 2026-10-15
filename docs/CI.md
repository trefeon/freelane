# CI

Every workflow runs on GitHub-hosted `ubuntu-latest` (`runs-on: ubuntu-latest`
in every job). Hosted runners are the only kind that execute checks for a
pull request opened from a fork — a self-hosted runner belongs to the
repository owner and is never dispatched for outside contributions — so the
tree is hosted-by-design and no self-hosted label set is configured.

## The billing block (current reality, verified 2026-10-16)

**Every hosted job currently fails before it starts.** The signature:

- the run completes in ~3 seconds with **zero steps** and an empty runner
  name (`"runner_name": ""`) — e.g.
  `gh api repos/<owner>/<repo>/actions/runs/<id>/jobs -q '.jobs[] | {name, conclusion, runner_name, steps: (.steps|length)}'`;
- the check-run annotation reads *"The job was not started because recent
  account payments have failed or your spending limit needs to be
  increased"* — read it with
  `gh api repos/<owner>/<repo>/check-runs/<id>/annotations`;
- the job log 404s when you try to open it, because no job ever started
  (never treat "log unavailable" as a job failure to debug).

This is account-level, not workflow-level: it hits every job of every
workflow, PR and `main` pushes alike. **While the block lasts, the recorded
local gates are the merge gate** — run the FULL lane from `AGENTS.md` §3,
state the exact commands and results in the PR body, and re-check the block
before merging rather than assuming it cleared. When hosted jobs run again,
this section is the first thing to rewrite.

## What gates a pull request

`.github/workflows/ci.yml` fans out from a single `changes` job
(`dorny/paths-filter`) so a PR only pays for the domain it touches. A
`frontend/`-only PR skips the Go race suite and golangci-lint; a `backend/`-
only PR skips the SPA build; a docs-only PR skips every heavy job.

| Job | Gates on | What it runs |
|---|---|---|
| `changes` | always | path filter; emits the `backend` / `frontend` / `workflows` booleans every other job keys off |
| `test` | `backend/**` (or go.mod/go.sum/ci.yml) | `gofmt` diff, `go build ./backend/...`, `go test -race -timeout 10m ./backend/...` (hermetic env), `go mod verify` |
| `frontend` | `frontend/**` or `backend/internal/dashboard/dist/**` | `npm ci`, `svelte-check`, eslint, prettier, `vite build`, then `git diff --exit-code -- backend/internal/dashboard/dist` |
| `lint` | backend paths | `golangci-lint` (pinned via the action, `only-new-issues`) |
| `workflows` | `.github/**` | `actionlint` over every workflow |
| `dependency-review` | always (`dependency-review.yml`) | `actions/dependency-review-action` |

Timeouts are deliberately generous (`test` 40m, `frontend` 40m, `lint` 30m):
golangci and the race suite are cold whole-backend compiles on a 4-vCPU
class machine, and a cancelled job also loses its cache save.

## The dashboard bundle is committed

`backend/internal/dashboard/dist/` is tracked by design: the binary serves it
through `go:embed`, so a stale bundle would ship stale UI. The `frontend` job
rebuilds it and fails on any diff. **Rebuild the bundle in the same commit as
any `frontend/src` change** — `npm --prefix frontend run build` writes
straight into that directory.

## The workflow syntax gate

GitHub rejects an unparseable workflow at push time with a 0s, zero-job
failure, which never surfaces as a red check on the PR that broke it.
`actionlint` in the `workflows` job catches that class up front. A workflow
that `gh workflow view` reports under its **file path** instead of its
`name:` is one GitHub cannot parse — check that first when a workflow
mysteriously never runs.

`.github/actionlint.yaml` drops the shellcheck `style`/`info` tiers only (long
run blocks carry cosmetic redirects); warnings and errors always report. Two
schema facts that have burned before: the file's schema is exactly three keys
(`self-hosted-runner`, `config-variables`, `paths`) — a top-level `ignore:`
parses and filters nothing, filtering lives under `paths` per glob — and
error filtering is anchored to the **start** of the message.

There is no `self-hosted-runner.labels` block, because nothing runs on a
self-hosted runner. If you retarget a workflow to your own runner, add its
label set back there or actionlint will flag every `runs-on` as unknown. Note
also that a local `actionlint` pass proves only YAML + expression validity:
the shellcheck integration only runs where shellcheck is installed.

## Release

Tag pushes bypass the branch- and PR-triggered runs, so `release.yml` calls
`verify-tag.yml` as a reusable workflow first — the same hermetic suite,
unfiltered (gofmt, build, race tests, modules verify, golangci-lint, SPA build
+ bundle freshness) — and only then builds with GoReleaser and pushes to
GHCR. The `docker` job registers QEMU binfmt in-job for its `linux/arm64`
leg, and publishes only on stable tags (`-rc`/`-beta`/`-alpha` suffixes skip
it; `:latest` never moves on a prerelease). Artifact attestations are
unaffected by where the build runs: `actions/attest` signs with the job's
OIDC token.

`e2e.yml` (the Playwright SPA suite) is off the PR path by design: it runs on
`main` pushes, tags, and manual dispatch, with retries and one worker.

## Running the same checks locally

```sh
go build ./backend/... && go vet ./backend/...
gofmt -l backend/                          # empty output = clean
env -u ADMIN_TOKEN go test ./backend/...   # hermetic
golangci-lint run ./backend/...
npm --prefix frontend ci
npm --prefix frontend run check            # svelte-check, ~3s
npm --prefix frontend run lint
npm --prefix frontend run format:check
npm --prefix frontend run test:unit
npm --prefix frontend run build            # refreshes the committed dist
git diff --exit-code -- backend/internal/dashboard/dist
go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12
```

`-race` needs cgo and is Linux-only in practice — on the Windows dev box it
never links (cgo exit 2). While the billing block stands, treat this list as
the gate: run the tiers from `Taskfile.yml` (`verify:quick` → `verify` →
`verify:full`) and record what actually ran.

## Windows dev hosts and anti-virus false positives

Freshly built, unsigned Go binaries trip heuristic engines: Kaspersky has
flagged Go test executables under `%TEMP%\go-build*` as
`VHO:Trojan-PSW.Win32.Convagent.gen` — a long-documented false-positive
family for developer-compiled binaries. Two consequences: a test executable
can be deleted mid-run (`fork/exec …: Access is denied`), and a full-screen
alert interrupts the operator.

Fix, in order:

1. Pin Go's scratch dir to ONE stable, excludable path:
   `mkdir C:\tmp\go-build && go env -w GOTMPDIR=C:\tmp\go-build`.
   Without this, every build gets a fresh random `%TEMP%\go-buildNNNN`, and
   folder exclusions can never match them. Until the exclusion below lands,
   expect stray `Access is denied` failures on in-flight test links — same
   root cause, not a code failure.
2. Exclude these paths from the AV (real-time + on-demand scan). Kaspersky:
   Settings → Security → Threats and Exclusions → Manage exclusions → Add:
   - `C:\tmp\go-build` (the pinned GOTMPDIR)
   - the `GOCACHE` dir (`go env GOCACHE`, e.g. `%LOCALAPPDATA%\go-build`)
   - the Go toolchain dir (`go env GOROOT`, e.g. `C:\Program Files\Go`)
   - the repo's build-output dirs.
   Kaspersky accepts masks — `C:\tmp\go-build\*` (and `*\Temp\go-build*` if
   a stray tool still writes under `%TEMP%`) — but NEVER exclude all of
   `%TEMP%`, and if the installed tier hides exclusion management, the
   fallback is the stable `GOTMPDIR` + a false-positive submission below,
   not disabling protection.
3. A flagged build artifact is disposable: let the AV quarantine it and
   rebuild — the source tree is untouched. Report recurring detections at
   <https://opentip.kaspersky.com/>; that is also the whitelist path.
4. Never disable real-time protection; exclusions are the supported fix.

This tree has no cgo imports and no Go plugins; local builds run pure Go
(`CGO_ENABLED=0` here), so no external compiler or linker subprocess writes
scratch files outside `GOTMPDIR`. `-race` additionally needs cgo and does not
link on this host; CI Linux owns race.
