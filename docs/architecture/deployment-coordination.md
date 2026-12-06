# Deployment coordination

**Implemented:** external observations have separate immutable events, deterministic derived state, machine attribution, historical binding and release correlation. Human requests/approvals/jobs remain separate, and workers fail closed with cloud_execution_disabled. Managed dispatch, policy tickets and independently verified outcomes remain proposed. See [observation API](../../platform/api/deployment-observations.md).

Original proposal: Tags: **[Verified]**, **[Proposed]**,
**[Open]** as in [overview](overview.md). Provider terms (binding, execution
reference, ...) are defined in [providers](providers.md).

## 1. What exists today

The following baseline is historical; the implementation note above supersedes outdated claims.

**[Verified]**

| Piece | Where | Behavior |
| --- | --- | --- |
| Release | `domain.Release`, table `releases` | Immutable commit + `sha256:` image digest; optional `release_sources` |
| Deployment request | `domain.DeploymentRequest`, `api/deployment_requests.go` | Service + environment + release + requester; idempotency key unique per `(organization, requester, key)` (`000004`) |
| Approval | `domain.Approval`, `domain/approval.go` | One approval per request; policy `not_required` / `required` / `required_by_different_user` on the environment |
| Job | `domain.Job`, `job_lifecycle.go` | `queued → running → retry_wait/succeeded/failed`, `cancel_requested → cancelled`; one job per request (`000005`) |
| Lease | `storage/postgres/job_leases.go` | Hashed token, heartbeat, expiry; attempt cap; claim re-checks grants/membership/approval |
| Attempt | `domain.Deployment`, table `deployments` | One row per attempt; `status` is free text; `outcome_code` string |
| Worker | `worker/worker.go` | Validates claim, always fails with `cloud_execution_disabled` |
| Actual delivery | `publish-image.yml`, `ecs_deploy.py` | Independent of the API; push to `main` builds, publishes, deploys, rolls back on failed verification |

**Gaps relevant to this design:**

- No link from a Launchpad deployment to a real downstream run. `Deployment` has no
  external reference, no origin, no mode.
- `CompleteDeploymentJob` accepts only `succeeded | retry | failed` plus a code
  (`api/worker_jobs.go`, `domain.JobOutcome`). There is no "outcome unknown" and no
  `rolled_back`.
- Approval has no expiry and is bound to the *request* (which fixes release,
  service, environment). It is not bound to any destination binding revision.
- No inbound reporting endpoint for pipelines. The only non-human caller is the
  worker, using one shared static token (`worker_auth.go`).
- `publish-image.yml` deploys on every merge to `main` that touches the relevant
  paths, gated by a GitHub Environment approval and a repo variable, not by
  Launchpad.
- The existing release record (`record.py`) already captures commit, digest,
  previous digest/commit, status (`planned | no_change | deployed | rolled_back |
  failed | refused`), durations, verification and rollback detail. That is a ready
  source for an observed-mode report.

## 2. Core concept: the operation

**[Proposed]** An *operation* is the unit Launchpad authorizes and records. It is the
existing `DeploymentRequest` plus resolved facts, made immutable at the moment it
is authorized.

```text
Operation (immutable once authorized)
  operation_id            Launchpad ID (also the correlation ID sent downstream)
  kind                    deploy | rollback | (future: infra.apply ...)
  service_id, environment_id
  release_id              -> immutable release (revision + artifact digest[s])
  binding_id, binding_revision    the trusted destination binding in force
  mode                    observed | managed | policy_gated
  requested_by, approvals[]       who asked, who approved
  operation_digest        hash over the canonical form of the fields above
  authorized_at, expires_at       authorization window
```

`operation_digest` is what authorization, approvals, dispatch and downstream
verification all refer to. Anything that changes it is a different operation.

### Immutable operation identity

- **Never reference mutable inputs.** Branch names, `latest` tags and "current
  binding" are resolved *before* authorization into revision, digest and binding
  revision. (Today's `ReleaseSource`/`Release` already require full commit hashes and
  `sha256:` digests: `domain/release.go`.)
- Operation IDs are server-generated and unguessable enough to be correlation IDs,
  but are **not secrets**; they do not authorize anything on their own.

## 3. The three modes

