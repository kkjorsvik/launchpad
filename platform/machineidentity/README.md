# Machine identities — increment 1

For credential lifecycle, registered sources, canonical observation capability and
machine audit attribution introduced in increment 2, see [CREDENTIALS.md](CREDENTIALS.md).

Machine identities are organization-owned non-human principals, intended for
external CI/CD, automation and deployment reporting. They are not users,
organization memberships, team members, provider connections or internal workers.
Human authorization and the existing static worker authenticator are unchanged.

## Identity and lifecycle

A MachineIdentity has server-generated stable ID, organization, descriptive
name, active/disabled status, creator/updater human user IDs and timestamps.
Names are trimmed (not silently normalized), 1–120 UTF-8 bytes without control
characters, unique within an organization. IDs remain stable when renamed.
Creation starts active with **no permissions**. Disable is terminal in the
management contract: no re-enable or delete method; create a replacement
identity if needed. A disabled identity remains retrievable and renameable
for administration, but cannot receive new grants or authorize operations.
Repeated disable remains disabled and records another administrative action.
Disabled and revoked records are retained for accountability.

## Exact grants

MachineScope is separate from the existing human Capability and GrantPrincipal.
Only these two capabilities are supported:

| Capability | Required scope | Motivation |
| --- | --- | --- |
| release.register | exact service, no environment | Release registration is service-scoped |
| deployment.observation.report | exact service + environment | Report only for an explicitly associated environment |

There are no organization-wide grants, wildcards, team membership inheritance,
human administrator roles, deployment request/approval permissions, secrets
permissions, provider management, or worker claim permissions. Each grant applies
to exactly one identity. A reporting grant requires a current service-environment
association; it does not choose a trusted binding, approve an operation, or
authorize execution. Reporting does not implicitly permit release registration.
Both are separate grants if a workflow needs both.

Grants have stable IDs, organization, principal, exact scope, grantor/time, and
optional revoker/time. One active grant per exact scope; revoke before granting
the same scope again. Revocation is idempotent and preserves the original grant.
No scope mutation or deletion API. Administrators can revoke grants of disabled
identities. Disabled identities retain historical grants, but those grants never
confer permission through the authorization check.

## Persistence and authorization

Migration 000015 creates machine_identities and machine_grants. Organization,
creator/updater/grantor/revoker and identity/service references are constrained
by foreign keys. The composite organization/service/environment FK enforces the
existing service-environment relationship for reporting grants. Capability and
scope combinations are constrained in PostgreSQL. The FK also prevents removing
a referenced service/environment association until historical retirement policy
is defined. Revoked grant history is retained.

Administrative methods CreateMachineIdentity, ListMachineIdentities,
GetMachineIdentity, UpdateMachineIdentity and DisableMachineIdentity use the
existing active organization-administrator transaction guard.
CreateMachineGrant, ListMachineGrants and RevokeMachineGrant use that same guard.
Reads include disabled identities and revoked grants. All mutations and
success audit records commit together under serializable transactions and the
organization lock; database diagnostics are reduced to fixed errors. No name
or grant configuration is included in audit metadata. Concurrent writes may
return conflict; retry intentionally. Names are last-write-wins for sequential
renames. Existing audit actor foreign keys refer to human admins only;
machine administration does not impersonate a machine as the actor.

CheckMachineAuthorization is an internal point-in-time check for an **already
authenticated** machine ID. It validates scope and checks active organization,
active machine and one exact unrevoked grant. Missing IDs, unknown capability,
wrong organization, disabled identity, revoked grant and storage errors all
fail closed. This method is not authentication and must never be called on
an arbitrary machine ID from an untrusted request as proof of identity.
It does not authorize a release or deployment transaction by itself.
Future write operations must repeat the check atomically in the same transaction
as the operation, sharing the organization lock with grant and identity changes;
never rely on a cached decision. No protected machine-authenticated writes
are implemented in this increment.

## Future authentication strategy

Prefer federated workload identities for CI/CD. Operators/admins should register
explicit trusted issuer, audience, subject and workload-claim constraints
(repository ID, workflow/environment/ref, as appropriate), scoped to precisely
one organization and machine identity. Validate cryptographic signatures,
issuer, audience, expiry, not-before and allowed claims, using a trusted issuer
configuration. No identity selection or grant inference from unverified claim
values; do not equate email, repository name or human OIDC subjects with machine
identity. Reject ambiguous mappings. Short-lived workload credentials avoid
storing a long-lived secret in the pipeline.

For tools without federation, future scoped opaque credentials may map to one
machine ID with expiry/revocation and a subset of that machine's grants.
Store only a verifier/digest of high-entropy generated credentials, never
the raw token; return raw material only once at issuance if implemented later.
Credential rotation and revocation must not restore disabled identity access.
Every operation intersects credential scope with the current explicit machine
grant and lifecycle state. No credential issuance, storage, exchange,
authentication middleware, or token verification is implemented here.

A subsequent release/report endpoint should derive organization and machine
identity from the verified principal, never caller-supplied IDs, perform the
atomic authorization check, validate source snapshots and trusted destination
revision, and enforce replay/idempotency policy. The existing release.created_by
and audit_events.actor_id currently reference human memberships. Add a distinct
machine actor reference with organization-consistent FK and mutually exclusive
human/machine actor attribution before accepting machine-created operations.
Do not fabricate human users or cast machine IDs to satisfy those constraints.
Coordinate those schema/contracts with deployment observation and typed release
API work. Internal workers retain their own separate auth boundary.

No execution capability, cloud execution, or HTTP endpoints are enabled.

Ownership: platform/domain machine identity records and validation,
platform/storage/postgres migration 000015, machine storage methods and
integration tests, and this documentation. No changes to API, startup,
authentication, worker, packaging, workflows or existing architecture docs.
