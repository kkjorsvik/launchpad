# Provider connections — increment 1

Historical increment-1 design. Runtime construction, restricted credential resolution,
link association, and lifecycle behavior are now described in
[RUNTIME_ROUTING.md](RUNTIME_ROUTING.md), which supersedes the deferred-runtime
statements below.

Implemented against architecture proposals `docs/architecture/providers.md` and
`docs/architecture/implementation-roadmap.md` (S1 / decision D1). This increment
intentionally stops before the roadmap's verifier-construction migration.

## Model and boundaries

A provider **type** is a compiled implementation (initially `github`). A provider
**connection** is an organization-owned, administrator-configured instance.
`domain.ProviderConnection` carries:

- Server-generated stable `pc_<UUID>` identity and immutable organization/type.
- Human-readable name (1–120 bytes, trimmed, no control characters).
- Explicit enabled state; disabled connections remain visible and editable.
- Provider-validated non-secret string configuration and credential references.
- Server-assigned creation/update timestamps and authenticated creator/updater IDs.

Names and configurations need not be unique: two connections of the same type
may intentionally use the same App. IDs are unique across organizations. Creation
is not idempotent; retrying a completed POST creates another identity. There is
no deletion operation until dependent-record behavior is specified.

`providers.registry` is private, explicit, and compiled into the binary. Supported
capabilities are computed from the interfaces implemented by each registration,
not persisted or accepted from clients. GitHub implements the existing small
`sourcecontrol.Verifier` interface, exposed as `source-verification`. This is a
supported capability even when a connection is disabled; it does not indicate
runtime readiness or permission to use it. No client is constructed by registry
lookup, validation, or management. No speculative execution/SCM interfaces were
introduced. Future non-Git adapters need provider-neutral revision interfaces;
this connection model has no Git URL, branch, commit, or revision assumptions.

Application requirements, deployment destinations, and trusted bindings are
absent from this model. Existing environment grants and worker execution behavior
are unchanged. Cloud execution remains disabled.

## HTTP contract

All routes require authentication and `organization.manage` via the existing
trusted authorization evaluator. Organization scope comes from the handler's
configured organization, never request parameters. PostgreSQL independently
requires an active user, active admin membership, and active organization.

| Method | Path | Result |
| --- | --- | --- |
| POST | `/v1/provider-connections` | Create, 201 |
| GET | `/v1/provider-connections` | List including disabled records, 200 |
| GET | `/v1/provider-connections/{id}` | Retrieve, 200 |
| PUT | `/v1/provider-connections/{id}` | Full settings replacement, 200 |
| POST | `/v1/provider-connections/{id}/disable` | Disable, 200 |

Create and PUT require every settings field, including explicit `enabled`:

```json
{
  "name": "Corporate GitHub",
  "provider_type": "github",
  "enabled": true,
  "configuration": {
    "app_id": "12345",
    "endpoint": "https://api.github.com"
  },
  "credential_references": {
    "private_key": "file:/run/secrets/github-app.pem"
  }
}
```

Responses add `id`, `organization_id`, `capabilities`, `created_by`, `updated_by`,
`created_at`, and `updated_at`. References are visible only to administrators;
resolved secret material never enters this API. PUT cannot change provider type,
identity, or ownership. PUT with `enabled: true` can re-enable a connection.
Disable is state-idempotent: repeating it remains disabled but records another
successful audited administrative action and updates modification metadata.
There is no optimistic version precondition; sequential edits use last-write-wins.
Serializable conflicts return 409 and require the caller to retry deliberately.

Malformed/unknown fields, inline credentials, invalid references and unsupported
provider types return fixed 400 codes. Unauthorized callers receive 401/403;
foreign-organization IDs and missing IDs return the same 404 to an authorized
administrator. Existing repository adapters without connection methods receive
503 for these routes; the PostgreSQL store implements all methods.

## Credential and configuration validation

GitHub allows exactly `app_id` (canonical positive signed-64-bit decimal string)
and `endpoint` (exactly `https://api.github.com`). It requires exactly the
`private_key` reference slot. Unknown settings, secret-bearing URLs, inline keys,
and extra credential slots are rejected before persistence. Valid reference forms:

- `env:` followed by an uppercase environment-variable identifier, at most 128
  characters (`[A-Z_][A-Z0-9_]*`).
- `file:` followed by a clean absolute non-root POSIX path, total reference length
  at most 1024 bytes. Only ASCII letters, digits, `_`, `.`, `/`, and `-` are allowed;
  traversal, repeated separators, trailing slashes and control characters fail.

