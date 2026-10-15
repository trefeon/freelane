# CI

Every job runs on GitHub-hosted `ubuntu-latest`. This repository is public, so
Actions minutes are free, and hosted runners are the only kind that execute
checks for a pull request opened from a fork — a self-hosted runner belongs to
the repository owner and is never dispatched for outside contributions.

## What gates a pull request

`.github/workflows/ci.yml` fans out from a single `changes` job
(`dorny/paths-filter`) so a PR only pays for the domain it touches. A
`frontend/`-only PR skips the Go race suite and golangci-lint; a `backend/`-only
PR skips the SPA build.

| Context | Gates | What it runs |
|---|---|---|
| `changes` | always | path filter; emits the `backend` / `frontend` / `workflows` booleans every other job keys off |
| `test` | backend changes | full `go test ./backend/...` |
| `frontend` | frontend changes | `npm ci`, `svelte-check`, eslint, prettier, `vite build`, then `git diff --exit-code -- backend/internal/dashboard/dist` |
| `lint` | backend changes | `gofmt` diff, `go vet`, `golangci-lint` |
| `workflows` | `.github/**` changes | `actionlint` over every workflow |
| `dependency-review` | always | `actions/dependency-review-action` |

`lint` folds what used to be a separate golangci job; there is no `analyze`
job, and CodeQL is not enabled.

## The dashboard bundle is committed

`backend/internal/dashboard/dist/` is tracked by design: the binary serves it
through `go:embed`, so a stale bundle would ship stale UI. The `frontend` job
rebuilds it and fails on any diff. **Rebuild the bundle in the same commit as
any `frontend/src` change** — `npm --prefix frontend run build` writes straight
into that directory.

## The workflow syntax gate

GitHub rejects an unparseable workflow at push time with a 0s, zero-job failure,
which never surfaces as a red check on the PR that broke it. `actionlint` in
the `workflows` job catches that class up front. `.github/actionlint.yaml`
drops the shellcheck STYLE tier only (`SC2xxx` cosmetic redirects in the long
run blocks); a parse error is always reported.

There is no `self-hosted-runner.labels` block, because nothing runs on a
self-hosted runner. If you retarget a workflow to your own runner, add its
label set back there or actionlint will flag every `runs-on` as unknown.

## Release

Tag pushes bypass the branch- and PR-triggered runs, so `release.yml` calls
`verify-tag.yml` as a reusable workflow first — the same hermetic suite,
unfiltered — and only then builds with GoReleaser and pushes to GHCR. The
`docker` job registers QEMU binfmt in-job for its `linux/arm64` leg. Artifact
attestations are unaffected by where the build runs: `actions/attest` signs
with the job's OIDC token.

## Upstream drift

`upstream-drift.yml` is the one automated path that proposes changes. A
`version_gate` job runs first and only signals: `pinned_version`,
`live_version`, `live_known`, `version_changed`, `skip`. The version signal
never changes a script exit code — the gate lives in workflow `if:`
conditions. Unknown live version fails open to a full classification run that
opens no PRs. Merge order is wire → registry → dashboard, one green merge
before the next.

The workflow needs `Settings → Actions → General → "Allow GitHub Actions to
create and approve pull requests"` enabled to open its own PRs.

## Running the same checks locally

```sh
go build ./backend/... && go vet ./backend/...
gofmt -l backend/
go test ./backend/...
npm --prefix frontend ci
npm --prefix frontend run check        # svelte-check, ~3s
npm --prefix frontend run lint
npm --prefix frontend run format:check
npm --prefix frontend run test:unit
npm --prefix frontend run build        # refreshes the committed dist
go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12
```

`-race` needs cgo and is Linux-only in practice; CI is the authority for it.