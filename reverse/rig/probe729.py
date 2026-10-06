import json, os, sys, time, urllib.request, urllib.error

KEY = os.environ.get("KEY", "").strip()
BASE = os.environ.get("PROBE_BASE", "http://vps-us:3457")  # vps-us gateway
MODEL = "deepseek/deepseek-v4-flash"
MSG = [{"role": "user", "content": "Say hello in one sentence."}]
TOOL = [{"type": "function", "function": {"name": "test_tool", "description": "A test tool",
        "parameters": {"type": "object", "properties": {}}}}]

def summarize(payload):
    if not isinstance(payload, dict):
        return "non-dict:" + type(payload).__name__
    if "error" in payload and "choices" not in payload:
        e = payload["error"] or {}
        return "error message=" + str(e.get("message"))[:200]
    ch = payload.get("choices", [])
    parts = ["choices=" + str(len(ch))]
    if ch:
        c0 = ch[0]
        parts.append("finish=" + str(c0.get("finish_reason")))
        m = c0.get("message", {}) or {}
        parts.append("content_len=" + str(len(str(m.get("content") or ""))))
        parts.append("tool_calls=" + str(len(m.get("tool_calls") or [])))
        d = c0.get("delta")
        if d is not None:
            parts.append("delta_keys=" + ",".join(sorted(d.keys())))
    u = payload.get("usage")
    if isinstance(u, dict):
        parts.append("usage pt=%s ct=%s" % (u.get("prompt_tokens"), u.get("completion_tokens")))
    return " ".join(parts)

def code_of(payload):
    if isinstance(payload, dict) and isinstance(payload.get("error"), dict):
        return payload["error"].get("code")
    return None

def do_probe(name, body, stream_first=False):
    last = None
    for attempt in (1, 2):
        t0 = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
        req = urllib.request.Request(BASE + "/v1/chat/completions",
            data=json.dumps(body).encode(),
            headers={"Content-Type": "application/json", "Authorization": "Bearer " + KEY},
            method="POST")
        try:
            to = 60 if stream_first else 180
            with urllib.request.urlopen(req, timeout=to) as r:
                status = r.status
                if stream_first:
                    raw = b""
                    try:
                        for line in r:
                            raw += line
                            if len(raw) > 2000 or raw.count(b"\n") >= 6:
                                break
                    except Exception:
                        pass
                    txt = raw[:600].decode("utf-8", "replace")
                    print("%s attempt=%d t0=%s status=%d code=n/a-sse first_bytes=%r"
                          % (name, attempt, t0, status, txt[:300]), flush=True)
                    return status
                payload = json.loads(r.read().decode())
                print("%s attempt=%d t0=%s status=%d code=%s shape: %s"
                      % (name, attempt, t0, status, code_of(payload), summarize(payload)), flush=True)
                return status
        except urllib.error.HTTPError as e:
            try:
                payload = json.loads(e.read().decode())
                detail = "code=" + str(code_of(payload)) + " shape: " + summarize(payload)
            except Exception:
                detail = "unparseable-body"
            print("%s attempt=%d t0=%s status=%d %s"
                  % (name, attempt, t0, e.code, detail), flush=True)
            last = e.code
            if e.code is not None and 500 <= e.code < 600 and attempt == 1:
                time.sleep(3)
                continue
            return e.code
        except Exception as ex:
            print("%s attempt=%d t0=%s EXC %s: %s"
                  % (name, attempt, t0, type(ex).__name__, str(ex)[:160]), flush=True)
            last = None
            if attempt == 1:
                time.sleep(3)
                continue
            return None
    return last

print("window_start=" + time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), flush=True)
do_probe("A-no-tools-nonstream",
          {"model": MODEL, "stream": False, "messages": MSG})
do_probe("B-tools-nonstream",
          {"model": MODEL, "stream": False, "messages": MSG, "tools": TOOL})
do_probe("C-tools-stream-firstchunk",
          {"model": MODEL, "stream": True, "messages": MSG, "tools": TOOL},
          stream_first=True)
print("window_end=" + time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), flush=True)