```mermaid
flowchart LR
  subgraph Observed
    O1["External pipeline decides and deploys"] --> O2["Launchpad records report"]
  end
  subgraph Managed
    M1["User requests"] --> M2["Launchpad authorizes"] --> M3["Dispatch to provider"] --> M4["Provider deploys"] --> M5["Status back"]
  end
  subgraph PolicyGated
    P1["Pipeline starts on its own"] --> P2{"Ask Launchpad: may I?"}
    P2 -- "yes, with ticket" --> P3["Pipeline deploys, reports"]
    P2 -- "no" --> P4["Pipeline stops"]
  end
```

A binding lists which modes are permitted for that service/environment. A
production environment might permit only `managed` and `policy_gated`; a scratch
environment might permit `observed`.

### 3.1 Observed

Existing pipelines initiate **and** authorize deployments independently.
Launchpad records outcomes.

Lifecycle **[Proposed]**:

1. Pipeline finishes (or starts) a deployment, then calls Launchpad's *report*
   endpoint with its workload identity (see §8): service, environment, release
   identity (revision + digest), outcome, external run reference, timestamps.
2. Launchpad resolves service/environment/release (creating the release record if
   absent and the reporter may), checks the reporter's identity is bound to that
   service/environment, and stores an **observation**: `origin = observed`,
   `authorization = not_evaluated`.
3. Launchpad may compare the report with policy and *flag* violations (e.g.
   "deployed to prod without approval") but cannot have prevented them.
4. Status updates are appended as further events for the same external reference.

Guarantees: none about authorization. Value: single history, drift detection, audit
of *what happened*. This is the zero-change adoption step; the existing GitHub
workflow needs one extra step posting `ReleaseRecord` data.

### 3.2 Managed

Launchpad authorizes and initiates the deployment through a provider.

Lifecycle **[Proposed]**, extending the existing flow:

1. `POST /v1/services/{id}/deployment-requests` (**[Verified]** exists) → request +
   queued job.
2. Approval if environment policy requires (**[Verified]**).
3. **Authorize & freeze:** resolve binding and revision, compute `operation_digest`,
   record authorization (new).
4. Worker claims the job (**[Verified]**; claim re-checks authorization — see §5).
5. Worker calls `DeploymentExecutor.Dispatch` with `operation_id` as correlation
   (new). Outcome is `Accepted(ref)`, `Rejected`, or `Ambiguous` (see §6).
6. Status tracking by polling and/or callback until a terminal state; record
   verification and any rollback as events.
7. Complete job; `deployments` row (attempt) carries external reference and outcome.

### 3.3 Policy-gated

External pipelines initiate deployments but must obtain Launchpad authorization
before performing privileged operations.

Lifecycle **[Proposed]**:

1. Pipeline starts independently (merge to `main`, schedule, tag).
2. Before the privileged step it calls `POST /v1/operations/authorize` with its
   workload identity and the proposed operation (service, environment, release
   identity, pipeline run reference).
3. Launchpad evaluates: binding exists and permits `policy_gated`; the caller's
   identity matches the binding's expected identity; release is verified; grants and
   approval policy are satisfied.
4. If approval is needed and absent, the response is `pending`; the pipeline polls
   or waits. An approver acts in the Launchpad console. Timeouts are the pipeline's
   choice.
5. On success Launchpad returns a short-lived, single-use **authorization ticket**
   bound to `operation_digest`, audience and expiry (§7).
6. The pipeline presents the ticket to whatever enforces it (§5) and performs the
   deployment, then reports status for the same `operation_id`.

**Honest limit:** Launchpad authorizes; it only *enforces* if something downstream
refuses to proceed without the ticket. See §5.

## 4. Mode comparison

| Concern | Observed | Managed | Policy-gated |
| --- | --- | --- | --- |
| Who starts it | Pipeline | Launchpad | Pipeline |
| Launchpad authorization | None (flag only) | Full, pre-dispatch and at claim | Full, on request |
| Pipeline change needed | Add a report step | Accept a dispatch trigger + report | Add an authorize step + enforcement |
| Credentials Launchpad holds | None | Right to trigger the pipeline | None (verifies pipeline identity) |
| Can prevent bad deploys | No | Yes for Launchpad-initiated; not for others | Only if downstream enforces |
| Inbound connectivity needed | Yes, from CI to Launchpad (or polling by Launchpad) | Optional | Yes, CI to Launchpad |

### Distinguishing observed from Launchpad-authorized deployments

