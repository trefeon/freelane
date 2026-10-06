# Upstream binary carve — method note

> Successor context: `reverse/decompile/` + `reverse/mitm/`; this note retained as method narrative.

When the vendor git clone is silent or the installed CLI has moved past the
pinned source, carve the ground truth out of the shipped binary itself.
Authority order: **binary > traffic capture > public clone.**
Adapted from a friend's runbook (their paths/commands don't apply here);
procedure generalized to this repo. No bundle is committed — the carve is a
local audit input like `$FREEBUFF_REFERENCE_DIR`, never tracked.

## 0. Pin the artifact first

The CLI self-updates in place: the installed path holds whatever version is
current, not the one you intended. Never assume the version, and never trust
a carve from an unidentified binary.

- Record size + mtime + sha256 of the binary before carving.
- Read the version literal out of the bytes (e.g. a `CODEBUFF_CLI_VERSION`
  marker); cross-check it against the published npm `binaryChecksums`.
  A mismatch is data — record it, don't wave it through.
- Our pins live in `backend/internal/wirefacts/testdata/wire/snapshots.json`
  (`upstream_sha`) + `scripts/vendor-version.txt`, verified by
  `scripts/check-upstream.sh`. A carve that disagrees with the pin starts a
  drift-classification round (`scripts/review-wire-drift.sh`), not a re-pin.

## 1. Carve the JS bundle (Bun single-file executables)

A Bun bundle embeds its sources between a `// @bun` line and a
`//# debugId=<hex>` trailer. Locate boundaries by byte offset with
line-anchored search; the module you want is the `// @bun` whose start is
nearest above the matching trailer. Confirm by size agreement against the
previous version's carve (±1% — a wrong region is wildly off).

Traps (all reproduced by the source runbook):

1. **Unanchored `// @bun` is a decoy.** Without `^` you also match CJS
   wrappers containing `// @bun @bytecode` — tens of MB of bytecode, not
   source. Always anchor, always size-check.
2. **`node --check` is necessary, not sufficient.** It passes on any valid
   module; it never tells you it's the right one. Size agreement is the
   real check.
3. **Beautifiers silently no-op on 5 MB inputs.** Prettier exits 0 while
   leaving the file byte-identical. Verify with two checks: line count must
   explode vs the minified file, and `cmp` against the input must differ.
   Cite minified byte offsets (`off N`) and pretty line numbers (`LNNNNNN`)
   explicitly — they are never interchangeable.
4. **Capture-export scripts hardcode output paths.** Parameterize the
   destination per capture into a new directory, or one run silently
   overwrites the previous capture. The raw capture (`.mitm`) is the source
   of truth — re-export to recover. Verify flow counts against the
   documented value per capture.

## 2. Audit discipline for parity lanes

Brief every drift-classification round with these (they exist because a
prior round produced ~40 findings, roughly half false positives):

- **The bar for REAL is four-part:** established by binary/capture (never
  by public-clone silence) · not a documented deliberate decision · actually
  wrong (would the server detect AND act on it) · fixing it doesn't trade one
  divergence for another. Else `REFUTED`, `DELIBERATE`, or `UNRESOLVED` —
  and `UNRESOLVED` is a legitimate verdict.
- **Frame as DELTA, not re-audit.** The prior surface was audited to
  exhaustion; `UNCHANGED` is the expected result and a high nothing-changed
  count is success.
- **Evidence rules:** search string literals, not identifiers (minification
  destroys names, preserves literals) · never filter flows on a `Date`
  *request* header (it's a response header) · beautifier artifacts
  (`T_$ = 9e4`-style expansions) are not evidence · one capture is one run:
  strong for what it contains, weak for what it omits — never read absence
  as permission, never dismiss for lack of a showing.
- **Self-test the gate.** A parity gate that cannot go red is worse than no
  gate: reintroduce each known regression periodically and require failure.
  (Not yet implemented here — see `scripts/review-wire-drift.sh` for the
  current classifier this would harden.)

## 3. What was deliberately NOT adopted

Their repo layout (`work/binNNN`, `scripts/freshness/`, vitest gates,
public/private snapshot flow, launchd/plist anecdotes) — none of it maps to
this tree. Their version pins and offsets are per-artifact and expire with
the next CLI release; only the method above carries over.
