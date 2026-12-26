# Local gates: no CI service

Status: accepted · 2026-10-16 · addendum 2026-12-26.

## Context

At the time of this decision the repository was private (it is public now;
see the addendum). GitHub-hosted Actions minutes bill to the account,
and since 2026-10-14 every hosted job has failed to start with an account
billing annotation (*"recent account payments have failed or your spending
limit needs to be increased"*) — zero steps, empty runner name. Two
self-hosted runners (`freelane-ci-1/2`) were registered as a workaround, but
the owner decided the pipeline itself is no longer needed.

## Decision

Remove the GitHub Actions setup entirely — `ci.yml`, `dependency-review.yml`,
`e2e.yml`, `release.yml`, `verify-tag.yml`, and `.github/actionlint.yaml`
(all deleted 2026-10-16). The merge gate is the **recorded local run**:

- `task verify:quick` → `task verify` → `task verify:full` (Taskfile), with
  the plain commands in `docs/CI.md`; the PR body records what actually ran.
- `-race` and the SPA e2e suite need a Linux/browser host; run them there
  when the change warrants (`verify:full`).
- Releases are cut manually: GoReleaser on a clean tag for the binaries +
  checksums, and a manual `docker buildx build --push` for the GHCR image
  (the old workflow did both; goreleaser only ever did the binaries).

## Consequences

- No automated checks on PRs, no automated releases, no SLSA attestations,
  no dependency-review bot. `dependabot.yml` stays; its PRs merge against
  the local gates.
- The formerly registered self-hosted runners are inert; deregister them
  from repository settings when convenient.
- Do not re-add workflows without the owner's sign-off; if re-added, restore
  `.github/actionlint.yaml` from git history.

## Verification

The Taskfile tiers in `docs/CI.md`, run on this host; the removal commit
carried `go build`/`go vet` and a doc-reference sweep.

## Addendum — 2026-12-26

The canonical repository is now public (`trefeon/freelane`). No Actions
workflows or self-hosted runners are configured on it (runner count checked
2026-12-26: 0). The workflows remain removed by owner decision; the merge gate
is still the recorded local run.
