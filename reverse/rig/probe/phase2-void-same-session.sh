#!/usr/bin/env bash
# Phase-2 void probe (a): SAME-SESSION second turn — OUR proxy only, one shot.
#
# Baseline (shared by all phase2-void-* probes):
#   model deepseek/deepseek-v4-flash, fresh session, sequential, stream:false,
#   tiny prompt. This script varies EXACTLY ONE input vs that baseline: it
#   sends a SECOND turn back-to-back so both turns ride the SAME upstream
#   session. Everything else (model, prompt shape, stream:false, sequential
#   issue) is identical to the baseline.
#
# How to force the same session (no client-side session control exists):
#   The proxy owns the upstream session server-side per pool token. A
#   back-to-back same-model request hits the EnsureSessionForModel fast path
#   ("session reused" — cached active instance served until expiresAt-5s;
#   see backend/internal/session/session_manager.go). So: send request 2
#   IMMEDIATELY after request 1 completes, same model, no proxy restart and
#   no other-model request in between. Verify afterwards via the server log
#   (second turn should log msg="session reused", not a fresh admission) or
#   the dashboard session view — never by adding headers; there is no client
#   session header on /v1/chat/completions.
#
# Spend cost: upstream bills charge-once at session start (the wire `prices`
#   map is the sole cost source; docs/TIERS.md section 4 rule 5). The second
#   turn rides the existing session, so this probe adds metered usage but NO
#   new admission charge. It still spends the PROD account's budget — one
#   shot only, never looped.
# 24h spacing rule: run at most ONE phase2-void probe per 24h window (limited
#   accounts get 6 sessions per 24h window; admissions are purchase-claim-
#   shaped events — ~15 claim-DELETE cycles in ~15 min hard-banned two
#   accounts on 2026-09-27, docs/ANTI-BAN-DESIGN.md section 1 rule 3).
#   Minimum 24h between this script and any other phase2-void-* run.
#
# STOP notes (abort, do not retry, do not proceed to the next probe):
#   - HTTP 401/403: client key dead or rotated — fix auth, never hammer.
#   - HTTP 428/429/503 or body containing waiting_room/superseded/rate_limited:
#     slot refusal — wait for nextExpiryAt, never hammer.
#   - Body containing banned|account_suspended|country_blocked|spend_limited:
#     quarantine signal — stop ALL probing, surface to the operator.
#   - Any transport error: record it, stop. This script NEVER retries
#     (a POST may already have committed upstream).
#
# Usage: PROXY_BASE=<our-proxy> PROXY_KEY=<client-key> ./phase2-void-same-session.sh
# Prints raw HTTP status + body for each turn to stdout (banked by operator).
set -u

PROXY_BASE="${PROXY_BASE:?set PROXY_BASE to our proxy base URL (e.g. http://<proxy-host>:3457)}"
PROXY_KEY="${PROXY_KEY:?set PROXY_KEY to a client API key for our proxy}"

MODEL="deepseek/deepseek-v4-flash"
PROMPT='Reply with exactly: ok'

post_turn() {
  _label="$1"
  _body_file="$2"
  _payload="{\"model\":\"$MODEL\",\"messages\":[{\"role\":\"user\",\"content\":\"$PROMPT\"}],\"stream\":false}"
  # Single shot: no --retry, no loop. --max-time bounds the wait only.
  if ! _code=$(curl -sS --max-time 120 -o "$_body_file" -w '%{http_code}' \
    -X POST "$PROXY_BASE/v1/chat/completions" \
    -H "Authorization: Bearer $PROXY_KEY" \
    -H 'Content-Type: application/json' \
    -d "$_payload"); then
    echo "TURN=$_label TRANSPORT_ERROR curl exit unclean (no retry; record and stop)"
    return 2
  fi
  echo "TURN=$_label HTTP_STATUS=$_code"
  cat "$_body_file"
  echo ""
  return 0
}

BODY1="$(mktemp)"
BODY2="$(mktemp)"
trap 'rm -f "$BODY1" "$BODY2"' EXIT

post_turn "1-baseline-fresh" "$BODY1" || exit 2
# Same session = immediacy: no sleep, no restart, same model.
post_turn "2-same-session" "$BODY2" || exit 2
