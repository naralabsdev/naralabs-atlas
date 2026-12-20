#!/usr/bin/env python3
"""Local webhook receiver for the D3 demo (scripts/webhook-demo.sh).

Records every POST it gets as one JSON line, with the NaraLabs headers and the
raw body, so the demo can check signatures and payloads afterwards. It answers
500 to every Nth request (--fail-every) so the demo can show retries.

It listens on 127.0.0.1 unless --bind says otherwise. The demo binds it to the
Docker bridge gateway so the worker container can reach it as host.docker.internal.
It is for local testing only, not for production.
"""

import argparse
import json
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

parser = argparse.ArgumentParser()
parser.add_argument("--bind", default="127.0.0.1", help="address to listen on")
parser.add_argument("--port", type=int, default=9100)
parser.add_argument("--log", required=True)
parser.add_argument("--fail-every", type=int, default=0)
args = parser.parse_args()

lock = threading.Lock()
count = 0
KEEP_HEADERS = {
    "content-type",
    "user-agent",
    "x-naralabs-delivery",
    "x-naralabs-event-type",
    "x-naralabs-signature",
}


class Handler(BaseHTTPRequestHandler):
    def do_POST(self):
        global count
        length = int(self.headers.get("Content-Length", 0))
        body = self.rfile.read(length).decode("utf-8", errors="replace")
        with lock:
            count += 1
            n = count
            failing = args.fail_every > 0 and n % args.fail_every == 0
            record = {
                "seq": n,
                "received_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
                "failed_on_purpose": failing,
                "headers": {k: v for k, v in self.headers.items() if k.lower() in KEEP_HEADERS},
                "body": body,
            }
            with open(args.log, "a", encoding="utf-8") as f:
                f.write(json.dumps(record) + "\n")
        status = 500 if failing else 200
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(b'{"ok":false}' if failing else b'{"ok":true}')

    def log_message(self, fmt, *a):
        pass


ThreadingHTTPServer((args.bind, args.port), Handler).serve_forever()
