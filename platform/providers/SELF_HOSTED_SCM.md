# Self-hosted Git source verification

The compiled registry supports separate `forgejo` and `gitea` connections
with the same minimal read-only source-verification implementation. GitHub App
connections and legacy GitHub routing remain unchanged. Explicit links never
fall back to another connection.

## Configuration

Create an organization-owned provider connection (existing management API):

```json
{
  "name": "Example SCM",
  "provider_type": "forgejo",
  "enabled": true,
  "configuration": {"base_url": "https://scm.example.test:8443/git"},
  "credential_references": {"access_token": "env:EXAMPLE_SCM_PAT"}
}
```

For Gitea, use provider type `gitea`. The URL is the installation root,
not the API endpoint. Use HTTPS, lowercase host, no trailing slash, query,
fragment or user information. Custom ports and safe installation subpaths
are supported. Link repositories using the same origin and root, e.g.
`https://scm.example.test:8443/git/team/repository`, and explicitly assign
the connection using existing repository routing operations.

Create a dedicated read-only account with access only to required repositories,
and a personal access token scoped to `read:repository` (restrict repository
selection where supported). Supply the token through the platform process
environment; never include it in connection configuration or logs.
Basic authentication, password credentials, OAuth token exchange and SSH
credentials are not supported by this adapter.

The operator's existing credential allowlist must additionally pin the exact
installation base URL for each Forgejo/Gitea credential grant:

```json
[{
  "organization_id": "org_example",
  "connection_id": "pc_example",
  "provider_type": "forgejo",
  "slot": "access_token",
  "reference": "env:EXAMPLE_SCM_PAT",
  "base_url": "https://scm.example.test:8443/git"
}]
```

See [runtime routing](RUNTIME_ROUTING.md) for the existing environment variable
and lifecycle. Merely editing an administrative connection does not authorize
the credential for a new URL; the operator must explicitly update the policy.
Use separate tokens and grants for distinct installations. Restrict process
egress to approved SCM destinations as defense in depth. The adapter does not
use environment proxies or follow redirects. TLS verification is mandatory;
operators can supply their trusted private CA using the Go system trust store
(on Unix, e.g. process-level SSL_CERT_FILE / SSL_CERT_DIR). Do not disable
certificate verification or give organization administrators control over
the trust store. Restart the process to apply trust or environment changes.

## Behavior and compatibility

- Repository metadata: GET /api/v1/repos/{owner}/{repo}; confirm full name,
  positive repository ID and default branch. External ID is installation
  root + '#' + numeric ID, preventing collisions across installations.
  Changing the canonical installation root changes this namespace.
- Immutable commit: GET /api/v1/repos/{owner}/{repo}/git/commits/{sha};
  accept only full hexadecimal SHA and exact returned SHA, not branch/tag
  resolution. SHA-256 Git repositories were not exercised in the real fixtures.
- Directory: GET /api/v1/repos/{owner}/{repo}/contents/{path}?ref=...
  checks the default branch, as with existing GitHub link verification. Root
  uses repository metadata; files, symlinks and submodules are not directories.
  This does not attest that the directory exists at every registered commit.
- Each request is bounded (12 seconds, 2 MiB response maximum). Missing
  resources, unavailable providers, and unsupported repository locators
  use existing safe error categories; provider response bodies and credentials
  are never returned. No writes, hooks, repository discovery or execution.
- Connection revisions and existing transactional route checks continue
  to reject stale results. No persistent client/token cache. No migration.
- These checks establish SCM metadata and commit existence, not artifact
  authenticity, deployment execution, or independent runtime verification.

The shared endpoint subset was independently exercised against **Forgejo
15.0.12 (LTS)** and **Gitea 1.27.3** using private synthetic repositories,
scoped tokens, and local TLS fixtures. These are the tested versions, not a
blanket guarantee across either product's major versions. Forgejo's version
suffix (e.g. +gitea-1.22.0) is not a Gitea compatibility guarantee. Token
creation/selection features, API releases and optional response fields differ;
the adapter uses only the shared documented read subset and does not attempt
product detection or automatically switch providers.

References: [Forgejo API usage](https://forgejo.org/docs/latest/user/api/usage/),
[Forgejo token scopes](https://forgejo.org/docs/v17.0/user/authentication/token-scope/),
[Forgejo version policy](https://forgejo.org/docs/latest/user/api/versions/),
[Gitea API usage](https://docs.gitea.com/1.24/development/api-usage/),
[Gitea commit endpoint](https://docs.gitea.com/api/1.27/operations/repo-get-single-commit/),
[Gitea contents endpoint](https://docs.gitea.com/api/operations/repo-get-contents/).

Future SCM implementations should register their configuration validator,
credential slot and capability-specific constructor against sourcecontrol.Verifier;
keep client-specific locators and authentication out of domain models.

## Reproduce

From platform/, run normal Go tests for local TLS fixtures. For optional
real interoperability testing, use a disposable local container engine
(no remote engine configuration) and the pinned public container images:

```sh
LAUNCHPAD_TEST_SELFHOSTED_SCM=1 go test -count=1 -v ./sourcecontrol/forgejo -run '^TestDisposableSCMInterop$'
```

The test creates ephemeral synthetic repositories and scoped credentials on
loopback only, then removes its containers. It does not contact configured
SCM installations.
