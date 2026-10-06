# devtools/ — local-only proxy dev tools (gitignored, never committed)

Working tools consolidated from box temp folders (2026-09-29).
Canonical maintained tools live in `../scripts/` (committed):
`live-pool-smoke.py`, `device-login.py`, `gen-freebuff-token.sh`.

- `probe729.py` — generic chat probe (`KEY` env, localhost:3457, three
  probes: no-tools / tools / stream-first-chunk). Older equivalent of
  `scripts/live-pool-smoke.py`; kept as-is.
- `fb-smoke*.json` — captured chat-completion response samples.
- `ffsmoke/` — earlier Node smoke rig (smoke/report/dump-models scripts
  + catalog + results), kept as-is, last touched 2026-09-22.
