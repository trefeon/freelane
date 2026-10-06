#!/usr/bin/env bash
# deploy-auto-repin.sh — hands-free GHCR repin for compose installs.
#
# Polls the latest stable GitHub release, and when the running container is
# behind: pull the pinned image first (zero disruption), then stop, snapshot
# the live store (backup-state.sh — a stopped DB checkpoints its WAL, so the
# copy is consistent), recreate with VERSION=<tag> (never bare `:latest`),
# and prove the cutover with verify-state.sh plus a /healthz pooled-mode
# check. Any failure prints ROLL BACK and exits nonzero; the rollback path
# restarts the previous image (still local — pull never prunes it).
#
# Trigger: cron on the deploy host (NOT a CI workflow, NOT a webhook, NOT
# Watchtower — see docs/DEPLOY-AUTO-REPIN.md for the choice). Suggested:
#   17 * * * * ADMIN_TOKEN="$(cat /etc/freebuff-proxy/admin-token)" /path/to/freebuff-proxy/scripts/deploy-auto-repin.sh >>/var/log/deploy-auto-repin.log 2>&1
# Overlapping cron runs serialize on a lock file (flock when present, else a
# mkdir guard), so a slow pull can never stack a second cutover behind it.
#
# Credential rule: ADMIN_TOKEN is read from the environment for the verify
# gate only — never printed, never logged (verify-state.sh enforces the same).
#
# Modes:
#   (default)            full repin when behind; no-op when already pinned.
#   --check              poll + compare only, never mutate (safe for testing).
#   --dry-run            resolve + print the exact plan, change nothing.
#   --pin VERSION        deploy VERSION instead of the polled latest (guarded
#                        by the same stable-tag + verify + rollback path).
#
# Usage:
#   scripts/deploy-auto-repin.sh [--check] [--dry-run] [--pin VERSION]
#     [--repo OWNER/REPO] [--container NAME] [--base URL]
#     [--compose-dir DIR] [--expect-mode MODE | --no-mode-check]
set -euo pipefail

REPO="trefeon/freebuff-proxy"
IMAGE="ghcr.io/trefeon/freebuff-proxy"
CONTAINER="freebuff-proxy"
BASE="http://127.0.0.1:3457"
COMPOSE_DIR=""
EXPECT_MODE="pooled"
CHECK=0
DRYRUN=0
PINNED=""

while [ $# -gt 0 ]; do
  case "$1" in
    --check) CHECK=1; shift ;;
    --dry-run) DRYRUN=1; shift ;;
    --pin) PINNED="${2:?--pin needs a value}"; shift 2 ;;
    --repo) REPO="${2:?--repo needs a value}"; shift 2 ;;
    --container) CONTAINER="${2:?--container needs a value}"; shift 2 ;;
    --base) BASE="${2:?--base needs a value}"; shift 2 ;;
    --compose-dir) COMPOSE_DIR="${2:?--compose-dir needs a value}"; shift 2 ;;
    --expect-mode) EXPECT_MODE="${2:?--expect-mode needs a value}"; shift 2 ;;
    --no-mode-check) EXPECT_MODE=""; shift ;;
    -h|--help) sed -n '2,31p' "$0"; exit 0 ;;
    *) echo "unknown arg: $1" >&2; exit 2 ;;
  esac
done

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
if [ -z "$COMPOSE_DIR" ]; then
  if [ -f "$SCRIPT_DIR/../docker-compose.yml" ]; then
    COMPOSE_DIR="$SCRIPT_DIR/.."
  else
    COMPOSE_DIR="$(pwd)"
  fi
fi
[ -f "$COMPOSE_DIR/docker-compose.yml" ] || { echo "ERROR: no docker-compose.yml in $COMPOSE_DIR (pass --compose-dir)" >&2; exit 2; }

need() { command -v "$1" >/dev/null 2>&1 || { echo "ERROR: $1 not found on this host" >&2; exit 2; }; }
need curl
HAVE_DOCKER=1; command -v docker >/dev/null 2>&1 || HAVE_DOCKER=0

# --- resolve the target release (fail-open: unknown live version is a no-op;
# the release is still one cron tick away, never a broken deploy). ---
LIVE_TAG=""
if [ -n "$PINNED" ]; then
  LIVE_TAG="$PINNED"
  # Normalize v1.9.0 -> 1.9.0 for the GHCR tag (release.yml strips the v).
  LIVE_TAG="${LIVE_TAG#v}"
  echo "pinned target: $PINNED (tag $LIVE_TAG)"
