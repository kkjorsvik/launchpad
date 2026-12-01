# Go platform API handlers

`platform/api` contains read-only HTTP handlers over trusted platform records.
It does not start a network listener, authenticate users, or persist data.

## Routes

| Route | Behavior |
| --- | --- |
| `GET /health` | Health response; no identity required. |
| `GET /v1/services` | Lists only services `domain.Authorize` says the caller may view. |
| `GET /v1/deployment-requests/{requestID}/approval-status` | Requires deployment-request capability, verifies the release belongs to the service, and reports approval policy status. It never starts a job. |

No mutation routes are registered. Unsupported methods and paths are rejected.
Responses are JSON, disable caching, and set `nosniff`. Unauthorized request
lookups return 404 so the endpoint does not reveal whether a request ID exists.
Internal storage errors are sanitized. Approval status does not claim that every
deployment prerequisite has passed.

## Trusted caller and repository boundary

Data routes are wrapped by `RequireAuthentication`, which uses an injected
`Authenticator` to verify credentials and resolve a stable internal user ID. It
returns 401 for missing/invalid credentials and 500 for verifier failures without
revealing details. The provider-specific verifier must validate signature, issuer,
audience, expiry, and revocation. No header or query parameter is treated as
identity. The middleware attaches only the identity returned by the verified
authenticator.

The `Repository` must load a consistent, organization-scoped authorization
snapshot, deployment request/approval records, and release records from
authoritative storage. Approval records must have been written only after a
separate `deployment.approve` authorization check. The handler checks the loaded
user and organization against the authenticated principal and configured
organization, then calls the Go domain authorization and approval policy functions.
It never trusts request-supplied roles, teams, owners, environment bindings, or
approval decisions.

There is no provider-specific authenticator or concrete repository yet, so the
handler cannot serve application data by itself. A future developer-only runner must bind to loopback;
production serving requires a reviewed authentication integration, durable storage,
atomic job creation, and explicit authorization/approval checks at the worker start.
No deployment or AWS operation is available through these routes.
