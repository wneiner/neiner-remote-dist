# Stand-in for the Cloudflare worker, for the Windows end-to-end test only.
import json, sys, threading, time, os, base64, hashlib, struct
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
ST = {"polls": [], "queue": [], "results": {}, "rel": None, "n": 0, "host": [], "client": {}, "chat": [], "help": 0, "alerts": [], "skew": 0, "key": "testkey-e2e", "byes": [], "refused": 0}
class H(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    def log_message(self, *a): pass
    def date_time_string(self, timestamp=None): return super().date_time_string(time.time() + ST["skew"])
    def do_HEAD(self): self.send_response(200); self.send_header("content-length", "0"); self.end_headers()
    def out(self, code, body, ct="application/json"):
        b = body if isinstance(body, bytes) else json.dumps(body).encode()
        self.send_response(code); self.send_header("content-type", ct); self.send_header("content-length", str(len(b))); self.end_headers(); self.wfile.write(b)
    def do_GET(self):
        if self.path in ("/", "/up"): return self.out(200, b"ok", "text/plain")
        if self.path == "/t/state": return self.out(200, {"polls": ST["polls"][-1:], "count": len(ST["polls"]), "results": ST["results"], "chat": ST["chat"], "help": ST["help"], "alerts": ST["alerts"], "byes": ST["byes"], "refused": ST["refused"], "lines": ST.get("lines", 0), "beat": ST.get("beat", 0), "now": time.time()})
        if self.path.startswith("/t/client?"): return self.out(200, ST["client"].pop(self.path.split("?")[1], []))
        if self.headers.get("authorization") != "Bearer " + ST["key"]: ST["refused"] += 1; return self.out(401, {"error": "no"})
        if self.path.startswith("/api/host/ws") and os.environ.get("LINE"): return self.line()
        if self.path == "/api/ice": return self.out(200, {"iceServers": [{"urls": ["turn::3478", "nonsense"], "username": "u", "credential": "p"}, {"urls": 5}]})
        if self.path == "/api/agent/manifest": return self.out(200, open(ST["rel"] + "/manifest.json", "rb").read()) if ST["rel"] else self.out(404, {})
        if self.path == "/api/agent/bin": return self.out(200, open(ST["rel"] + "/neiner-remote.exe", "rb").read(), "application/octet-stream")
        self.out(404, {})
    def line(self): # the WebSocket, as much of it as the agent uses
        k = base64.b64encode(hashlib.sha1((self.headers["sec-websocket-key"] + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11").encode()).digest()).decode()
        self.send_response(101); self.send_header("upgrade", "websocket"); self.send_header("connection", "Upgrade"); self.send_header("sec-websocket-accept", k); self.end_headers(); self.wfile.flush()
        ST["lines"] = ST.get("lines", 0) + 1; self.close_connection = True
        while True:
            h = self.rfile.read(2)
            if len(h) < 2 or h[0] & 15 == 8: return
            n = h[1] & 127
            if n == 126: n = struct.unpack(">H", self.rfile.read(2))[0]
            elif n == 127: n = struct.unpack(">Q", self.rfile.read(8))[0]
            mask = self.rfile.read(4); d = bytes(c ^ mask[i & 3] for i, c in enumerate(self.rfile.read(n)))
            ST["beat"] = time.time()
            if ST.pop("cut", None): return # the line of the old key ends
            if d == b"ping": self.wfile.write(b"\x81\x04pong"); self.wfile.flush(); continue
            m = json.loads(d); ST["polls"].append({"t": time.time(), "name": m.get("name"), "info": m["info"]})
            o = b'{"msgs":[],"cmds":[],"ok":true}'
            if not ST.get("deaf"): self.wfile.write(bytes([0x81, len(o)]) + o); self.wfile.flush()
    def do_POST(self):
        b = json.loads(self.rfile.read(int(self.headers.get("content-length") or 0)) or b"{}")
        if self.path == "/t/cmd": ST["n"] += 1; ST["queue"].append({"id": ST["n"], "cmd": b["cmd"], "arg": b.get("arg", "")}); return self.out(200, {"id": ST["n"]})
        if self.path == "/t/host": ST["host"].append({"age": 0, **b}); return self.out(200, {})
        if self.path == "/t/skew": ST["skew"] = b["s"]; return self.out(200, {})
        if self.path == "/t/key": ST["key"] = b["key"]; ST["cut"] = True; return self.out(200, {})
        if self.path == "/api/host/bye" and self.headers.get("authorization") == "Bearer " + ST["key"]: ST["byes"].append(b); return self.out(200, {"ok": True})
        if self.path == "/t/release": ST["rel"] = b["dir"]; return self.out(200, {})
        if self.headers.get("authorization") != "Bearer " + ST["key"]: ST["refused"] += 1; return self.out(401, {"error": "no"})
        if self.path == "/api/host/poll":
            ST["polls"].append({"t": time.time(), "name": b.get("name"), "info": b["info"]})
            for _ in range(12):
                if ST["queue"] or ST["host"]: break
                time.sleep(.25)
            q, ST["queue"] = ST["queue"], []; m, ST["host"] = ST["host"], []
            return self.out(200, {"msgs": m, "cmds": q})
        if self.path == "/api/host/chat":
            if b.get("help"): ST["help"] += 1; return self.out(200, {"ok": True, "told": 1})
            ST["chat"].append(b["text"]); return self.out(200, {"ok": True})
        if self.path == "/api/host/alert": ST["alerts"].append(b); return self.out(200, {"ok": True})
        if self.path == "/api/host/send": ST["client"].setdefault(b["sid"], []).append(b["data"]); return self.out(200, {})
        if self.path == "/api/host/cmdresult": ST["results"][str(b["cmdId"])] = {"ok": b["ok"], "out": b["out"]}; return self.out(200, {})
        self.out(200, {})
class S(ThreadingHTTPServer): request_queue_size = 128 # five, the usual, turns people away
S(("127.0.0.1", 8099), H).serve_forever()