Every deployment record carries `origin`/`authorization` fields **[Proposed]**:

| Origin | Authorization | Meaning |
| --- | --- | --- |
| `managed` | `authorized` | Launchpad authorized and dispatched it |
| `policy_gated` | `authorized` | Launchpad authorized; pipeline executed |
| `observed` | `not_evaluated` | Reported only; Launchpad did not decide |
| `observed` | `policy_violation_detected` | Reported; policy says it should not have happened |
| `break_glass` | `override` | See §12 |

The console and API must never present an `observed` deployment as approved. Today
`Deployment` has none of this and the console would render any row as Launchpad's
decision, so adding the field is a prerequisite to ingesting observations.

## 5. Authorization and approvals

### Requests and approvals — what exists

**[Verified]** `HasRequiredApproval` (`domain/approval.go`) requires exactly one
approval record when policy requires it, approved after request creation, by a
different user when policy says so. An approval refers to the request, which fixes
service, release and environment.

### Execution-time authorization

**[Verified]** `ClaimDeploymentJob` re-evaluates at claim time: org active,
requester membership and user status, `service_environments` link, the requester's
`deployment.request` grant, and approver membership and `deployment.approve` grant.
This is the right pattern: authorization is checked again when work starts, not
only when requested.

**[Proposed]** Extend the same re-check to dispatch time and, for policy-gated mode,
at ticket issuance. Also re-check binding `enabled` and `revision`.

### Approval scope and invalidation

An approval should be valid for exactly one `operation_digest` (service,
environment, release, binding revision, mode). **[Proposed]** invalidation rules:

- Release, environment, binding revision or mode changes → new operation, new
  approval. (Today release/service/environment are fixed by the request, so these
  hold; the binding revision is the new element.)
- Approver loses the grant or membership before execution → approval no longer
  satisfies policy. **[Verified]** at claim time.
- Time limit: **[Open]** — approvals currently never expire. Recommend an
  `expires_at` per environment policy for production.
- A rejected or expired approval does not carry over to a retry of a *different*
  operation.
- Retry of the *same* operation after a transient failure reuses its approval.

### Downstream authorization enforcement

Launchpad's decision is only as strong as the downstream check. Layers, strongest
first:

1. **Cloud identity scoped by Launchpad-bound claim** (e.g. the IAM role trust
   condition includes a claim that only a Launchpad-dispatched workflow carries).
2. **Pipeline platform gates** (GitHub Environment protection, Woodpecker approval)
   — independent of Launchpad; keep them for defense in depth. **[Verified]** exists
   in the ECS path (`environment: dev`).
3. **Ticket verification step** in the pipeline that fails closed when the ticket is
   missing, expired or for a different digest.
4. **Convention only** (pipeline voluntarily asks) — advisory.

Document which layer applies per binding so no one assumes enforcement that does not
exist.

## 6. Dispatch semantics

### Idempotency

- **User → Launchpad:** already idempotent via request idempotency key
  (**[Verified]** `000004`).
- **Launchpad → provider:** Dispatch carries `operation_id` and an attempt number.
  Providers must either dedupe on it or be `Find`-able by it. A provider that cannot
  do either is flagged *non-idempotent*, and automatic retries are disabled for it.
- **Provider → Launchpad (reports/callbacks):** each event has a provider event ID
  or monotonic sequence; storing `(operation_id, source, event_id)` uniquely makes
  re-delivery a no-op.

### Asynchronous execution

A dispatch returns quickly; execution continues downstream. The job therefore
remains `running` with a lease, extended by the dispatcher heartbeating while it
polls. **[Open]** `Job` currently conflates "queued to dispatch" and "executing
downstream". The existing leases are fine for the dispatcher, but long rollouts
(30 minutes in the ECS workflow) argue for separating a **dispatch job** (short) from
an **execution watch** (long, tolerant of dispatcher restarts).

### Ambiguous dispatch outcomes

Network failure after sending a trigger leaves the truth unknown. Rules **[Proposed]**:

1. Record `dispatch_state = ambiguous` before any retry. Never convert it to
   `failed` or retry blindly.
2. Reconcile with `Find(correlation)` using `operation_id` embedded in the
   downstream request (e.g. as a workflow input and run name).
3. If found → adopt the external reference and continue as accepted.
4. If provably absent after a bounded wait (provider-defined) → mark not dispatched
   and allow a retry.
