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
evidence even when derived state is disputed. No approval assessment is asserted. Optional `run.expected_gitops_commit`
carries a full lowercase 40-hex GitOps commit. Only the authorized detail GET
may include `argo_checks`. See the [evidence contract](../../docs/argo-evidence.md).
The same detail GET can include `woodpecker_checks` with the latest sample and
an earlier confirmation. See [Woodpecker evidence](../../docs/woodpecker-evidence.md).

Schema 1 Woodpecker reports with an expected GitOps commit may also carry
`run.pipeline_trigger_commit`, a nonzero lowercase 40-hex SHA of the push.
It is immutable header evidence outside run identity. Omission preserves
legacy encoding. Replay the same payload without adding or changing the
trigger on retry. A changed header on the same identity returns 409.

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

Relative to the architecture proposal, arbitrary details, unrestricted URLs, free text,
durations, external request links and field-level error paths remain deferred. Bounded
external pipeline references are now supported (see below).
Rejection auditing, federated identity, global
rate limiting and large-scale query optimization are follow-up work. Scope
authorization and successful ingestion audits remain atomic; no deployment
execution or infrastructure access is introduced.


## External pipeline navigation (v0.2)

The existing immutable run header has one additive optional field,
`run.reference`. The registered `source.system` and `source.instance` already
identify the reporting system and installation. The existing `run.id`,
`run.attempt` and `run.job` remain the correlation identity; reference metadata
does not change uniqueness, authorization or release correlation.

Synthetic Woodpecker example (fragment of a schema 1 report):

```json
{
  "source": {"system":"woodpecker","instance":"ci.example.test"},
  "run": {
    "id":"opaque-existing-run-id",
    "attempt":2,
    "reference":{
      "repository":"team/website",
      "workflow":"release",
      "number":"42",
      "label":"Pipeline #42",
      "url":"https://ci.example.test/repos/7/pipeline/42"
    }
  }
}
```

For GitHub Actions use e.g. source system `github-actions`, instance
`github.com`, repository `team/website`, workflow `release`, number `42`,
label `Run #42` and URL `https://github.com/team/website/actions/runs/123456`.
Run number is display metadata (not the stable external run ID).

| Reference field | Contract |
| --- | --- |
| repository | Required, 1–200 ASCII characters, letters/digits/dot/underscore/hyphen/slash, starts alphanumeric; no empty or dot path segments |
| number | Required string of 1–20 decimal digits, first digit nonzero |
| workflow | Optional, 1–128 characters if nonempty; alphanumeric first character, then ASCII letters/digits, spaces, dot, underscore, colon, slash, hash or hyphen |
| label | Same rules as workflow; use non-secret concise display label |
| url | Optional, max 768 bytes; canonical HTTPS, exact registered source instance hostname, absent or explicit 443 port, 1–511 characters of clean ASCII path after slash; no credentials, query, fragment, escaping, dot/empty segments or trailing slash |

An instance which is an alias rather than the actual navigation hostname
can still report metadata without a URL. URLs are never fetched by Launchpad,
and not checked for reachability, correct run or redirect behavior. Do not
put any credential or signed link in display fields. The server checks
source equality and the existing service/environment grant transactionally.
Invalid references return HTTP 422 `invalid_observation`, without including
the supplied data in the error. Unknown fields remain rejected.

**Compatibility:** schema remains 1, no migration or new authorization.
Absent or null reference is equivalent to an old report; historical hashes
are unchanged, and reads omit the new property. The reference is included
in the immutable header hash when present. Repeat exactly the same reference
on every event/retry; changing, adding or removing it once a run exists
returns 409 `run_identity_conflict`. Adopt it on a new run/attempt only.
Existing observation events, releases and historical destination revisions
are unchanged.

### Frontend handoff

Both list and individual observation responses, and the ingestion response
under `observation`, expose the optional object as
`reported.run.reference`. The same existing authorized service visibility
and organization scoping apply. No machine credential or additional
permissions are exposed. Do not infer a run number from the opaque ID.

Use `label` (or repository + number), then fall back to the existing run ID when
missing. Treat all fields as **reported** evidence. Render text as escaped text
and offer an explicit external link only for a validated HTTPS URL; show the
destination hostname, use safe new-tab handling (noopener/noreferrer), never
automatically navigate, preview, fetch or embed it. Historical observations
may have no reference or only metadata without a link. No independently
verified pipeline state, deployment authorization, or currently-running
artifact is implied.

A future native read-only Woodpecker provider could use operator-authorized
installation-scoped credentials and the documented pipeline metadata API to
independently retrieve a repo ID, pipeline number, attempt and status. The
reported reference must remain immutable; any independently derived evidence
would be stored separately with its own provenance/timestamps and capability
boundary. Do not grant reporting machines Woodpecker API permissions or use
reported URLs as server-side network targets. Pipeline dispatch/modification,
agent administration, and deployment execution remain out of scope.
