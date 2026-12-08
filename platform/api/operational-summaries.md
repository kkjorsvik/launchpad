# Operational dashboard and service summary API — v0.2 increment 1

Two additive **human-authenticated**, read-only endpoints. No changes to
existing catalog, observation, release, destination or write APIs. No machine
or worker access. Organization is always the configured tenant; all records
and counts are restricted by the existing `service.view` evaluator, evaluated
inside one repeatable-read transaction per request. An active administrator
sees all authorized services; members see only their authorized owning-team
services. An environment grant alone is not visibility.

## Shared time window and semantics

Both endpoints accept `range=24h|7d|30d`, default `7d`. These are rolling
24, 168 or 720 hours, not local calendar periods. A single database server
clock value is used per request, UTC in the response:

```json
{"range":"7d","since":"2026-12-01T10:00:00Z","as_of":"2026-12-08T10:00:00Z"}
```

Count **one immutable observation run** with its first server receipt in
`[since, as_of)`. Exact event retries, subsequent events, duplicate terminal
events and sequence gaps do not create additional runs. A distinct external
attempt is a distinct run according to the existing run identity model.
Counts use the run's current derived outcome in the transaction snapshot,
not its state as it was when first reported. Delayed events may revise state
of an earlier bucket; charts are not a historical state-at-time reconstruction.
Reporter-provided occurred-at timestamps do not choose buckets.

Outcome rule matches the observation history: no terminal result is
`in_progress`; one distinct terminal result is that result; conflicting
terminal results are `disputed`. All eight outcome buckets are present:
`succeeded`, `failed`, `rolled_back`, `disputed`, `in_progress`,
`cancelled`, `no_change`, `refused`. These sum to `total`. `stale` is a
subset of in-progress runs (first receipt at least 24 hours before as_of),
not a ninth outcome. Old stale runs outside the chosen window are excluded.
Use the existing observation list's stale filter for all-time stale history.

Release correlation uses the persisted correlation at initial reporting,
not a fresh lookup. `matched` means exactly that stored outcome.
`not_matched` is the sum of `artifacts_only`, `reference_only`,
`ambiguous` and `unmatched`. Literal `unmatched` is only that category.
Both `matched + not_matched` and the five individual categories sum to total.
No percentages are computed by the backend. If UI displays "reported
successful share" use succeeded / total of all runs in the window (not
availability or verified success); if displaying a match share use matched /
total. Use no value (dash), not 0% or 100%, for a zero denominator. Do not
collapse a reported refusal, rollback, dispute or stale run into success.

## Dashboard

`GET /v1/dashboard/summary?range=7d`

Only `range` is accepted. Response, synthetic example:

```json
{
  "window":{"range":"24h","since":"2026-12-07T10:00:00Z","as_of":"2026-12-08T10:00:00Z"},
  "visible_services":2,
  "associated_environments":1,
  "registered_destinations":1,
  "never_reported_services":1,
  "observations":{"total":1,"succeeded":1,"failed":0,"rolled_back":0,"disputed":0,"in_progress":0,"cancelled":0,"no_change":0,"refused":0,"stale":0},
  "release_correlation":{"matched":1,"not_matched":0,"artifacts_only":0,"reference_only":0,"ambiguous":0,"unmatched":0},
  "recent_activity":[{
    "id":"obs_example","service_id":"svc_example","environment_id":"env_example",
    "first_received_at":"2026-12-08T09:00:00Z","last_received_at":"2026-12-08T09:02:00Z",
    "state":"succeeded","stale":false,
    "source_system":"woodpecker","destination_type":"kubernetes",
    "release_id":"rel_example","release_match":"matched",
    "binding_id":"binding_example","binding_revision":1,"binding_match":"matched"
  }],
  "by_day":[{"day":"2026-12-07","count":0},{"day":"2026-12-08","count":1}],
  "by_source_system":[{"key":"woodpecker","count":1}],
  "other_source_system_count":0,
  "by_destination_type":[{"key":"kubernetes","count":1}]
}
```

