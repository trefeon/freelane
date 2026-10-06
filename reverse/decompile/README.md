# reverse/decompile/ — binary carve + struct recovery

The npm wrapper ships no logic; the prebuilt binary holds all CLI/TUI code.
When the clone (TypeScript sources) and the wire disagree, the binary wins:
**binary > live capture > vendor clone > gateway code**.

## Rules

- Carve in the lab, publish shapes. Binaries, dumps and decompiler project
  files never enter the repo (no rule allowlists them — keep it that way).
- Recovered structs land as tracked notes in `reverse/re-kit/` or as
  pinned testdata (`backend/internal/registry/testdata/upstream/`,
  `backend/internal/wirefacts/testdata/wire/`), never as pasted binary blobs.
- Every recovered claim cites binary version + capture date + clone SHA so
  the drift bot can re-verify it on the next re-pin.
- UI copy, picker rows and ad machinery move constantly with no chat-wire
  change: per-revision CLI deltas are consumed, not maintained — wire-relevant
  deltas surface through `review-wire-drift.sh --exact` and land via the port
  flow (`docs/UPSTREAM.md` §1), never via prose edits.

## Pointers

- Large local vendor mirror (read-only source material): `reference/` (ignored).
- Struct-recovery precedent: `backend/internal/upstream/` parse files
  (`session_parse.go`, `classify.go`) plus their `_test.go` verbatim pins.
