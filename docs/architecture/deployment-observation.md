# Deployment observation and CI/CD integration

**Implemented in v0.1:** machine identities, scoped grants and revocable bearer credentials, release registration, append-only observation runs/events, correlation and human read APIs. Federation, external verification, general audit read UX and policy-gated execution remain deferred. The original design below is historical; actual schemas and behavior are specified in [observation API](../../platform/api/deployment-observations.md) and [machine API](../../platform/api/machine-identities.md).

Original proposal: Tags: **[Verified]** (observed in the repository at `1e2be14`, with
a path or symbol cited), **[Proposed]**, **[Open]**, as in the
[overview](overview.md).

Companion documents:
[API contract and examples](deployment-observation-api.md) ·
[integration scenarios](deployment-observation-scenarios.md) ·
[deployment coordination](deployment-coordination.md) (this document is the
detailed design for its §3.1 "Observed" mode and roadmap stage S5) ·
[providers](providers.md) · [implementation roadmap](implementation-roadmap.md).

## 1. Purpose and scope

External CI/CD pipelines already build, deploy and roll back real workloads.
Launchpad must be able to **learn what they did** and relate it to what Launchpad
knows (services, environments, releases, source revisions, trusted destinations)
**without taking over execution, holding deployment credentials, or pretending to
have authorized or verified anything it did not.**

Goals:

1. An immutable record of externally reported deployments (§4).
2. A hard, visible separation between what Launchpad *authorized*, what a pipeline
   *reported*, what Launchpad *derived* from its own data, and what was
   *independently verified* (§5).
3. A reporting contract that is the same for GitHub Actions, Woodpecker/Forgejo,
   the existing ECS workflow and anything else able to make an HTTPS request (§10,
   [API](deployment-observation-api.md)).
4. Correct behavior when reports are duplicated, late, missing, out of order or
   contradictory (§7).
5. A first implementation small enough to ship without cloud or Kubernetes
   credentials, webhooks or any access to external infrastructure (§12).

Non-goals: executing, dispatching, cancelling or retrying deployments; log
collection; polling provider APIs; runtime inspection; policy enforcement;
approvals for externally started deployments. Each is a later, separate decision
(§13, §15).

## 2. What exists today

**[Verified]**

| Area | Fact | Where |
| --- | --- | --- |
| Deployment intent | `DeploymentRequest` + one `Job` per request; approvals bound to the request | `domain/model.go`, `000005`, `domain/approval.go` |
| Attempts | `deployments` row per job attempt; `status` and `outcome_code` are unconstrained text; NOT NULL FKs to `jobs` and `deployment_requests` | `000001_initial.sql:170` |
| Execution | The worker validates a claim and **always fails with `cloud_execution_disabled`**. Therefore *every real deployment today is performed outside Launchpad*; Launchpad's `deployments` table can only ever describe attempts by a worker that cannot execute anything | `worker/worker.go` |
| Real delivery | `publish-image.yml` builds, publishes, deploys to ECS, verifies, rolls back. Independent of the API. Writes a `ReleaseRecord` even on failure | `.github/workflows/publish-image.yml`, `tools/release/.../record.py`, `ecs_deploy.py` |
| Inbound reporting (original baseline) | **None at proposal time.** Superseded by the implemented observation API | `api/` |
| Non-human callers | Only the worker, with one shared static token on loopback-only `/internal/v1/jobs/*` | `api/worker_auth.go`, `worker/client.go` |
| Principal model | `Principal{UserID}` only. `RequireAuthentication` rejects anything without a user ID | `api/handler.go`, `api/auth.go` |
| Bearer verification | Generic OIDC bearer path requires RFC 9068 `at+jwt` tokens with the API audience, or WorkOS/Cognito shapes. **A GitHub Actions OIDC token is none of these** and cannot be accepted by it | `api/oidc_auth.go` `verifyAccessToken` |
| Audit | `audit_events` is append-only (trigger). `actor_id` is a **foreign key to `organization_memberships`**, so a non-human actor cannot be recorded; `outcome` is free text | `000001_initial.sql:192` |
| Releases | Immutable; source snapshot + typed artifact set (`oci-image`, `static-bundle`), server-assigned artifact IDs, duplicate detection by fingerprint; `image_digest` is a compatibility projection | `domain/release_artifact.go`, `000014`, `api/releases.md` |
| Trusted destinations | Revisioned, immutable bindings per *(organization, service, environment)*; destination types `aws-ecs`, `kubernetes`, `aws-s3`; locators are identity only | `domain/destination_binding.go`, `destinations/validate.go`, `000013` |
| Idempotent replay convention | `Idempotency-Key` header, `200` + `Idempotent-Replay: true` on replay, uniqueness `(organization, requester, key)` | `api/deployment_requests.go`, `000004` |
| AWS-side workload trust | The deploy role trusts one immutable GitHub OIDC subject: `repo:<owner>@<owner_id>/<repo>@<repo_id>:environment:<env>`, audience `sts.amazonaws.com` | `infra/modules/github-ecs-deployer/main.tf` |
| Slugs | Service and environment slugs are unique per organization (`^[a-z0-9][a-z0-9-]{0,62}$`) | `000001_initial.sql` |

**Consequences used throughout this design**

- Observation is not a niche mode. It is **the only way Launchpad can currently see
  a real deployment.**
