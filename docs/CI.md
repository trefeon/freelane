# CI

**There is no CI service.** GitHub Actions was removed 2026-10-16
(`docs/decisions/local-ci.md`) while the repository was private, after a
hosted billing hold made every hosted job fail to start (zero steps, empty
runner name; the job log 404s because no job ever started). The repository is
now public (`trefeon/freelane`), with no workflows or runners configured, and
workflows remain removed by owner decision. The merge gate is the **recorded
local run**.

## The gate

```sh
task verify:quick     # gofmt + vet + svelte-check, seconds
task verify           # + build + fast-tier tests + frontend check/lint/format
task verify:full      # + race tests + SPA e2e + dist freshness (race needs Linux)
```

The plain commands behind those targets:

```sh
go build ./backend/... && go vet ./backend/...
gofmt -l backend/                          # empty output = clean
env -u ADMIN_TOKEN go test ./backend/... -count=1   # hermetic
npm --prefix frontend ci
npm --prefix frontend run check            # svelte-check, ~3s
npm --prefix frontend run lint
npm --prefix frontend run format:check
npm --prefix frontend run test:unit
npm --prefix frontend run build            # refreshes the committed dist
git diff --exit-code -- backend/internal/dashboard/dist
```

The Taskfile tiers cover `backend/` and `frontend/`; the in-progress `app/`
rewrite tree is tested separately with `go test ./app/...` and is not part of
`task verify` yet.

`-race` needs cgo and a Linux host (the Windows dev box fails cgo exit 2).
When a failure looks host-specific, reproduce it on a Linux box before
blaming the change — the discipline the old hosted runner enforced. Record
the exact commands and results in the PR body.

## The dashboard bundle is committed

`backend/internal/dashboard/dist/` is tracked by design: the binary serves it
through `go:embed`, so a stale bundle would ship stale UI. **Rebuild the
bundle in the same commit as any `frontend/src` change** — `npm --prefix
frontend run build` writes straight into that directory — and verify byte
freshness with `git diff --exit-code -- backend/internal/dashboard/dist`
after a second build.

## Releases

Manual: run GoReleaser locally on a clean tag (`goreleaser release`) — it
cuts the cross-compiled binaries plus `checksums.txt` (`.goreleaser.yml` has
no docker section). The GHCR image is now a manual
`docker buildx build --push`, published under the same tag convention
documented in `docker-compose.yml` (stable tags publish `X.Y.Z`, `X.Y`, `X`
and `latest`; prereleases publish nothing). No SLSA attestation and no SBOM
are produced anymore.

## Repository automation notes

- `dependabot.yml` is still configured; its PRs arrive without CI — review
  and merge them against the local gates like any other change.
- No self-hosted runners are registered on the public repository (checked
  2026-12-26); the former private-repo `freelane-ci-1/2` runners are not
  present here.
- The former workflow-syntax gate (`actionlint` + `.github/actionlint.yaml`)
  went with the workflows; if workflows are ever re-added, restore the config
  from git history and read the schema traps recorded there.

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
link on this host; a Linux host owns race.
