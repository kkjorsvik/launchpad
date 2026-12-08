# Deployment observation HTTP API — increment 2

This API records external claims, not Launchpad deployment requests, approvals,
jobs or execution results. Cloud execution remains disabled. The server-configured
organization is the only tenant selector. See the [persistence design](../observations/README.md).

## Reporting

`POST /v1/deployment-observations`, with a Launchpad-issued machine credential in
the single `Authorization: Bearer <credential>` header. Never send it in JSON or
query parameters. Human sessions/bearers and worker tokens cannot report.
The authenticated source must match the header. Both target selectors must
contain exactly one ID or slug. Storage resolves the pair, and rechecks the
live credential and exact `deployment.observation.report` grant within the
same organization-locked transaction as the events, correlation and audit.
A concurrently revoked credential/grant or disabled identity fails closed.
An inaccessible or nonexistent pair is denied without revealing its existence.

Synthetic request (adjust occurrence timestamps to the actual run):

```json
{
  "schema": 1,
  "source": {"system": "github-actions", "instance": "github.com"},
  "run": {"id": "repo-example:987", "attempt": 1, "job": "deploy"},
  "kind": "deploy",
  "target": {"service": {"slug": "catalog"}, "environment": {"slug": "dev"}},
  "release": {
    "artifacts": [{"name": "image", "type": "oci-image", "digest": "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}],
    "sources": [{"commit": "0123456789abcdef0123456789abcdef01234567"}]
  },
  "destination": {"type": "aws-ecs", "locator": {"account_id": "123456789012", "region": "us-east-1", "cluster": "example", "service": "catalog"}},
  "events": [
    {"event_id": "start", "sequence": 1, "kind": "started", "occurred_at": "2026-12-02T10:00:00Z", "data": {}},
    {"event_id": "finish", "sequence": 2, "kind": "finished", "occurred_at": "2026-12-02T10:01:00Z", "data": {"result": "succeeded", "destination_effect": "changed"}}
  ]
}
```

The immutable header is repeated on every report. Attempt defaults to 1;
job is optional. Release may refer to an existing release ID, typed artifact
digests and source revisions, or both; optional `previous_release` has the
same shape. An optional `binding: {"id":"binding_example","revision":1}`
pins historical correlation; never substitute a later revision. A separately
reported locator is always retained. Destination types are aws-ecs, kubernetes,
aws-s3; locator schemas are the same as trusted destinations. No provider is called.
Unmatched release claims never create releases.

Event IDs and sequence are unique within a run; stable IDs permit retries.
Source times must be RFC3339 with timezone; server receipt is independent.
Event data: started requires an empty object; progress requires a short
`stage` code; finished requires `result` and `destination_effect`.
Supported results: succeeded/changed, no_change/unchanged, refused/unchanged,
failed or cancelled/changed, unchanged or unknown, rolled_back/restored.
Failed, refused and rolled_back require `failure: {"code":"health"}`.
Optional finished fields: `resulting_release`, `verification` (performed,
method, passed nullable when not performed), `rollback` (attempted, verified
required if attempted). Successful rollback requires attempted and verified;
an unsuccessful attempted rollback is failed/unknown. These are claims only.
Delayed events, conflicting terminal outcomes, gaps and rollback reports
retain the existing deterministic state projection. Stale is in_progress
for at least 24 hours from first server receipt, not failed.

Return 201 if any new event is stored, 200 plus `Idempotent-Replay: true`
if all events already exist. The entire batch commits or rolls back.
The response contains `observation` (run view below) and per-input `events`
with event_id, sequence, outcome (accepted, accepted_flagged or replayed)
and advisory flags. For example an event outcome:

```json
{"event_id":"finish","sequence":2,"outcome":"accepted","flags":[]}
```

Machine identity management exposes nullable last_reported_at, updated only
on accepted event receipts in the same transaction; migration 18 backfills
from prior immutable events. Authentication alone and replay do not advance
it. last_used_at remains an authentication diagnostic.

## Human reads

Existing human bearer and WorkOS/generic OIDC session authentication only.
Active organization admins can see all services; members require service.view
through the owning team, not merely an environment-wide deployment grant.
Authorization and records share a repeatable-read database snapshot.

| Method and path | Result |
| --- | --- |
| GET /v1/deployment-observations | Run list, default 25, maximum 100 |
| GET /v1/deployment-observations/{id} | Full run view (404 for hidden or absent) |
| GET /v1/deployment-observations/{id}/events | Event history, default 100, maximum 200 |

