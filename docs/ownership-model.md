# Ownership model — one organization, multiple teams

Status: initial design contract, not implemented authorization.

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

## Proposed initial permissions

All permissions below are server-side product requirements, not current behavior.

| Capability | Organization admin | Team owner | Developer | Viewer |
| --- | --- | --- | --- | --- |
| Manage organization settings/users | Yes | No | No | No |
| Manage team membership | Yes | Own team; no org-admin grants | No | No |
| Register/edit service metadata | Yes | Own team | Own team | No |
| View service/releases | Yes | Own team | Own team | Own team |
| Request deploy or rollback | Explicit environment grant | Explicit environment grant | Explicit environment grant | No |
| Approve protected deployment | Explicit approver grant | Explicit approver grant | Explicit approver grant | No |
| Read logs | Explicit log-access grant | Explicit log-access grant | Explicit log-access grant | Explicit log-access grant |
| Configure runtime bindings/quotas | Yes | No | No | No |

Admin status does not automatically bypass a protected deployment approval. An
emergency override, if later supported, must be explicit and audited. Separate
requester/approver enforcement is environment policy; do not silently change the
existing single-user GitHub environment's self-review setting.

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