else
  API_JSON="$(curl -sSL --max-time 15 -H 'Accept: application/vnd.github+json' \
    "https://api.github.com/repos/$REPO/releases/latest" 2>/dev/null || true)"
  if command -v python3 >/dev/null 2>&1; then
    LIVE_TAG="$(printf '%s' "$API_JSON" | python3 -c 'import json,sys; print(json.load(sys.stdin).get("tag_name",""))' 2>/dev/null || true)"
  else
    LIVE_TAG="$(printf '%s' "$API_JSON" | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' | head -1)"
  fi
  LIVE_TAG="$(printf '%s' "$LIVE_TAG" | tr -d '\r\n \t')"
  if [ -z "$LIVE_TAG" ]; then
    echo "live version unknown (release lookup failed); not deploying — next tick retries."
    exit 0
  fi
  echo "latest stable release: $LIVE_TAG"
fi

# Stable tags only (mirrors release.yml: hyphenated prereleases publish no
# image, so deploying one would pin a tag that does not exist).
case "$LIVE_TAG" in
  v[0-9]*.[0-9]*.[0-9]*|v[0-9]*.[0-9]*.[0-9]*) ;;
  *) echo "target $LIVE_TAG is not a stable vX.Y.Z tag; refusing (prereleases publish no image)."; exit 0 ;;
esac
case "$LIVE_TAG" in
  *-*) echo "target $LIVE_TAG carries a prerelease suffix; refusing."; exit 0 ;;
esac
TARGET_TAG="${LIVE_TAG#v}"
TARGET_IMAGE="$IMAGE:$TARGET_TAG"

# --- compare against the running container ---
RUNNING_IMAGE=""
if [ "$HAVE_DOCKER" = "1" ] && docker inspect "$CONTAINER" >/dev/null 2>&1; then
  RUNNING_IMAGE="$(docker inspect -f '{{.Config.Image}}' "$CONTAINER" 2>/dev/null || true)"
fi
if [ -n "$RUNNING_IMAGE" ]; then
  echo "running image: $RUNNING_IMAGE"
  if [ "$RUNNING_IMAGE" = "$TARGET_IMAGE" ]; then
    echo "already pinned at $TARGET_IMAGE; nothing to do."
    exit 0
  fi
  case "$RUNNING_IMAGE" in
    "$IMAGE:"*)
      PREV_TAG="${RUNNING_IMAGE##*:}" ;;
    *)
      echo "ERROR: running image is not a $IMAGE build ($RUNNING_IMAGE) — likely a local dev build; refusing to clobber it." >&2
      exit 1 ;;
  esac
else
  if [ "$HAVE_DOCKER" = "0" ]; then
    [ "$CHECK" = "1" ] || [ "$DRYRUN" = "1" ] || { echo "ERROR: docker not found on this host" >&2; exit 2; }
    echo "note: docker not found — cannot compare the running image (plan only)."
  else
    echo "note: container $CONTAINER absent — fresh-install path (no backup, no rollback)."
    PREV_TAG=""
  fi
fi

if [ "$CHECK" = "1" ]; then
  if [ -n "$RUNNING_IMAGE" ]; then
    echo "repin pending: $RUNNING_IMAGE -> $TARGET_IMAGE (run without --check to deploy)."
  else
    echo "repin target: $TARGET_IMAGE."
  fi
  exit 0
fi

PLAN="pull $TARGET_IMAGE, stop $CONTAINER, backup-state.sh, VERSION=$TARGET_TAG up -d, verify-state.sh + /healthz mode=${EXPECT_MODE:-any}"
if [ "$DRYRUN" = "1" ]; then
  echo "dry-run plan: $PLAN; tag-sync :latest after green. No changes made."
  exit 0
fi

# --- pre-flight (fail closed: no gate without ADMIN_TOKEN, no overlap) ---
[ "$HAVE_DOCKER" = "1" ] || { echo "ERROR: docker not found on this host" >&2; exit 2; }
[ -n "${ADMIN_TOKEN:-}" ] || { echo "ERROR: ADMIN_TOKEN is unset — verify-state.sh cannot gate the cutover, refusing to deploy." >&2; exit 2; }
command -v flock >/dev/null 2>&1 && HAVE_FLOCK=1 || HAVE_FLOCK=0
LOCK_FILE="$COMPOSE_DIR/.deploy-auto-repin.lock"
if [ "$HAVE_FLOCK" = "1" ]; then
  exec 9>"$LOCK_FILE"
  flock -n 9 || { echo "another deploy-auto-repin run holds $LOCK_FILE; exiting."; exit 0; }
else
  mkdir "$LOCK_FILE" 2>/dev/null || { echo "another deploy-auto-repin run holds $LOCK_FILE; exiting."; exit 0; }
  trap 'rmdir "$LOCK_FILE" 2>/dev/null || true' EXIT
fi

cd "$COMPOSE_DIR"
compose() { VERSION="$1"; shift; VERSION="$VERSION" docker compose "$@"; }

