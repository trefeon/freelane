#!/usr/bin/env bash
# Phase-2 void probe (b): DIFFERENT MODEL — OUR proxy only, one shot.
#
# Baseline (shared by all phase2-void-* probes):
#   model deepseek/deepseek-v4-flash, fresh session, sequential, stream:false,
#   tiny prompt. This script varies EXACTLY ONE input vs that baseline: the
#   model, google/gemini-3.8-flash. Single turn, sequential, stream:false,
#   same tiny prompt shape — nothing else changes.
#
# Why a model change matters: the proxy binds one upstream session per model
#   (EnsureSessionForModel — a model mismatch drops the cached row and
#   re-admits a fresh session for the requested model; see
#   backend/internal/session/session_admission.go). So this probe forces a NEW
#   upstream admission where the baseline reuses/creates the DeepSeek one.
#   Note Gemini 3.8 Flash is a slot-bound, plan-gated row (docs/TIERS.md
#   section 2): on a planless/limited account expect coercion or refusal —
#   THAT OUTCOME IS THE DATA, not a failure. Record it verbatim.
#
# Spend cost: a fresh admission is charge-once at session start (the wire
#   `prices` map is the sole cost source; docs/TIERS.md section 4 rule 5) AND
#   burns one of the account's sessions-per-24h budget (6 on limited). This
#   is the most expensive probe of the three in session budget. One shot.
# 24h spacing rule: run at most ONE phase2-void probe per 24h window.
#   Minimum 24h between this script and any other phase2-void-* run
#   (admissions are purchase-claim-shaped; churn bans — see
#   docs/ANTI-BAN-DESIGN.md section 1 rule 3).
#
# STOP notes (abort, do not retry, do not proceed to the next probe):
#   - HTTP 401/403: client key dead or rotated — fix auth, never hammer.
#   - HTTP 428/429/503 or body containing waiting_room/superseded/rate_limited:
#     slot refusal — wait for nextExpiryAt, never hammer.
#   - Body containing banned|account_suspended|country_blocked|spend_limited:
#     quarantine signal — stop ALL probing, surface to the operator.
#   - Coercion/refusal for the Gemini row (plan_required/region_limited or a
#     DeepSeek-coerced answer): expected on limited accounts — bank it, stop.
#   - Any transport error: record it, stop. This script NEVER retries
#     (a POST may already have committed upstream).
#
# Usage: PROXY_BASE=<our-proxy> PROXY_KEY=<client-key> ./phase2-void-model.sh
# Prints raw HTTP status + body to stdout (banked by operator).
set -u

PROXY_BASE="${PROXY_BASE:?set PROXY_BASE to our proxy base URL (e.g. http://<proxy-host>:3457)}"
PROXY_KEY="${PROXY_KEY:?set PROXY_KEY to a client API key for our proxy}"

MODEL="google/gemini-3.8-flash"
PROMPT='Reply with exactly: ok'

BODY="$(mktemp)"
trap 'rm -f "$BODY"' EXIT

PAYLOAD="{\"model\":\"$MODEL\",\"messages\":[{\"role\":\"user\",\"content\":\"$PROMPT\"}],\"stream\":false}"
# Single shot: no --retry, no loop. --max-time bounds the wait only.
if ! CODE=$(curl -sS --max-time 120 -o "$BODY" -w '%{http_code}' \
  -X POST "$PROXY_BASE/v1/chat/completions" \
  -H "Authorization: Bearer $PROXY_KEY" \
  -H 'Content-Type: application/json' \
  -d "$PAYLOAD"); then
  echo "MODEL=$MODEL TRANSPORT_ERROR curl exit unclean (no retry; record and stop)"
  exit 2
fi
echo "MODEL=$MODEL HTTP_STATUS=$CODE"
cat "$BODY"
echo ""
