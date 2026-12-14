"""The test double of the manager host (#93), as one long-running process.

  python3.12 -I doubles.py --dir DIR --cert C --key K [--sink-port 18300]

- HTTPS audit sink on https://127.0.0.1:<sink-port>/bitscan: every POST body is
  appended to DIR/sink.jsonl with its arrival time, answered 200.
The OpenBao Transit double that stood here is gone: the manager encrypts with
its own data key (TS §8.6 "Data key", REQ-293), a file the runbook creates.
It stands in for a system outside Bitscan; nothing here is a product file.
"""

from __future__ import annotations

import argparse
import http.server
import json
import ssl
import sys
import threading
import time
from pathlib import Path

LOCK = threading.Lock()


def append(path: Path, entry: dict) -> None:
    with LOCK, path.open("a", encoding="utf-8") as f:
        f.write(json.dumps(entry, sort_keys=True) + "\n")


def serve(port: int, ctx: ssl.SSLContext, handler: type) -> threading.Thread:
    server = http.server.ThreadingHTTPServer(("127.0.0.1", port), handler)
    server.socket = ctx.wrap_socket(server.socket, server_side=True)
    t = threading.Thread(target=server.serve_forever, daemon=True)
    t.start()
    return t


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--dir", required=True)
    ap.add_argument("--cert", required=True)
    ap.add_argument("--key", required=True)
    ap.add_argument("--sink-port", type=int, default=18300)
    a = ap.parse_args()
    d = Path(a.dir)
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    ctx.minimum_version = ssl.TLSVersion.TLSv1_2
    ctx.load_cert_chain(a.cert, a.key)

    class Sink(http.server.BaseHTTPRequestHandler):
        def do_POST(self) -> None:  # noqa: N802
            raw = self.rfile.read(int(self.headers.get("Content-Length", "0")))
            try:
                body: object = json.loads(raw)
            except ValueError:
                body = raw.decode(errors="replace")
            append(d / "sink.jsonl", {"t": time.time(), "path": self.path, "body": body})
            self.send_response(200)
            self.send_header("Content-Length", "0")
            self.end_headers()

        def log_message(self, format: str, *args: object) -> None:  # noqa: A002
            return None

    serve(a.sink_port, ctx, Sink)
    print(f"doubles up: sink 127.0.0.1:{a.sink_port}", flush=True)
    threading.Event().wait()
    return 0


if __name__ == "__main__":
    sys.exit(main())
