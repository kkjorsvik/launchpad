# Architecture decisions and implementation sequence

Status: **v0.1 observed-mode implementation and release acceptance.**
The baseline is merged PR #105, commit `43b484c93698ffbf116c179feb2d82d0452f7bee`.
The original sequence, decisions and risks below are retained for historical
context; they are not the current implementation queue. See
[v0.1 capability status](v0.1-status.md) for authoritative implementation links.

## 1. Current roadmap

| Stage | v0.1 status | Remaining work |
| --- | --- | --- |
| S0 Foundation | Implemented: additive migrations, authorization, audit, lifecycle and integration CI | Continue regression testing |
| S1 Provider connections | Implemented: compile-time GitHub registry, restricted credential aliases and routing | Additional adapters only on demand |
| S2 Trusted bindings | Implemented: administrator-authored revisioned ECS, Kubernetes and S3 locators | Legacy TOML import and execution selection not implemented |
| S3 Operation record | Partial: separate observed runs/events and typed derived outcomes | Managed dispatch state/operations not implemented |
| S4 Fake executor | Deferred | No runtime dispatch, even fake |
| S5 Observed reporting | Implemented: scoped bearer identities, release registration, observation API, reporter | Federated workload authentication, external verification |
| S6 Managed GHA/ECS | Deferred | No managed executor |
| S7 Typed artifacts | Implemented: OCI and static bundle, immutable sets | Additional artifact types on demand; worker remains validation-only |
| S8 S3/K3s integration | Implemented examples and disposable rehearsals | Real operator onboarding remains unverified |
| S9 Policy-gated | Deferred | No external enforcement tickets |
| S10 SCM routing | Partial: explicit GitHub connection routing | Forgejo/Gitea and generic Git verification deferred |
| S11–S13 | Deferred | Woodpecker execution, non-Git revision model, external discovery |

**Current release gate:** accept generated source/CLI archives, single-instance
Compose/Kubernetes, OIDC and database recovery; validate scoped reporting,
service metadata lifecycle and console reads. Freeze scope, fix demonstrated
blockers, and obtain explicit operator approval. See [acceptance checklist](../v0.1-acceptance.md).
No managed execution, publication or persistent site installation is implied.

**After v0.1:** prioritize real observed-mode feedback, bounded service/environment
association disablement, operator diagnostics and release supply-chain signing/SBOM/provenance.
Only revisit S4/S6/S9 after an explicit decision to introduce execution.

## 2. Principles for sequencing

1. **Foundation before features.** Codex's work comes first on anything touching
   persistence and CI.
2. **Smallest step that delivers value and tests an assumption.** Prefer a fake
   provider before a real one, observed mode before managed.
3. **Additive migrations, dual-write, then deprecate.** No big-bang rewrites.
4. **Don't freeze interfaces early.** Settle signatures only after the fake executor
   and the first real executor both exist.
5. **Each stage is independently shippable and leaves the existing ECS pipeline
   working untouched.**

## 3. Original proposed sequence (historical)

Dependencies are written as `needs: Sx`. Sizes are rough (S/M/L) and are guesses, not
estimates.

```mermaid
flowchart TD
  S0["S0 Foundation hardening (Codex)"]
  S1["S1 Provider connections + credential refs"]
  S2["S2 Trusted destination bindings"]
  S3["S3 Operation record + typed outcomes"]
  S4["S4 Fake execution provider"]
  S5["S5 Observed reporting + workload auth"]
  S6["S6 First managed: GHA + ECS"]
  S7["S7 Typed artifacts (static / non-image)"]
  S8["S8 S3 + k3s website integrations"]
  S9["S9 Policy-gated execution"]
  S10["S10 SCM routing + Forgejo/Gitea"]
  S11["S11 Woodpecker executor"]
  S12["S12 SCM independence beyond Git"]
  S13["S13 Infrastructure visibility"]
  S0 --> S1 --> S2 --> S3 --> S4 --> S6
  S3 --> S5 --> S6
  S5 --> S8
  S7 --> S8
  S5 --> S9
  S6 --> S9
  S1 --> S10 --> S11
  S4 --> S11
  S10 --> S12
  S6 --> S13
```

### S0 — Foundation hardening (assigned to Codex)

PostgreSQL integration tests, migration validation, persistence tests and the
associated CI. Original status: assigned elsewhere; now implemented (see §1).

**Gate:** do not start any schema-changing stage (S1–S3, S7, S10 steps that migrate)
until S0's migration validation is merged, so new migrations are validated by it
rather than racing it.

### S1 — Provider connections and credential references  (needs S0) — M

- Connection record and registry (compile-time), `env:`/`file:` credential references,
  redaction rules for provider errors.
- Migrate the GitHub verifier to be constructed from a connection, keeping the two
  existing env vars as the default connection.
