# VERSION-CHECK — always-check-latest-FreeBuff-CLI rules

Mirror of `AGENTS.md` Workflow item 11. The workflow item is normative;
this doc is the trigger/gate reference. Full drift/PR chain: item 6.
Workflow config: `.github/workflows/upstream-drift.yml`.

## Mandatory pre-work (before any upstream wire/registry/model task)

1. `bash scripts/check-upstream.sh` — exit 0 all-SAME, 1 DRIFT/MISSING,
   2 environment error (incl. a full-SHA ref the snapshots manifest does
   not pin). The npm wrapper version NEVER flips the exit code; unknown
   live fails open to the full file check.
2. `bash scripts/review-wire-drift.sh --exact` — classify BEFORE refreshing
   any baseline (`--update-wire-baseline` or `repin-all.sh`), else every row
   reports SAME against the new anchors and FUNCTIONAL rows hide.

## Live-version triggers (cheapest first)

| Trigger | Source | Notes |
|---|---|---|
| `repository_dispatch` `freebuff-cli-release` | Infra-cron `scripts/watch-freebuff-release.sh` (`*/15`), NOT CI | Payload `client_payload.version` becomes `live_version` with NO npm lookup; validated (malformed → unknown, fail-open) and must still differ from pinned |
| `workflow_dispatch` | Manual, optional `version` input | Same fast path; dry-tests the dispatch path without an event |
| Schedule `17 5,17 * * *` | 12h npm fallback (`npm view freebuff version`, 15s timeout) | Fail-open on unknown |

## Gate semantics (`version_gate` job, workflow `if:` only)

- `pinned_version` — from `scripts/vendor-version.txt`.
- `live_version` — empty when unknown. `live_known` — non-empty live.
- `version_changed` — true only when live is known AND differs from pinned.
- `skip` — true only on positively-confirmed SAME (live known AND equal).
- Unknown/empty live fails OPEN (`skip=false`, `version_changed=false`) to a
  full classification run that opens NO PRs and writes NO dashboard data.
- `version_dedupe` stands downstream jobs down when an open PR already
  carries the live version (title match, never duplicates).

## Dual-pin atomicity + merge order

- Pins: `scripts/vendor-version.txt` + `snapshots.json`
  (`upstream_sha`/`vendor_version`) advance in ONE commit via
  `repin-all.sh --bot <live-version>` (exact stamp, no npm lookup).
- Auto re-pin fires only on a confirmed bump with no open drift/port/notices/
  dashboard PR and (for functional drift) a merged wire-port PR for the version.
- Serial merge order: wire → registry → dashboard → re-pin, one green merge
  before the next. Never auto-merge (port and re-pin need human judgment).
