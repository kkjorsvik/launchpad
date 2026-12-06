# Destination bindings API

Management endpoints for trusted destination bindings (storage and domain model:
`platform/destinations/README.md`). A binding is accepted catalog configuration
that names, for one service in one logical environment, where a future
deployment would go. **It is not executable and nothing here deploys anything.**
Observation correlation may reference immutable binding revisions; no execution operation consumes bindings. Cloud execution remains disabled.

All management endpoints documented here are organization-scoped, require an authenticated **active
organization administrator** (the same capability as provider connections), and
work with every supported credential: bearer access tokens, WorkOS sessions and
generic OIDC sessions. Browser-session mutations also need the usual `Origin`
and `X-CSRF-Token` headers.

| Method and path | Purpose | Success |
| --- | --- | --- |
| `POST /v1/destination-bindings` | Create binding (revision 1) | `201` |
| `GET /v1/destination-bindings` | List bindings, including disabled | `200` |
| `GET /v1/destination-bindings/{bindingID}` | Current state | `200` |
| `PUT /v1/destination-bindings/{bindingID}` | Replace settings: appends a new revision | `200` |
| `POST /v1/destination-bindings/{bindingID}/disable` | Disable: appends a new revision | `200` |
| `GET /v1/destination-bindings/{bindingID}/revisions` | Immutable history, oldest first, paginated | `200` |
| `GET /v1/destination-bindings/{bindingID}/revisions/{revision}` | One historical revision | `200` |

There is no delete, no in-place edit of a revision, and no endpoint that moves a
binding to another service or environment. `enable` is not a separate action: a
disabled binding is re-enabled by an explicit `PUT` with `"enabled": true`.

## Concepts

- **Settings** (the closed, client-supplied part): `destination_type`,
  `locator`, `execution_connection_id`, `enabled`. Unknown fields are rejected,
  so clients cannot set IDs, organization, actors, timestamps or revision numbers.
- **`destination_type`**: `aws-ecs`, `kubernetes`, and `aws-s3` are supported. The ECS `locator` has exactly four
  string keys: `account_id` (12 digits), `region`, `cluster`, `service`
  (resource names, not ARNs or URLs). These are syntactic checks only; they are
  not evidence that the cluster exists or that Launchpad can reach it. No
  credentials belong in a locator. See [destination types](../destinations/README.md)
  for the Kubernetes and S3 locator contracts.
- **`execution_connection_id`**: `null`, or the ID of an enabled provider
  connection in the same organization that has the `deployment-execution`
  capability. No registered provider has that capability yet, so today only
  `null` succeeds.
- **Revisions** are numbered `1..N` without gaps and never change. Every
  `PUT` and every `disable` (including a repeated one) appends revision `N+1`
  and records the acting administrator and time.
- **Concurrency:** every change carries `expected_revision`. If it is not the
  binding's current revision the request fails with `409` and nothing changes.
  Of two competing writers using the same revision, exactly one succeeds; the
  other must re-read and decide whether to retry.
- **Disabled bindings** stay visible forever (list, get, history). Disabling keeps
  the last locator and connection. Use `GET /v1/destination-bindings?enabled=true`
  to see only bindings that are acceptable for new work.

## Binding object

```json
{
  "id": "binding_6f1c2d9e0a7b4c35",
  "organization_id": "acme",
  "service_id": "svc_checkout",
  "environment_id": "env_prod",
  "revision": 3,
  "destination_type": "aws-ecs",
  "locator": {"account_id": "123456789012", "region": "us-east-1", "cluster": "prod", "service": "checkout"},
  "execution_connection_id": null,
  "enabled": true,
  "created_by": "usr_admin", "created_at": "2026-12-01T10:00:00Z",
  "updated_by": "usr_admin", "updated_at": "2026-12-02T09:30:00Z"
}
```

`created_*` describe the binding's identity; `updated_*` describe the current
revision. A revision object has `binding_id`, `organization_id`, `revision`,
the four settings fields, and `created_by` / `created_at` (who and when that
revision was written).

## Examples

All examples assume `TOKEN` holds an administrator's access token (or use your
browser session) and `API=https://launchpad.example.com`.

Create:

```sh
curl -sS -X POST "$API/v1/destination-bindings" \
  -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{
    "service_id": "svc_checkout",
    "environment_id": "env_prod",
    "destination_type": "aws-ecs",
    "locator": {"account_id": "123456789012", "region": "us-east-1", "cluster": "prod", "service": "checkout"},
    "execution_connection_id": null,
    "enabled": true
  }'
```

