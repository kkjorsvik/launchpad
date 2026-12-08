# Reporting integration diagnostics — v0.2 increment 2

Read-only administrator diagnostic for a selected machine identity, service
and environment. It examines persisted configuration and accepted observation
history; it does **not** authenticate a supplied credential, test a pipeline,
probe infrastructure, verify a deployment, or grant any new access.

## Request

```http
GET /v1/machine-identities/machine_example/reporting-diagnostics?service_id=svc_example&environment_id=env_home
```

Use existing human authentication (WorkOS or generic OIDC session or supported
human bearer credential). Requires current `organization.manage` (active
organization administrator). Machine and internal worker credentials are not
accepted. Organization is the configured handler tenant, never a query input.
The store rechecks the same administrative requirements in a read-only
repeatable-read transaction before reading the selected configuration.

| Parameter | Behavior |
| --- | --- |
| service_id | Required exact existing service ID in this organization |
| environment_id | Required exact existing environment ID in this organization |
| limit | Optional credential metadata page size 1–100, default 25 |
| after | Optional credential ID cursor from previous credentials.next_after |

All IDs follow the existing bounded identifier syntax; reject unknown, empty,
repeated and malformed parameters. A nonexistent or foreign machine, service
or environment yields the same 404. An existing service/environment pair that
is **not associated** is valid diagnostic input and returns `associated:false`.
The credential cursor must exist within this machine and tenant. It is only
used for metadata pagination: aggregate counts and reporting evidence always
consider the entire matching history.

## Example: observation-only credential

Synthetic response for a reporter that recorded an observation without a
matching release registration grant:

```json
{
  "as_of":"2026-12-08T12:00:00Z",
  "service_id":"svc_example",
  "environment_id":"env_home",
  "associated":true,
  "destination":{"id":"binding_example","revision":2,"type":"kubernetes","enabled":true},
  "machine":{
    "id":"machine_example",
    "status":"active",
    "source":{"system":"woodpecker","instance":"example-ci"},
    "last_authenticated_at":"2026-12-08T11:58:00Z",
    "last_accepted_report_at":"2026-12-08T11:58:01Z"
  },
  "release_grant":{"capability":"release.register","status":"missing","active_grant_id":null,"revoked_count":0},
  "observation_grant":{"capability":"deployment.observation.report","status":"active","active_grant_id":"grant_report","revoked_count":0},
  "credentials":{
    "counts":{
      "total":1,"active":1,"expired":0,"revoked":0,
      "authentication_eligible":1,
      "active_with_release_scope":0,
      "active_with_observation_scope":1,
      "active_with_both_scopes":0
    },
    "items":[{
      "id":"credential_example",
      "status":"active",
      "created_at":"2026-12-07T12:00:00Z",
      "expires_at":"2026-12-14T12:00:00Z",
      "revoked_at":null,
      "last_authenticated_at":"2026-12-08T11:58:00Z",
      "release_scope":"missing",
      "observation_scope":"active",
      "has_live_grants":true,
      "authentication_eligible":true
    }],
    "next_after":null
  },
  "reporting":{
    "ever_reported":true,
    "latest":{
      "observation_id":"obs_example",
      "first_received_at":"2026-12-08T11:57:00Z",
      "last_received_at":"2026-12-08T11:58:01Z",
      "release_id":null,
      "release_match":"unmatched",
      "binding_id":"binding_example",
      "binding_revision":1,
      "binding_match":"matched"
    }
  },
  "configuration_complete":false,
  "issues":["release_grant_missing"]
}
```

All shown fields are returned; arrays are present and may be empty; nullable
fields are explicitly null. All times are RFC3339 server timestamps. The
database uses one `as_of` clock for credential expiration and one consistent
snapshot for all selected records.

## Configuration fields

- `associated`: exact service/environment association exists.
- `destination`: current binding identity, revision, type and enabled state;
  null when none. No locators, provider settings or credential references.
  Disabled bindings remain visible as disabled.
- `machine.status`: active or disabled. `source` is the registered immutable
  source system/instance label, or null. These are provenance labels, not
  network endpoints. Last authenticated is persisted successful machine
  authentication time across all credentials; last accepted report is the
  most recent accepted observation event receipt across all pairs for this
  machine. Either may be null. Authentication can succeed before an operation
  fails, so last authenticated does not imply release/report acceptance.
- `release_grant`: exact service-scoped grant (environment null).
- `observation_grant`: exact service/environment report grant.
  State `active` means a current unrevoked grant exists and active_grant_id
  identifies it. `revoked` means no active grant exists but at least one
  historical revoked grant does. `missing` means none ever existed for the
  exact scope. revoked_count includes all historical revoked grants even
  after a regrant. Grants are identity assignments, not credential scopes.

### Credential lifecycle and scope

Each credential contains only ID, creation/expiration/revocation/last-use
metadata and computed diagnostics. It deliberately omits secret, verifier,
unrelated grants, actor IDs and credential references. No endpoint behavior
or credential issuance/rotation contract changes.

- Status is `revoked` if revoked_at is non-null, otherwise `expired` if
  expires_at <= as_of, otherwise `active`. These disjoint counts sum to total.
  Active here describes **credential lifecycle**, not identity state.
- release_scope and observation_scope each are active/revoked/missing, based
  on the exact **immutable assigned grant IDs** for this credential:
  active if any exact assigned grant is live; revoked if only revoked exact
  grants are assigned; missing if none are assigned. Adding/recreating a
  grant does not expand a previously issued credential. Rotation preserves
  the previous credential's scope; an administrator must issue a new
  correctly scoped credential when scopes change.
