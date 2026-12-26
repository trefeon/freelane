# Architecture decisions (public subset)

Status: index. This directory carries the decisions that are safe to publish;
the numbered series cited from code comments (ADR-0016, ADR-0019, ADR-0022,
ADR-0027, …) lives in the maintainer's gitignored local dev trail, so a code
comment naming one of those numbers will not resolve to a file here.

The records below are kept as historical documents: a decision record is
never rewritten when the world moves past it. Three are **current** (they
describe the tree as it is today); the rest are **historical — pooled era**
(the account-authenticated side that was excised 2026-10-16, decision record
below). Read a historical record for the reasoning, never as a description
of the current transport.

## Current

| Document | Subject |
|---|---|
| `keyless-lanes.md` | Keyless lanes: a sibling transport for free upstreams — lane vs model, id namespacing, alternative-not-fallback, the refusal taxonomy (including `402` + `Retry-After` throttling), the Zen scope decision; iteration log through 2026-12-26. |
| `freebuff-removal.md` | The excision decision and its slice order: vendor-dead rationale, the keyless-only end state, S0–S5 (landed; legacy DB disposition pending). |
| `local-ci.md` | GitHub Actions removal (2026-10-16): workflows remain removed on the now-public repository; the recorded local run (Taskfile tiers) is the merge gate and releases are manual. |

## Historical — pooled era

| Document | Subject |
|---|---|
| `data-architecture.md` | DB vs env vs JSON vs log vs mem: where each datum lives, the crash/update/backup law, and the unified-store addendum (mem-authoritative, DB-persisted, `.env` seed-only) — the addendum still describes the surviving store; the pooled-era tables it names await the DB disposition decision. |
| `tool-name-translation.md` | Client tool names on the wire: one mapper per request, ownership by the ordered pass, and universal wire-name legalization — the wire grammar this defended no longer exists. |
| `pool-only-removal.md` | Bridge/hybrid excision: pool-only routing, bridge knobs deleted not deprecated. |
| `smart-probe.md` | The quota prober: what shipped, why it is trigger-based rather than sweeping, and the knobs. |
| `claim-rotate-closed.md` | Dead-claim wedge: the 409 admission rotation with exactly one fresh-claim retry. |
| `ordered-account-placement.md` | Ordered account placement: prefer the lowest-index account that can serve a turn; the seat tradeoff and why it was opt-in. |
| `locality-timezone.md` | Session locality and timezone alignment for the account-authenticated wire. |

House style for a decision record: a status line, non-goals, the rules or
eligibility conditions, the constants and knobs with their defaults, the files
it touches, and how it is verified. Citations are symbols plus the HEAD SHA
they were read at (e.g. `lanes.ResolveModel` in
`backend/internal/lanes/resolve.go`), never bare `path:line` numbers, which
rot on every edit.

Citation policy: a claim that cannot be re-checked against this repo carries
its source revision + fetch date, or is labeled ASSUMED. Live figures (model
specs, output caps, quotas) are never pinned as fact in prose — the in-repo
lane table (measured by probe) or the live probe itself is the source of
truth.
