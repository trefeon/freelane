"""Reverse-proxy MITM for freebuff CLI traffic analysis (lab use only).
Listens with a lab CA cert; forwards to real upstreams with full verification.
Logs flows with Authorization redacted. Usage: python3 mitm.py (runs 1 listener
per upstream origin; drive CLI with NEXT_PUBLIC_*_APP_URL env overrides)."""
import http.client
import http.server
import json
import os
import socket
import socketserver
import ssl
import sys
import threading
import urllib.parse

HERE = os.path.dirname(os.path.abspath(__file__))
FLOW_LOG = os.path.join(HERE, "flows.log")
FLOWS = []
LOCK = threading.Lock()

UPSTREAMS = {
    8443: "codebuff.com",
    8444: "freebuff.com",
}

LEAF_CERT = os.path.join(HERE, "leaf-cert.pem")
LEAF_KEY = os.path.join(HERE, "leaf-key.pem")

# hosts-file override for the same names can never loop the forwarder
# back into our own listeners.
_IP_CACHE = {}


def real_ip(host):
    if host in _IP_CACHE:
        return _IP_CACHE[host]
    import urllib.request
    url = "https://1.1.1.1/dns-query?name=%s&type=A" % host
    req = urllib.request.Request(url, headers={"Accept": "application/dns-json"})
    with urllib.request.urlopen(req, timeout=15) as r:
        ans = json.load(r)
    for a in ans.get("Answer", []):
        if a.get("type") == 1 and a.get("data"):
            _IP_CACHE[host] = a["data"]
            print("upstream %s -> %s (DoH)" % (host, a["data"]), flush=True)
            return a["data"]
    raise RuntimeError("DoH: no A record for " + host)


class SNIConnection(http.client.HTTPSConnection):
    """Dial a literal IP but SNI/verify the real hostname."""
    def __init__(self, ip, port, sni, timeout=60):
        ctx = ssl.create_default_context()
        try:
            ctx.set_ciphersuites(["TLS_AES_128_GCM_SHA256",
                                  "TLS_AES_256_GCM_SHA384",
                                  "TLS_CHACHA20_POLY1305_SHA256"])
            ctx.set_ciphers("ECDHE-ECDSA-AES128-GCM-SHA256:"
                            "ECDHE-RSA-AES128-GCM-SHA256:"
                            "ECDHE-ECDSA-AES256-GCM-SHA384:"
                            "ECDHE-RSA-AES256-GCM-SHA384:"
                            "ECDHE-ECDSA-CHACHA20-POLY1305:"
                            "ECDHE-RSA-CHACHA20-POLY1305:"
                            "ECDHE-RSA-AES128-SHA:"
                            "ECDHE-RSA-AES256-SHA")
        except Exception:
            pass
        ctx.set_alpn_protocols(["http/1.1"])
        super().__init__(ip, port, timeout=timeout, context=ctx)
        self._sni = sni

    def connect(self):
        self.sock = socket.create_connection((self.host, self.port),
                                             self.timeout)
        self.sock = self._context.wrap_socket(self.sock,
                                              server_hostname=self._sni)

def redact(headers):
    out = {}
    for k, v in headers.items():
        if k.lower() == "authorization":
            out[k] = "Bearer [redacted]"
        else:
            out[k] = v
    return out


def decode_body(headers, body):
    """Decode Content-Encoding for LOGGING only; wire bytes untouched."""
    enc = ""
    for k, v in (headers or {}).items():
        if k.lower() == "content-encoding":
            enc = v.lower()
            break
    if not body or "br" not in enc and "gzip" not in enc:
        return body or b""
    try:
        if "br" in enc:
            import brotli
            return brotli.decompress(body)
        import gzip
        return gzip.decompress(body)
    except Exception:
        return body