- A dependable machine identity does not exist yet (being built separately); this
  design states a contract for it (§10.3) and does not assume its implementation.
- Existing tables cannot hold observations: `deployments` requires a request and a
  job, `audit_events` cannot name a machine.

## 3. Principles

1. **Reported is not authorized, and authenticated is not true.** An authenticated
   reporter proves *who said it*, never *that it happened*.
2. **Append-only facts, recomputable conclusions.** Reports are stored as immutable
   events. State is a pure function of the stored events.
3. **Never lose a contradiction.** Conflicting reports are both kept and surfaced;
   nothing silently picks a winner.
4. **Never invent an outcome.** A missing report is "outcome unknown", never
   "failed" and never "succeeded".
5. **Immutable identity.** Correlation uses IDs, digests and revision numbers,
   never mutable names, tags, branches or "latest".
6. **Deny by default, no oracle.** A reporter may report only for explicitly scoped
   *(service, environment)* pairs; unauthorized and nonexistent targets look the
   same.
7. **No credentials for external systems.** Reporting needs only a credential
   *for Launchpad*. Launchpad never gains reach into the destination.
8. **Provider neutral.** The contract has no GitHub, Kubernetes or AWS fields in its
   core; provider specifics live in validated, display-only detail and in the
   identity adapter.

## 4. The model

### 4.1 Vocabulary

| Term | Meaning |
| --- | --- |
| **Report** | One authenticated HTTP request: a run header plus one or more events. Transport unit; not stored as such |
| **Run** (deployment observation) | One external deployment execution against one *(service, environment)*, e.g. one GitHub job attempt. The aggregate; has an immutable identity and a derived state |
| **Event** | One immutable statement about a run (`started`, `progress`, `finished`). The unit of evidence and of idempotency |
| **Reporter** | The authenticated machine identity that submitted events |
| **Source** | The external system a run executed in: `system` (`github-actions`, `woodpecker`, ...) + `instance` (host). Registered with the reporter's identity by an administrator; **never taken from the payload alone** |
| **Annotation** | An append-only, human or system note about a run (acknowledgement, dispute resolution). Never edits events |
| **Evidence class** | `reported`, `derived`, `verified` (§5) |

### 4.2 Run identity (immutable)

A run is identified by its **natural key**, so retries are idempotent without any
client-invented opaque ID:

```text
(organization, source.system, source.instance,
 run.id, run.attempt, run.job, service, environment)
```

- `run.id` is the external system's run identifier (GitHub `run_id`, Woodpecker
  pipeline number). `run.attempt` defaults to 1 and is the external re-run counter
  (GitHub `run_attempt`). **A re-run is a different run**, never an update.
- `run.job` is optional (empty when absent) and distinguishes several deploy jobs in
  one run.
- *service* and *environment* are part of the key because one pipeline run can
  deploy several targets (matrix jobs).

At creation Launchpad also freezes, immutably: `kind` (`deploy` | `rollback`), the
reported release, previous release and destination, the resolved IDs and match
results (§6), the reporter identity ID and the first receipt time. Later events
that disagree with a frozen field are rejected (§7.5).

`kind = rollback` is a run whose *intent* is to restore an earlier release
(an operator-triggered rollback pipeline). A deploy that fails and is automatically
reverted inside the same run is **not** a separate run; it ends with result
`rolled_back` (§4.5).

### 4.3 Events

```text
event_id      unique within the run; reporter-chosen, stable across retries
sequence      positive integer, unique within the run; gaps are meaningful (§7.3)
kind          started | progress | finished
occurred_at   the reporter's clock (source time; untrusted)
received_at   Launchpad's clock (set on receipt; authoritative for arrival)
ingest_seq    Launchpad's monotonic per-run counter (display tie-break only)
data          closed, per-kind schema (see the API document)
payload_hash  SHA-256 of the canonical event; used for idempotent replay
reporter      machine identity that sent it
flags         derived ingest-time flags
```

- `started` — the reporter began executing. Optional; absence is flagged, not
  rejected (§7.3).
- `progress` — informational stage note. Never changes state. Capped and
  rate-limited; useful for long rollouts.
- `finished` — terminal. Carries the **result** (§4.5).

Events are never updated or deleted by the application (§11).

### 4.4 Run state is a pure function of the event set

```text
state = project(set of events)
```

`project` does not depend on arrival order:

| Stored events | State |
| --- | --- |
| none finished, at least one `started`/`progress` | `in_progress` |
| exactly one distinct terminal result | that result (`succeeded`, `failed`, `rolled_back`, `cancelled`, `no_change`, `refused`) |
| several terminal events, all with the same result | that result; extra events flagged `duplicate_terminal` |
| terminal events with **different** results | `disputed` |

Terminal detail fields (effect, resulting release, verification, rollback, failure)
come from the terminal event with the lowest `(sequence, event_id)`; if other
terminals disagree on details, flag `terminal_detail_differs`. A run that has had
no terminal event for longer than the stale threshold is **additionally** reported
as `stale` at read time (§7.4); `stale` is not a state and never becomes
`failed`.

The property "any permutation of the same events yields the same projection" is a
required test (§14).

### 4.5 Results and destination effect

The reporter states the **result** and, separately, what it believes happened to the
destination. Both are reported claims.