List with filters (`service_id`, `environment_id`, `enabled=true|false`);
add `limit` or `after` to opt into bounded pagination:

```sh
curl -sS "$API/v1/destination-bindings?service_id=svc_checkout&enabled=true" -H "Authorization: Bearer $TOKEN"
```

Revise (read `revision` from the binding first):

```sh
curl -sS -X PUT "$API/v1/destination-bindings/binding_6f1c2d9e0a7b4c35" \
  -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{
    "expected_revision": 1,
    "destination_type": "aws-ecs",
    "locator": {"account_id": "123456789012", "region": "us-east-1", "cluster": "prod", "service": "checkout-v2"},
    "execution_connection_id": null,
    "enabled": true
  }'
```

Disable:

```sh
curl -sS -X POST "$API/v1/destination-bindings/binding_6f1c2d9e0a7b4c35/disable" \
  -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"expected_revision": 2}'
```

History, two at a time (`limit` 1 to 200, default 50; `after_revision` is the
last revision already seen):

```sh
curl -sS "$API/v1/destination-bindings/binding_6f1c2d9e0a7b4c35/revisions?limit=2" -H "Authorization: Bearer $TOKEN"
# {"revisions":[{...rev 1...},{...rev 2...}],"next_after_revision":2}
curl -sS "$API/v1/destination-bindings/binding_6f1c2d9e0a7b4c35/revisions?limit=2&after_revision=2" -H "Authorization: Bearer $TOKEN"
# {"revisions":[{...rev 3...}],"next_after_revision":null}
```

One revision: `GET /v1/destination-bindings/{id}/revisions/1`.

## Errors

All errors are `{"error": "<code>"}`. Messages never echo request content or
internal detail.

| Status | Code | Cause |
| --- | --- | --- |
| 400 | `invalid_request_body` | Not JSON, unknown field, trailing data, body over 16 KiB |
| 400 | `invalid_destination_binding` | Failed validation: missing `enabled`, bad `expected_revision` (absent, zero, negative, non-integer), unknown `destination_type`, malformed locator, malformed IDs |
| 400 | `invalid_filter` / `invalid_pagination` / `invalid_revision` | Bad query parameter or revision number |
| 401 | `authentication_required` | No or invalid credential |
| 403 | `access_denied` | Not an active organization administrator, or user, membership or organization inactive; `csrf_validation_failed` for browser sessions missing CSRF |
| 404 | `not_found` | Unknown binding or revision, service/environment not associated, referenced connection not found, or the object belongs to another organization (indistinguishable by design) |
| 409 | `conflict` | `expected_revision` is stale; the referenced execution connection is disabled; or the service/environment pair already has a binding (one binding per pair, verified against PostgreSQL) |
| 422 | `unsupported_execution_connection` | The connection exists but does not support deployment execution |
| 503 | `destination_bindings_unavailable` | The configured repository does not provide destination bindings |
| 500 | `internal_error` | Unexpected failure, or a repository result that failed integrity checks |

A `409` does not say which revision is current: re-read the binding.

## Behavior guarantees

- Authorization runs before any persistence call; non-administrators cause no
  repository access. Storage re-checks the same rule in its own transaction.
- Every repository call is scoped to the server's organization, never to a value
  from the request. Responses are verified (organization, IDs, revision number,
  destination validity) before serialization; a failing check returns `500`
  without data.
- Writes (revision, current-revision pointer, audit record) are one storage
  transaction. Audit entries record action, actor, organization, binding and
  time, not locator contents.

## Limitations and open contract points

- The PostgreSQL revision history endpoint reads a bounded contiguous range
  in one admin-authorized transaction (max 200).
- The legacy admin list returns a plain array; opt into keyset pagination
  with limit/after. See the [service destination read handoff](service-destinations.md)
  for both the paginated administrator contract and the separate reduced
  member-visible service projection.
- The API cannot distinguish "stale revision" from "connection disabled" because
  storage returns one `conflict` error for both.
- "Cannot be used for new operations" is exposed as `enabled` plus the
  `enabled=true` filter. No operation exists yet that consumes a binding, so
  there is nothing to enforce beyond that; future operations must pin the exact
  binding revision and re-check `enabled` themselves.
- No existence or reachability check of the destination is performed.

For service-scoped current and precise historical display reads, see the [service destination API](service-destinations.md). Full locator and management access remain restricted to administrators.
