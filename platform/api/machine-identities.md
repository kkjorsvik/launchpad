# Machine identity management and authentication — increment 3

The internal lifecycle from #83/#85 is exposed through administrator-only HTTP
routes. Reporting is documented separately in [deployment observations](deployment-observations.md).
Machine-authorized release creation is documented in [releases](releases.md#machine-authorized-release-registration).

## Authentication boundaries

Human administration uses the existing human bearer or WorkOS/generic OIDC
browser session, with organization.manage authorization. Browser mutations
continue using the existing origin and CSRF checks. Storage independently
rechecks the active human administrator and organization in the transaction.
The organization is configured on the server, never selected in request JSON.

Machine authentication uses only a single Authorization: Bearer header carrying
the generated lpm1 credential format. It does not accept human access tokens,
browser cookies, internal worker tokens, credentials in query/body fields, or
federated workload JWTs. The header must be at most 256 bytes; malformed or
duplicate headers are rejected before credential storage lookup. The separate
MachinePrincipalFromContext accessor exposes a verified domain.MachinePrincipal,
never a human UserID. The verifier checks the listener's organization before
writing last-use metadata, then uses the original lifecycle verification and
live grant checks. No authorization result is cached.

Human/external/worker middleware reserves the lpm1 bearer family and does not
pass it into their respective authenticators, even when a valid human session
cookie is present. Existing human and worker token formats and execution
behavior otherwise remain unchanged. Operators must not use the reserved
machine credential format for worker tokens.

The machine identity diagnostic route is:

| Method | Path | Result |
| --- | --- | --- |
| GET | /v1/machine/self | 200, authenticated machine/organization/credential IDs, authentication method and registered source |

The diagnostic verifies active identity/organization, non-expired, non-revoked
credential and at least one live assigned grant. It does not grant permission
to register a release or report an observation. It records successful
authentication as last use, not last accepted report. It returns no secret,
verifier, claims or grant list. A disabled identity, expired/revoked credential,
credential with no remaining live grant, wrong-organization credential or
invalid token receives the same 401 machine_authentication_required response,
with a Bearer challenge. Storage failures are also denied. Missing verifier
adapter returns 503 machine_authentication_unavailable.

Future machine operations must extract the verified principal, resolve their
target and recheck the exact credential/grant scope inside the mutation
transaction (as #86 already does internally); authentication alone is not
authorization. Never use the bare machine identity grant lookup for opaque
credentials. No route accepts a caller-provided principal.

## Reporting integration diagnostics

Administrator-only read projection: see [reporting diagnostics](reporting-diagnostics.md)
for exact pair grants, immutable credential scope coverage, lifecycle and
accepted reporting history. No authentication or reporting behavior changes.

## Management contracts

All routes below are administrator-only. Paths beginning with
`/v1/machine-identities/{machineID}` are scoped to the configured organization
and nested credential/grant records are scoped to that identity.

| Method | Path suffix (relative to /v1/machine-identities) | Input | Status |
| --- | --- | --- | --- |
| GET | (none) | — | 200 list |
| POST | (none) | name | 201 |
| GET | /{machineID} | — | 200 |
| PUT | /{machineID} | name | 200 |
| POST | /{machineID}/disable | empty body | 200 |
| PUT | /{machineID}/source | system, instance | 200 |
| GET | /{machineID}/grants | — | 200 list |
| POST | /{machineID}/grants | capability, service_id, environment_id (nullable) | 201 |
| POST | /{machineID}/grants/{grantID}/revoke | empty body | 200 |
| GET | /{machineID}/credentials | — | 200 list |
| POST | /{machineID}/credentials | grant_ids, expires_at | 201 one-time secret |
| GET | /{machineID}/credentials/{credentialID} | — | 200 metadata |
| POST | /{machineID}/credentials/{credentialID}/revoke | empty body | 200 metadata |
| POST | /{machineID}/credentials/{credentialID}/rotate | expires_at | 201 one-time replacement secret |

Example identity creation body:

```json
{"name":"Homelab website reporter"}
```

Identity responses include id, organization_id, name, status, source (null
until registered), created_by, updated_by, created_at, updated_at, last_used_at, last_reported_at (last accepted observation event receipt, null until reporting).
Names are validated by the existing domain rules; rename does not change ID.
Disable is terminal, and disabled identities remain visible to administrators.
Source registration uses e.g. {"system":"github-actions","instance":"github.com"}
and cannot be changed once registered. Create a new identity for a new source.

Grant creation example:

```json
{"capability":"deployment.observation.report","service_id":"svc_example","environment_id":"env_home"}
```

release.register takes an exact service and null or omitted environment_id.
deployment.observation.report and [policy.decision.read](../../examples/policy-decision/README.md) each require an exact associated service/environment pair.
No human admin, deployment request/approval or worker permissions.
Grant responses contain id, organization_id, machine_identity_id, capability,
service_id, environment_id, granted_by, granted_at, revoked_by, revoked_at.
Lists include revoked grant history. Revoke is idempotent; regrant creates a
different ID. No update/delete of grants.

Credential issuance accepts:

```json
{"grant_ids":["machine_grant_example"],"expires_at":"2027-01-01T12:00:00Z"}
```

Use an actual future expiry within 90 days of issuance. A source registration,
active identity and 1–64 distinct active grant IDs are required. The 201 response
has exactly these top-level fields: credential (metadata object) and secret
(the generated bearer string). Credential metadata fields: id, organization_id,
machine_identity_id, grant_ids, created_by, created_at, expires_at, last_used_at,
revoked_by, revoked_at, rotated_from. See
[credential lifecycle](../machineidentity/CREDENTIALS.md) for verifier storage,
rotation/expiration and lifecycle rules.

The secret is returned once, **only** after committed issue or rotate.
All responses use Cache-Control: no-store; only issue/rotate can serialize the
secret-bearing response type. Metadata get/list/revoke and self responses
never contain a secret or verifier. Errors are fixed codes without request
or database diagnostic values. Server handlers do not log the bearer, body,
issuance response or verifier. Deploy through HTTPS outside loopback and
ensure reverse proxies/clients do not log Authorization headers or issuance
bodies; never put credentials in URLs, names or source metadata.

Rotation accepts only expires_at, not grant_ids. It atomically revokes the old
credential and returns the new one with exactly its original scope. A new
grant does not expand old credentials; a revoked grant cannot be revived by
regranting. A credential with other still-live grants may continue to authenticate,
but cannot exercise the revoked grant. Failed rotation returns no secret and
does not revoke the predecessor. Retrying issuance can create another
credential, not recover the first; if the response is lost, revoke and issue
a fresh credential. No credential deletion or re-enable operation exists.

## Request limits and errors

JSON mutation bodies are capped at 16 KiB, reject unknown fields and trailing
JSON; bodyless mutations accept only empty/whitespace within that limit.
Identifiers are bounded to the existing 200-character API identifier syntax.
The machine bearer header has a tighter 256-byte cap and strict format;
grant count, names, source and expiry also have existing domain/storage limits.
Lists follow the existing administrator list contract; pagination and
per-machine/pre-auth rate limiting are deferred with the future report endpoint.

- 401 authentication_required for absent/invalid human credentials (including
  machine bearer presented to human routes).
- 403 access_denied for authenticated non-admin or authorization failure.
- 404 not_found for missing or foreign-scoped admin targets.
- 400 invalid_request_body, invalid_machine_identifier, invalid_machine_identity,
  invalid_machine_grant, invalid_machine_credential for invalid input.
- 409 conflict for duplicates, disabled issuance, source reassignment,
  already-revoked rotation and concurrent transaction conflicts.
- 503 machine_identities_unavailable when the repository has no machine
  management adapter; 500 internal_error for unexpected sanitized failures.

No migrations were necessary. Existing machine credential verification has one
new organization-scoped entry point; the original internal entry point remains
compatible. API wiring only adds the management routes and diagnostic to
existing handler construction. No reporting, release, infrastructure or
execution behavior is enabled. Cloud execution remains disabled.
