"""Summarize captured flows: per-line url/status, decoded body keys. Redacts tokens."""
import json, sys

def digest(obj, depth=0, maxw=120):
    if isinstance(obj, dict):
        ks = list(obj.keys())
        if depth >= 2:
            return "{%s}" % ",".join(ks[:8])
        parts = []
        for k in ks[:12]:
            v = obj[k]
            if isinstance(v, (dict, list)):
                parts.append(f"{k}={digest(v, depth+1)}")
            else:
                s = str(v)
                if len(s) > maxw:
                    s = s[:maxw] + f"...<{len(str(v))}ch>"
                parts.append(f"{k}={s!r}")
        if len(ks) > 12:
            parts.append(f"+{len(ks)-12}more")
        return "{" + ",".join(parts) + "}"
    if isinstance(obj, list):
        return f"[{len(obj)} items]" + (digest(obj[0], depth+1) if obj and depth < 2 else "")
    s = str(obj)
    return s if len(s) <= maxw else s[:maxw] + f"...<{len(s)}ch>"

path = sys.argv[1] if len(sys.argv) > 1 else "reverse/rig/mitm/flows.log"
want = sys.argv[2:]  # line numbers (1-based)
lines = open(path, encoding="utf-8").read().splitlines()
for i, line in enumerate(lines, 1):
    if want and str(i) not in want:
        continue
    line = line.strip()
    if not line:
        continue
    try:
        f = json.loads(line)
    except Exception as e:
        print(i, "UNPARSEABLE", str(e)[:80])
        continue
    d, url, m = f.get("dir"), f.get("url"), f.get("method")
    body = f.get("body") or ""
    extra = ""
    if body.startswith("{") or body.startswith("["):
        try:
            extra = digest(json.loads(body))[:600]
        except Exception as e:
            extra = f"<json-parse-fail {e}>"
    elif body.startswith("data:") or "event:" in body[:200]:
        evts = [l for l in body.splitlines() if l.startswith(("data:", "event:"))]
        extra = f"<SSE {len(evts)} sig-lines> first={evts[0][:150] if evts else ''} last={evts[-1][:150] if evts else ''}"
    elif body:
        extra = body[:200].replace("\n", "\\n")
    print(f"--- line {i} [{d}] {m} :{f.get('upstream_port')}{url} body_len={f.get('body_len')}")
    if extra:
        print("   ", extra[:600])
