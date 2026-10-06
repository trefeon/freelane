# reverse/ — reverse-engineering kit (method index)

How this repo learns the official FreeBuff CLI and its wire, and how that
knowledge lands in the gateway without hand-copy drift.

## Authority order

1. Official CLI **binary** behavior (what it actually sends).
2. **Live capture** of the official CLI (shapes from your own lab runs).
3. **Vendor clone** (`upstream/freebuff` at the pinned SHA).
4. Gateway code (mirrors the above; never the other way around).

## Method rules

- **Vendor-clone-is-truth**: the clone is read at a pinned SHA, never
  `main`. Cite SHA + file path for every claim.
- **Pin-verbatim**: pins move together, never alone, and only via
  `scripts/repin-all.sh`. Never hand-edit a pin or paste current numbers
  into prose — name procedures and paths, not values.
- **Codegen over hand-ports**: registry/testdata mirrors and wirefacts
  constants are generated (`sync-upstream.sh`, `wiregen`), then verified
  (`check-upstream.sh`, wirefacts tests). Hand edits to generated files
  are drift by definition.
- **Classify-first**: run the drift classifiers
  (`review-wire-drift.sh`, `--exact`) BEFORE refreshing any baseline;
  classifying after a refresh reports all-SAME and hides FUNCTIONAL rows.
- **Serial chain**: version_gate → drift → wire → registry → dashboard →
  re-pin merges strictly in order, one green merge before the next, re-pin
  last. Never auto-merge.

## Layout

| Path | Job |
|---|---|
| `reverse/cli/` | Official-CLI reference: clone handling, pin rules, codegen flow, plus the six `CLI-*.md` analysis notes (moved in from `upstream/` 2026-10-06 so all tracked context lives here; raw `upstream/freebuff` clone + npm dirs stay ignored in place — scripts address them by path) |
| `reverse/mitm/` | Capture rig: probes, shapes-only rule, lab-only note |
| `reverse/decompile/` | Binary carve + struct recovery, authority notes |
| `reverse/rig/` | Lab rig (absorbed `devtools/` 2026-10-06): repro/probe scripts, smoke samples, mitm tooling + redacted dumps |
| `reverse/re-kit/` | Tracked finding notes (CLI flow, endpoints, session, login, tiers…) |
| `docs/UPSTREAM.md` | Single upstream note: wire order, pin procedure, port ledger |

## Pins (by path only — values live in the files)

> Pin-verbatim: pins move together, never alone, and only via
> `scripts/repin-all.sh`. Never hand-edit a pin or paste current numbers
> into prose — name procedures and paths, not values.

- `scripts/vendor-version.txt` + `backend/internal/wirefacts/testdata/wire/snapshots.json`
  (`upstream_sha` / `vendor_version` / `llm_providers_version` / `bun_version`) — the quad pin; `repin-all.sh` moves all four.
- `backend/internal/registry/testdata/upstream/` — byte-identical vendor mirrors,
  refreshed by `scripts/sync-upstream.sh`.
- `backend/internal/convert/testdata/cli-tools.json` — the 16-definition canonical floor.

## Ignored corpora (by path only — never commit)

- `upstream/freebuff` — vendor clone. Point `FREEBUFF_REFERENCE_DIR` at a fresh
  clone; every drift script refuses a stale gitignored default without it.
- `reference/` — large local vendor mirror, read-only source material.
- `reverse/rig/mitm/` — capture tooling and redacted dumps; keys (`*.pem`) stay gitignored and local-only.

## Where the pre-purge docs went

The purge (`dc27b981`) intentionally deleted the old scattered set; this
`reverse/` tree is its curated successor. **No redirect stubs**: resurrecting
the old paths would undo the purge. Mapping for archaeologists:

| Old path | Successor |
|---|---|
| `docs/UPSTREAM-CLI.md` | Absorbed by `docs/UPSTREAM.md` (§4 + ledger); method by `reverse/cli/` |
| `docs/UPSTREAM-CARVE.md` | `reverse/decompile/` |
| `docs/CLI-PARITY-PORT.md` | Absorbed by `docs/UPSTREAM.md`; residue in `reverse/re-kit/DIVERGENCES.md`, `PORT-MAP.md` |
| `docs/MITM-CAPTURE.md`, `docs/LIVE-CAPTURE.md` | `reverse/mitm/`; capture scripts in `reverse/re-kit/capture/` |
| `docs/UNIVERSAL-GATEWAY-PLAN.md`, `docs/UNIVERSAL-GATEWAY-PROBES.md`, `docs/UNIVERSAL-CLIENTS.md` | Design landed in `backend/internal/convert/` (see `docs/decisions/tool-name-translation.md`); method by `reverse/` |
| `docs/UPSTREAM-PORT-QUEUE.md` | Absorbed by `docs/UPSTREAM.md` (§3 ledger) |
| `docs/reverse-guide/*` | `reverse/` (incl. `reverse/re-kit/`) |

Known residue: Go comments plus a few probe/kit notes still cite the old
`docs/` paths as historical provenance (the purge left them; Go edits are
out of scope for this lane). Follow-up: repoint those citations at this tree.
