# Security Policy

## Supported Versions

Only the latest release on `main` is supported with security fixes.

## Reporting a Vulnerability

Please do **not** open a public GitHub issue for suspected security vulnerabilities.

Report vulnerabilities privately using [GitHub Security Advisories](https://github.com/trefeon/freelane/security/advisories/new) with:

- A clear description of the issue and affected endpoint or component
- Minimal reproduction steps or proof of concept
- Any suggested mitigation or patch

## Security Model & Operator Guidance

Key security invariants enforced in the codebase:

- **Loopback-first bind (`LISTEN_ADDR=127.0.0.1:3457`):** Default host bind is loopback-only. Under Docker Compose, the container listens on `:3457` and publishes `3457:3457`; bind `127.0.0.1:3457:3457` on the host if you do not intend to expose the port publicly.
- **Unauthenticated observability endpoints:** `GET /healthz` and `GET /metrics` are unauthenticated by design so orchestrators and probes work without credentials. Do not expose them directly to untrusted networks without a reverse proxy.
- **Optional client auth (`API_KEYS`):** When `API_KEYS` is empty, `/v1/*` is open to any caller able to reach `LISTEN_ADDR`. Set `API_KEYS` before exposing the gateway beyond localhost.
- **Dashboard authentication (`ADMIN_TOKEN`):** The embedded `/admin` dashboard ships with factory password `123456`. Rotate `ADMIN_TOKEN` before exposing the port, and set `ADMIN_FORCE_SECURE_COOKIES=true` (or send `X-Forwarded-Proto: https`) behind TLS. Disable the dashboard completely with `DASHBOARD_ENABLED=false` for headless deployments.
- **Local state file permissions (`DB_PATH`):** The SQLite store (default `./data/freelane.db`) holds dashboard-saved settings overlays and is created with mode `0600`. Never commit `.env` or database files.
- **Keyless upstream invariant:** Built-in lanes declare `Auth: none`; the lane transport refuses static upstream `Authorization` headers and does not store upstream account credentials.