def log_flow(direction, port, method, url, headers, body):
    entry = {
        "dir": direction,
        "upstream_port": port,
        "method": method,
        "url": url,
        "headers": redact(headers),
        "body_len": len(body or b""),
        "body": (body or b"")[:300000].decode("utf-8", "replace"),
    }
    with LOCK:
        FLOWS.append(entry)
        with open(FLOW_LOG, "a", encoding="utf-8") as f:
            f.write(json.dumps(entry) + "\n")
    print(f"[{direction}] {method} :{port}{url} ({len(body or b'')}B)", flush=True)


def forward(method, url, body, fwd, port):
    up_host = UPSTREAMS.get(port, "codebuff.com")
    chain = []

    def dial(host):
        host = host.split(":")[0]
        return SNIConnection(real_ip(host), 443, host, timeout=60)

    conn = dial(up_host)
    # http.client derives Host from the dial IP; Cloudflare 403s that.
    # Send the real hostname (refresh on cross-host redirect hops).
    fwd = {k: v for k, v in fwd.items() if k.lower() != "host"}
    fwd["Host"] = up_host
    try:
        for _ in range(4):
            conn.request(method, url, body=body, headers=fwd)
            resp = conn.getresponse()
            rbody = resp.read()
            rh = dict(resp.getheaders())
            loc = next((v for k, v in resp.getheaders()
                        if k.lower() == "location"), None)
            if resp.status in (301, 302, 303, 307, 308) and loc:
                chain.append(f"{resp.status}->{loc[:80]}")
                url = urllib.parse.urljoin(f"https://{up_host}{url}", loc)
                parts = urllib.parse.urlparse(url)
                if parts.netloc != up_host:
                    up_host = parts.netloc.split(":")[0]
                    conn.close()
                    conn = dial(up_host)
                    fwd["Host"] = up_host
                url = parts.path + (("?" + parts.query) if parts.query else "")
                if resp.status == 303:
                    method, body = "GET", b""
                continue
            break
    finally:
        conn.close()
    if chain:
        log_flow("UP-REDIRECT", port, method, " <- ".join(chain), {}, b"")
    return resp.status, rh, rbody


class Handler(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    server_version = "FB-MITM"
    sys_version = ""

    def _proxy(self):
        up_port = self.server.server_port
        length = int(self.headers.get("Content-Length") or 0)
        body = self.rfile.read(length) if length else b""
        log_flow("CLI->MITM", up_port, self.command,
                 self.path, dict(self.headers), body)
        fwd = {k: v for k, v in self.headers.items()
               if k.lower() not in ("host", "content-length", "connection",
                                    "proxy-connection", "keep-alive",
                                    "transfer-encoding")}
        status, rh, rbody = forward(self.command, self.path, body, fwd, up_port)
        log_flow("UP->MITM", up_port, str(status), self.path, rh,
                 decode_body(rh, rbody))
        self.send_response(status)
        for k, v in rh.items():
            if k.lower() not in ("content-length", "connection",
                                 "transfer-encoding"):
                self.send_header(k, v)
        self.send_header("Content-Length", str(len(rbody)))
        self.send_header("Connection", "close")
        self.end_headers()
        self.wfile.write(rbody)

    do_GET = _proxy
    do_POST = _proxy
    do_PUT = _proxy
    do_DELETE = _proxy
    do_PATCH = _proxy
    do_OPTIONS = _proxy

    def log_message(self, *a):
        pass


class ThreadedHTTPServer(socketserver.ThreadingMixIn,
                         http.server.HTTPServer):
    daemon_threads = True


def serve(port):
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    ctx.load_cert_chain(LEAF_CERT, LEAF_KEY)
    srv = ThreadedHTTPServer(("127.0.0.1", port), Handler)
    srv.socket = ctx.wrap_socket(srv.socket, server_side=True)
    print(f"MITM listening 127.0.0.1:{port} -> {UPSTREAMS[port]}", flush=True)
    srv.serve_forever()


if __name__ == "__main__":
    for p in UPSTREAMS:
        threading.Thread(target=serve, args=(p,), daemon=True).start()
    print("MITM up. Ctrl-C to stop.", flush=True)
    try:
        while True:
            threading.Event().wait(3600)
    except KeyboardInterrupt:
        pass
