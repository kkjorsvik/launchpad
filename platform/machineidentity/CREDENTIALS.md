# Machine identities — increment 2

This is the internal persistence foundation for the deployment-observation
contract (§10.3, MI-1–MI-10). It establishes no public credential or reporting
endpoint and changes neither human nor worker authentication.

## Principal, credential, grant

A machine identity is distinct from a human user, provider connection, and
worker. A credential has its own stable ID, owning machine and organization,
creator/time, expiry, last-use, revocation actor/time, and optional predecessor.
Grant IDs are a separate, fixed credential scope. A credential never conveys
more than the intersection of its assigned IDs and currently active exact
machine grants. A new identity grant cannot expand an existing credential;
revoking a grant removes it immediately, and regranting creates a different ID.
No wildcard, human role, request/approve, administration, or worker permissions.

An administrator sets one registered source (system, instance) before issuance.
Both are lowercase identifiers of 1–128 characters using ASCII letters,
digits, dot, underscore and hyphen; they are not resolvable endpoints or URLs.
A source is immutable through the management contract; replace the identity
if its source changes. Existing identities start unregistered after migration.
Source is taken from the trusted record, never from a submitted report.
Multiple identities may share a source namespace; observation must corroborate
run identity independently and define ownership/dispute rules.

## Opaque credential lifecycle

IssueMachineCredential generates a 256-bit random secret with crypto/rand and a
separate random stable credential ID. The versioned opaque format is bounded and
strictly parsed before storage lookup. Only the SHA-256 verifier of the entire
high-entropy token is stored (32 bytes); constant-time verification is used.
A slow password hash is unnecessary because these are generated random secrets,
not user-chosen passwords. No token or verifier is returned by get/list,
included in audit rows, logged, or returned in errors. Issuance returns the
plaintext only once and only after the transaction commits. The caller must
deliver it through a secure channel and avoid logging it. Go strings and
process memory are not guaranteed to be erased; tokens must never be copied to
diagnostics or URLs.

Credentials require 1–64 distinct active grant IDs, an active machine with a
registered source, and an explicit expiration after issuance, no more than
90 days (2160 hours). Scope FKs include organization and machine, and count
and immutability triggers seal the scope set. Admin-only list/get return
metadata including grant IDs; active state is derived from expiry, revocation,
identity status and current grants, not a mutable enabled flag.

Revocation preserves metadata and is idempotent. Rotation atomically revokes
the predecessor and issues a fresh credential with exactly the same grant IDs
and a new explicit expiry, including audit events for both operations. Revoked
credentials cannot rotate. Expired credentials may be rotated by an administrator
if their identity and original grants are still active. If a grant was revoked,
issue a separate credential with an explicitly reviewed scope and revoke the
old one; never silently reinterpret grant IDs. Failed rotation leaves the old
credential unchanged and returns no plaintext. Concurrent rotations serialize;
only one can succeed. If a commit succeeds but delivery fails, the lost token
cannot be recovered; revoke and issue anew. Revocation and disablement do not
delete credential history. Disabled identities cannot issue/rotate/authenticate
but administrators can still revoke credentials.

## Authentication and transaction boundaries

AuthenticateMachineCredential is a storage primitive, not HTTP authentication.
It parses the token, looks up only the credential ID and verifier, verifies in
constant time, obtains the organization's write lock and rechecks verifier,
active organization/identity, source, expiry, revocation, and existence of an
active scoped grant in a fresh read-committed statement. All failures return
access denied, without token/diagnostic text. Authentication returns a typed
MachinePrincipal containing organization, machine ID, credential ID, method
and registered source; it updates machine/credential last-used timestamps in
the same transaction. Last use measures successful authentication, not
successful release registration or reporting. Last report remains future work.
Obtaining a principal is not permission to act.

CheckMachinePrincipalAuthorization checks the principal method, source,
organization, identity, current credential status/expiry, and exact scope
intersection. Unsupported auth methods deny. Use this for opaque principals;
the earlier CheckMachineAuthorization is a bare identity grant lookup, NOT
sufficient for credential-authenticated operations. Neither point-in-time
check is an authorization ticket. No public handler calls these primitives.