List filters: service_id, environment_id, destination_type, binding_id,
state, kind, source_system, release_id, release_match, stale (true/false),
since (inclusive first receipt) and until (exclusive first receipt), both
RFC3339 timestamps. When both bounds are supplied since must precede until;
otherwise 400 invalid_observation_query. Existing since-only and unbounded queries
remain compatible. An explicit inaccessible service filter returns 403.
release_match accepts matched, artifacts_only, reference_only, ambiguous,
unmatched, or the query-only aggregate not_matched (all categories other
than matched). These filters use persisted original correlation; they
never recalculate release association or consult the current binding.
For dashboard drill-down, pass window.since and window.as_of as since and
until, and use not_matched for the aggregate nonmatched count. See
[operational summaries](operational-summaries.md#dashboard-drill-down).
Binding and release filters refer to frozen correlation, destination type to
the reported destination. State includes in_progress, all terminal results,
and disputed; stale is an independent filter. Lists sort by first receipt and
ID descending. Both list and event history return
`{"items":[...],"next_after":null}` (or a string cursor); pass the returned
value as `after` with the same filters. Unknown/duplicate/empty query fields
are rejected. The list cursor is opaque, not authorization. Events sort by
source time, sequence, and ingest sequence; event cursor is the event ID.
Late events may precede a previously returned cursor; refresh history from
the beginning to see them. Separate requests do not share a database snapshot. List pages hydrate events
for the authorized returned runs in one bounded batch; the shared derived
projection and event ordering are unchanged.

Run view example (synthetic):

```json
{
  "id":"obs_example",
  "provenance":"externally_observed",
  "authorization_assessment":"not_evaluated",
  "identity":{"reporter_id":"machine_example","source":{"system":"github-actions","instance":"github.com"}},
  "reported":{
    "run":{"id":"repo-example:987","attempt":1,"job":"deploy"},
    "kind":"deploy",
    "release":{"id":"rel_example"},
    "destination":{"type":"aws-ecs","locator":{"account_id":"123456789012","region":"us-east-1","cluster":"example","service":"catalog"}},
    "started_at":"2026-12-02T10:00:00Z",
    "finished_at":"2026-12-02T10:01:00Z",
    "terminal":{"result":"succeeded","destination_effect":"changed"}
  },
  "derived":{
    "service_id":"svc_example","environment_id":"env_example","state":"succeeded","stale":false,
    "release":{"id":"rel_example","match":"reference_only","artifact_ids":[],"source_mismatch":false},
    "binding":{"reference":null,"match":"no_binding","disabled":false},
    "first_received_at":"2026-12-02T10:01:01Z","last_received_at":"2026-12-02T10:01:01Z",
    "event_count":2,"flags":[],"terminal_event_id":"finish"
  },
  "verified":[]
}
```

Event views separately expose reported (occurred_at and data), derived
(received_at, ingest_seq, flags) and identity (reporter_id, credential_id).
No credential secret or verifier is returned. A selected terminal is source
evidence even when derived state is disputed. No independent verification
or approval assessment is asserted.

## Limits and errors

No response is cacheable. Reporting accepts a closed 64 KiB JSON body,
1–20 events per request, at most 200 unique events per run. Existing typed
field and time bounds apply. After authentication, the fixed-window rate
budget is 60 attempts per minute per organization and machine identity,
including invalid reports and replays; rotation does not reset that budget.
The process holds at most 4096 live identity windows and refuses additional
keys until space is available. 429 includes Retry-After seconds. This is
process-local, not distributed or an unauthenticated perimeter limit; operators
should impose ingress request/connection limits for production.

Errors use a fixed `{"error":"code"}` schema; values and internal errors are
never reflected:

| HTTP | Codes |
| --- | --- |
| 400 | invalid_request_body (including oversized bodies), invalid_observation_query |
| 401 | machine_authentication_required, existing human authentication errors |
| 403 | access_denied (including source mismatch or missing exact grant) |
| 404 | not_found |
| 409 | run_identity_conflict, event_conflict, sequence_conflict, conflict |
| 422 | unsupported_schema, invalid_observation, release_mismatch, observation_limit_exceeded |
| 429 | rate_limited |
| 503 | machine_authentication_unavailable, deployment_observations_unavailable |
| 500 | internal_error |

Relative to the architecture proposal, arbitrary details, URLs, free text,
durations, external request links and field-level error paths remain deferred.
Rejection auditing, independent verification, federated identity, global
rate limiting and large-scale query optimization are follow-up work. Scope
authorization and successful ingestion audits remain atomic; no deployment
execution or infrastructure access is introduced.