- has_live_grants includes any assigned live grant, even for another pair.
  authentication_eligible is true only if lifecycle is active, identity is
  active, source is registered and at least one assigned grant is live.
  This is a persisted eligibility assessment, not proof that a secret works
  or is available to the external runner.
- Counts active_with_release_scope / active_with_observation_scope include
  active credentials assigned the corresponding exact live grant. They
  deliberately exclude expired/revoked credentials, but are independent
  of identity state (disabled identities still show scope configuration).
  active_with_both_scopes requires **one credential with both**. Distinct
  credentials covering one each do not qualify as a combined credential.
- authentication_eligible count is the number of credentials passing the
  persisted authentication prerequisites. Eligibility is weaker than
  target-specific operation authorization.

Credential page order: created_at descending, ID ascending on ties.
next_after is null at end, otherwise pass it as after. Page membership
may change between requests; each obtains a fresh authorization snapshot.
Totals and issues do not depend on page contents; scope aggregation takes
place in PostgreSQL across all credentials for the selected identity.

### Configuration completeness

configuration_complete is a **guided configuration assessment for a
single-credential release-and-report workflow**. It requires association,
enabled destination, active identity, registered source, both exact live
grants and at least one active credential covering both scopes. It does not
require a recent report or successful outcome. Observation-only or split
credential workflows may intentionally remain incomplete; this does not
invalidate them or change their authorization. Disabled/missing binding
diagnostics likewise do not change existing observed-mode acceptance rules.

issues is an ordered array of stable issue codes; no raw database or external
error text. Multiple conditions can coexist:

| Code | Meaning |
| --- | --- |
| service_environment_not_associated | Pair not associated |
| destination_missing | No binding |
| destination_disabled | Current binding disabled |
| identity_disabled | Machine disabled |
| source_missing | No registered source |
| release_grant_missing / release_grant_revoked | Required release assignment absent or historically revoked |
| observation_grant_missing / observation_grant_revoked | Required report assignment absent or historically revoked |
| credentials_missing | No credentials issued |
| no_active_credentials | Credentials exist but all expired/revoked |
| release_scope_not_covered | Live release grant exists but no active credential contains it |
| observation_scope_not_covered | Live report grant exists but no active credential contains it |
| combined_credential_missing | Both scopes covered separately but no active credential covers both |

An empty array with configuration_complete true means the configuration
satisfies the described prerequisites at the snapshot time. Never label
this "pipeline healthy", "connected", "verified" or "deployment authorized".

## Historical reporting evidence

reporting.ever_reported is true if there is at least one persisted accepted
observation event for the **selected identity and exact pair**, regardless
of current credentials or binding status. latest is null if no evidence.
Otherwise latest is the run containing the latest accepted event receipt
(server max received_at, run ID descending tie-break), not necessarily the
run most recently first received. Delayed accepted events on older runs can
therefore become latest. Exact replays do not advance receipt. The query
uses all persisted matching history, not a newest-25 window.

release_id and release_match describe immutable original correlation, not
a new lookup. Match categories: matched, artifacts_only, reference_only,
ambiguous, unmatched. Only matched is exact matched-release evidence.
binding_id / binding_revision and binding_match (matched/mismatch/no_binding)
describe the historical binding reference, not the current binding.
A later grant change, binding revision or disablement does not rewrite
accepted evidence. Link observation_id to the existing authorized
observation details for reported outcomes, derivation and event history.

## Errors

| HTTP | Error code | Interpretation |
| --- | --- | --- |
| 400 | invalid_query | Missing/malformed IDs, invalid limit, unknown/foreign cursor, unknown/repeated parameter |
| 401 | authentication_required | Existing human authentication required; machine/worker tokens rejected |
| 403 | access_denied | Caller not authorized as active administrator |
| 404 | not_found | Machine, service or environment absent in configured tenant |
| 500 | internal_error | Sanitized storage/repository failure |
| 503 | reporting_diagnostics_unavailable | Store adapter does not implement diagnostics |

Existing human auth can return 401 when no active membership can be resolved.
Responses are no-store. No diagnostic reads update authentication/report
timestamps, issue credentials, modify grants or write audit events.

## Frontend onboarding and limitations

Use this route for administrator-guided setup and machine details once
service and environment are selected. Show configuration checks and
historical evidence separately. If a grant exists but credential scope is
missing, explain the immutable scope and link to existing permission and
credential management rather than changing the existing credential. When
both scopes are present on separate credentials, distinguish that from
one combined credential. Use expires_at/revoked_at for explicit lifecycle
feedback. Show never reported / unmatched separately from missing permission.

The diagnostic cannot identify which secret is installed in a pipeline,
whether its runner can reach Launchpad, whether it attempted a rejected
request, or why any particular report did not arrive. A latest unmatched
report does not prove permission caused the missing correlation. Use a
real scoped reporter identity check and authorized report from the pipeline
to establish new accepted evidence. No rejected-authentication recording,
new security-event subsystem, provider probes or remediation is introduced.

The projection uses existing indexes, scoped set aggregation and at most
100 credential metadata rows per page. Counts scan the selected identity's
credential/grant history; latest evidence examines the matching pair's
accepted event receipts. Cost grows with retained matching history; no
migration or capacity guarantee.
