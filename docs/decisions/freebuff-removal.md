# Freebuff removal: the pooled side is excised

Status: accepted · 2026-10-16 · slice S0 of the Freebuff-removal workstream.
Plan (local dev trail): `devdocs/plans/2026-10-16-freebuff-removal.md`.

## Context

The Freebuff vendor is dead to this project (owner, 2026-10-15): the upstream
no longer supplies usable free capacity and its availability posture is
region-locked. The gateway pivoted to keyless lanes
(`docs/decisions/keyless-lanes.md`), whose first live lane — Kilo Gateway —
landed 2026-10-15 (PR #140). The keyless loop runbook's non-goal ("do not fix
the upstream Freebuff wire; that lane stays as it is") assumed a live vendor
and is superseded by this decision.

## Decision

Excise the account-pooled Freebuff side of the gateway outright; it is not
kept dormant behind a flag. The end state is a keyless-only free-AI gateway:
the OpenAI / Responses / Anthropic surfaces, the lane table + transport
(`internal/lanes`, `internal/lanewire`), the store, and the dashboard shell
stay; the wire client, pool, sessions, runs, credential discovery, vendor
pins and the drift/CI machinery go.

Slices — one PR each, serial, local gates green:

- **S0** — this record.
- **S1** — drift/CI amputation: `upstream-drift.yml`, the drift/parity
  scripts, `wire-baseline.tsv`, `vendor-version.txt`, the drift docs, and
  every dangling reference in README/AGENTS/CI docs. (Lands with this
  record.)
- **S2** — `convert` classification: keep the normalization IR; delete the
  Freebuff wire-grammar files (16-tool floor, official-signature tool
  renaming, generated tool names).
- **S3** — core amputation: `pool`, `session`, `runs`, `upstream`,
  `clicreds`, `registry`, `wirefacts`, `modelcat`, `stealth`, `egress`, the
  server pool path, config knobs, cli wiring, and their tests; the pinned
  wire snapshots die with `wirefacts`.
- **S4** — dashboard: pool cards out, lane views in, openapi + `dist`.
- **S5** — identity sweep: README/AGENTS/docs rewrite, the
  `X-Freelane-Served-Model` header decision, DB table disposition, ops trim.

## Consequences

- Until S3 lands the pooled path still compiles and serves; the drift
  machinery is gone, so the pinned snapshots are frozen by design (they are
  deleted in S3).
- The dashboard still renders the compiled `upstream_drift.json` snapshot —
  stale by design now — until S4 removes it.
- No new vendor pins, drift workflows, or sync scripts may be added; wire
  work is frozen while the wire client is excised.

## Verification

Per slice: `gofmt`/build/vet, archtest, affected packages, the fast tier;
S3+ add a local smoke (lane models + one real keyless turn). CI runs
whatever the account billing state allows — as of 2026-10-16 hosted jobs
are blocked by an account-level billing annotation, so the recorded local
gates are the gate.

## Completion addendum (2026-12-26)

S1–S5 are landed: the pooled side, vendor/drift machinery, and pooled-era
dashboard views are gone, and `backend/` is the keyless-only gateway. The
"until S3/S4 lands" notes above describe the S0 state and are kept as
history. Remaining follow-up: the legacy pooled-era SQLite tables await the
DB-disposition decision (`docs/REPO-MAP.md`).
