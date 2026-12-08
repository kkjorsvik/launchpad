# Provider runtime routing — increment 2

This extends PR #73's administrative catalog. It does not add deployment execution,
new SCMs, manifest-driven provider configuration, or a general secrets manager.
The worker still fails with `cloud_execution_disabled`.

## Credential trust model

There are two distinct authorities:

1. **Platform operators** control the process environment and credential allowlist.
2. **Organization administrators** manage connection records and repository-link
   associations, but cannot read process secrets or authorize new references.

`LAUNCHPAD_PROVIDER_CREDENTIAL_ALLOWLIST` is operator-owned JSON. Each grant binds
an exact **organization ID + connection ID + provider type + credential slot +
reference**. No wildcards, implicit permissions, or client-provided allowlists are
supported. Empty/unset policy denies all configured-connection resolution. Example
(non-secret identifiers only; substitute actual IDs after creating a connection):

```json
[
  {
    "organization_id": "org_example",
    "connection_id": "pc_example",
    "provider_type": "github",
    "slot": "private_key",
    "reference": "env:LAUNCHPAD_GITHUB_TEAM_A_KEY"
  }
]
```

The named environment variable contains the PEM private key, supplied through an
operator-controlled process environment. The allowlist itself must not contain
PEM or other secret values. Unknown policy fields, duplicate grants, unsupported
providers/slots and invalid references cause startup to fail with a fixed error.
Policy input and individual credential values are limited to 64 KiB.

Only `env:` references are resolvable in this increment. Authorization happens
**before** `LookupEnv`. The same variable cannot be used by another organization,
connection, or credential slot unless the operator explicitly grants that tuple.
A valid reference stored in PostgreSQL is not permission to resolve it. The policy
is immutable after startup; connections cannot amend it. Resolution failures do
not disclose whether a non-allowlisted variable exists.

New runtime resolution performs **no filesystem access**. `file:` references remain
valid administrative records for compatibility with PR #73, but cannot be added to
the runtime allowlist. This excludes traversal, symlinks, devices, FIFOs, large
files, and arbitrary process-readable files entirely. A future file resolver would
need operator-pinned roots/exact paths, safe descriptor-relative opens, symlink
rejection at every path component, regular-file and size checks, and race-resistant
containment. Merely calling `Clean`, `EvalSymlinks`, or checking a path prefix is not
sufficient. No such resolver is claimed here.

The **legacy** `LAUNCHPAD_GITHUB_APP_PRIVATE_KEY_FILE` path remains an operator-owned
startup setting read by the existing constructor. It is never sourced from a
connection record, and it cannot be used as a new runtime allowlist entry. Its
existing operator filesystem trust remains unchanged.

Raw key bytes exist only in process memory. The temporary resolver byte slice is
cleared after parsing; parsed RSA material and environment strings remain managed
by the Go runtime (no guaranteed memory erasure). Only references/configuration
enter PostgreSQL or management responses. Audit records contain identities/actions,
not configuration, references, keys, or tokens. Construction/resolution failures
return fixed `source_control_not_configured` responses, and provider failures retain
the existing safe classifications. Provider response/error bodies are not logged.

## Construction and lifecycle

The private compiled registry has a source-verifier factory returning the existing
`sourcecontrol.Verifier` capability. There is no universal provider interface.
GitHub's new `NewWithPrivateKey` constructor parses authorized in-memory key bytes;
the old file-based `New` delegates to it and preserves compatibility. The registered
GitHub configuration still permits only the fixed github.com API endpoint and a
canonical positive App ID. No arbitrary endpoints or live calls occur on construction.

Each repository verification or source-commit verification:

1. Uses the trusted service-repository link's explicit connection ID, if any.
2. Loads that connection in the same organization, checking active organization,
   enabled state, supported configuration, and revision.
3. Resolves only its allowlisted `github` / `private_key` reference.
4. Constructs a fresh GitHub client and captures the link/connection revisions.
5. Rechecks the connection before and after the remote verification.
6. Checks route/connection revisions transactionally before persisting the result.

There is **no runtime client cache between operations**. GitHub installation-token
caching remains private to that short-lived client and can help within an operation;
it cannot outlive that operation in the API. Concurrent operations get independent
clients, RSA state, and token caches. This intentionally trades additional key
parsing and installation-token requests for simple invalidation. Do not introduce
shared caching without a configuration/credential revision and revocation design.

Every connection update or disable increments its database revision and clears
verification timestamps on associated links, in the same audited transaction.
Every association change increments the link routing revision and clears its
verification timestamp, even if assigning the same ID again. Revision evidence is
server-generated; it is not an accepted JSON request field. Both repository
verification recording and release creation reject stale evidence. Transactions
share the existing organization lock with connection/association mutations.

Credential values are looked up per operation, but an external deployment cannot
mutate the environment of an already-running process. To rotate, either restart
instances with new environment material/policy, or pre-provision both environment
variables and grants, then update the connection reference (which increments its
revision). Remove old grants/material by restarting all instances. The legacy
verifier still reads its key once at startup and retains its existing token cache.