- *Value:* removes the "single global verifier" assumption; no behavior change.
- *Risk:* inventing a connection admin capability; see decision D1.

### S2 — Trusted destination bindings  (needs S1) — M

- Go loader for the existing `dev.toml` schema; revision-pinned import into a table.
- Binding admin is read-only at first (import, don't author).
- *Value:* the control plane knows destinations for the first time.
- *Decision:* D2 (storage location).

### S3 — Operation record and typed outcomes  (needs S2) — M/L

- Add fields to `deployments`/a new `operations` record: mode/origin, authorization
  state, `operation_digest`, binding revision, external execution reference, dispatch
  state (`not_dispatched | accepted | ambiguous | rejected`).
- Extend completion outcomes (today `succeeded | retry | failed`) with
  `ambiguous` and `rolled_back` representations.
- Add an event table with a unique `(operation_id, source, event_id)` for replay
  protection.
- *Risk:* `deployments.status` is unconstrained free text today; needs a defined
  vocabulary before anything else writes to it.

### S4 — Fake execution provider  (needs S3) — S/M

- A `DeploymentExecutor` implementation that simulates accept/reject/ambiguous/slow/
  fail/cancel, used by the worker in tests and local development.
- Replace `cloud_execution_disabled` by dispatching to the fake when a fake
  connection is bound.
- *Value:* proves claim → dispatch → reconcile → complete, ambiguity handling and
  retries with zero cloud dependency. Gives the first real shape of the interface.

### S5 — Observed deployment reporting  (needs S3) — M

- Authenticated *report* endpoint; workload-identity verification (OIDC issuer,
  audience, bound claims) per binding; event replay protection.
- A workflow step (owned by whoever owns the workflows) posts the existing
  `ReleaseRecord` after `ecs-deploy`.
- *Value:* first end-to-end value on the real pipeline with no execution change.
- Decision: D4 (workload authentication).

### S6 — First managed integration: GitHub Actions + ECS  (needs S4, S5) — L

- `github-actions` executor (dispatch with `operation_id`, find-by-correlation,
  status poll, optional cancel).
- Workflow changes to expose a dispatchable deploy entry point and to stop
  auto-deploying on merge for managed bindings (see
  [deployment coordination](deployment-coordination.md) §11).
- Review GitHub App permissions, double-approval policy.
- *Risk:* highest. Keep the existing `deploy` job intact until the managed path has
  run successfully several times; do not fork the execution logic.

### S7 — Typed artifacts  (needs S0; independent of S1–S6) — M

- `release_artifacts` table; backfill `oci-image` from `releases.image_digest`;
  relax `NOT NULL`; dual-write; update `worker.validateClaim`.
- *Why early-ish:* it is the real blocker for Scenarios B and C and touches
  `releases`, so schedule alongside or before SCM-revision migration to avoid two
  migrations on the same table (see D5).

### S8 — Existing S3 and k3s website integrations  (needs S5, S7) — S each

- Observed reporting only, using `static-bundle` / `oci-image`. No new executor.
- Scenario C and B as defined in [integration scenarios](integration-scenarios.md).
- Optional read-only `RuntimeInspector` for k3s.

### S9 — Policy-gated execution  (needs S5, S6) — M/L

- Authorize endpoint, approval flow for external callers, tickets (or advisory-only v1),
  and the recorded *enforcement layer* per binding.
- Decision: D6 (tickets vs advisory).

### S10 — SCM routing and Forgejo/Gitea  (needs S1) — M

- Verifier registry selected by host/connection (step 1); move URL canonicalization
  behind the adapter (step 2); Forgejo/Gitea adapter.
- Add generic Git fallback only if needed.
- Required for Scenario D; independent of S2–S9.

### S11 — Woodpecker executor  (needs S4, S10) — M

- `woodpecker` `DeploymentExecutor`; reuses ambiguous-dispatch/reconciliation logic
  from S6. Observed-mode Woodpecker reporting needs no executor.

### S12 — SCM independence beyond Git  (needs S10) — M each, only on demand

- Revision schemes, reproducibility level, source events
  ([source control](source-control.md) §4 steps 3–6). Individual non-Git adapters only
  when a user needs them.

### S13 — Infrastructure visibility  (needs S6) — L, deferred

- Start with `RuntimeInspector` slices; inventory and graph later.
- Explicitly deferred until core deployment coordination is functional.

## 4. Original decision points

| ID | Decision | Options | Recommendation | Needed by |
| --- | --- | --- | --- | --- |
| D1 | Who administers provider connections? New capability vs org-admin only | New capability; reuse `organization.manage` | Org-admin only initially; no change to the grants `CHECK` | S1 |
| D2 | Where bindings live | PostgreSQL authored; reviewed config repo; hybrid import | Hybrid import of existing `dev.toml` shape, revision pinned | S2 |
| D3 | Is one operation one deployment across components? | Per-service operation; per-component operations | One operation, per-component sub-results | S3 |
| D4 | Workload authentication for inbound reports | OIDC (CI platform issuer); shared secret/HMAC; both | OIDC where available, HMAC fallback for Woodpecker/self-hosted | S5 |
| D5 | Order of artifact vs SCM-revision migrations | Artifacts first; SCM first; combined | Artifacts first (scenario-driven), SCM step 3 later | S7/S12 |
| D6 | Policy-gated enforcement | Signed tickets; advisory | Advisory in v1, recorded as such; tickets once a verifier exists | S9 |
| D7 | Managed-mode approval relative to GitHub Environment approval | Keep both; Launchpad only; per-binding | Per-binding, defaulting to keep both | S6 |
| D8 | Manifest ingestion path | Pull at release creation; CI push; manual | Pull at release creation from verified snapshot | S7/S8 |
| D9 | Separate dispatch job from long-running execution watch | Single job; split | Split when the first real executor needs >lease durations | S6 |
| D10 | Approval expiry | Never; per-environment time limit | Per-environment limit for production | S3/S9 |

## 5. Original architectural risks

1. **Two catalogs** (files read by Python, PostgreSQL read by Go) remain unreconciled.
   Every later stage leans on one of them. Decide authority before S2.
2. **The delivery path is outside the API.** S5/S6 add the first coupling; a
   regression in the workflow could break the one working deployment. Mitigate with
   observed-first and an unchanged existing job.
3. **Interface lock-in.** Do not freeze `DeploymentExecutor` before S4 and S6.
4. **Trust of workflow + bindings edited together** (`docs/environment-bindings.md`).
   Launchpad cannot fix this unless bindings live where the app repo cannot change
   them alone.
5. **Single static worker token** (`worker_auth.go`) blocks any non-loopback worker.
   Needed before remote workers; not on the critical path for S4–S6 if the
   dispatcher stays beside the API.
6. **Ambiguous dispatch** is the part most likely to be implemented incorrectly under
   deadline pressure; the fake provider (S4) exists to force it early.
7. **Scope creep** into a CI engine (SSH executor, log streaming) and into monitoring.
8. **Migration collisions** with Codex's persistence work.

## 6. Original constraints to respect

- `platform/domain` is described as "storage-neutral" with no persistence or wire
  format (`domain/doc.go`); keep provider and SDK code out of it.
- The worker client intentionally refuses non-loopback URLs
  (`ErrAPIURLMustBeLoopback`); relaxing it is a security decision, not a refactor.
- `deployments.status` and `audit_events.outcome` are unconstrained text; vocabularies
  must be defined before widespread writes.
- DB `CHECK` on `environment_grants.capability` lists four capabilities; new
  environment-level capabilities need a migration.
- Python SHA-1-only commit pattern vs Go's 40/64-hex (see
  [source control](source-control.md) §1).