5. If neither → leave `ambiguous` for operator resolution; surface prominently.
   Cleaner than risking a duplicate production rollout.

### Retry behavior

**[Verified]** the lease model retries by re-claiming a `retry_wait` job, with
`maximumDeploymentAttempts`. **[Proposed]** retries apply only when: failure is
classified transient, the dispatch state is `not_dispatched` or reconciled-absent,
and authorization still holds. A deployment that *started and failed* is not
"retried" by re-dispatching the same operation; a new operation (possibly a
rollback) is created so the record stays truthful.

### Status reconciliation

A reconciler periodically, for non-terminal operations: calls
`DeploymentExecutor.Status(ref)`; where available, `RuntimeInspector` to confirm what
is actually running matches the release digest; and records any mismatch as a
discrepancy event without overwriting the execution result. Polling is the baseline
(works behind NAT); callbacks reduce latency.

### Authenticated callbacks

For providers that push status (webhooks or pipeline steps):

- **Identity:** prefer workload identity (OIDC token from the CI platform with
  audience = this Launchpad, verified against the issuer and bound claims such as
  repository/ref/environment) over static shared secrets. The existing OIDC
  verification code (`platform/api/oidc_auth.go`) is a starting point but is user
  oriented. **[Open]** generalizing it for workload tokens.
- **Webhook signatures** (HMAC) per provider when OIDC is unavailable, with per-binding
  secrets referenced, not stored inline.
- **Authorization of the claim**, not just authentication: the identity must be
  allowed to report for *this* service/environment (binding match).
- Never let a callback *create authorization*; it can only add observations or
  advance an operation it is bound to.

### Event replay protection

Each inbound event carries an identifier and timestamp. Launchpad stores event IDs
(unique constraint), rejects events outside a freshness window, and applies state
transitions only forward (e.g. a `succeeded` event cannot revert a terminal
`rolled_back`). OIDC tokens are short-lived; authorization tickets are single-use and
bound to `operation_digest`.

### Cancellation

**[Verified]** `JobCancelRequested`/`JobCancelled` exist in `job_lifecycle.go`.
**[Proposed]** cancellation of a managed operation requests `Canceller.Cancel(ref)`
if the provider supports it, then records the *observed* result. Cancel is a request,
not a guarantee: after dispatch, the final state may still be succeeded. Authorization
for cancel is a distinct capability (**[Open]**, would require adding to the
capability set).

### Rollback reporting

The ECS tool already rolls back automatically on verification failure and records
`status = rolled_back` with `rollback` detail (`ecs_deploy.py` `_roll_back`,
`record.py`). **[Proposed]** model a rollback as a *result* of an operation (with
`previous_release` and reason) and, if an operator later requests one explicitly, as a
separate `kind = rollback` operation referencing the prior release. In observed mode
Launchpad records what was reported; in managed mode a provider-driven rollback is
reported as part of the same execution.

## 7. Authorization ticket (policy-gated)

**[Proposed]** shape, illustrative:

```json
{
  "iss": "https://launchpad.example",
  "aud": "deploy:aws-ecs:dev",
  "operation_id": "op_...",
  "operation_digest": "sha256:...",
  "binding_revision": 7,
  "exp": 1700000000,
  "jti": "unique-once"
}
```

- Signed by a Launchpad key; verifiable offline by a pipeline step or, better, by a
  small verifier an administrator installs next to the destination.
- Single-use via `jti` recorded on first presentation.
- Short lifetime (minutes). The pipeline must request a fresh one if it waits longer.
- It does **not** contain cloud credentials.

Building this introduces key management. **[Open]** whether to do it in v1 or begin
policy-gated mode with "advisory" semantics.

## 8. Trusted execution bindings and caller identity

- A binding names the execution connection and, for inbound modes, the **expected
  caller identity**, e.g. issuer + subject pattern
  (`repo:<owner>/<repo>:environment:dev`, `ref:refs/heads/main`). The existing AWS
  trust policy already encodes the same facts on the cloud side
  (`infra/modules/github-ecs-deployer`).
- Launchpad rejects reports/authorizations whose identity does not match the binding,
  regardless of payload.
- A repository manifest cannot widen a binding.

## 9. Auditability

