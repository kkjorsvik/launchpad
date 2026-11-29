"""Small, dependency-free demo service for exercising Launchpad build reuse."""

import json
import os
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer


class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        responses = {
            "/live": {"status": "healthy"},
            "/readyz": {"status": "ready"},
            "/release": {
                "version": "0.1.0",
                "commit": os.environ.get("APP_COMMIT_SHA", "unknown"),
            },
            "/": {"service": "status-api", "message": "Hello from Launchpad"},
        }
        payload = responses.get(self.path)
        code = 200 if payload is not None else 404
        body = json.dumps(
            payload if payload is not None else {"error": "not found"}
        ).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


if __name__ == "__main__":
    ThreadingHTTPServer(("0.0.0.0", 9000), Handler).serve_forever()
