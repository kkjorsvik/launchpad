# Go platform API

`platform/api` provides authenticated handlers over trusted platform records.
The local executable uses WorkOS/OIDC authentication and PostgreSQL persistence,
and binds to loopback by default. See [the platform setup guide](../platform/README.md)
for local configuration and account bootstrapping.

## Routes

| Route | Behavior |
| --- | --- |
| `GET /health` | Health response; no identity required. |
| `GET /v1/services` | Lists only services `domain.Authorize` says the caller may view. |
| `POST /v1/services` | Registers service metadata for an owning team and optionally binds environments. |
| `GET /v1/services/{serviceID}/releases` | Lists immutable release records for a service the caller may view. |
| `POST /v1/services/{serviceID}/releases` | Records a full source commit and SHA-256 image digest for a service the caller may manage. |
| `GET /v1/deployment-requests/{requestID}/approval-status` | Requires deployment-request capability, verifies the release belongs to the service, and reports approval policy status. It never starts a job. |
| Organization, team, project, environment, and invitation routes | Authenticated management operations; access varies by route. See the platform setup guide. |

Responses are JSON, disable caching, and set `nosniff`. Unauthorized deployment
request lookups return 404 so the endpoint does not reveal whether a request ID
exists. Internal storage errors are sanitized. Approval status does not claim
that every deployment prerequisite has passed. Release registration stores
references only; it does not verify or publish artifacts, create a job, or deploy.

## Trusted caller and repository boundary

Data routes are wrapped by `RequireAuthentication`, which uses an injected
`Authenticator` to verify credentials and resolve a stable internal user ID. It
returns 401 for missing/invalid credentials and 500 for verifier failures without
revealing details. The provider-specific verifier validates signature, issuer,
audience, and expiry. No header or query parameter is treated as identity. The
middleware attaches only the identity returned by the verified authenticator.

The repository loads organization-scoped authorization snapshots and durable
records from PostgreSQL. The handler checks the loaded user and organization
against the authenticated principal and configured organization, then calls the
Go domain authorization and approval policy functions. It never trusts
request-supplied roles, teams, owners, environment bindings, or approval decisions.
Privileged writes recheck current authorization in their transaction.

Deployment request creation, job execution, and cloud operations are not exposed
by this API yet. A future worker must recheck authorization at job start and use
the recorded immutable release and service/environment binding.
