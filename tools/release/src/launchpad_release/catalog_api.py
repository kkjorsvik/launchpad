"""Loopback-first, read-only HTTP view of the local service catalog."""

import json
from http import HTTPStatus
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlsplit

from .catalog import read_catalog, select_catalog
from .manifest import _slug


class CatalogRequestHandler(BaseHTTPRequestHandler):
    """Minimal JSON API. No AWS calls, auth, or mutating endpoints."""

    server_version = "LaunchpadCatalog/1"
    sys_version = ""

    def do_GET(self):  # noqa: N802
        parsed = urlsplit(self.path)
        if parsed.path == "/health":
            if parsed.query:
                return self._error(
                    HTTPStatus.BAD_REQUEST, "health route takes no query"
                )
            return self._send(HTTPStatus.OK, {"ok": True})
        if parsed.path == "/v1/services":
            try:
                query = (
                    parse_qs(parsed.query, strict_parsing=True) if parsed.query else {}
                )
                if set(query) - {"service", "owner", "environment"}:
                    raise ValueError("unsupported query parameter")
                if any(len(values) != 1 for values in query.values()):
                    raise ValueError("query parameters must appear once")
                data = read_catalog(self.server.repo_root, self.server.catalog_path)
                result = select_catalog(data, **{k: v[0] for k, v in query.items()})
                return self._send(HTTPStatus.OK, result)
            except ValueError:
                return self._error(
                    HTTPStatus.BAD_REQUEST, "invalid catalog filter or configuration"
                )
            except OSError:
                return self._error(
                    HTTPStatus.INTERNAL_SERVER_ERROR, "catalog unavailable"
                )
        if parsed.path.startswith("/v1/services/"):
            raw_name = parsed.path.removeprefix("/v1/services/")
            try:
                name = raw_name
                if not name or "/" in name:
                    raise ValueError
                _slug(name, "service")
                if parsed.query:
                    raise ValueError
                data = read_catalog(self.server.repo_root, self.server.catalog_path)
                result = select_catalog(data, service=name)
                if not result["services"]:
                    return self._error(HTTPStatus.NOT_FOUND, "service not found")
                return self._send(HTTPStatus.OK, result["services"][0])
            except ValueError:
                return self._error(
                    HTTPStatus.BAD_REQUEST,
                    "invalid service request or catalog configuration",
                )
            except OSError:
                return self._error(
                    HTTPStatus.INTERNAL_SERVER_ERROR, "catalog unavailable"
                )
        return self._error(HTTPStatus.NOT_FOUND, "route not found")

    def do_POST(self):  # noqa: N802
        return self._error(HTTPStatus.METHOD_NOT_ALLOWED, "read-only API")

    do_PUT = do_POST
    do_PATCH = do_POST
    do_DELETE = do_POST

    def _send(self, status, payload):
        body = json.dumps(payload, separators=(",", ":")).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Cache-Control", "no-store")
        self.send_header("X-Content-Type-Options", "nosniff")
        self.end_headers()
        self.wfile.write(body)

    def _error(self, status, message):
        return self._send(status, {"error": message})

    def log_message(self, format, *args):
        # Request URLs can contain user-supplied filters; do not echo them to logs.
        return


def serve(repo_root, *, host="127.0.0.1", port=8765, catalog="platform/catalog.toml"):
    if host not in {"127.0.0.1", "::1", "localhost"}:
        raise ValueError("catalog API may bind only to loopback")
    if type(port) is not int or not 0 <= port <= 65535:
        raise ValueError("port must be an integer from 0 to 65535")
    server = ThreadingHTTPServer((host, port), CatalogRequestHandler)
    server.repo_root = repo_root
    server.catalog_path = catalog
    server.daemon_threads = True
    return server