- `domain.AuditEvent` comment says immutable storage is not implemented while a
  trigger enforces append-only: documentation drift to correct.

## 7. Original questions (some resolved for v0.1)

1. Is the intended long-term catalog authority PostgreSQL, the repository manifest, or
   a reconciliation of both?
2. How should the managed-mode GitHub flow avoid both double approval and the `push`
   auto-deploy (§D7, deployment-coordination §11)?
3. For Scenarios B/C/D/E/F: how are they deployed *today* (not described in this
   repository)? Observed-mode steps depend on it.
4. Does the user ever expect Launchpad to hold deployment credentials? The proposal
   says no.
5. Is multi-organization support ever wanted? Today's handlers are bound to one
   `organizationID`.
6. Self-hosted OIDC: which IdP, and who verifies the claim `email_verified` handling
   used by invitations (`workos_auth.go`/`oidc_auth.go`)?

## 8. Historical coordination notes

Likely overlap with Codex's PostgreSQL integration, migration validation and CI work:

- **Migrations:** S1–S3, S7 and S12 add migrations. Numbering (`000011+`) can collide
  and must be sequenced after Codex's migration-validation changes.
- **`.github/workflows/go-platform-ci.yml` and test infrastructure:** new
  integration tests for these stages should use Codex's harness, not their own.
- **`platform/storage/postgres/*`:** same package; coordinate file ownership.
- **Docs:** `docs/platform-data-model.md` and `docs/go-api.md` will need updates when
  any stage lands; this directory deliberately does not edit them.

## 9. Decisions realized in v0.1

D1: organization administrators manage provider connections. D2: PostgreSQL
stores administrator-authored immutable binding revisions; legacy Python
TOML remains independent. D4: scoped, expiring, revocable machine bearer
credentials; federation deferred. D5: typed artifacts landed first, with
legacy OCI compatibility. D3/D6–D10 remain managed-mode design decisions,
not executed policy. See §1 for the updated stage status.
