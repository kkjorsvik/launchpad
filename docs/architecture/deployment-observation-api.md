# Deployment observation: API contract and examples

**The observed reporting API is implemented.** The field names, codes and examples below are the original proposal and not a wire reference. Use the [implemented observation API](../../platform/api/deployment-observations.md), [machine API](../../platform/api/machine-identities.md) and [reporter command reference](../../platform/reporting/README.md) for exact requests, authentication and responses.

Original proposal: All paths, fields and codes are
illustrative of the intended contract. Rationale, model and security analysis:
[deployment observation](deployment-observation.md). Scenarios:
[integration scenarios](deployment-observation-scenarios.md).

Conventions follow the existing API (`api/*.md`, `docs/go-api.md`): JSON, closed
schemas (unknown fields rejected), errors as `{"error": "<code>"}`, fixed codes that
never echo request content, `Idempotent-Replay: true` on replays.

One proposed addition to the error convention (**[Open]** D11): validation errors may
carry `"fields": ["events[1].data.result"]` — JSON paths of offending fields, never
their values.

## 1. Authentication and authorization

- **Writers** authenticate as a **machine identity** (see
  [machine identity contract](deployment-observation.md#103-machine-identity-contract)):
  `Authorization: Bearer <workload OIDC token or Launchpad-issued credential>`. User
  tokens and sessions are **not** accepted by the report endpoint, and machine
  credentials are **not** accepted by any existing user endpoint.
- The identity needs capability `deployment.observation.report` scoped to the
  resolved *(service, environment)* pair of the report. Unauthorized and nonexistent
  targets both return `403 access_denied`.
- **Readers** are users: `service.view` on the service (like releases). Browser
  sessions and bearer tokens work as for other management routes; there are no
  mutating user routes in the first increment.
- Reporting never grants anything, never approves, never creates releases and never
  changes bindings.

## 2. Endpoints

| Method and path | Who | Purpose |
| --- | --- | --- |
| `POST /v1/deployment-observations` | machine | Submit a report: run header plus 1–20 events |
| `GET /v1/deployment-observations` | user | List runs (filters below), newest first, cursor-paginated |
| `GET /v1/deployment-observations/{id}` | user | One run: identity, reported, derived, verified |
| `GET /v1/deployment-observations/{id}/events` | user | Immutable events of one run, in display order |
| `POST /v1/deployment-observations/{id}/annotations` | user | (O5) acknowledge, resolve a dispute, add a note |

There is no update or delete endpoint for runs or events, ever.

**Limits (proposed):** request body 64 KiB; 1–20 events per report; 200 events per
run; `progress.message` 2 KiB; `failure.message` 2 KiB; string identifiers 128
characters; `locator` as in each destination type. Rate limits per machine identity
(`429` + `Retry-After`).

## 3. The report

### 3.1 Header

```json
{
  "schema": 1,
  "source": { "system": "github-actions", "instance": "github.com" },
  "run": {
    "id": "9876543210",
    "attempt": 1,
    "job": "deploy",
    "url": "https://github.com/acme/app/actions/runs/9876543210"
  },
  "kind": "deploy",
  "target": {
    "service": { "slug": "example-api" },
    "environment": { "slug": "dev" }
  },
  "release": {
    "id": null,
    "sources": [
      { "repository_url": "https://github.com/acme/app", "commit": "0123456789abcdef0123456789abcdef01234567" }
    ],
    "artifacts": [
      { "name": "image", "type": "oci-image",
        "digest": "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" }
    ]
  },
  "previous_release": {
    "sources": [ { "commit": "89abcdef0123456789abcdef0123456789abcdef" } ],
    "artifacts": [
      { "name": "image", "type": "oci-image",
        "digest": "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" }
    ]
  },
  "destination": {
    "type": "aws-ecs",
    "locator": { "account_id": "123456789012", "region": "us-east-1", "cluster": "launchpad-dev", "service": "launchpad-dev" }
  },
  "launchpad_request_id": null,
  "details": { "workflow": ".github/workflows/publish-image.yml", "trigger": "push" },
  "events": [ ]
}
```

| Field | Rules |
| --- | --- |
| `schema` | `1`. Unknown versions are rejected (`unsupported_schema`) |
| `source.system` | `^[a-z0-9][a-z0-9-]{0,39}$`, e.g. `github-actions`, `woodpecker`, `forgejo-actions`, `gitlab-ci`, `jenkins`, `argocd`, `other`. **Must equal** the system registered for the authenticated identity, else `422 source_mismatch` |
| `source.instance` | Host or instance ID (`github.com`, `ci.example.lan`). Must equal the registered instance |
| `run.id` | The external run identifier, string, 1–128 `[A-Za-z0-9._:-]`. Must be unique within the source instance and the service/environment pair; for CI systems with repository-scoped run numbers, compose `"<repo-id>:<number>"` (scenarios §0.3) |
| `run.attempt` | Integer ≥ 1; a re-run is a **different** run. Default 1 |
| `run.job` | Optional, same charset; distinguishes several deploy jobs in one run |
| `run.url` | Optional `https` URL; display only, **never fetched** |
| `kind` | `deploy` or `rollback`. Frozen |
| `target.service` / `target.environment` | Exactly one of `{"slug": …}` or `{"id": …}` each; resolved to IDs and frozen |
| `release` | `id` (optional, a Launchpad release ID), `sources[]` (`commit` 40/64 hex lower-case; `repository_url` optional canonical URL), `artifacts[]` (1–100; `name`, `type`, `digest` as in release registration). At least one of `id` or `artifacts` is required. If `id` and identities are both given they must match (`release_mismatch`) |
| `previous_release` | Optional, same shape without `id`. Used for rollback context |
| `destination` | `type` (`aws-ecs`, `kubernetes`, `aws-s3` today) and `locator` validated by the **same** closed schemas as trusted destination bindings. Identity only, never credentials |
| `launchpad_request_id` | Reserved. Must be `null` or absent in the first increment (`launchpad_link_unsupported`) |
| `details` | Optional map of at most 16 string→string entries (≤ 256 characters each). Provider-specific, display-only, **never used for decisions or matching** |

The header is **frozen at the first accepted report of a run**. Later reports must
repeat identical values for `source`, `run.id/attempt/job`, `kind`, `target`,
`release`, `previous_release`, `destination` and `launchpad_request_id`
(`run.url` and `details` may differ and are ignored after the first). Any other
difference is `409 run_identity_conflict`; nothing from that report is stored.

### 3.2 Events

```json
{ "event_id": "9876543210-1-deploy-started", "sequence": 1, "kind": "started",
  "occurred_at": "2026-12-02T10:00:00Z", "data": {} }
```

| Field | Rules |
| --- | --- |
| `event_id` | 1–128 `[A-Za-z0-9._:-]`, unique within the run, **stable across retries** |
| `sequence` | Integer ≥ 1, unique within the run. Gaps are allowed and meaningful |
| `kind` | `started`, `progress`, `finished` |
| `occurred_at` | RFC 3339 **with** an explicit offset. The reporter's clock; untrusted |
| `data` | Closed schema per kind (below) |

`started.data`: `{}` or `{"message": "..."}`.

`progress.data`: `{"stage": "rollout", "message": "waiting for 3 of 3 replicas"}`.
Informational; never changes state.

`finished.data`:

```json
{
  "result": "succeeded",
  "destination_effect": "changed",
  "resulting_release": {
    "sources": [ { "commit": "0123456789abcdef0123456789abcdef01234567" } ],
    "artifacts": [ { "name": "image", "type": "oci-image",
      "digest": "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" } ]
  },
  "verification": {
    "performed": true,
    "method": "http-health",
    "passed": true,
    "summary": "liveness, readiness and version endpoints matched the commit"
  },
  "rollback": { "attempted": false },
  "failure": null,
  "durations_s": { "total": 214.6 }
}
```

| `data` field | Rules |
| --- | --- |
| `result` | `succeeded`, `no_change`, `refused`, `failed`, `rolled_back`, `cancelled` |
| `destination_effect` | `changed`, `unchanged`, `unknown`, `restored`. Must be allowed for the result (table in the design document §4.5); otherwise `422 invalid_result_combination` |
| `resulting_release` | Optional: what the reporter says is active **after** the run. Compared with `release` (`result_release_mismatch`) |
| `verification` | `performed` (bool), `method` (short token, e.g. `http-health`, `rollout-status`, `none`), `passed` (bool or null if not performed), `summary` (≤ 512 chars) |
| `rollback` | `attempted` (bool); when true: `target` (≤ 128 chars), `verified` (bool), `summary`. `rolled_back` requires `attempted: true, verified: true` |
| `failure` | Required for `failed`, `refused`, `rolled_back`: `{"code": "<token>", "message": "<≤2 KiB>"}`. `code` matches `^[a-z0-9][a-z0-9_.-]{0,63}$` |
| `durations_s` | Optional map of up to 8 non-negative numbers; reported, not verified |

## 4. Response to a report

`201 Created` if the run was created or at least one new event was stored; `200 OK`
(+ `Idempotent-Replay: true`) if every event was a replay.

```json
{
  "observation": {
    "id": "obs_7d2c9a41e0b84f3a",
    "state": "succeeded",
    "provenance": "externally_observed",
    "authorization_assessment": "not_evaluated",
    "flags": [],
    "event_count": 2
  },
  "events": [
    { "event_id": "9876543210-1-deploy-started", "sequence": 1, "outcome": "accepted", "flags": [] },
    { "event_id": "9876543210-1-deploy-finished", "sequence": 2, "outcome": "accepted", "flags": [] }
  ]
}
```

Per-event `outcome`: `accepted`, `accepted_flagged` (stored, with flags), `replayed`
(identical event already stored; no change). The full run view is available from
`GET`.

## 5. The run view

The JSON is **split by evidence class** so a client cannot show reported content as
fact by accident:

```json
{
  "id": "obs_7d2c9a41e0b84f3a",
  "provenance": "externally_observed",

  "identity": {
    "reporter_id": "mid_5c1f0d92",
    "source": { "system": "github-actions", "instance": "github.com" },
    "corroborated_claims": { "run_id": "9876543210", "run_attempt": "1", "repository_id": "123456789" }
  },

  "reported": {
    "run": { "id": "9876543210", "attempt": 1, "job": "deploy", "url": "https://github.com/acme/app/actions/runs/9876543210" },
    "kind": "deploy",
    "release": { "sources": [ { "repository_url": "https://github.com/acme/app", "commit": "0123456789abcdef0123456789abcdef01234567" } ],
                 "artifacts": [ { "name": "image", "type": "oci-image", "digest": "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" } ] },
    "previous_release": { "sources": [ { "commit": "89abcdef0123456789abcdef0123456789abcdef" } ],
                          "artifacts": [ { "name": "image", "type": "oci-image", "digest": "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" } ] },
    "destination": { "type": "aws-ecs", "locator": { "account_id": "123456789012", "region": "us-east-1", "cluster": "launchpad-dev", "service": "launchpad-dev" } },
    "result": "succeeded",
    "destination_effect": "changed",
    "resulting_release": { "sources": [ { "commit": "0123456789abcdef0123456789abcdef01234567" } ],
                           "artifacts": [ { "name": "image", "type": "oci-image", "digest": "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" } ] },
    "started_at": "2026-12-02T10:00:00Z",
    "finished_at": "2026-12-02T10:03:34Z",
    "verification": { "performed": true, "method": "http-health", "passed": true, "summary": "liveness, readiness and version endpoints matched the commit" },
    "rollback": { "attempted": false },
    "failure": null,
    "details": { "workflow": ".github/workflows/publish-image.yml", "trigger": "push" }
  },

  "derived": {
    "state": "succeeded",
    "stale": false,
    "service": { "id": "svc_checkout", "slug": "example-api" },
    "environment": { "id": "env_dev", "slug": "dev" },
    "release": { "id": "rel_41b7", "match": "matched",
                 "artifacts": [ { "id": "art_88f1", "name": "image" } ] },
    "binding": { "id": "binding_6f1c2d9e", "revision": 3, "match": "matched" },
    "authorization_assessment": "not_evaluated",
    "first_received_at": "2026-12-02T10:03:36Z",
    "last_received_at": "2026-12-02T10:03:36Z",
    "event_count": 2,
    "flags": []
  },

  "verified": []
}
```

- `identity` = who reported and what the verified token corroborated.
- `reported` = verbatim reporter assertions (after validation). Time values here are
  the **reporter's** clock.
- `derived` = Launchpad's computation over its own records, plus **server receipt
  times**. `state` is the projection; `stale` is computed at read time.
- `verified` = reserved for independent verification; **always empty** in the first
  increment. Presence of an item here later never rewrites `reported`.

This example comes from a single report carrying both events, so there are no
flags; the vocabulary is in §8.

### List

`GET /v1/deployment-observations?service_id=&environment_id=&state=&kind=&source_system=&release_id=&flag=&since=&limit=&after=`

- `limit` 1–100 (default 25); `after` is an opaque cursor; ordering is
  `first_received_at` descending, then `id`. This introduces cursor pagination for
  this resource only (**[Open]**: the existing lists return whole arrays).
- Returns `{"items": [ <summary> ], "next_after": "<cursor>" | null}`. A summary
  contains `id`, `provenance`, `derived.state`, `derived.service`,
  `derived.environment`, `derived.release.match`, `derived.flags`, `reported.kind`,
  `reported.result`, `identity.source`, `derived.first_received_at`.
- Visibility is limited to services the user can view.

### Events

`GET /v1/deployment-observations/{id}/events` returns every stored event with both
clocks and the ingest order:

```json
{
  "events": [
    { "event_id": "9876543210-1-deploy-started", "sequence": 1, "kind": "started",
      "reported": { "occurred_at": "2026-12-02T10:00:00Z", "data": {} },
      "derived": { "received_at": "2026-12-02T10:03:36Z", "ingest_seq": 1, "flags": ["late_report"] },
      "identity": { "reporter_id": "mid_5c1f0d92" } }
  ]
}
```

## 6. Example calls

Report (the minimum viable reporter: one request at the end of the job):

```sh
curl -sS -X POST "$LAUNCHPAD_URL/v1/deployment-observations" \
  -H "Authorization: Bearer $LAUNCHPAD_TOKEN" -H "Content-Type: application/json" \
  --data @report.json
```

Read:

```sh
curl -sS "$LAUNCHPAD_URL/v1/deployment-observations?service_id=svc_checkout&state=failed&limit=10" \
  -H "Authorization: Bearer $USER_TOKEN"
curl -sS "$LAUNCHPAD_URL/v1/deployment-observations/obs_7d2c9a41e0b84f3a" \
  -H "Authorization: Bearer $USER_TOKEN"
```

Retry safely (same body, same `event_id`s): returns `200` with each event
`"outcome": "replayed"`.

## 7. Example event flows

### 7.1 Successful single-report deployment

```mermaid
sequenceDiagram
    participant CI as Pipeline (deploy job)
    participant LP as Launchpad
    CI->>CI: deploy, verify, roll back on failure
    CI->>LP: POST report {header, events: [started(1), finished(2)]}
    LP->>LP: authenticate machine, check scope for (service, env)
    LP->>LP: resolve IDs, match release by digest+commit, resolve binding revision
    LP-->>CI: 201 {state: succeeded, flags: []}
```

### 7.2 Network failure and retry

```mermaid
sequenceDiagram
    participant CI as Pipeline
    participant LP as Launchpad
    CI->>LP: POST report (event_id E1, E2)
    LP-->>CI: (stored, response lost)
    CI->>LP: POST same report
    LP->>LP: hashes match stored events
    LP-->>CI: 200 Idempotent-Replay: true (E1 replayed, E2 replayed)
    Note over CI,LP: Retried with a changed E2 body instead:
    CI->>LP: POST report (E2 with different content)
    LP-->>CI: 409 event_conflict (nothing changed)
```

### 7.3 Out of order and delayed reports

```mermaid
sequenceDiagram
    participant CI as Pipeline
    participant LP as Launchpad
    CI->>LP: finished(seq 3), arrives first
    LP-->>CI: 201 state=succeeded, flags=[missing_start, sequence_gap]
    CI->>LP: progress(seq 2), arrives late
    LP-->>CI: 201 state=succeeded (unchanged), flags=[missing_start, sequence_gap, late_report]
    CI->>LP: started(seq 1), arrives much later
    LP-->>CI: 201 state=succeeded, flags=[late_report]
    Note over CI,LP: sequence_gap and missing_start clear once 1..3 are present
```

State is identical no matter the arrival order; only flags reflect what is still
missing.

### 7.4 Contradiction

```mermaid
sequenceDiagram
    participant CI as Pipeline
    participant LP as Launchpad
    participant OP as Operator
    CI->>LP: finished(seq 4) result=succeeded
    LP-->>CI: 201 state=succeeded
    CI->>LP: finished(seq 5) result=failed (different event_id)
    LP-->>CI: 201 accepted_flagged, state=disputed
    OP->>LP: GET run: sees both terminal claims, state=disputed
    OP->>LP: POST annotation {kind: resolve_dispute, text: "..."} (increment O5)
```

### 7.5 Failed deployment with automatic rollback

```json
{ "event_id": "r1-fin", "sequence": 2, "kind": "finished", "occurred_at": "2026-12-02T10:09:50Z",
  "data": {
    "result": "rolled_back",
    "destination_effect": "restored",
    "resulting_release": { "sources": [ { "commit": "89abcdef0123456789abcdef0123456789abcdef" } ],
      "artifacts": [ { "name": "image", "type": "oci-image", "digest": "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" } ] },
    "verification": { "performed": true, "method": "http-health", "passed": false, "summary": "version endpoint did not report the new commit" },
    "rollback": { "attempted": true, "target": "previous task definition revision", "verified": true, "summary": "known-good release verified" },
    "failure": { "code": "verification_failed", "message": "release failed verification; previous release restored" }
  } }
```

The run state is `rolled_back`; the release the reporter *attempted* stays in
`reported.release` and the restored one is `reported.resulting_release`.
A rollback that was attempted but not verified is `failed`, `destination_effect:
unknown`, and carries the derived flag `rollback_failed`.

## 8. Derived flags

Flags are Launchpad's observations about a report, never reporter input.

| Flag | Severity | Meaning |
| --- | --- | --- |
| `missing_start` | info | A terminal event arrived with no `started` event |
| `sequence_gap` | info | Sequence numbers up to the terminal event are not all present |
| `late_report` | info | `received_at` is more than the lateness threshold after `occurred_at` |
| `source_time_in_future` | info | `occurred_at` is ahead of `received_at` by more than the skew threshold |
| `duplicate_terminal` | info | More than one terminal event with the same result |
| `terminal_detail_differs` | warning | Terminal events agree on result but differ in details |
| `release_unmatched` | warning | No registered release matches the reported artifacts |
| `release_artifacts_only` | info | Artifact digests match a release but source revision was absent or could not be compared |
| `release_ambiguous` | warning | More than one release matches; none is linked |
| `release_source_mismatch` | warning | Reported commit differs from the matched release's sources |
| `result_release_mismatch` | warning | `resulting_release` differs from the targeted release though the result is `succeeded` |
| `binding_missing` | warning | No trusted destination binding exists for the pair |
| `binding_disabled` | warning | The binding in force is disabled |
| `destination_mismatch` | alert | Reported destination differs from the binding's destination |
| `binding_changed_during_run` | info | The binding revision changed between first receipt and the terminal event |
| `rollback_failed` | alert | A rollback was attempted and not verified |
| `disputed` | alert | Different terminal results were reported |
| `stale` | warning | Read-time only: no terminal event within the stale threshold |

## 9. Errors

| Status | Code | Meaning |
| --- | --- | --- |
| 400 | `invalid_request_body` | Not JSON, unknown field, trailing data, over the size limit |
| 400 | `invalid_report` | A field failed validation (see `fields`); includes bad `event_id`, `sequence`, `occurred_at`, locator, digest |
| 400 | `unsupported_schema` | `schema` is not `1` |
| 400 | `unsupported_destination_type` / `unsupported_artifact_type` | Not supported by this Launchpad |
| 401 | `authentication_required` | Missing or invalid machine credential |
| 403 | `access_denied` | Identity lacks scope for the target, **or** the target does not exist (indistinguishable) |
| 403 | `claim_mismatch` | A reported run identifier disagrees with the verified token claims |
| 409 | `event_conflict` | `event_id` already stored with different content |
| 409 | `sequence_conflict` | `sequence` already used by a different event |
| 409 | `run_identity_conflict` | Header disagrees with the frozen run identity |
| 413 | `request_too_large` | Body over the limit |
| 422 | `source_mismatch` | `source` differs from the identity's registered source |
| 422 | `service_not_in_environment` | Scoped pair is not associated |
| 422 | `release_mismatch` | `release.id` and reported identities disagree |
| 422 | `invalid_result_combination` | `result`/`destination_effect`/`rollback`/`failure` inconsistent |
| 422 | `launchpad_link_unsupported` | `launchpad_request_id` supplied |
| 429 | `rate_limited` | `Retry-After` header set |
| 503 | `deployment_observation_unavailable` | Feature disabled or storage unsupported |

Read endpoints add `404 not_found` (also used for runs of other organizations or
services the user cannot view).

## 10. Compatibility and evolution

- `schema` versions the report. New optional fields are additive within a version;
  incompatible changes use a new version served alongside.
- The `reported`/`derived`/`identity`/`verified` split is part of the contract: new
  verification will appear under `verified` and never under `reported`.
- Destination and artifact types are exactly those of the trusted-destination and
  release APIs; adding a type there makes it reportable here without a schema
  change.
- Mixed-state upgrades: runs created before an increment keep their frozen
  correlation; later increments may add association events, never rewrite.