These are syntactic references only: management never reads a file, environment
variable, or network resource. Reference existence and access are not verified.
`vault:` and `aws-sm:` are deferred. Names and paths are administrative metadata;
operators must not place secrets in them. Arbitrary text cannot be classified as
secret material reliably. Actual credential values have no accepted input slot.
Before runtime resolution is added, operators must define allowed environment
names/file roots and secret access policy; syntax validation alone does not
constrain which process-readable secrets a reference could select.

Validation runs in both API and repository methods. Reads validate persisted
settings before serialization and fail closed on invalid records. Database errors
are reduced to fixed classified errors (including trigger errors); submitted
values and database diagnostics never appear in returned errors or logs. Audit
records contain only action, organization, actor, target identity, outcome and
time—no names, configuration, credential references or provider error text.

## Persistence and auditing

Additive migration `000011_provider_connections.sql` creates one table and an
organization-listing index. It does not backfill or alter existing tables. JSONB
columns are constrained to objects; provider-specific schemas are owned by code,
so adding a compiled type does not require a provider-type database enum migration.
The management repository is the validation boundary: privileged direct SQL writes
can bypass provider validation and must remain operator-controlled.

Ownership and actor membership use foreign keys. Creation and every update/disable
use serializable transactions, organization authorization locking, row locking for
updates, and an audit insert in the same transaction. An audit failure rolls back
the data change. Read-only operations use repeatable-read transactions. Supported
capabilities are never database fields. Successful mutations are audited;
read operations and rejected requests follow existing management conventions and
do not add success audit records.

## Existing GitHub verifier and transition

`platform/cmd/launchpad-platform/main.go:configuredRepositoryVerifier` currently reads
`LAUNCHPAD_GITHUB_APP_ID` and `LAUNCHPAD_GITHUB_APP_PRIVATE_KEY_FILE`, constructs
`githubapp.New(appID, privateKeyPath)`, and injects a single verifier into the API.
The constructor reads/parses the private-key file. The adapter fixes its endpoint
to github.com and caches short-lived installation tokens in memory. None of that
construction or runtime behavior changes here. A disabled database connection
therefore does **not** disable the existing environment-configured verifier.

A later increment can select a connection within the service's organization,
check enabled state and required capability, validate settings again, and resolve
credentials at point of use. File references can feed the existing constructor;
environment-held PEM values would require a separate safe constructor or resolver
interface rather than treating a value as a file path. Preserve the two environment
variables as a compatibility default with explicit precedence, then associate
repository verification with connection identity and safe invalidation on rotation
or disable. Enterprise endpoints need adapter work before registration accepts
them. Provider lookup must not assume every SCM implements Git or its commit model.
These runtime changes belong to future work in `platform/cmd/` and
`platform/sourcecontrol/`; no changes there are required for this increment.

## Future authorization scopes

Existing environment-wide deployment grants can authorize operations against
services owned by other teams. This increment neither changes that behavior nor
uses those grants for provider administration.

Future service grants and service/environment grants can coexist additively:
retain current environment grants as an explicit broad scope, add service-scoped
and service/environment-scoped records with organization-consistent foreign keys,
and evaluate a request against any applicable, unrevoked grant after the current
active identity, service/environment binding, and approval checks. An environment
grant would continue covering all eligible services in that environment; a service
grant could cover that service's eligible environments; a pair grant covers only
the named pair. Narrow grants cannot reduce access already conferred by a broad
grant: administrators must revoke broad grants deliberately. Define capability
semantics and any deny precedence before implementing this union. Preserve the
worker's claim-time authorization recheck and include grant scope in audit evidence.
No new grant kinds or changes to the environment grant CHECK are made here.

## Validation and ownership

New domain tests cover reference/name validation; registry tests cover capability
inference and provider allowlists. HTTP tests reuse the existing trusted-world
fixtures for all five operations, including role/suspension boundaries, scoping,
unknown fields, safe errors, and malformed response defenses. PostgreSQL tests use
the existing disposable PostgreSQL 17 runner, exercising migration application,
multiple instances, duplicate IDs, foreign-organization access, persisted metadata,
disabled state, redaction, audit records and atomic rollback for all mutations.
The existing GitHub and worker suites remain part of full Go testing.

Owned changes: `platform/domain/provider_connection*`, `platform/providers/`,
`platform/storage/postgres/provider_connections*`, migration 000011,
`platform/api/provider_connections*`, and one route-registration line in
`platform/api/handler.go`. Packaging, containers, CI, console, existing source
control implementation, and deployment authorization files are untouched.
Architecture overview/status documents can link here in a later documentation
update; this implementation note stays inside the permitted provider package.