# Pull first: a failed pull changes nothing, the old container keeps serving.
echo "pulling $TARGET_IMAGE ..."
VERSION="$TARGET_TAG" docker compose pull --quiet || { echo "ERROR: pull of $TARGET_IMAGE failed — container untouched, next tick retries." >&2; exit 1; }

rollback_to_prev() { # $1=reason — restart the previous image, then report.
  echo "GATE TRIP — ROLL BACK: $1" >&2
  if [ -n "${PREV_TAG:-}" ]; then
    echo "restarting previous image $IMAGE:$PREV_TAG ..." >&2
    VERSION="$PREV_TAG" docker compose up -d >&2 || true
    wait_healthy || true
  fi
  cat >&2 <<EOF
rollback note: container is back on ${PREV_TAG:-unknown} (or was already absent).
If verify-state.sh tripped on migrate/counts, the new build may have touched
the live DB before failing — compare live counts against the recovery copy:
  ls -t ./state-recovery/*/manifest.txt | head -1
Restore is MANUAL (never auto-restore a DB): stop the container, copy the
recovery freebuff.db over the live path, restart the previous image, re-run
scripts/verify-state.sh --manifest <that manifest>. See docs/DEPLOY-AUTO-REPIN.md.
EOF
  exit 1
}

wait_healthy() { # poll /healthz 200 (up to ~60s)
  for _ in $(seq 1 30); do
    CODE="$(curl -s -o /dev/null -w '%{http_code}' --max-time 5 "$BASE/healthz" 2>/dev/null || true)"
    [ "$CODE" = "200" ] && return 0
    sleep 2
  done
  return 1
}

# Stop BEFORE backup: a stopped DB checkpoints its WAL into the main file,
# so the plain copy is consistent (backup-state.sh refuses a running
# container without --live).
if docker inspect "$CONTAINER" >/dev/null 2>&1; then
  echo "stopping $CONTAINER for a consistent snapshot ..."
  docker compose stop "$CONTAINER"
fi
STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
RECOVERY_DIR="./state-recovery/${STAMP}-${CONTAINER}-autorepin"
if ! "$SCRIPT_DIR/backup-state.sh" --container "$CONTAINER" --out-dir "$RECOVERY_DIR"; then
  echo "backup failed — restarting previous image to end the downtime." >&2
  [ -n "${PREV_TAG:-}" ] && VERSION="$PREV_TAG" docker compose up -d || true
  echo "ERROR: no manifest, deploy blocked. Container restarted on previous image." >&2
  exit 1
fi
MANIFEST="$RECOVERY_DIR/manifest.txt"

echo "recreating on $TARGET_IMAGE ..."
VERSION="$TARGET_TAG" docker compose up -d || rollback_to_prev "compose up failed"
wait_healthy || rollback_to_prev "/healthz did not answer 200 within ~60s"

# Pooled-mode check: /healthz is {"status":"ok","mode":"pooled",...} — a boot
# that lost its pool (empty store) must not pass the gate.
if [ -n "$EXPECT_MODE" ]; then
  HZ_BODY="$(curl -s --max-time 10 "$BASE/healthz" 2>/dev/null || true)"
  HZ_MODE=""
  if command -v python3 >/dev/null 2>&1; then
    HZ_MODE="$(printf '%s' "$HZ_BODY" | python3 -c 'import json,sys; print(json.load(sys.stdin).get("mode",""))' 2>/dev/null || true)"
  else
    HZ_MODE="$(printf '%s' "$HZ_BODY" | grep -o '"mode"[[:space:]]*:[[:space:]]*"[^"]*"' | head -1 | sed 's/.*"\([^"]*\)"$/\1/')"
  fi
  [ "$HZ_MODE" = "$EXPECT_MODE" ] || rollback_to_prev "/healthz mode is '$HZ_MODE', want '$EXPECT_MODE' (pool lost?)"
  echo "/healthz pooled check: mode=$HZ_MODE"
fi

ADMIN_TOKEN="$ADMIN_TOKEN" "$SCRIPT_DIR/verify-state.sh" --base "$BASE" --manifest "$MANIFEST" --container "$CONTAINER" \
  || rollback_to_prev "verify-state.sh tripped (state stranded or boot not a strict no-op)"

# Green: sync :latest so an accidental bare `docker compose up` lands on the
# just-deployed build instead of reverting to a stale :latest.
docker tag "$TARGET_IMAGE" "$IMAGE:latest" 2>/dev/null || echo "warning: :latest tag-sync failed (harmless — pinned runs are unaffected)."
echo "deploy GREEN: $CONTAINER on $TARGET_IMAGE (manifest $MANIFEST). Previous tag: ${PREV_TAG:-none (fresh install)}."
