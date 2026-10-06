# Deploy auto-repin runbook (compose installs)

Hands-free GHCR repin: `scripts/deploy-auto-repin.sh` keeps a compose
install on the latest stable release with zero manual maintenance. It is the
only supported unattended path — never combine it with another updater.

## Trigger choice

**Cron polling the GitHub releases API (default).** The script resolves
`GET /repos/<owner>/<repo>/releases/latest`, compares it to the running
container image, and deploys only on a stable `vX.Y.Z` difference.

- **Why not Watchtower:** Watchtower tracks the floating `:latest` tag and
  restarts on any new image — that reintroduces the exact stale-`:latest`
  revert class this program eliminates (bare `:latest` recreates reverted the
  box twice), and it restarts with no backup, no verify gate, and no pooled
  check. It also cannot distinguish stable releases from rebuilds.
- **Why not a release webhook:** a webhook needs a public listener plus a
  shared secret on the deploy host — new attack surface and new failure modes
  for a box whose worst case is "update an hour late". Cron polling is
  self-contained and fails open (unknown live version = no-op, retry next tick).
- **Why not a systemd timer:** heavier for the same job (two unit files plus
  `daemon-reload` on every script change) with no extra safety. The script
  self-serializes (flock, mkdir fallback), so a one-line cron entry is the
  whole scheduler. A timer unit remains a fine alternative if the host already
  standardizes on timers — the script needs no changes, only the schedule.

Poll hourly (`17 * * * *`); releases are infrequent and every tick is a cheap
API GET plus a `docker inspect` when already pinned. GitHub's unauthenticated
rate limit (60 req/h) covers one host; fleets should set `GH_TOKEN` or stagger
minutes.

## Install / enable

1. Copy this checkout's `scripts/` and `docker-compose.yml` to the deploy
   host (or `git clone` the release tag there). The script defaults to the
   checkout it lives in (`--compose-dir` overrides).
2. Store the dashboard admin token where cron can read it but nobody else:
   `install -m 600 /dev/null /etc/freebuff-proxy/admin-token`, then write the
   token value into that file (0600, root-owned; never in the crontab line).
3. Add the cron entry (replace the script path with the real one):
   `17 * * * * ADMIN_TOKEN="$(cat /etc/freebuff-proxy/admin-token)" /opt/freebuff-proxy/scripts/deploy-auto-repin.sh >>/var/log/deploy-auto-repin.log 2>&1`
4. Keep the checkout's `.env` as-is: `VERSION` is passed in the process
   environment per invocation and must NOT be written into `.env`
   (compose interpolation would then pin every manual command too, and env
   beats the mounted `.env` for gateway keys).

## Verify

- `scripts/deploy-auto-repin.sh --help` — usage, no dependencies.
- `scripts/deploy-auto-repin.sh --check` — poll + compare only; prints
  `already pinned` or the pending `old -> new` pair. Safe to run anytime.
- `scripts/deploy-auto-repin.sh --dry-run` — resolves the target and prints
  the exact deploy plan without changing anything.
- After a scheduled run: `tail /var/log/deploy-auto-repin.log` shows
  `deploy GREEN ... on <image>` (or the no-op lines); then
  `curl -s http://127.0.0.1:3457/healthz` answers
  `{"status":"ok","mode":"pooled",...}`.

## What a deploy does (in order)

1. Resolve latest stable release; fail open on lookup failure.
2. Refuse prerelease tags (`-rc`/`-beta` publish no image) and non-GHCR
   running images (local dev builds are never clobbered).
3. `docker compose pull` the pinned image — a failed pull changes nothing.
4. `stop` the container, then `backup-state.sh` (stopped DB = consistent
   copy + counts manifest). Backup failure restarts the old image and blocks.
5. `VERSION=<tag> up -d`, wait ~60s for `/healthz` 200.
6. Assert `/healthz` `mode` is `pooled` (default; `--no-mode-check` skips),
   then the full `verify-state.sh` gate (strict no-op boot + manifest counts).
7. On green: `docker tag <new> :latest` so an accidental bare `up` cannot
   revert. On any trip: restart the previous image and print the rollback note.

## Rollback (automatic + manual)

Automatic: every gate trip restarts the previous image (still local) and exits
nonzero; the recovery copy stays under `./state-recovery/<stamp>-autorepin/`.

Manual (only if the trip mentions migrate/counts divergence — the new build
may have touched the live DB before failing):

1. `ls -t ./state-recovery/*/manifest.txt | head -1` — the blessed manifest.
2. Stop the container, copy that recovery `freebuff.db` over the live DB path,
   restart the previous pinned image (`VERSION=<prev-tag> docker compose up -d`).
3. Re-run `scripts/verify-state.sh --manifest <that manifest>` — green means
   the box is back; file an issue with the log tail before retrying the release.

DB restore is deliberately manual: auto-restoring a database can destroy the
evidence of what the new build changed. The script never deletes recovery dirs.

## Scope notes

- Binary installs (systemd service, `freebuff-ops -update`) are NOT covered:
  the dashboard update badge stays badge-only there until an explicit opt-in
  auto-update design lands (checksums-required, stable-tags-only, disabled
  under docker, service restart after swap).
- Prerelease tags never auto-deploy; pin them by hand with
  `VERSION=<tag> docker compose pull && VERSION=<tag> docker compose up -d`
  if you want to trial one.
