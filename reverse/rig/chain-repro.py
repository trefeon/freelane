#!/usr/bin/env python3
"""Full CLI-chain reproduction against the real upstream (stdlib only).

Replays the exact captured CLI flow that answered 200 + tool call:
  1. GET /api/v1/me?fields=id,email          (acting-user id + identity)
  2. GET /api/v1/freebuff/streak
  3. POST /api/v1/ads                        (waiting-room auction)
  4. POST /api/v1/freebuff/session/admission (PURCHASES the slot-bound hour)
  5. POST /api/v1/agent-runs START
  6. POST /api/v1/chat/completions           (exact captured body, fresh ids)
  7. POST /api/v1/agent-runs FINISH          (best effort)
  8. DELETE session                          (releases slot + refund receipt)

Credential travels via env only, never printed or logged:
  FB_AUTH_TOKEN=<pool-token> python3 reverse/rig/chain-repro.py | tee reverse/rig/chain-<date>.log

Step 4 bills a session hour; step 8 refunds the remainder. Do not run
bare admission probes without the trailing DELETE.
"""
import json
import os
import sys
import urllib.error
import urllib.request
import uuid

TOKEN = os.environ.get("FB_AUTH_TOKEN", "")
if not TOKEN:
    print("FB_AUTH_TOKEN is required (pass it via the environment).")
    sys.exit(1)

BUN = "Bun/1.3.14"
AI_SDK_UA = ("ai-sdk/openai-compatible/0.0.0-test/codebuff "
             "ai-sdk/provider-utils/3.0.25 runtime/browser")
MODEL = "z-ai/glm-5.3-flash"
AGENT = "base3-free-glm-5-3-flash"
WWW = "https://www.codebuff.com"


def call(method, path, body=None, headers=None, host=WWW, timeout=60):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(host + path, data=data,
                                 headers=headers or {}, method=method)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            raw = r.read().decode("utf-8", "replace")
            try:
                return r.status, json.loads(raw)
            except ValueError:
                return r.status, raw
    except urllib.error.HTTPError as e:
        return e.code, e.read()[:800].decode("utf-8", "replace")


def auth(extra=None):
    h = {"Authorization": "Bearer " + TOKEN, "User-Agent": BUN}
    if extra:
        h.update(extra)
    return h


print("== 1. /me ==")
st, me = call("GET", "/api/v1/me?fields=id,email",
              headers={"Authorization": "Bearer " + TOKEN, "User-Agent": BUN})
print("me:", st, json.dumps(me)[:200])
if st != 200 or not isinstance(me, dict) or not me.get("id"):
    sys.exit("no acting-user id, aborting")
user_id = me["id"]

print("== 2. streak ==")
st, streak = call("GET", "/api/v1/freebuff/streak", headers=auth())
print("streak:", st, json.dumps(streak)[:200])

print("== 3. ads waiting_room ==")
ad = {"provider": "gravity", "surface": "waiting_room", "messages": [],
      "sessionId": str(uuid.uuid4()),
      "device": {"os": "windows", "timezone": "Asia/Singapore", "locale": "en-US"},
      "userAgent": ("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
                    "(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")}
st, ads = call("POST", "/api/v1/ads", body=ad,
               headers={"Authorization": "Bearer " + TOKEN,
                        "Content-Type": "application/json",
                        "User-Agent": "Freebuff-CLI/0.1.0"})
n_ads = len(ads.get("ads", [])) if isinstance(ads, dict) else "?"
print("ads:", st, f"count={n_ads}")

print("== 4. session admission (bills the hour) ==")
claim_id = f"cli:{uuid.uuid4()}"
st, admit = call("POST", "/api/v1/freebuff/session/admission", body=None,
                 headers={"Authorization": "Bearer " + TOKEN, "User-Agent": BUN,
                          "x-freebuff-model": MODEL,
                          "x-freebuff-wallet-spend-limit": "0",
                          "x-freebuff-instance-id": claim_id,
                          "x-freebuff-multi-session": "1",
                          "x-freebuff-purchase-continuity": "1",
                          "x-freebuff-desktop-attempt-id": claim_id[4:],
                          "x-fb-timezone": "Asia/Singapore",
                          "x-freebuff-first-tab-discount": "0"})
