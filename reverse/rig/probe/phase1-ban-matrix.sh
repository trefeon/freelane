#!/usr/bin/env bash
# Phase-1 ban-matrix probe: five one-shot upstream reads/claims on ONE burned token.
#
# STOP RULE (burned account only): run this script ONLY with $BURNED_TOKEN set
# to a disposable, already-burned account token. NEVER point it at a healthy,
# prod, or shared-pool token. Each probe fires EXACTLY ONCE (no retry, no
# loop): probes 2 (admission), 4 (agent-runs START), and 5 (ads auction) are
# state-changing upstream (session-slot claim, run registration, ad auction),
# so a re-run is a SECOND claim, not a free repeat. If any probe returns
# 401/403 or a body containing banned|account_suspended|country_blocked,
# stop the whole matrix, bank the output, and surface it to the operator —
# do not proceed to the remaining probes on another token.
#
# Single-variable design: fixed inputs (one burned token, pinned UAs, UTC
# zone); the ONLY varied dimension is the endpoint, one shot each. Prints raw
# HTTP status + full body per probe to stdout (banked by the operator).
#
# Host map (why each probe goes where it goes):
#   codebuff leg (www.codebuff.com): /api/v1/me (sdk/src/run.ts:649-658 via
#     the codebuff base), /api/v1/freebuff/session/admission (proxy
#     SessionAdmissionPath on the codebuff base,
#     backend/internal/upstream/session.go CreateSessionForModel), streak
#     (proxy GetStreak on the codebuff base), agent-runs START (codebuff.com
#     leg, docs/LIVE-CAPTURE.md per-turn chain step 2).
#   freebuff leg (freebuff.com): POST /api/ads (no /v1 — the freebuff.com leg
#     shape from docs/LIVE-CAPTURE.md fourth turn; the proxy's own auction
#     posts /api/v1/ads on the codebuff base, ads.go:237 — this probe replays
#     the CAPTURED path, not the proxy's).
#
# UA map: the four codebuff-leg probes send Bun/1.3.14 (bare-Bun-fetch default;
# client.go bunUserAgent fallback, LIVE-CAPTURE.md "everything else sends
# Bun/1.3.14"). The ads probe sends Freebuff-CLI/<version> (NOT Bun —
# LIVE-CAPTURE.md:134, ads.go freebuffCliUA), because that is what the real
# CLI puts on the ads wire.
#
# RESULTS (fill in after the run; one row per probe, redact ids/tokens):
# | # | probe                                     | HTTP | body sketch              |
# | 1 | GET /api/v1/me?fields=id,email            |      |                          |
# | 2 | POST /api/v1/freebuff/session/admission   |      |                          |
# | 3 | GET /api/v1/freebuff/streak               |      |                          |
# | 4 | POST /api/v1/agent-runs START             |      |                          |
# | 5 | POST /api/ads (gravity)                   |      |                          |
#
# Usage: BURNED_TOKEN=<burned-token> ./phase1-ban-matrix.sh
#   Optional overrides: CODEBUFF_BASE, FREEBUFF_BASE, FREEBUFF_CLI_VERSION.
#   PROXY_BASE is accepted but UNUSED by design (these probes bypass the proxy
#   and go direct to upstream hosts).
set -u

: "${BURNED_TOKEN:?set BURNED_TOKEN to the burned-account token (never a healthy token)}"
: "${PROXY_BASE:=}" # documented-only: phase-1 probes bypass the proxy; see above.
CODEBUFF_BASE="${CODEBUFF_BASE:-https://www.codebuff.com}"
FREEBUFF_BASE="${FREEBUFF_BASE:-https://freebuff.com}"
FREEBUFF_CLI_VERSION="${FREEBUFF_CLI_VERSION:-0.0.204}" # repo pin scripts/vendor-version.txt

BUN_UA="Bun/1.3.14"
ADS_UA="Freebuff-CLI/$FREEBUFF_CLI_VERSION"
# Exact captured body UA (windows Chrome-151; adUserAgents["windows"] in
# backend/internal/upstream/ads.go, LIVE-CAPTURE.md fourth turn).
ADS_BODY_UA="Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36"

new_uuid() {
  # Single mint per call site (no loop): uuidgen where present, else kernel.
  if command -v uuidgen >/dev/null 2>&1; then
    uuidgen | tr '[:upper:]' '[:lower:]'
  else
    cat /proc/sys/kernel/random/uuid
  fi
}

# bank LABEL BODYFILE CODE: print one probe's raw status + full body.
bank() {
  _label="$1"
  _body_file="$2"
  _code="$3"
  echo "PROBE=$_label HTTP_STATUS=$_code"
  cat "$_body_file"
  echo ""
}

BODY="$(mktemp)"
trap 'rm -f "$BODY"' EXIT

echo "=== [1/5] GET /api/v1/me?fields=id,email on $CODEBUFF_BASE (Bun UA)"
# Single shot: no --retry, no loop. --max-time bounds the wait only.
if ! CODE=$(curl -sS --max-time 30 -o "$BODY" -w '%{http_code}' \
  -X GET "$CODEBUFF_BASE/api/v1/me?fields=id,email" \
  -H "Authorization: Bearer $BURNED_TOKEN" \
  -H "User-Agent: $BUN_UA"); then
  echo "PROBE=1-me TRANSPORT_ERROR curl exit unclean (no retry; record and stop)"
  exit 2
