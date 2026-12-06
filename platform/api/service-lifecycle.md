# Service lifecycle — frontend integration handoff

All endpoints use existing human authentication and the configured organization.
They do not accept machine credentials or worker credentials. Existing service
list, detail and registration response shapes have one additive field:
`revision` (positive integer), initially 1 for both existing and new services.
The revision covers service name and environment associations, not releases,
observations, destination revisions, grants or other related resources.

## Rename a service

`PUT /v1/services/{serviceID}`

```json
{"expected_revision":1,"name":"Personal website"}
```

Requires existing `service.manage`: an active organization administrator or
active owner/developer of the owning team. Only the display name is mutable;
slug, service ID, owning team, project and source links remain unchanged.
The name is trimmed and must not be empty. Unknown fields are rejected.

## Associate an existing environment

`POST /v1/services/{serviceID}/environments`

```json
{"expected_revision":2,"environment_id":"env_home"}
```

Requires both `service.manage` and `environment.configure` (currently an
active organization administrator). The existing environment must belong
to the configured organization. No environment, grant, destination, release
or deployment is created. An existing environment-wide grant can become
effective for this newly associated pair; the UI should explain this before
submission. Ownership alone is not sufficient to perform this operation.

## Responses and optimistic concurrency

Both operations return HTTP 200 and the same service projection as
[service detail](catalog-reads.md):

```json
{"id":"svc_example","slug":"website","name":"Personal website","owning_team_id":"team_example","revision":3,"environment_ids":["env_dev","env_home"],"requestable_environment_ids":[]}
```

`project_id` is included when set. Requestable environments are computed for
the authenticated caller, not for the organization as a whole.

Read the current revision before editing and supply it on every mutation.
A substantive change increments the revision exactly once. An identical
name or existing association at the current revision returns 200 without
incrementing or writing an audit event. A stale revision always returns
409, even if the requested change is already present. On 409, re-read and
let the user reconcile changes; do not blindly overwrite the newer state.
Treat concurrent requests as conflicting across both endpoints.

| HTTP | Error code |
| --- | --- |
| 400 | invalid_request_body (malformed/unknown JSON), invalid_service_lifecycle (missing/invalid revision, name or environment ID) |
| 401 | authentication_required |
| 403 | access_denied (including inaccessible service) |
| 404 | not_found (invalid service path or environment absent in this organization) |
| 409 | conflict |
| 500 | internal_error |
| 503 | service_lifecycle_unavailable (repository lacks support) |

The normal API body size limits and no-store behavior apply. UI: show rename
for owning-team owners/developers and administrators; show add-environment
only to administrators. Fetch choices from the existing administrator
environment list, excluding environments already associated. Server-side
authorization is authoritative and rechecked in the transaction.

## Historical records and removal

No removal or disable endpoint exists in this increment. Do not render a
removal control. Existing association IDs and foreign keys remain intact.
A service rename does not change historical source snapshots or external
service slugs. The additive migration gives all legacy services revision 1.
Successful mutations append transactional human audit events:
`service.rename` (target service ID) or `service.environment.add` (target
new service_environment ID).

Future removal must be a separate association lifecycle (active/disabled,
not physical deletion). Trusted destination bindings, scoped machine
grants and observation runs reference the pair; deployment requests,
approvals, and worker claims depend on it. Before disabling, block on enabled
destination bindings and pending requests/jobs until explicitly resolved;
never silently cancel or reassign them. Exact scoped machine grants must
cease authorizing new operations on disabled pairs. Environment-wide grants
remain intact for other services, but must not apply to disabled pairs.
Define whether delayed events for already-existing runs can still be
accepted under a scoped policy, distinct from authorizing new runs.
Historical reads must retain correlation even after disablement. Coordinate
all these consumers before introducing any state transition. This increment
does not change authorization rules, worker behavior, or enable execution.
