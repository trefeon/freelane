# devdocs/ — FreeBuff CLI reverse-engineering notes (vendor 89703d78126e)

Local research notes only. Gitignored, never committed, no PR/CI/deploy.
Tree: `upstream/freebuff` at 89703d78126e ("Sync public snapshot
from freebuff-private"). Repo: `backend/`, `frontend/`.

## Index

- `01-freebucks-meter.md` — prices source, charge/refund/refill,
  wallet, metered-vs-unmetered incl model flags.
- `02-session-wire.md` — endpoint envelope, headers, statuses,
  session lifecycle.
- `03-repo-implementation.md` — mechanic-to-file:symbol map plus
  known stale-copy hits to fix.
- `04-open-questions.md` — `[INFERENCE]`-marked unknowns + next probes.

Kept tool files (not notes, do not delete):

- `maps/cli-remap-92c4f5ef8.md` — older-vendor header/gate remap.
- `token_ref/reference.py` — token tooling reference.

## Re-research protocol (classify-before-refresh)

Learned from upstream syncs: `scripts/wire-drift-latest.json` still
anchors an older vendor, and refreshing the baseline before
classifying hides FUNCTIONAL rows (review-then-diff reports
all-SAME against the new anchors).

1. Diff the fresh tree against the pinned vendor first;
   classify each delta (cosmetic / functional / note-only).
2. Only then refresh baselines/snapshots.
3. Never carry a sentence from an older note without
   re-verifying it against the fresh tree at path:symbol.
4. Claims the tree cannot prove are marked `[INFERENCE]`.