print("admission:", st, json.dumps(admit)[:400])
if st != 200:
    sys.exit("admission refused, aborting before spend")
admitted = admit.get("instanceId") or claim_id
fb = (admit.get("freebucks") or {})
print("admitted:", admitted, "balance:", fb.get("balance"))

print("== 5. agent-runs START ==")
st, start = call("POST", "/api/v1/agent-runs",
                 body={"action": "START", "agentId": AGENT, "ancestorRunIds": []},
                 headers={"Authorization": "Bearer " + TOKEN,
                          "x-freebuff-acting-user-id": user_id,
                          "Content-Type": "application/json", "User-Agent": BUN})
print("start:", st, json.dumps(start)[:200])
run_id = start["runId"]

print("== 6. chat (exact captured body, fresh ids) ==")
with open("reverse/rig/mitm/flows.log", encoding="utf-8") as f:
    for i, line in enumerate(f, 1):
        if i == 176:
            exact = json.loads(json.loads(line)["body"])
            break
exact["codebuff_metadata"]["run_id"] = run_id
exact["codebuff_metadata"]["trace_session_id"] = str(uuid.uuid4())
exact["codebuff_metadata"]["freebuff_instance_id"] = admitted
print("body tools:", [t["function"]["name"] for t in exact.get("tools", [])][:20],
      f"({len(exact.get('tools', []))} total)")
req = urllib.request.Request(
    WWW + "/api/v1/chat/completions", data=json.dumps(exact).encode(),
    headers={"Authorization": "Bearer " + TOKEN,
             "x-freebuff-acting-user-id": user_id,
             "Content-Type": "application/json", "User-Agent": AI_SDK_UA,
             "Accept": "text/event-stream"}, method="POST")
tool_calls, content = [], []
try:
    with urllib.request.urlopen(req, timeout=120) as r:
        print("chat status:", r.status)
        for line in r:
            s = line.decode("utf-8", "replace").strip()
            if s.startswith("data: ") and s != "data: [DONE]":
                try:
                    delta = json.loads(s[6:])["choices"][0].get("delta", {})
                except (ValueError, KeyError, IndexError):
                    continue
                if delta.get("tool_calls"):
                    tool_calls.append(delta["tool_calls"])
                if delta.get("content"):
                    content.append(delta["content"])
    print("stream done")
except urllib.error.HTTPError as e:
    print("chat HTTP", e.code, e.read()[:400].decode("utf-8", "replace"))
print("tool_calls:", json.dumps(tool_calls)[:600])
print("content:", "".join(content)[:300])

print("== 7. agent-runs FINISH (best effort) ==")
st, fin = call("POST", "/api/v1/agent-runs",
               body={"action": "FINISH", "runId": run_id, "status": "completed"},
               headers={"Authorization": "Bearer " + TOKEN,
                        "x-freebuff-acting-user-id": user_id,
                        "Content-Type": "application/json", "User-Agent": BUN})
print("finish:", st, json.dumps(fin)[:200])

print("== 8. session DELETE (release + refund) ==")
st, end = call("DELETE", "/api/v1/freebuff/session/attempt",
               headers={"Authorization": "Bearer " + TOKEN, "User-Agent": BUN,
                        "x-freebuff-instance-id": admitted,
                        "x-freebuff-multi-session": "1",
                        "x-freebuff-purchase-continuity": "1",
                        "x-freebuff-desktop-attempt-id": admitted[4:],
                        "x-fb-timezone": "Asia/Singapore",
                        "x-freebuff-first-tab-discount": "0"})
print("delete:", st, json.dumps(end)[:300] if not isinstance(end, str) else end[:300])
print("CHAIN COMPLETE")
