# A network cable that can be pulled: 8098 -> 8099. "stall" swallows everything without closing
# anything, which is what a Wi-Fi outage looks like to a program; "refuse" turns new ones away.
import socket, threading, time, http.server
mode = "pass"; socks = set(); born = {}
def pump(a, b, m):
    try:
        while d := a.recv(65536):
            if mode != "pass" or m["dead"]: m["dead"] = True; continue # lost for good, like after an outage
            b.sendall(d)
    except OSError: pass
    if not m["dead"]:
        for s in (a, b):
            try: s.shutdown(2)
            except OSError: pass
def serve():
    l = socket.create_server(("127.0.0.1", 8098), backlog=128)
    while True:
        c, _ = l.accept()
        if mode == "refuse": c.close(); continue
        m = {"dead": mode != "pass"}; live.append(m); u = socket.create_connection(("127.0.0.1", 8099))
        threading.Thread(target=pump, args=(c, u, m), daemon=True).start(); threading.Thread(target=pump, args=(u, c, m), daemon=True).start()
live = []
class C(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_GET(self):
        global mode; mode = self.path[1:]
        if mode != "pass":
            for m in live: m["dead"] = True
        self.send_response(200); self.send_header("content-length", "0"); self.end_headers()
threading.Thread(target=serve, daemon=True).start()
http.server.ThreadingHTTPServer(("127.0.0.1", 8097), C).serve_forever()