All integer counts are nonnegative 64-bit values. Catalog counts are not
windowed: `visible_services` is the count of distinct visible services;
`associated_environments` counts distinct environment IDs referenced by
those services (not service/environment pairs or the org inventory);
`registered_destinations` counts current binding identities for those
services, including disabled bindings, not revisions or discovered resources;
`never_reported_services` counts visible services with no observation ever
received as of the response.

`recent_activity` is at most 10 runs in the window, newest first by
(first_received_at DESC, id DESC), not event entries. Nullable release_id
and binding_id/revision preserve the original correlation; binding_match
is matched/mismatch/no_binding. The destination type and reporting system
are the **reported** values. Last receipt is the maximum persisted event
receipt for the run (or first receipt), not the external deployment finish
time. Row fields are the same in environment-level cards.

Chart `by_day` is UTC dates in ascending order with explicit zero buckets
for every intersecting date. Rolling windows normally span 2, 8 or 31 dates
(the first and last may be partial); if as_of is exactly midnight, that
date is excluded. `by_source_system` returns the top 20 distinct registered
reporting system labels seen in the window, count descending and key ascending
on ties; `other_source_system_count` is the aggregate count of remaining
runs, not a system label. `by_destination_type` includes observed destination
types with nonzero count sorted by key. Each breakdown sums to total
(include the other count for source system). No source instance, external run
identifier, machine/credential identifier, locator or privileged provider
configuration is included. Link activity rows to
`GET /v1/deployment-observations/{id}` for authorized full detail.

## Service catalog summaries

`GET /v1/service-summaries?range=7d&limit=25`

Filters: `range` as above, `limit` integer 1–100 (default 25),
`after` opaque service ID from previous next_after, `service_id` exact visible
service ID (may not combine with after). Use service_id for one service
detail without paging the catalog. Page order is service ID ascending
(stable across renames); an inaccessible/unknown cursor is invalid. Each
request is a new authorized snapshot, not a multi-page frozen transaction;
refresh if a cursor becomes inaccessible due to membership changes.
No client-selected tenant or sort parameter.

Synthetic response for the same service, showing a newer registered release
and a current destination revision newer than its latest report:

```json
{
  "window":{"range":"7d","since":"2026-12-01T10:00:00Z","as_of":"2026-12-08T10:00:00Z"},
  "items":[{
    "service":{"id":"svc_example","name":"Website","slug":"website","owning_team_id":"team_example","project_id":null,"revision":2},
    "environments":[{
      "id":"env_example","name":"Homelab","slug":"home",
      "destination":{"id":"binding_example","revision":2,"type":"kubernetes","enabled":true},
      "latest_reported_deployment":{
        "id":"obs_example","service_id":"svc_example","environment_id":"env_example",
        "first_received_at":"2026-12-08T09:00:00Z","last_received_at":"2026-12-08T09:02:00Z",
        "state":"succeeded","stale":false,"source_system":"woodpecker","destination_type":"kubernetes",
        "release_id":"rel_example","release_match":"matched",
        "binding_id":"binding_example","binding_revision":1,"binding_match":"matched"
      }
    }],
    "latest_registered_release":{"id":"rel_new","created_at":"2026-12-08T09:30:00Z","source_commit":"0123456789abcdef0123456789abcdef01234567"},
    "observations":{"total":1,"succeeded":1,"failed":0,"rolled_back":0,"disputed":0,"in_progress":0,"cancelled":0,"no_change":0,"refused":0,"stale":0},
    "release_correlation":{"matched":1,"not_matched":0,"artifacts_only":0,"reference_only":0,"ambiguous":0,"unmatched":0},
    "last_received_at":"2026-12-08T09:02:00Z",
    "never_reported":false
  }],
  "next_after":null
}
```

- Service identity, ownership, project and revision are the same stable
  catalog fields; project_id is nullable. Use `GET /v1/catalog-metadata` to
  resolve team/project names. Slug and display name are not cursor keys.