fi
bank "1-me" "$BODY" "$CODE"

# Admission shape (backend/internal/upstream/session.go CreateSessionForModel):
# the POST carries NO body and therefore no Content-Type; the model rides the
# x-freebuff-model header, ordinary models add a client-minted cli:<uuid>
# attempt identity (x-freebuff-instance-id + multi-session + purchase-
# continuity + desktop-attempt headers), every session call stamps
# x-freebuff-wallet-spend-limit (proxy sends the "0" default), x-fb-timezone,
# and x-freebuff-first-tab-discount "0" (sessionCall).
ATTEMPT_UUID="$(new_uuid)"
echo "=== [2/5] POST /api/v1/freebuff/session/admission on $CODEBUFF_BASE (no body, Bun UA)"
if ! CODE=$(curl -sS --max-time 30 -o "$BODY" -w '%{http_code}' \
  -X POST "$CODEBUFF_BASE/api/v1/freebuff/session/admission" \
  -H "Authorization: Bearer $BURNED_TOKEN" \
  -H "User-Agent: $BUN_UA" \
  -H "x-freebuff-model: deepseek/deepseek-v4-flash" \
  -H "x-freebuff-wallet-spend-limit: 0" \
  -H "x-freebuff-instance-id: cli:$ATTEMPT_UUID" \
  -H "x-freebuff-multi-session: 1" \
  -H "x-freebuff-purchase-continuity: 1" \
  -H "x-freebuff-desktop-attempt-id: $ATTEMPT_UUID" \
  -H "x-fb-timezone: UTC" \
  -H "x-freebuff-first-tab-discount: 0"); then
  echo "PROBE=2-admission TRANSPORT_ERROR curl exit unclean (no retry; record and stop)"
  exit 2
fi
bank "2-admission" "$BODY" "$CODE"

echo "=== [3/5] GET /api/v1/freebuff/streak on $CODEBUFF_BASE (Bun UA)"
if ! CODE=$(curl -sS --max-time 30 -o "$BODY" -w '%{http_code}' \
  -X GET "$CODEBUFF_BASE/api/v1/freebuff/streak" \
  -H "Authorization: Bearer $BURNED_TOKEN" \
  -H "User-Agent: $BUN_UA"); then
  echo "PROBE=3-streak TRANSPORT_ERROR curl exit unclean (no retry; record and stop)"
  exit 2
fi
bank "3-streak" "$BODY" "$CODE"

# START shape verbatim from docs/LIVE-CAPTURE.md per-turn chain step 2
# (Bearer-only + Bun UA; no x-codebuff-api-key on agent-runs — StartRun).
echo "=== [4/5] POST /api/v1/agent-runs START on $CODEBUFF_BASE (Bun UA)"
if ! CODE=$(curl -sS --max-time 30 -o "$BODY" -w '%{http_code}' \
  -X POST "$CODEBUFF_BASE/api/v1/agent-runs" \
  -H "Authorization: Bearer $BURNED_TOKEN" \
  -H "User-Agent: $BUN_UA" \
  -H 'Content-Type: application/json' \
  -d '{"action":"START","agentId":"base3-free-deepseek-flash","ancestorRunIds":[]}'); then
  echo "PROBE=4-agent-runs-start TRANSPORT_ERROR curl exit unclean (no retry; record and stop)"
  exit 2
fi
bank "4-agent-runs-start" "$BODY" "$CODE"

# Ads gravity body verbatim from docs/LIVE-CAPTURE.md fourth turn (sessionId
# freshly minted per probe — the capture notes it is client-minted per
# session and differs from the codebuff-leg cli:<uuid> instance id).
ADS_SESSION_ID="$(new_uuid)"
echo "=== [5/5] POST /api/ads (gravity) on $FREEBUFF_BASE (Freebuff-CLI UA)"
if ! CODE=$(curl -sS --max-time 30 -o "$BODY" -w '%{http_code}' \
  -X POST "$FREEBUFF_BASE/api/ads" \
  -H "Authorization: Bearer $BURNED_TOKEN" \
  -H "User-Agent: $ADS_UA" \
  -H 'Content-Type: application/json' \
  -d "{\"provider\":\"gravity\",\"messages\":[],\"sessionId\":\"$ADS_SESSION_ID\",\"device\":{\"os\":\"windows\",\"timezone\":\"UTC\",\"locale\":\"en-US\"},\"capabilityInspection\":{\"status\":\"unavailable\",\"reason\":\"windows_no_containment\"},\"surface\":\"cli_chat\",\"placementId\":\"Single-Ad-Unit-1\",\"userAgent\":\"$ADS_BODY_UA\",\"cliDockArm\":\"control\"}"); then
  echo "PROBE=5-ads-gravity TRANSPORT_ERROR curl exit unclean (no retry; record and stop)"
  exit 2
fi
bank "5-ads-gravity" "$BODY" "$CODE"
