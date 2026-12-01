# Ownership model — one organization, multiple teams

Status: initial capability contract with a local Go evaluator; no authenticated
API currently invokes it.

See [the first platform data model](platform-data-model.md) for explicit record
relationships and the distinction between a deployment request, job, and result.

## Objects and responsibility

- Organization: the single Launchpad installation's administrative boundary.
- User: an authenticated person with lifecycle status and team memberships.
- Organization membership: assigns organization-level roles, including admin;
  kept separate from team membership.
- Team/group: one concept for v1; membership groups people and assigns roles.
- Project: an optional future grouping of services, not a second permissions
  inheritance system in this first slice.
- Service: organization-unique stable ID/slug and exactly one accountable team.
- Environment: administrator-managed deployment destination with independent
  grants and approval policy. A service can request access to multiple environments.
- Deployment/release: references service, environment, immutable image identity,
  requesting actor, approval (if needed), and an auditable result.

The manifest declares requested ownership. A trusted catalog must resolve the team
and check permission to register that service. Editing a file cannot transfer a
registered service or expand its deployment rights. Transfer requires acceptance
by a destination team owner and authorization by the current owner or organization
admin; record both sides and recompute access before accepting new jobs.

## Initial capability matrix

All permissions below are server-side product requirements, not current behavior.

| Capability | Organization admin | Team owner | Developer | Viewer |
| --- | --- | --- | --- | --- |
| Manage organization settings, users, teams | Organization-wide | No | No | No |
| Manage team membership | Any team | Own team | No | No |
| Register/manage service metadata | Any service/team | Own team | Own team | No |
| View service/releases | Organization-wide | Own team | Own team | Own team |
| Configure environments and issue/revoke grants | Organization-wide | No | No | No |
| Request deployment or rollback | Explicit environment grant | Explicit environment grant | Explicit environment grant | No |
| Approve protected deployment | Explicit environment grant | Explicit environment grant | Explicit environment grant | No |
| Read environment logs | Explicit environment grant | Explicit environment grant | Explicit environment grant | Explicit environment grant |
| Use environment secrets | Explicit environment grant | Explicit environment grant | Explicit environment grant | Explicit environment grant |

Admin status does not automatically bypass a protected deployment approval. An
emergency override, if later supported, must be explicit and audited. Separate
requester/approver enforcement is environment policy; do not silently change the
existing single-user GitHub environment's self-review setting.

### Environment grant rules

Environment capabilities are individual grants for `deployment.request`,
`deployment.approve`, `logs.read`, or `secrets.use`. A grant targets exactly one
user or one team. Team grants are effective only while the user has an active
membership in that team; direct user grants support exceptions without creating
another group or role hierarchy. Organization admins may issue and revoke grants;
team owners cannot grant themselves environment access. Project membership never
implies access.

A grant is necessary but not sufficient for deployment: the service must also be
bound to the environment, the user and memberships must be active, and the exact
release/request must pass the deployment policy. Request and approval capabilities
are separate. Whether an approver must differ from the requester is an
environment-level policy.

The Go `EnvironmentGrant.Validate` method checks only the record's local shape.
It does not validate references or authorize the grantor. No API currently issues
or enforces these grants.

### Go authorization evaluator

`domain.Authorize` evaluates a capability against a trusted snapshot loaded from
authoritative records. It denies by default and requires an active user, active
organization, and exactly one valid active organization membership. Missing,
unknown, cross-organization, or ambiguous team/service/environment records deny.
It grants organization management only to organization admins; team owners manage
their team's memberships; owners and developers register/manage their team's
services; and active members can view their team's services.

Environment operations require an active, matching environment grant. Deploy and
approval requests also require the service to be explicitly bound to that
environment. A team grant for deploy/approval is effective for owners/developers,
not viewers. An explicit user grant is a narrow org-admin-approved exception and
can cover a viewer. Log and secret grants can apply to any active team member.
Organization-admin status alone never supplies these environment capabilities.

The evaluator is not authentication and does not load its own snapshot. The API or
worker must derive the snapshot from trusted storage, never client-supplied role or
owner claims. It does not check whether a deployment request has its required
approval; `domain.HasRequiredApproval` performs that separate policy check. No API
currently calls either function.

### Deployment approval policy

Each environment has one explicit `DeploymentApprovalPolicy`; an empty or unknown
value is invalid and fails closed:

| Policy | Requirement |
| --- | --- |
| `not_required` | No approval record is needed or accepted for the request. |
| `required` | Exactly one approved decision is needed; an authorized requester may approve their own request if they also have the separate approval capability. |
| `required_by_different_user` | Exactly one approved decision from a user other than the requester is needed. |

An authorized rejection does not satisfy either required policy; submit a new
immutable request to try again. The decision timestamp must be at or after request
creation. The approver must pass `domain.Authorize` for
`deployment.approve` before their decision is recorded. `domain.HasRequiredApproval`
checks the policy and decision record shape, but does not authorize the approver,
expire or revoke approvals, or validate the associated release beyond the
immutable request reference. Multi-approver quorums and emergency overrides are
out of scope for this first version.

Secrets are never returned as plaintext by normal catalog or manifest APIs.
Secret-use permission, log access, deployment access and membership administration
are separate capabilities. A viewer is not automatically entitled to sensitive logs.

## Enforcement requirements for the future API and workers

Deny by default. Check active user, current memberships, service ownership, target
environment grants, and approval policy for every action. Validate again when a
queued job starts; record the identity under which it actually runs. Bind approvals
to the exact service/environment/release and invalidate on relevant changes.
Membership removal or suspension must revoke sessions/grants and prevent queued
unauthorized work from starting. Define cancellation for already-running work
separately so revocation cannot leave resources in an unsafe partial state.

Use stable internal IDs when the catalog exists; renameable display names/slugs
must not change identity. Prevent removing the last organization admin or orphaning
a service/team. Archive services with deployment-history retention rather than
silently deleting audit records. Cross-team collaboration needs explicit grants,
not guessed ownership from repository names or paths.

Tests for enforcement must cover other teams, revoked memberships, edited ownership
claims, expired approvals, and user input attempting to choose a privileged runtime.
The local manifest validator performs none of these authorization checks.
