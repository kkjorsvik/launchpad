# Go platform API

`platform/api` provides authenticated handlers over trusted platform records.
The local executable uses WorkOS/OIDC authentication and PostgreSQL persistence,
and binds to loopback by default. See [the platform setup guide](../platform/README.md)
for local configuration and account bootstrapping.

## Current API index

The public APIs distinguish human sessions, machine credentials and the local
validation-only worker. The following is an overview; linked API contracts
are authoritative for wire schemas, pagination and error codes.

## Routes

| Route | Behavior |
| --- | --- |
| `GET /health` | Unchanged liveness response; no identity required. |
| `GET /ready` | Runtime executable readiness (bounded database pool probe); no identity required. See [runtime observability](runtime-observability.md). |
| `GET /v1/me`, `GET /v1/environment-metadata` | Authorized [console context](../platform/api/console-context.md). |
| `GET /v1/dashboard/summary`, `GET /v1/service-summaries` | Authorized operational read [summaries](../platform/api/operational-summaries.md), rolling windows, filtered/sorted service pages and action capabilities. |
| `GET /v1/services` | Lists only services `domain.Authorize` says the caller may view. |
| `POST /v1/services` | Registers service metadata for an owning team and optionally binds environments. |
| `GET /v1/services/{serviceID}` | [Service detail](../platform/api/catalog-reads.md), same visibility as list. |
| `PUT /v1/services/{serviceID}`, `POST /v1/services/{serviceID}/environments` | Revision-checked [service lifecycle](../platform/api/service-lifecycle.md). |
| `GET /v1/services/{serviceID}/releases` | Immutable release history, opt-in pagination; service-scoped release detail also available. |
| `POST /v1/services/{serviceID}/releases` | Registers immutable typed artifacts and source snapshots; legacy image-only request remains supported. When repositories are linked, requires one commit per link. |
| `GET /v1/services/{serviceID}/deployment-requests` | Lists request, approval, job state, and ordered deployment attempt history with outcome codes for a service the caller may view. |
| `POST /v1/services/{serviceID}/deployment-requests` | Records an idempotent request for a service-bound environment using a release owned by the service. Requires an explicit request grant and queues a job when approval is not required. |
| `POST /v1/deployment-requests/{requestID}/approval` | Records one immutable approval or rejection after explicit approver grant and policy checks; an approval queues a job. |
| `GET /v1/deployment-requests/{requestID}/approval-status` | Requires service visibility, request, or approval access; reports whether the request satisfies environment policy. It never starts a job. |
| `POST /v1/machine/services/{serviceID}/releases` | Scoped machine [release registration](../platform/api/releases.md). |
| `GET /v1/machine-identities/{machineID}/reporting-diagnostics` | Admin [reporting configuration and accepted evidence](../platform/api/reporting-diagnostics.md). |
| `/v1/machine-identities`, `GET /v1/machine/self` | Admin [machine lifecycle](../platform/api/machine-identities.md), distinct machine identity inspection. |
| `POST /v1/deployment-observations` | Machine [observation reporting](../platform/api/deployment-observations.md) with scope/replay checks. |
| `GET /v1/deployment-observations`, `GET /v1/deployment-observations/{id}`, `GET /v1/deployment-observations/{id}/events` | Human service-visible history with bounded pagination, receipt-time and correlation filters. |
| `/v1/destination-bindings`, `GET /v1/services/{serviceID}/destination-bindings` | Admin [revisioned bindings](../platform/api/destination-bindings.md) and [member-safe projection](../platform/api/service-destinations.md). |
| `/v1/provider-connections` | Admin provider configuration, [restricted credential resolution](../platform/providers/RUNTIME_ROUTING.md). |
| Organization, team, project, environment, and invitation routes | Authenticated management operations; access varies by route. See the platform setup guide. |

## Internal worker routes

The local service enables these routes only when `LAUNCHPAD_WORKER_TOKEN` is
configured with at least 32 bytes. They use a separate bearer credential; a
WorkOS user session does not authorize worker actions. The server currently
binds to loopback only.

| Route | Behavior |
| --- | --- |
| `POST /internal/v1/jobs/claim` | Atomically claims one eligible job, or returns 204 when the queue is empty. The body supplies a bounded `worker_id`. |
| `POST /internal/v1/jobs/{jobID}/heartbeat` | Extends a current 60-second lease using the `worker_id` and one-time `lease_token`. |
| `POST /internal/v1/jobs/{jobID}/complete` | Finishes an attempt as `succeeded`, `retry`, or `failed`, requiring its live lease. |

Each claim returns the immutable request/service/environment/release identifiers,
the compatibility source commit, all repository source revisions when present,
the image digest, attempt number, lease token, and expiry. The raw
lease token is returned once; PostgreSQL stores only its SHA-256 hash. Claiming
uses `FOR UPDATE SKIP LOCKED`, so concurrent workers do not receive the same
live job. A missed heartbeat makes the job claimable again. Retryable outcomes
use capped exponential backoff and stop after five attempts. Stale workers
cannot extend or complete a reclaimed job.

These routes only lease and record job state. They do not resolve an AWS target,
assume a cloud role, run a deployment, or contact AWS. A future executor must
recheck current authorization and resolve the destination from trusted binding
configuration before taking any cloud action. Do not expose the static worker
token over an untrusted network; replace the local shared-token mechanism with
workload identity before remote worker deployment.

Responses are JSON, disable caching, and set `nosniff`. Unauthorized deployment
request lookups return 404 so the endpoint does not reveal whether a request ID
exists. Internal storage errors are sanitized. Approval status does not claim
that every deployment prerequisite has passed. Release registration stores
references only; it does not verify or publish artifacts, create a job, or deploy.

## Trusted caller and repository boundary

Human data routes are wrapped by `RequireAuthentication`, which uses an injected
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

Deployment requests and decisions are persisted. When approval is satisfied,
Launchpad atomically records one `queued` job and exposes its ID, status, and
attempt history with the request. The local validation-only worker can claim a
job and records a `cloud_execution_disabled` failure after validating its
immutable release metadata. No cloud execution is available. A future executor
must recheck authorization at job start and use the recorded immutable release
and service/environment binding.
