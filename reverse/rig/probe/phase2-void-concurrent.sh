#!/usr/bin/env bash
# Phase-2 void probe (c): CONCURRENT second request — OUR proxy only, one shot.
#
# *** BAN RISK — READ BEFORE RUNNING. RUN THIS PROBE LAST. ***
# Concurrent runs from one account are a FIRST-CLASS upstream ban signal, not
# an inference: the wire carries a dedicated `free_mode_run_fanout` marker
# ("the account's concurrent-run counter looked like proxy fanout"), and the
# 2026-09-27 incident hard-banned TWO accounts after ~15 claim-DELETE cycles
# in ~15 min across two proxies sharing tokens (docs/ANTI-BAN-DESIGN.md
# section 1 rules 1, 3, 4). Genuine clients hold ONE seat per account and
# never fight `superseded` (same doc, section 2). This probe deliberately
# deviates from that posture for exactly one paired request — that is why it
# runs LAST (after (a) and (b) are banked, >=24h apart each), exactly ONCE,
# and only with explicit opt-in (see CONFIRM_CONCURRENT below).
#
# Baseline (shared by all phase2-void-* probes):
#   model deepseek/deepseek-v4-flash, fresh session, sequential, stream:false,
#   tiny prompt. This script varies EXACTLY ONE input vs that baseline:
#   TIMING — two identical turns fired simultaneously instead of
#   sequentially. Same model, same tiny prompt, stream:false.
#
# Spend cost: both turns race the same session slot; the loser may trigger a
#   re-admission (charge-once at session start per the wire `prices` map —
#   docs/TIERS.md section 4 rule 5) or a superseded fight the proxy must NOT
#   re-fight. Upstream-metered usage + possible extra admission billed to the
#   PROD account. One paired shot, never repeated.
# 24h spacing rule: run at most ONE phase2-void probe per 24h window, and
#   this one LAST. Minimum 24h after probe (b), and no further probes after
#   it until the operator reviews both bodies.
#
# STOP notes (abort, do not retry either leg, run nothing after):
#   - Refusal to start (missing CONFIRM_CONCURRENT=1) is the SAFE outcome.
#   - HTTP 401/403 on either leg: client key dead — fix auth, never hammer.
#   - HTTP 428/429/503 or body containing
#     waiting_room/superseded/rate_limited/free_mode_run_fanout on EITHER
#     leg: the ban-shaped signal fired — stop ALL probing, surface both
#     bodies to the operator, do not re-run to "confirm".
#   - Body containing banned|account_suspended|country_blocked|spend_limited:
#     quarantine signal — stop everything, surface to the operator.
#   - Any transport error: record it, stop. This script NEVER retries.
#
# Usage (refuses unless the gate is set):
#   PROXY_BASE=<our-proxy> PROXY_KEY=<client-key> CONFIRM_CONCURRENT=1 ./phase2-void-concurrent.sh
# Prints raw HTTP status + body for BOTH legs to stdout (banked by operator).
set -u

# Explicit confirm gate: refuse unless the operator opts in. RUN LAST.
if [ "${CONFIRM_CONCURRENT:-0}" != "1" ]; then
  echo "REFUSED: concurrent probe carries fanout ban risk (free_mode_run_fanout;"
  echo "see docs/ANTI-BAN-DESIGN.md section 1). Re-run with CONFIRM_CONCURRENT=1"
  echo "in the environment, only AFTER probes (a) and (b) are banked (>=24h apart)."
  exit 1
fi

PROXY_BASE="${PROXY_BASE:?set PROXY_BASE to our proxy base URL (e.g. http://<proxy-host>:3457)}"
PROXY_KEY="${PROXY_KEY:?set PROXY_KEY to a client API key for our proxy}"

MODEL="deepseek/deepseek-v4-flash"
PROMPT='Reply with exactly: ok'

BODY_A="$(mktemp)"
BODY_B="$(mktemp)"
trap 'rm -f "$BODY_A" "$BODY_B"' EXIT

fire_leg() {
  _out="$1"
  _payload="{\"model\":\"$MODEL\",\"messages\":[{\"role\":\"user\",\"content\":\"$PROMPT\"}],\"stream\":false}"
  # Single shot per leg: no --retry, no loop. --max-time bounds the wait only.
  _code=$(curl -sS --max-time 120 -o "$_out" -w '%{http_code}' \
    -X POST "$PROXY_BASE/v1/chat/completions" \
    -H "Authorization: Bearer $PROXY_KEY" \
    -H 'Content-Type: application/json' \
    -d "$_payload") || _code="TRANSPORT_ERROR(no-retry)"
  echo "$_code"
}

# The experiment: both legs in flight at once. Exactly one pair, then stop.
fire_leg "$BODY_A" > "$BODY_A.code" &
fire_leg "$BODY_B" > "$BODY_B.code" &
wait

echo "LEG=A HTTP_STATUS=$(cat "$BODY_A.code")"
cat "$BODY_A"
echo ""
echo "LEG=B HTTP_STATUS=$(cat "$BODY_B.code")"
cat "$BODY_B"
echo ""
rm -f "$BODY_A.code" "$BODY_B.code"