| `result` | Meaning | Allowed `destination_effect` | Requires |
| --- | --- | --- | --- |
| `succeeded` | Target release is active as intended | `changed` | — |
| `no_change` | Target release was already active; nothing done | `unchanged` | — |
| `refused` | The pipeline declined to deploy (guard failed); nothing done | `unchanged` | `failure.code` |
| `failed` | Target release did not become active | `unchanged`, `changed`, `unknown` | `failure.code` |
| `rolled_back` | Target was applied, failed verification, and the previous release was **restored and verified** | `restored` | `failure.code`, `rollback.attempted=true`, `rollback.verified=true` |
| `cancelled` | Stopped before completion | `unchanged`, `changed`, `unknown` | — |

Invalid combinations are rejected (`invalid_result_combination`). In particular a
rollback that was attempted but not verified is `failed` with effect `unknown` and
raises the derived flag `rollback_failed`. This matches the existing ECS tool, where
`rolled_back` requires a verified rollback and an unverified one is `failed`
(`ecs_deploy.py`; mapping in
[scenario 4](deployment-observation-scenarios.md#scenario-4-the-existing-ecs-fargate-delivery-workflow)).

Lifecycle:

```mermaid
stateDiagram-v2
    [*] --> in_progress: started / progress
    [*] --> succeeded: finished (no started seen)
    in_progress --> succeeded
    in_progress --> failed
    in_progress --> rolled_back
    in_progress --> cancelled
    in_progress --> no_change
    in_progress --> refused
    succeeded --> disputed: different terminal result
    failed --> disputed: different terminal result
    rolled_back --> disputed: different terminal result
    disputed --> [*]: operator annotation records resolution
    succeeded --> [*]
    failed --> [*]
    rolled_back --> [*]
    cancelled --> [*]
    no_change --> [*]
    refused --> [*]
```

`disputed` is never resolved by editing events. An administrator may add a
`resolution` annotation (§11) that the console shows beside both claims.

## 5. Authorized, reported, derived, verified

### 5.1 Provenance: observed versus Launchpad-authorized

**[Proposed]** Two record families, never merged into one table or one status:

| Family | Created by | Authorization evidence | Provenance label |
| --- | --- | --- | --- |
| Launchpad-authorized deployment | `deployment_requests` (+ approval, + job/attempt) | The request, the approval record satisfying environment policy, and claim-time re-checks (**[Verified]** `ClaimDeploymentJob`) | `launchpad_authorized` |
| Externally observed deployment | a *run* of this design | **None.** The pipeline decided and acted on its own | `externally_observed` |

Every API response and console row for an observation carries
`provenance = externally_observed` and
`authorization_assessment = not_evaluated` (v1). Later increments may compute
`consistent_with_policy` or `policy_violation_detected` with reason codes, as a
*derived* value (§5.2); an observation is **never** shown as approved, and it never
satisfies, replaces or creates an approval. A pipeline cannot upgrade its own
provenance by naming a Launchpad request ID: such a link is reserved for managed
mode, must be corroborated by Launchpad's own dispatch record, and is rejected in
v1 (§13 O7).

A future unified ledger (`launchpad_authorized` ∪ `externally_observed`) must show
the provenance on every row and must not offer an "approved" indicator for
observations.

### 5.2 Evidence classes

Every datum belongs to exactly one class, and the API shape enforces it (the
response has separate `reported`, `derived`, `identity` and `verified` objects):

| Class | Source of truth | Examples | Trust |
| --- | --- | --- | --- |
| **identity** | Verified credential or token claims, bound to an administrator-registered source | reporter ID, source system/instance, corroborated claims such as external run ID and repository ID | Establishes **who reported**, and that run identifiers match the token. Does not establish that the content is true |
| **reported** | The reporter's payload, stored verbatim (validated, closed schema) | result, destination effect, resulting release, verification summary, durations, failure messages, source timestamps, run URL | Self-asserted. Display as "reported" |
| **derived** | Launchpad computation over its **own** records at ingest or read time | resolved service/environment IDs, release match, binding ID + revision + match, flags, receipt times, `stale`, `authorization_assessment` | Reliable *as to Launchpad's data*; inherits the weakness of the reported inputs it compares |
| **verified** | A separate, independent Launchpad check against the real world | e.g. a read-only inspector confirming the running digest | **Empty in v1.** A future `verification` record type; never overwrites reported data; may *contradict* it |

Rules:

- The console must label observation content "Reported by `<source>`
  (authenticated)" and must not render self-reported success as an unqualified
  "Deployed". It may show "Reported succeeded".
- Derived comparisons are about *Launchpad's* records only (e.g. "the reported image
  digest equals a registered release's artifact digest"). They are not evidence that
  the image runs anywhere.
- Free-text reported fields are display-only and never used in decisions.
- A future verifier produces its own events with class `verified` and a distinct
  source; the run projection then exposes both and flags disagreement
  (`verification_contradicts_report`). That is why the class lives on the data, not
  in a status column.

## 6. Correlation

Correlation links a run to Launchpad's immutable records. It is **derived at
ingest, stored with the run, and not silently recomputed**; later changes are added
as append-only association events (§11).

| Dimension | Reporter supplies | Launchpad resolves and stores | Outcome |
| --- | --- | --- | --- |
| Service / environment | `slug` or `id` of each | `service_id`, `environment_id`; requires a `service_environments` association and the reporter's scope | Unauthorized or nonexistent → `403 access_denied` (no oracle). In scope but not associated → `422 service_not_in_environment` |
| Release | `release.id`, **or** artifact identities (`name`, `type`, `digest`) plus source commit(s) | `release_id` if a release of that service matches; `release_match` | `matched` (artifact digest set and source commit(s) equal), `artifacts_only` (digests equal, source absent or unattributable), `ambiguous` (several releases fit; **none linked**), `unmatched`. If both `id` and identities are given they must agree or the report is rejected (`release_mismatch`) |
| Artifacts | per artifact `name`, `type`, `digest` | link to the release's artifact IDs when matched | Compared by digest; names are labels. A reported digest set that is a strict subset/superset yields `artifacts_only`, not `matched` |
| Source revisions | `sources[]` of `{repository_url?, commit}` | comparison with `release_sources` and `service_repositories` | Mismatch is flagged (`release_source_mismatch`); **no SCM call is made** in v1, so no source verification is claimed |
| Destination | `destination.type` + `locator` | the binding of *(service, environment)* in force at first receipt: `binding_id`, `binding_revision`; `binding_match` | `matched` (type and locator equal), `mismatch` (flag `destination_mismatch`), `no_binding` (flag `binding_missing`); a disabled binding is matched but flagged `binding_disabled` |
| Launchpad request | `launchpad_request_id` (reserved) | — | Must be absent in v1 |

Design decisions:

- **Unmatched releases are recorded, not rejected.** An observed deployment of
  something Launchpad never registered is exactly the drift an operator wants to
  see. Rejecting it would hide it. The flag `release_unmatched` makes it visible.
  Launchpad does **not** auto-register releases from reports: registration is an
  authorized, source-verified operation with its own capability (`service.manage`
  today) and must stay that way.
- **Binding resolution uses receipt time, not reported time.** The reporter's clock
  is untrusted, so the revision in force is chosen as of `first_received_at`.
  Because bindings are revisioned and immutable, the stored
  `(binding_id, binding_revision)` remains precisely interpretable forever. If the
  current revision differs when the terminal event arrives, flag
  `binding_changed_during_run`.
- **Fingerprint reuse.** Release matching reuses the identity already enforced by
  release registration (source snapshot + artifact set, order-independent,
  **[Verified]** `artifacts/README.md`), so "same release" means the same thing in
  both places. It needs an indexed lookup by artifact digest within a service,
  which storage lacks today (§9).
- **Corroboration over assertion.** Where the verified token carries a value that
  maps to a report field (GitHub `run_id`, `run_attempt`, `repository_id`), the
  report must agree or is rejected (`claim_mismatch`); the corroborated value is
  stored under `identity`. A claim that is *context only* (e.g. the workflow's
  `sha`, which may legitimately differ from the release commit when rolling back an
  older release) is stored, never equality-checked.

## 7. Ordering, idempotency and anomalies

### 7.1 Idempotent reporting

- **Event idempotency key:** `(run natural key, event_id)`. Re-sending the same
  event with an identical canonical body (same hash) returns `200` with outcome
  `replayed` and `Idempotent-Replay: true`, changing nothing. This mirrors the
  existing deployment-request convention.
- Same `event_id`, **different** body → `409 event_conflict`. Never an overwrite.
- Different `event_id`, same `sequence` → `409 sequence_conflict`.
- A report is **atomic**: every event in it is accepted, or none is.
- Reports may be retried indefinitely and in any interleaving; the result converges.
- The event hash covers `event_id`, `sequence`, `kind`, normalized `occurred_at` and
  `data`, with canonical JSON (sorted keys, no insignificant whitespace). Clients
  must not put a send-time clock in an event.

`event_id` is in the body rather than a header because it is evidence that is
stored, queried and shared by batched events.

### 7.2 Ordering

- **Arrival order never decides state.** Only §4.4's projection does.
- Display order within a run: `occurred_at`, then `sequence`, then `ingest_seq`.
  Cross-run and audit ordering uses `received_at` (Launchpad's clock).
- Wall-clock comparison across reporter and server is never used for correctness,
  only for advisory flags (§7.4).

### 7.3 Missing, partial and out-of-order reports

| Situation | Behavior |
| --- | --- |
| `finished` arrives with no `started` | Accepted. Flag `missing_start`. Common when a pipeline reports once at the end |
| `started`/`progress` arrives after `finished` | Accepted and stored. State remains terminal. `started_at` is the earliest source time |
| Terminal event has `sequence` N but the run holds only some of 1..N-1 | Accepted. Flag `sequence_gap` (history may be incomplete or still in flight). Clears if the gap fills |
| Terminal event never arrives | Run stays `in_progress`; read-time `stale` after the threshold (§7.4). Never converted to `failed` |
| Run created by a `progress` or `started` event whose header later turns out wrong | Header fields are frozen at first receipt; a later disagreeing header is rejected (§7.5) |

### 7.4 Time

- `occurred_at` is **reported, untrusted**: RFC 3339 with an explicit offset,
  normalized to UTC, stored as received and as normalized. `received_at` is
  Launchpad's clock and the only trusted time.
- `occurred_at` more than 5 minutes after `received_at`: accepted, flag
  `source_time_in_future`. More than 24 hours ahead: rejected as malformed.
- `received_at - occurred_at` greater than 15 minutes: flag `late_report`
  (**[Open]** thresholds; operator-configurable). Old events are accepted up to the
  retention horizon; a delayed report is evidence, not an error.
- Durations in the UI are computed from source times of one reporter and labeled
  "reported"; server-side latency is shown separately.
- A run with no terminal event for longer than the stale threshold (default 6 h,
  **[Open]** per binding later) is marked `stale` at read time. A late terminal
  event simply makes `stale` disappear.

### 7.5 Contradictions

Distinguish protocol violations from semantic disputes:

| Kind | Example | Handling |
| --- | --- | --- |
| **Protocol violation** | malformed body; auth failure; scope failure; `source` not equal to the reporter's registered source; later header disagrees with the frozen run identity; claim mismatch; invalid result combination | Rejected, atomic, nothing stored. A rejection audit row records identity, reason code and time, **not** the body |
| **Semantic dispute** | two terminal events with different results; a `succeeded` whose `resulting_release` differs from the target release (`result_release_mismatch`); a report that contradicts a stored derived fact | Accepted and stored: both are facts a trusted reporter asserted. Flagged, `disputed` where results differ. Surfaced to operators; resolved only by annotation |

Reasoning: rejecting a semantically contradictory report would let the *first*
report win by arrival luck. Storing both preserves the truth that the system
disagreed with itself.

### 7.6 Rollbacks and failures

- **Automatic rollback inside the run** is a terminal result `rolled_back` with a
  `rollback` block (target, verification). The release field is the *attempted*
  release; `resulting_release` is the restored one.
- **Manual rollback** is a separate run with `kind = rollback` whose `release` is
  the release being restored and whose `previous_release` is what it replaced. It
  is correlated like any run. Launchpad does not assume the restored release equals
  an earlier registered release: it is matched by digest like any other.
- **Failures are first-class.** `failed` and `refused` carry a required
  `failure.code` (a short machine-readable token from a closed-ish vocabulary or
  `other`) and an optional bounded message. The failed release's identity is kept.
  Failed runs are never hidden by later successes.
- **Rollback failed** (`failed` + `rollback.attempted` + not verified) raises the
  highest-severity derived flag `rollback_failed` and effect `unknown`.

## 8. Data model

**[Proposed]** Illustrative; follows existing patterns (composite organization-scoped
FKs, immutability triggers as in `000013`/`000014`). Numbering is "next free"; do
not reserve numbers here (parallel migration work exists).

```text
deployment_observations                    -- one row per run
  id                      TEXT PK           -- 'obs_' + random
  organization_id         TEXT NOT NULL
  -- natural key (immutable)
  source_system           TEXT NOT NULL
  source_instance         TEXT NOT NULL
  external_run_id         TEXT NOT NULL
  external_attempt        INTEGER NOT NULL CHECK (>=1)
  external_job            TEXT NOT NULL DEFAULT ''
  service_id, environment_id             -- FK (organization_id, ...), FK to service_environments
  UNIQUE (organization_id, source_system, source_instance, external_run_id,
          external_attempt, external_job, service_id, environment_id)
  -- frozen at first receipt (immutable)
  kind                    TEXT NOT NULL CHECK (kind IN ('deploy','rollback'))
  reporter_identity_id    TEXT NOT NULL     -- opaque ID from the machine identity track
  first_received_at       TIMESTAMPTZ NOT NULL
  reported_release        JSONB NOT NULL    -- sources + artifacts as reported
  reported_previous       JSONB
  reported_destination    JSONB NOT NULL
  release_id              TEXT              -- FK (organization_id, service_id, id), nullable
  release_match           TEXT NOT NULL
  binding_id, binding_revision              -- composite FK to destination_binding_revisions, nullable
  binding_match           TEXT NOT NULL
  run_url                 TEXT
  -- projection (the only mutable columns; fully recomputable from events)
  state, result, destination_effect, started_at_source, finished_at_source,
  terminal_event_id, last_received_at, event_count, flags TEXT[]

deployment_observation_events              -- append-only
  id, organization_id, run_id (FK), event_id TEXT, sequence INTEGER,
  kind, occurred_at TIMESTAMPTZ, received_at TIMESTAMPTZ, ingest_seq BIGINT,
  data JSONB, payload_hash BYTEA, reporter_identity_id, flags TEXT[]
  UNIQUE (run_id, event_id), UNIQUE (run_id, sequence)

deployment_observation_annotations         -- append-only, later increment
  id, run_id, kind ('acknowledge'|'resolve_dispute'|'note'|'association'),
  body JSONB, author_kind ('user'|'system'), author_id, created_at
```

- Triggers: events and annotations reject UPDATE/DELETE; the run's identity and
  frozen columns reject UPDATE; only projection columns may change. A single
  sanctioned purge function (§11) is the only exception.
- `data` is validated against a closed schema in Go (new package, same style as
  `platform/artifacts`) before insertion; the database stores it as JSONB.
- Indexes: `(organization_id, service_id, environment_id, first_received_at DESC)`,
  partial index on `state = 'in_progress'` for stale queries, and an index on
  `release_artifacts(organization_id, service_id, digest)` for release matching.
- The `deployments`/`jobs` tables are **not** reused. Overloading them would
  conflate "Launchpad attempted" with "someone else did" (the very distinction §5.1
  protects).

## 9. Reuse and required changes

| Existing contract | Reuse | Change needed |
| --- | --- | --- |
| Release identity and artifacts (`000014`, `api/releases.md`) | **Reuse as is** as the correlation target | Add an indexed lookup by `(service, digest)`; optionally a read method that returns a release by artifact set |
| Destination bindings (`000013`) | Reuse revision identity for correlation | None for v1. Policy such as "observed deployments permitted for this binding" would need a new binding setting (a `platform/destinations` schema change; **[Open]**, §15 D5) |
| `service_environments` | Reuse as the authority that a pair is valid | None |
| Idempotent replay convention | Reuse status codes and header | None |
| Closed-schema JSON decoding, size limits | Reuse (`decodeJSONBodyLimit`) | Larger cap for batched reports (64 KiB) |
| Authorization (`domain.Authorize`, capabilities) | Reuse the deny-by-default model | Machine principals and **machine-scoped capabilities**; today capabilities are for users and `environment_grants` has a DB `CHECK` on four names (§10.3) |
| `audit_events` | Reuse append-only table | **Actor cannot be a machine** (FK to memberships). Needs a machine actor representation |
| Generic OIDC verification (`oidc_auth.go`, keyfunc) | Reuse the JWKS fetch/verify machinery | A *workload-token* verifier distinct from the user bearer verifier (different audience, claim set and subject handling). Owned by the machine identity track |
| `Principal{UserID}` / `RequireAuthentication` | — | A separate machine principal type and middleware so a machine can never be mistaken for a user |
| `deployments`, `jobs`, worker | **Not reused** | None. No behavior change to managed/validate-only flow |
| Console | — | Read-only list/detail with provenance and evidence labels |
| ECS `ReleaseRecord` | Reuse as the data source of the first reporter | A new reporting step in the workflow (workflow owner, outside this design's PR) |
| `docs/architecture/*` | — | Roadmap S5 should be re-pointed at this document when accepted (not done here) |

## 10. Security

### 10.1 Threats

| Threat | Mitigation |
| --- | --- |
| Stolen reporter credential posts false history | Short-lived OIDC tokens where the CI offers them; narrow scope (reporting only, specific pairs); revocation effective next request; per-identity rate limits; everything is tagged "reported", so a forged success is visible as unverified and never grants anything |
| False `succeeded` hides a failure | Cannot be prevented without verification; mitigated by `reported` labeling, release/binding comparisons, `sequence_gap`/`missing_start` flags, and the verified-evidence slot (§5.2) |
| False failure or flooding to erode trust or fill storage | Rate limits, per-run event cap (200), body cap, retention (§11), no state change from `progress` |
| Cross-service/environment injection | Scope check on every report against the **resolved** pair; association required |
| Existence oracle | Unauthorized and nonexistent targets return the same `403` |
| Replay of an old report | Idempotent: replays are no-ops. A *new* forged event needs the credential |
| Run identity spoofing (claim someone else's run) | Natural key scoped by the reporter's registered source; run identifiers corroborated against token claims; mismatch rejected |
| Repository rename/transfer or re-creation | Identity binding must use immutable numeric IDs (the existing AWS trust already does: `repo@<id>`), never names alone |
| Untrusted PR code obtaining a token | Binding constraints (ref, environment, `job_workflow_ref`) so only the intended workflow on the protected ref can report; fork PR runs do not receive `id-token` |
| Stored XSS / log injection via free text, URLs | Closed schema; length caps; control characters stripped; displayed as text; `run.url` must be `https`, is **never fetched**, rendered with `rel="noopener noreferrer"` |
| SSRF | Launchpad never dereferences reporter-supplied URLs or hosts |
| Secret leakage in messages | No log upload; 2 KiB message cap; best-effort pattern redaction (known token shapes); documented as best effort; reporters instructed not to send secrets; free-text subject to the short retention class (§11) |
| PII | Only a source-system actor display string is optional and display-only; no emails |
| Clock manipulation | Source times untrusted and only advisory (§7.4) |
| Stale-run exhaustion | Read-time `stale`, no per-run timers |

### 10.2 Network

Observation requires the pipeline to reach Launchpad over HTTPS (outbound from the
runner). For self-hosted setups that is a deployment concern (LAN, VPN, reverse
proxy); Launchpad never calls back into the pipeline in this design. The
loopback-only worker listener is unrelated and is not touched.

### 10.3 Machine identity contract

**[Proposed]** What this design requires from the machine identity foundation. It
states needs, not an implementation; the foundation is free to meet them as it sees
fit.

| # | Requirement |
| --- | --- |
| MI-1 | A **machine principal** type distinct from users. Handlers obtain it through its own accessor, so no code path can treat a machine as a `UserID`. A machine has an ID, organization, name, status (active/disabled), creation and last-use times |
| MI-2 | Authentication by **workload OIDC token** (issuer, audience, and claim constraints: immutable repository/owner IDs, environment, ref, `job_workflow_ref` for GitHub) **and** by a **Launchpad-issued credential** for systems with no OIDC (store only a hash; shown once; rotatable; expirable) |
| MI-3 | An administrator-registered **source** per identity (`system`, `instance`). The payload's `source` must equal it; the payload can never choose it |
| MI-4 | **Verified claims** exposed to handlers as a map (e.g. `run_id`, `run_attempt`, `repository_id`, `sha`, `environment`, `job_workflow_ref`) so reporting can corroborate run identity |
| MI-5 | **Scopes**: grants of capability + resource, deny by default, administered by an organization administrator, evaluated per request after resolving the target. Required capability names, **machine-only**: `deployment.observation.report` scoped to explicit *(service, environment)* pairs (or all environments of listed services), and later `release.register` scoped to services. Never `deployment.request` / `deployment.approve`. Scope changes take effect on the next request and are audited |
| MI-6 | **Audit** of machine actions: audit rows must be able to name a machine actor (today's `audit_events.actor_id` cannot) |
| MI-7 | **Revocation and disable** effective immediately for credentials and for OIDC-bound identities (disabling the identity, not waiting for token expiry) |
| MI-8 | **Rate limiting** keyed by machine identity, with `429` and `Retry-After` |
| MI-9 | **Self-hosted operation**: JWKS fetched and cached by Launchpad; no vendor call required per request; works with a self-hosted CI that has its own issuer |
| MI-10 | A **non-interactive diagnostic** for administrators: "what scopes does this identity have, and when did it last report" |

If the foundation cannot provide MI-5 per-pair scoping initially, the fallback is a
coarser scope with an additional **explicit allow-list owned by the observation
feature** (service/environment pairs per identity). That duplicates authorization
data and is discouraged.

## 11. Audit and retention

**Audit (`audit_events`)** — one row each for:

- `deployment_observation.run.created` (identity, source, service, environment,
  match results);
- `deployment_observation.run.finished` (first accepted terminal);
- `deployment_observation.disputed` and `.dispute.resolved`;
- `deployment_observation.report.rejected` (reason code, reporter, target if
  resolvable; **never the body**), rate-limited per identity to bound volume;
- annotation creation; retention purge; scope or identity changes (owned by the
  machine track).

Individual `progress` events and replays are **not** audited row-by-row: the event
table itself is the append-only evidence, with reporter identity and
`received_at` on every row. Audit rows carry the run ID and the external run
reference as searchable columns, not free text.

**Retention** (**[Open]** defaults, all operator-configurable):

| Data | Default | Notes |
| --- | --- | --- |
| Runs and events (structured facts) | 24 months | minimum 12; never shorter than the audit rows that refer to them |
| Free-text fields inside event `data` (messages, failure text) | 90 days, then cleared | by the sanctioned purge function, writing an audit row |
| Rejection audit rows | 90 days | aggregated counters kept longer |
| Annotations | same as their run | |
| Audit rows for observations | 36 months | |

Purging is the **only** permitted mutation of otherwise immutable data. It is a
single database function executed by a dedicated role, never reachable from the
HTTP API. When a whole run is purged it leaves a tombstone (run natural key, hash
of its final projection, event count, purge time and policy) so idempotent replay
still returns "replayed or conflict" rather than silently recreating history, and
so the gap in the record is explicit rather than silent.

## 12. Minimal first implementation

Scope: **store, validate and display reports from an authenticated machine; derive
correlation from Launchpad's own data. Nothing else.**

In:

- `platform/observations` validation package (closed schemas, result matrix,
  canonical hash), pure functions: `Project(events)`, `Correlate(...)`.
- Migration for the three tables, triggers and indexes; storage with integration
  tests (including concurrent report races and replay).
- `POST /v1/deployment-observations` and read endpoints
  (`GET` list, run, events) per the [API document](deployment-observation-api.md).
- Machine-principal consumption behind a feature flag **off by default**.
- Derived checks: service/environment association, release match by digest and
  commit, binding revision match, source commit comparison against registered
  release sources, flags.
- Audit rows as in §11 (needs the machine actor change).
- A read-only console list/detail with provenance and evidence labels.
- A reference reporting step (plain `curl`) in the documentation.

Out (each is an explicit later increment):

- webhooks or any Launchpad-initiated call to a provider or to infrastructure;
- cloud, Kubernetes or SSH credentials of any kind;
- independent verification (`verified` evidence);
- policy evaluation (`authorization_assessment` beyond `not_evaluated`);
- annotations and dispute resolution UI; stale-run notifications; purge job;
- auto-registration of releases; linking to Launchpad requests;
- unified ledger; managed or policy-gated modes.

Credentials in play: only a **credential for Launchpad** held by the reporter (a
short-lived OIDC token requiring no stored secret on GitHub, or one Launchpad-issued
secret on a CI without OIDC). The pipeline already holds whatever it needs to
deploy; Launchpad adds none.

## 13. Implementation increments

Each increment is independently shippable, leaves the existing pipelines untouched,
and is gated by the feature flag until O3.

| ID | Increment | Needs | Delivers | Verification |
| --- | --- | --- | --- | --- |
| **O0** | Accept this design; agree the machine identity contract (§10.3) with that track; decide D1–D6 (§15) | — | Frozen contract | Review |
| **O1** | `platform/observations` package, migration, storage, projection and correlation, with the `audit_events` machine-actor change | O0 | Library + schema, no HTTP | Unit tests incl. permutation property; PostgreSQL integration tests (races, replay, immutability triggers, org isolation) |
| **O2** | Report and read endpoints; console read-only view; feature flag | O1, machine identity (MI-1..MI-5) | Reports accepted from a test identity | API tests (admin/machine/non-machine boundaries, no-oracle, malformed, replay, conflict); live check against the disposable smoke stack |
| **O3** | Reference reporter for the **existing ECS workflow** (workflow owner), then enable the flag in the dev deployment | O2 | First real observed history | Dogfood: successful, no-change, failed, rolled-back runs recorded; contradiction and duplicate injected manually |
| **O4** | Documented reporters for GitHub Actions → Kubernetes, GitHub Actions → S3, Forgejo/Gitea + Woodpecker | O2 | Copy-paste integrations | Each scenario exercised against a disposable target or a fake |
| **O5** | Annotations and dispute resolution; stale-run notifications; retention purge job | O2 | Operability | Tests, purge tombstone behavior |
| **O6** | Policy assessment: compare observations with approvals, binding permissions and environment policy (needs the binding policy decision D5) | O2, D5 | `consistent_with_policy` / `policy_violation_detected` with reasons | Policy matrix tests |
| **O7** | Independent verification: separate, read-only inspectors producing `verified` evidence; link to Launchpad requests for managed/policy-gated modes | roadmap S6/S9/S13 | Real corroboration; unified ledger | Per-provider tests; contradiction handling |

Migration collisions: schema work must follow whatever persistence work is in
flight; use the next free number at implementation time.

## 14. Test strategy (to be built in O1/O2)

- **Projection:** property tests that every permutation and every duplicated subset
  of an event set yields the same state and flags; table tests for each row of §4.4
  and §4.5.
- **Idempotency:** replay equal/different body; concurrent identical reports (exactly
  one set of rows); sequence/ID collisions.
- **Atomicity:** a report with one bad event stores nothing.
- **Isolation:** another organization's runs are never readable or matchable;
  response integrity checks as for destination bindings.
- **Authorization:** every route across user, machine with and without scope, other
  organization, disabled identity; `403` identical for unknown and unauthorized
  targets.
- **Immutability:** triggers reject UPDATE/DELETE of events and frozen run columns,
  and only the purge function may bypass them.
- **Correlation:** matched / artifacts_only / ambiguous / unmatched; binding
  revision at receipt vs later; disabled binding.
- **Security:** canary strings never echoed; free-text redaction; URL scheme rules;
  body, event and rate limits.

## 15. Unresolved decisions

| ID | Question | Options | Recommendation |
| --- | --- | --- | --- |
| D1 | May **humans** record manual observations (operator ran a hotfix by hand)? | No; yes with a user capability and `reporter_kind=user` | Yes, later (O5), clearly labeled; needs an environment capability and a DB `CHECK` change |
| D2 | Unmatched release | Record and flag; reject | **Record and flag** (§6) |
| D3 | Report for a pair the identity is scoped to but is not associated | Reject (`422`); quarantine | Reject; revisit if drift detection demands quarantine |
| D4 | Who may **read** observations | `service.view`; organization admin only; environment-level | `service.view` (as releases), with environment visibility an open extension |
| D5 | Where do "observed deployments permitted/expected" policies live | new binding setting (`platform/destinations`); environment policy; config | Environment-level policy first (no destination change) |
| D6 | `sequence` required or optional | Required; optional | **Required** (cheap, enables gap detection) |
| D7 | Stale threshold source | Global; per binding | Global in O2, per binding in O5 |
| D8 | Retention defaults and unit of purge | See §11 | Confirm numbers |
| D9 | Dispute resolution authority | Organization admin; service owner | Service owner or admin |
| D10 | Max events per report / per run | 20 / 200 | Confirm |
| D11 | Error shape: add `fields` pointers to errors (new convention) | Add; keep code-only | Add (`fields` holds paths, never values) |
| D12 | Name | "deployment observation" vs "deployment report" | Observation (it is what Launchpad holds); "report" for the call |
| D13 | Forgejo Actions / Woodpecker OIDC availability | Verify per deployed version | Design assumes **no** OIDC and uses a Launchpad-issued credential |
| D14 | Verify GitHub OIDC claim names and Woodpecker `CI_*` variable names against the versions in use | — | Must be checked before writing O4 guides; this design cites them from general knowledge, not from this repository |

## 16. Risks

| Risk | Mitigation |
| --- | --- |
| Operators read "recorded" as "approved" or "true" | Evidence classes in the API shape; mandatory UI labeling; no approved indicator on observations |
| Machine identity foundation slips or diverges | Contract (§10.3) agreed in O0; O1 is storage-only and independent; flag off until MI-1..MI-5 exist |
| Reporters send secrets in free text | Closed schemas, short caps, best-effort redaction, short retention for free text, no log upload |
| Data growth from chatty pipelines | Progress events capped and rate-limited; per-run cap; retention |
| False confidence from `derived` checks | Documented as comparisons against Launchpad's own records; `verified` class is empty until a verifier exists |
| Pipeline brittleness: a reporting failure must not fail a deployment | Reference steps run `if: always()` and are non-blocking by default; retry with the same `event_id` |
| Identity bound to mutable names | Require immutable IDs in binding constraints (numeric repository/owner IDs) |
| Scope creep into a CI engine or monitoring tool | Non-goals (§1); no log collection; no provider polling |
| Two sources of truth for what is running (Launchpad vs GitOps) | Observed runs make no claim about desired state; reconciliation is a later verifier concern |
| Migration collisions with parallel work | Next-free numbering at implementation time; storage owned by one track at a time |