### Concurrency limits

A request already sent to GitHub cannot be recalled. A disable/update can race
between a preflight check and network I/O; postflight and transactional checks
prevent accepting its stale result after the change commits. Rebinding a link
while verification runs can similarly cause an unnecessary request using the old
route, but cannot commit its result. No database transaction spans network I/O.

An environment value changed after client construction is a snapshot for that
in-flight operation; it is not compared to secret bytes in later checks. The next
operation resolves again. Emergency invalidation should disable the connection,
restart instances as needed, and revoke GitHub credentials/tokens at their source.
A rolling restart can temporarily leave instances with different operator policy
or key material; plan rotation accordingly. Provider unavailability does not trigger
fallback or automatic retries through another connection.

## Routing and repository identity

`repositories` already has organization-scoped canonical URL and provider external
identity uniqueness. Multiple service links can reference that one repository with
different source directories and independent verification timestamps. Therefore
connection association lives on **service_repositories**, not repositories: the
same repository can be accessed through different GitHub Apps in different service
contexts without duplicating its identity. Git hashes and existing URL handling
are unchanged.

New administrator-only endpoint:

```text
PUT /v1/services/{serviceID}/repositories/{linkID}/provider-connection
{"provider_connection_id":"pc_example"}
```

It checks organization ownership and source-verification capability, rejects a
disabled connection, updates atomically with an audit event, and returns 204. A
missing or foreign-scope link/connection returns 404 to an authorized administrator.
Explicit `{"provider_connection_id":""}` returns the link to legacy routing;
omitted/null fields are rejected. Ordinary service managers cannot change the
association through this endpoint. Configuration cannot be supplied by manifests,
release submissions, or the link-creation API.

Repository-link responses include `provider_connection_id` when selected and
`routing_revision`; connection responses add `revision`. Repository verification
and release source-commit verification use the same router. A selected connection
that is disabled, unauthorized, malformed, missing, or unavailable **never** falls
back to another connection or to the legacy verifier.

Existing links migrate with NULL association and revision 0 and continue using the
legacy environment-configured verifier. Both modes can coexist in the same service
and release. No environment variables are converted to database records implicitly.
Legacy constructors also fail closed when handed an explicitly associated link.

Connection association governs credential routing, not a new service authorization
policy. Existing service-management permissions (including unlink/relink) remain
unchanged; a newly created link starts in legacy mode. Operators needing mandatory
configured routing must remove legacy credentials after migrating all links. That
avoids silently expanding this increment into a broad authorization redesign.

## Migration and compatibility

Additive migration `000012_provider_runtime_routing.sql`:

- Adds positive `provider_connections.revision`, default 1.
- Adds nullable `service_repositories.provider_connection_id` and nonnegative
  `routing_revision`, default 0.
- Adds a composite organization/connection foreign key and association index.

No repository identities, release fingerprints, existing source revisions, or
existing grant semantics change. Legacy repository callers without verification
evidence remain valid only for untouched NULL/revision-0 links. Once a link has
been associated (even if later cleared), current server-generated evidence is
required. This prevents old callers from bypassing a configured route.

## Tests, findings, and file ownership

Tests use generated RSA keys and local HTTP servers; no real credentials or live
provider calls. Domain tests cover stale/disabled/legacy evidence. Provider tests
cover exact allowlist boundaries, multiple App IDs and keys, missing/oversize/bad
keys, denied files, malformed configuration, credential rotation, no shared token
cache, stale sessions, concurrent requests, and in-flight disable. API tests cover
selection for both repository and release verification, trusted evidence propagation,
admin-only association, no fallback, foreign/disabled configuration, and redaction.
PostgreSQL tests cover organization FKs, revisions, timestamp invalidation, stale
repository/release results, audit records, and rollback of association/update/disable.
Startup tests preserve the legacy environment/file constructor contract. Existing
GitHub, API boundary, and deployment lifecycle suites remain enabled.

The existing write path did not associate provider configuration revisions with
verification results; connecting mutable records without revision guards would
have admitted stale results. This increment closes that race. Testing also caught
and corrected an initial change to the established unknown-release-source error
classification; it remains `invalid_release_sources`. Generic provider errors keep
the existing HTTP 502 response rather than introducing a new status.

Owned files are confined to `platform/`: domain records/evidence, providers registry,
resolver/runtime/docs/tests, API routing/management/tests, GitHub key construction,
PostgreSQL routing/migration/persistence/tests, and control-plane startup wiring.
No `packaging/platform/` or GitHub Actions workflow files are modified. Packaging
may optionally document/pass the operator allowlist and secret environment variables
later; that work is outside this PR and is not required for legacy compatibility.

See also [self-hosted Forgejo/Gitea SCM routing](SELF_HOSTED_SCM.md), including mandatory installation-root credential pinning.
