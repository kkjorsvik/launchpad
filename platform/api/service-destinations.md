# Service-scoped destination reads — frontend contract handoff

These additive reads let developers understand the registered destination
of a service without opening administrator destination management or
infrastructure/provider configuration. Nothing here discovers, verifies,
connects to or executes against infrastructure. Cloud execution remains
disabled.

Both new service routes use the existing human authentication middleware
(WorkOS/generic OIDC sessions or supported human bearer credentials).
The server's configured organization is the tenant; no request tenant
selector is accepted. Machine and worker credentials are rejected.
Responses are JSON with Cache-Control: no-store.

## Current registered destinations

`GET /v1/services/{serviceID}/destination-bindings`

200 returns a plain array sorted by environment ID ascending, then binding
ID. A service with no registered bindings returns []. Include disabled
bindings. The exact service must satisfy the existing service.view rule
(active admin or active member of the owning team with service visibility);
an environment grant alone does not confer service visibility.

Example:

```json
[
  {
    "id": "binding_example",
    "service_id": "svc_website",
    "environment_id": "env_home",
    "revision": 3,
    "destination_type": "kubernetes",
    "enabled": false,
    "display": {
      "namespace": "sites",
      "workload_kind": "deployment",
      "workload_name": "website"
    },
    "revision_created_at": "2026-12-05T17:00:00Z"
  }
]
```

The same reduced schema is returned to administrators and members through
these endpoints. Administrators wanting the full configuration continue to
use the existing administrator-only GET /v1/destination-bindings routes.

| Field | Meaning |
| --- | --- |
| id | Opaque binding identity |
| service_id | The exact service requested |
| environment_id | The immutable logical environment association |
| revision | Positive integer; current revision for the list |
| destination_type | aws-ecs, kubernetes, aws-s3 |
| enabled | Registered state of this revision, not health or authorization |
| display | Closed per-type map of non-secret workload-level display fields |
| revision_created_at | RFC3339 timestamp when this immutable revision was recorded |

All fields are present. No arbitrary query parameters are accepted.

### Display allowlist

| Destination type | Display keys | Explicitly withheld |
| --- | --- | --- |
| aws-ecs | region, service | account_id, cluster |
| kubernetes | namespace, workload_kind, workload_name | cluster_id |
| aws-s3 | region, prefix (may be empty for bucket root) | account_id, bucket |

These are deliberately incomplete labels, never the raw registered locator.
Region, namespace, workload names and website prefix are workload-level
display metadata, not infrastructure connection configuration. The omission
of account, cluster and bucket identity means these labels must not be used
as an exact locator or evidence of matching infrastructure. No execution
connection ID, provider configuration or credential references, actor IDs,
organization ID or raw locator is serialized. No unknown destination type
or arbitrary locator key is returned. The storage layer validates the
registered settings and projects explicitly selected keys; the HTTP layer
also filters the keys and verifies the organization/service of each result.

Use GET /v1/environment-metadata to resolve the environment name. Compare
the returned association with GET /v1/services/{serviceID}.environment_ids
to label associated environments with no registered destination; no binding
is automatically created or inferred.

## One historical registered revision

`GET /v1/services/{serviceID}/destination-bindings/{bindingID}/revisions/{revision}`

200 returns **one object of the same reduced schema**. revision must be a
positive integer. This is precisely the specified immutable historical
revision, not the current revision. Its enabled state and timestamp describe
that revision only. A disabled current binding does not hide earlier
revisions. The binding must belong to the exact visible service and
organization. No general member history listing or full locator is added.

For deployment observation details, use the observation's existing
derived.service_id and derived.binding.reference.id/revision, when non-null,
to request the exact registered revision. Never substitute another binding,
resolve current settings as historical evidence, or infer correlation from
the display fields. The reported destination locator and derived match,
disabled flag and verification/authorization assessment retain their
original observation contracts. A null or unmatched reference does not
justify a new binding lookup. Display the reported and registered information
separately, and rely on the server's recorded match assessment.

## Administrator inventory pagination (optional)

`GET /v1/destination-bindings` and its existing service_id, environment_id,
enabled filters keep the original **plain array** and complete admin object
schema. To opt into bounded inventory pagination, supply limit and/or after:

`GET /v1/destination-bindings?limit=25&enabled=true`

```typescript
interface DestinationBindingPage {
  items: DestinationBinding[]; // existing full administrator DTO
  next_after: string | null;
}
```

The items are exactly the existing administrator binding objects, not the
reduced service projection. The envelope has items (array, even when empty)
and next_after (string or null). Limit is 1–100, default 25 if only after
is supplied. after is the opaque string returned by next_after; URL-encode
it and keep the same filters on continuation. An unknown or foreign anchor,
or one outside the selected immutable service/environment filter, returns
400 invalid_pagination. An anchor whose enabled status changed is still
valid because the ordering key is immutable. Duplicate, empty, malformed
or unknown parameters in a pagination request return 400; legacy
non-paginated filtering retains existing behavior.

Ordering is the existing service_id, environment_id, id ascending.
There is exactly one binding per organization/service/environment, so
the keyset anchor resolves to the immutable pair within the organization.
Filters and the limit are applied in SQL, before response materialization.
The existing pair index supports the query; no migration was required.

Each page rechecks active organization administrator access. Separate
requests do not share a snapshot: new bindings or changed enabled status
may alter subsequent results. No OFFSET is used. Refresh to see preceding
new bindings or changes.

## Administrator immutable revision history

The existing `GET /v1/destination-bindings/{bindingID}/revisions?limit=&after_revision=`
shape and limits are **unchanged**:

- revisions array oldest-first, next_after_revision integer or null;
- default 50, maximum 200, after_revision defaults to 0;
- cursor beyond current revision returns an empty terminal page.

PostgreSQL now authorizes once and reads the bounded range in one
repeatable-read transaction (current revision pointer and contiguous
revision range) rather than one transaction per revision. Both the full
individual revision route and admin-only authorization are unchanged.
Adapters lacking the new batch method retain their existing bounded
fallback. The extreme int64 cursor is handled without overflow.

## Error contract

| Status | Code | Cause |
| --- | --- | --- |
| 401 | authentication_required | Missing or invalid human credential |
| 403 | access_denied | Inactive snapshot or non-admin on administrator endpoints |
| 404 | not_found | Missing/hidden/foreign service, unresolved membership, missing binding/revision, or wrong service |
| 400 | invalid_filter | Unsupported query on reduced routes, invalid admin filters |
| 400 | invalid_revision | Invalid historical revision number |
| 400 | invalid_pagination | Invalid pagination or anchor |
| 500 | internal_error | Sanitized storage or projection integrity failure |
| 503 | destination_bindings_unavailable | Repository lacks the corresponding read adapter |

The PostgreSQL implementation uses an authoritative repeatable-read
authorization snapshot including service.view for the new service reads.
All full configuration and management endpoints remain administrator-only.
No write semantics or observation correlation behavior are changed.

The service list is not itself paginated: one binding per associated
environment bounds it to the service's environment associations. The
existing administrator unpaginated array remains available for legacy
clients; new consumers should use explicit limit. No actor-name directory,
infrastructure discovery, health check or provider routing is added.
