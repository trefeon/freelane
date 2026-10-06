# reverse/mitm/ — capture rig (shapes only, lab only)

## Lab-only

Captures run against your own accounts in an isolated lab. Capture material
is working data, never repo content: raw dumps live under `devtools/mitm/`
(gitignored) or stay out of the tree entirely.

## Shapes-only rule

Record shapes, endpoints, sequences and status codes — never tokens, keys,
cookies, fingerprints or personal identifiers. Every sample committed
anywhere (`devdocs/re-kit/`, testdata, fixtures) must be redacted; no
hostnames, IPs, local paths or key material in tracked files.

Per-turn wire order and the canonical chat shape are documented in
`docs/UPSTREAM.md` §2 (procedures and shapes, never current numbers).

## Rig

- `scripts/chat-tools-probe.py`, `scripts/free-tier-gate-probe.py` — gate
  probes (definition-vs-gate matrix; the free-tier gate keys on tool
  DEFINITIONS).
- `scripts/device-login.py`, `scripts/gen-freebuff-token.sh` — lab login helpers.
- `scripts/live-pool-smoke.py` — live smoke against your own pool.
- `devdocs/re-kit/capture/` — checked-in capture scripts plus its README;
  `devdocs/re-kit/LOCAL-EMU.md` + `local-emu.sh` for the local emulator.

Redirect handling is load-bearing: the CLI follows redirects by re-issuing
method + headers + body at the `Location` — any replay rig must do the same.