- All associated environments ordered by ID, with name/slug, nullable
  **current** destination identity/revision/type/enabled (one per pair)
  and nullable **latest reported deployment** (all-time, by first receipt
  descending, ID descending on ties). Disabled destinations remain present.
  Historical binding identity/revision on a report is independent of current
  destination. Fetch the historical revision projection using the existing
  service-scoped destination read API if more display information is needed.
- Latest registered release is all-time, created_at descending, ID ascending
  on ties (same as release history); nullable when absent. Source_commit is
  the existing compatibility field (may be empty for multiple sources).
  Link to the authorized release detail for artifacts and source snapshots.
- last_received_at is the latest server-received event across **all** runs
  for the service, including delayed events on an older run, or null if
  never reported. It is not necessarily the latest card's last receipt.
  never_reported is independent of recent counts. Counts/correlation are
  windowed; the latest release, environment cards and last receipt are not.
- next_after is null at end; otherwise request the next page with that ID.
  An empty page is `items:[]`. No hidden truncation of a service's associations.

Never label the most recently registered release or latest reported artifact
as "currently running". Deployment observations are not independent runtime
verification or deployment authorization. Use explicit "reported" labels and
display current binding separately from the historical reference.

## Errors and frontend behavior

| HTTP | code | Meaning |
| --- | --- | --- |
| 400 | invalid_query | Invalid, repeated, unknown or empty query parameter, range/limit, incompatible filter/cursor or inaccessible cursor |
| 401 | authentication_required | Missing/invalid human authentication, machine or worker token |
| 403 | access_denied | No active organization membership |
| 404 | not_found | Unknown or hidden exact service_id (indistinguishable) |
| 503 | operational_summary_unavailable | Repository adapter does not implement summaries |
| 500 | internal_error | Sanitized storage error |

Normal API no-store response and request timeout apply. Responses have no
credential material; no new privileges or mutations. An active member
with no visible services gets 200 with zero counts and empty lists; zero
day buckets remain present. A service with releases but no observation
shows its latest registered release, never_reported true, null latest
cards and null last receipt. A service with older observations outside
the selected window can have zero recent counts and never_reported false.
Render zero/empty states, not fake outcomes; refresh on range selection,
and keep chart labels explicit about server receipt (UTC).

## Query shape and scaling

One repeatable-read authorization snapshot per request. Authorization uses
the existing evaluator for each catalog service before data selection.
Dashboard uses a catalog-count query, materialized bounded-window SQL
aggregation (states, matches, date, top reporting systems, destination),
and a bounded recent-activity query. Service pages first select authorized
IDs, then use five set-based queries for associations/current destinations,
latest release, latest reported run per environment, maximum all-time
receipt, and windowed counts. No application-side per-service or per-env
database queries; no event bodies returned. SQL groups observations by
run, using existing event/run and release/target indexes. No migration.

The window bounds time, not the number of reports; aggregate cost grows with
run/event volume. Latest/all-time lookups and the authorization snapshot
still grow with retained history and org catalog size. Each page includes
all associations for its selected services; a large association list is not
separately paginated. No production capacity claim, cache, persisted summary,
or background synchronization is introduced.

Reproduce the synthetic performance baseline with the established disposable
PostgreSQL integration harness (includes `TestOperationalSummaryPerformance`):

```sh
GOFLAGS=-v bash platform/scripts/test-postgres-integration.sh
```

Fixture bulk-seeds 101 services, 5,001 immutable runs and 5,001 events,
25+ reporting labels over 30 days. It tests top-system bounds, recent
activity bounds, page limit, totals, and logs one dashboard and 100-service
page elapsed time including authorization. Synthetic DB insert setup is
not an ingestion throughput test; no real credentials or infrastructure.

Initial measured local PostgreSQL 17 race-enabled integration run (Linux,
101 services / 5,001 runs): approximately **42 ms dashboard** and **73 ms
100-service page**, including authorization and database round trips. This
is a single synthetic sample, not a percentile, service-level objective or
production throughput claim. Re-run the fixture on the intended hardware
and monitor retained history growth before increasing page sizes.
