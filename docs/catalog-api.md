# Local catalog API

Run from the repository root:

```sh
uv run --project tools/release --locked launchpad-release catalog-api --repo-root .
```

The server binds to `127.0.0.1:8765`. It refuses non-loopback bind addresses.
Stop it with Ctrl+C. It reads the same explicit `platform/catalog.toml` and calls
the existing catalog reader for each request. It needs no AWS credentials and does
not discover live resource status.

| Request | Result |
| --- | --- |
| `GET /health` | `{"ok":true}` |
| `GET /v1/services` | Catalog JSON |
| `GET /v1/services?owner=platform&environment=dev` | Filtered catalog JSON |
| `GET /v1/services/status-api` | One service record |

Ownership is declared metadata; `deployment_enabled` is configuration; live status
is `not_checked`. Errors return a small JSON `error` field without file paths,
tracebacks or request strings. Responses disable caching and MIME sniffing. Request
URLs are not logged. The API accepts no POST/PUT/PATCH/DELETE operations; they return
405. Unknown routes return 404 and invalid filters/configuration return 400.

This first version is for a developer's local machine only. It has no login or
authorization and must not be exposed on a network interface. Do not add mutation,
deployment or AWS operations here; those need authenticated identity, authorization,
and the platform job model first. The server uses Python's standard library and
is not designed as a public production web server.

Validation includes actual loopback HTTP requests for routes, filters, errors,
read-only methods, headers and invalid bind addresses. It verifies the shared
catalog's ownership/live-status semantics remain intact.
