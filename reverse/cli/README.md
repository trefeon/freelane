# reverse/cli/ — official-CLI reference

The official CLI (npm package `freebuff`: thin wrapper resolving,
downloading, verifying and spawning a prebuilt binary — all CLI/TUI code
lives in the binary) is the reference client for everything the proxy
mirrors. Version truth is the published wrapper version; a revision is
identified by **SHA, not tag**.

## Clone handling

- Work from `upstream/freebuff` (gitignored) at the pinned SHA, or set
  `FREEBUFF_REFERENCE_DIR` to a fresh clone. `scripts/check-upstream.sh`
  refuses a possibly-stale default clone without the env override.
- `git show` + LF normalize when snapshotting (CRLF checkouts fake drift).
- Never commit the clone or any part of it.

## Pin-verbatim + codegen

1. Classify first (`scripts/review-wire-drift.sh`, `--exact`).
2. Re-pin atomically (`scripts/repin-all.sh` — both pins, never one).
3. Regenerate (`go run ./backend/cmd/wiregen -upstream <sha>`,
   `scripts/sync-upstream.sh` for the registry mirrors).
4. Verify (`scripts/check-upstream.sh <sha>`, wirefacts tests,
   `TestFallbackParityWithPinnedUpstream`).

Mirrors live at `backend/internal/registry/testdata/upstream/` (byte-identical
copies of the listed vendor files — the list is owned jointly by
`backend/internal/registry/registry.go` `sourceFiles` and
`scripts/check-upstream.sh` `REGISTRY_FILES`; keep the three in sync).
The chat gate keys on the 16 canonical tool definitions in
`backend/internal/convert/testdata/cli-tools.json` (full schemas — skeletons
without schemas fail the gate).

## Finding notes

Per-flow notes live in `reverse/re-kit/` (`CLI-FLOW.md` synthesis;
`ENDPOINTS.md`, `HEADERS.md`, `SESSION.md`, `LOGIN-TUI.md`,
`MODEL-SELECT.md`, `ACCOUNT-REQUEST.md`, `DIVERGENCES.md`, `PORT-MAP.md`,
`TIER-RESET.md`, `ADS.md`, `ADS-VERDICT.md`, `WEB.md`,
`LOCAL-EMU.md` (+ `local-emu.sh`), `CATALOG-DEVICE.md` (0.2.12+ catalog +
device plane), `DESKTOP-ORCHESTRATOR.md` (desktop app session/wire model),
`VENDOR-TOOLS.md` (per-family vendor behavior + gateway verdicts),
`TOOL-CAPTURES.md` (live VPS-lab captures, 2026-10-07),
`capture/` capture scripts + README).
Kit line numbers are pin-era; lines
re-verified at a newer tip carry a mark — check the header before trusting
a line number. The full set is 18 `.md` notes + `capture/`.
