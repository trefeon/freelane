# reverse/rig/ — lab rig (moved from `devtools/` 2026-10-06; old path removed)

Working tools consolidated from box temp folders (2026-09-29).
Canonical maintained tools live in `../../scripts/` (committed):
`live-pool-smoke.py`, `device-login.py`, `gen-freebuff-token.sh`.

- `probe729.py` — generic chat probe (`KEY` env, vps-us gateway default,
  three probes: no-tools / tools / stream-first-chunk). Older equivalent of
  `scripts/live-pool-smoke.py`; kept as-is.
- `chain-repro.py` — full CLI-chain replay (`FB_AUTH_TOKEN` env; bills then refunds a session hour).
- `fb-smoke*.json` — captured chat-completion response samples.
- `ffsmoke/` — earlier Node smoke rig (smoke/report/dump-models scripts
  + catalog + results), kept as-is, last touched 2026-09-22.
- `mitm/` — capture tooling + redacted logs; `*.pem` keys local-only.
- `probe/` — ban-matrix + void-turn probe scripts (env keys only).