Future release registration/observation must resolve and lock trusted organization
and target records inside the mutation transaction, and recheck credential,
identity, grants and binding revision there. Use the organization lock shared
by all administrative mutations; under read committed, obtain the lock before
the fresh authorization read. The existing release transaction uses serializable
isolation; do not rely on an earlier snapshot acquired while waiting for a lock.
Either design a fresh read-committed locked transaction for machine writes or
explicitly lock and recheck the relevant credential/grant/identity rows with
serialization conflict handling. Do not hold a DB transaction across network
verification. A request that already committed before a revocation is historical
evidence; after revocation commits a new authorization must fail. Wall-clock
expiry uses DB time and is checked again at acceptance. Keep idempotency/replay
and source-snapshot/binding validation in the same write transaction.

## Audit actors

Migration 000016 adds nullable machine_actor_id and machine_credential_actor_id
to audit_events with composite organization/identity/credential FKs. A generated
actor_kind distinguishes human, machine and system (existing null human actor,
including worker events). Existing actor_id, human FK, rows, outcome conventions
and append-only trigger are preserved. Constraints forbid simultaneous human and
machine actors and require a machine for credential attribution. Machine actor
without a credential is structurally supported for future federation.
Domain AuditActor/Kind provides a typed representation while AuditEvent.ActorID
remains the existing human field. The internal insertMachineAudit helper accepts
an already verified opaque principal and participates in the caller's transaction;
future federation can extend it. It does not itself authorize a write. Admin
credential/source actions use the existing human audit helper; no audit event
records a verifier or raw token. Last-use bookkeeping is not a per-request audit.

Release.created_by still refers to human membership. Machine-authenticated release
creation needs additive actor attribution in that table and an authorization-aware
creation path; avoid any fictitious human user or cast of machine ID. Reporting
must similarly record the authenticated reporter on accepted observations and
bounded rejection audits, not the payload's actor display label. Coordinate
those schema changes with the observation implementation.

## MI contract coverage

| Requirement | This increment / follow-up |
| --- | --- |
| MI-1 | Distinct typed machine principal, stable identity, status, last use. Separate HTTP accessor deferred. |
| MI-2 | Internal scoped opaque issuance/verification, expiry/revocation/rotation. Federated workload OIDC deferred. |
| MI-3 | Admin-only immutable registered source; enforce equality with payload in future report handler. |
| MI-4 | Verified claims mapping belongs to future federation; opaque principal has no token claims to corroborate. |
| MI-5 | Exact service and pair grants, per-credential intersection. Old deployment.report spelling migrates to deployment.observation.report with IDs and history preserved. No broad grants. |
| MI-6 | Separate machine and credential audit actor fields and transactional write helper. |
| MI-7 | Live identity/credential/grant checks; no decision cache. Future federated method must recheck active identity/grants per operation too. |
| MI-8 | Rate limiting deferred to HTTP integration; key by verified machine ID, bound pre-auth attempts separately. |
| MI-9 | No vendor dependency for opaque credentials. Future operator-trusted issuers and local JWKS cache, no per-request vendor call. |
| MI-10 | Admin storage reads expose grant/credential scope and last authentication; last accepted report and CLI/API diagnostics deferred until reporting exists. |

Federation should verify issuer, audience, signature, expiration/not-before,
immutable repository/owner IDs and explicit workflow/ref/environment constraints;
map unambiguously to an organization/machine and registered source. Use verified
claims only for corroborating external run metadata. A separate authentication
method with no opaque credential ID can resolve to the same MachinePrincipal
concept; authorization must intersect any federation binding constraints with
live machine grants, not bypass them. No token exchange or JWT verifier is
included here.

Migration is additive except normalization of the earlier report capability
value; no migration of human users or audit rows is required. Upgrade all
readers before accepting the new capability spelling. No changed API, startup,
authentication middleware, packaging, CI, external clients or execution.
Cloud execution remains disabled.
