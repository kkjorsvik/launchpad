# Platform data model — first design

Status: **historical conceptual model**. PostgreSQL persistence and
authorization enforcement are implemented. See the [v0.1 architecture
status](architecture/v0.1-status.md) for authoritative contracts. Notable
additions are provider connections, revisioned destination bindings, immutable
typed artifacts, machine identities/grants/credentials, append-only observation
runs/events, human/machine actor attribution, and service revisions. The
separate legacy file catalog is not the Go platform authorization source.
The original design below retains its architectural rationale; its future
operations are not promises of shipped functionality.

## Scope and assumptions

The first complete platform serves one organization with multiple teams. Stable
internal IDs identify records; names are descriptive labels; in v0.1 service slugs are stable and not mutable. Teams are
the single group concept for the first version. Projects may group services but
do not grant access or add a second permission-inheritance system.

This model describes product records and their relationships. It does not select
an identity provider, database, API framework, or deployment runtime. The legacy local file catalog remains separate; declared owner
fields and filters in repository manifests are not authorization.

## Records and relationships

| Record | Purpose and key relationships |
| --- | --- |
| Organization | Administrative boundary. The initial deployment has one organization. |
| User | Person identified by an external identity-provider subject; has lifecycle state. |
| OrganizationMembership | Links a user to the organization and assigns organization-level role and membership state. |
| Team | Organization-owned group of people responsible for services. |
| Membership | Links one user to one team with a team role and active/suspended state. |
| Project | Optional organization-owned grouping of services; grants no permissions. |
| Service | Organization-unique stable identity, owned by exactly one team; may belong to a project. |
| Repository | Organization-scoped HTTPS source location, reusable by multiple services; contains no provider credentials. |
| ServiceRepository | Link from a service to a repository and optional repository-relative source directory. |
| Environment | Centrally managed deployment destination with its own grants and approval policy. |
| EnvironmentGrant | Grants one environment capability to one user or one team. |
| ServiceEnvironment | Explicit record connecting a service to an environment it may target; the connection alone is not a user grant. |
| Release | Immutable service source snapshot and typed artifact metadata; belongs to a service and has one or more ReleaseSource records when repository-attributed. |
| ReleaseSource | Snapshot of one linked repository, source directory, and commit included in a release. |
| DeploymentRequest | User's intent to deploy a specific release to a specific service and environment. |
| Approval | A single decision record for the exact deployment request, release, service, and environment; records approver and time. |
| Job | Durable execution record for a request, with state, retries, idempotency key, and timestamps. |
| Deployment | Outcome/history record for an execution attempt, including target, release, actor, status, and result. |
| AuditEvent | Append-only record of actor, action, target, time, and outcome for security-relevant changes. |

Relationships at a glance:

```text
Organization ──< OrganizationMembership >── User
      ├──< Team ──< Membership >── User
      ├──< Environment
      └──< Project (optional)

Team ──< Service >── Project (optional)
Service ──< ServiceRepository >── Repository
Service ──< Release ──< ReleaseSource >── Repository
Service ──< ServiceEnvironment >── Environment
Environment ──< EnvironmentGrant >── User or Team

DeploymentRequest ──> Service + Release + Environment
        ├──< Approval
        └──< Job ──< Deployment

AuditEvent ──> actor + action target
```

The request captures what was asked for, the job captures work lifecycle and
recovery, and the deployment captures the attempted/resulting release in the
environment. These are separate records so retries, cancellation, and failures do
not overwrite the user's intent or immutable release identity.

Existing releases retain their original single commit and have no ReleaseSource
rows; they are shown as unattributed. New releases for a service with linked
repositories snapshot one commit per service-repository link. The snapshot keeps
its repository and directory identity after that link is later removed.

## Identity and authorization requirements

- Use stable internal IDs for domain records. Keep stable IDs and explicitly scoped labels. In v0.1 service slugs
  are immutable; display names can be updated with an expected revision.
- A manifest's owner and requested environment are claims to validate, not grants
  of ownership or deployment access.
- Deny by default. Check active user status, current team membership, service
  ownership, and explicit environment capability for each action.
- Recheck authorization when a queued job starts. Membership removal or
  suspension must prevent not-yet-started unauthorized work from running.
- Bind approval to the exact service, release, environment, and request. Material
  changes invalidate the approval. An administrator does not silently bypass a
  protected-environment approval rule.
- Keep deployment, approval, log reading, secret use, and membership management
  as distinct capabilities. Secrets are never returned in ordinary catalog or
  manifest responses.
- Environment capabilities are explicit grants to a user or team. Organization
  administrators issue/revoke them; projects do not confer access.
- Ownership transfer requires authorization by the current owner or organization
  administrator and acceptance by the destination team's owner. Record both sides
  and recalculate access before accepting new work.
- Preserve audit history when users, teams, services, or environments are
  suspended or archived. Prevent removing the last organization administrator
  or leaving services without an accountable team.

Initial role names are organization admin, team owner, developer, and viewer.
Environment capabilities such as deploy and approve are additional grants rather
than implied powers of a team role. The detailed capability matrix and enforcement
rules are in [the ownership model](ownership-model.md).

## Still open

The following choices are intentionally deferred:

- Identity provider, login/session design, invitations, and account recovery.
- Database, migration tool, repository interfaces, and ID encoding.
- Whether audit events share the primary database or use a separate durable sink.
- Approval expiry/revocation and multi-approver policies; retry limits/cancel
  timing for jobs; and how concurrent work is serialized per service/environment.
- Retention periods, archival behavior, and the schema evolution policy.
- Project lifecycle and future cross-team collaboration grants.

## Next design increment

The Go domain package now defines typed record shapes, job transitions, environment
grants, a pure deny-by-default authorization evaluator, and environment approval
policies. `Authorize` uses a trusted snapshot and checks active membership,
ownership, scope, bindings, and explicit environment grants. `HasRequiredApproval`
checks whether a request has the single decision required by its environment.
Neither function authenticates callers, loads storage, or integrates with an API.
Next, add the repository/API layer that constructs trusted snapshots and uses
atomic writes.

## Job lifecycle

The initial job states and allowed direct transitions are:

- `queued` → `running` or `cancelled`
- `running` → `retry_wait`, `succeeded`, `failed`, or `cancel_requested`
- `retry_wait` → `running`, `cancel_requested`, or `cancelled`
- `cancel_requested` → `cancelled`, `succeeded`, or `failed`; the last two allow
  the worker's completion to win a cancellation race
- `succeeded`, `failed`, and `cancelled` are terminal

`TransitionJob` rejects other transitions, requires monotonic nonzero timestamps,
and increments the attempt count on each transition into `running`. It is a
storage-neutral domain rule: it does not schedule retries, impose a retry limit,
signal a worker, or persist changes. A future repository must use an atomic
version check so two workers cannot both claim or advance the same job. Terminal
states have no outgoing transitions.