**[Verified]** `audit_events` is append-only (trigger) and records job queue/claim and
other actions; nothing yet records dispatch, external references, observations or
authorization decisions.

**[Proposed]** audit at least: authorization decision (allow/deny + reason code),
approval, dispatch attempt and outcome (including ambiguous), ticket issued/used,
inbound report accepted/rejected, reconciliation discrepancy, cancellation, break-glass
use, binding changes. Store `operation_id` and `external_reference` as searchable
fields rather than only in free text. Log denials, not just successes.

## 10. Emergency / break-glass

Principles **[Proposed]**:

- Break-glass is a *named, separate capability*, granted per environment, never
  implied by organization admin (consistent with `docs/ownership-model.md`: "An
  emergency override, if later supported, must be explicit and audited").
- It records `origin = break_glass`, a required reason, and notifies a configured
  channel; it may skip *approval*, never identity or release verification.
- It does not suppress downstream protections it cannot control. A pipeline that has
  its own gate still has it.
- Post-hoc review required: an unreviewed break-glass operation is a visible open
  item.
- Out-of-band deployments directly through the cloud console appear (if at all) only
  via reconciliation as *drift*, not as break-glass.

## 11. First managed integration: GitHub Actions + ECS

Goal: reuse, not recreate. The execution logic is `ecs_deploy.py` (register new task
definition revision, update service, wait, verify, roll back) invoked by the `deploy`
job in `.github/workflows/publish-image.yml`.

**[Proposed] approach, in order of increasing change:**

1. **Observed first.** Add a final workflow step that posts the already-produced
   `ReleaseRecord` JSON to the report endpoint. No behavior change to deployment.
   Delivers value and validates the event model.
2. **Managed via workflow dispatch.** Split what is deploy-only into a
   dispatchable entry point (a `workflow_dispatch` or `workflow_call` workflow that
   takes `digest`, `commit`, `operation_id` and invokes the *same*
   `launchpad-release ecs-deploy`). The `publish` job stays as is, producing the
   release. Launchpad dispatches the deploy workflow through a `github-actions`
   `DeploymentExecutor`, locating the run by `operation_id` and polling its
   conclusion; the job's release record supplies verification/rollback detail.
3. **Policy-gated** later, using the same workflow with an authorize step.

What does *not* need to change: the IAM trust (still the `dev` GitHub Environment on
`main`), the OIDC role assumption, the account/region/repository guards, the
verification and rollback behavior.

**Things to resolve [Open]:**

- **Double approval.** The `deploy` job already requires a GitHub Environment approval
  (`environment: dev`). A Launchpad-managed dispatch would be approved twice unless
  the environment's reviewers are removed (weakening the existing control) or both are
  intentionally kept. Decide per environment; do not silently drop it.
- **GitHub App permissions.** Dispatch needs `actions: write` on the repository,
  broader than the read-only endpoints the App client calls today (**[Verified]**
  `githubapp/client.go` uses only repository, commit, contents and installation-token
  endpoints; the App's configured permissions are not visible in the repository).
  Review needed.
- **Trigger conflict.** The workflow runs on `push` to `main`. In managed mode a
  merge should *publish* but not auto-deploy; otherwise Launchpad and the push both
  deploy. Needs a mode switch in the workflow keyed by binding, i.e. a workflow
  change the owner must make.
- **Dispatch idempotency.** `workflow_dispatch` does not dedupe. Use `operation_id` as
  an input and run-name to make `Find` possible.
- **Digest handoff.** The `publish` job's output digest flows to `deploy` through job
  outputs; a standalone deploy needs the digest from the Launchpad release record.
- **Concurrency.** The workflow already serializes with a `concurrency` group
  (`deploy-dev`); keep it as the downstream guard against overlapping deployments, and
  have Launchpad also serialize per binding.
- **Required changes outside `docs/architecture/`** (workflow, Go code, migrations) are
  listed in the [roadmap](implementation-roadmap.md); none are made here.

## 12. Risks

- Believing policy-gated means enforced. Mitigate by recording the enforcement layer
  per binding (§5).
- Duplicate production rollouts from ambiguous dispatch. Mitigate with the
  ambiguous state and `Find`.
- Inflating `Job` to mean everything. Prefer small separate records over overloading
  `jobs`/`deployments`.
- Drift between the TOML binding (read by Python) and any new Go binding store.
  Mitigate by one-directional import until managed mode is real.
