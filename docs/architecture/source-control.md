# Source-control independence

**Implemented:** explicit GitHub connection routing and immutable source snapshots. Explicit Forgejo and Gitea connections provide read-only repository, commit and directory verification; see [self-hosted SCM configuration](../../platform/providers/SELF_HOSTED_SCM.md). The model still assumes Git revisions; no webhook ingestion or non-Git adapter exists. See [runtime routing](../../platform/providers/RUNTIME_ROUTING.md).

Original proposal: Tags: **[Verified]**, **[Proposed]**,
**[Open]** as in [overview](overview.md). Provider vocabulary is in
[providers](providers.md).

Goal: eventually support multiple *SCM systems* (not only multiple Git hosts)
without breaking the existing Git/GitHub behavior, and without implementing every
system now.

## 1. Git-specific assumptions in the repository today

The following baseline is historical; the implementation note above supersedes outdated claims.

**[Verified]** each item cites its location.

### Domain model — `platform/domain`

| Assumption | Location |
| --- | --- |
| Revision is a *commit hash*: 40 or 64 hex characters | `release.go` `commitHashPattern`, `ValidateReleaseSource`, `ValidateReleaseArtifact` |
| `Release.SourceCommit` is the "compatibility primary commit" | `model.go` `Release` |
| `ReleaseSource.Commit` | `model.go` `ReleaseSource` |
| `Repository.DefaultBranch`, `CanonicalURL`, free-text `Provider` | `model.go` `Repository` |
| `ServiceRepository.SourcePath` — a directory inside the repository | `model.go` `ServiceRepository` |

### Database — `platform/storage/postgres/migrations`

| Assumption | Location |
| --- | --- |
| `release_sources.source_commit` has `CHECK (source_commit ~ '^(?:[a-fA-F0-9]{40}|[a-fA-F0-9]{64})$')` | `000008_release_sources.sql` |
| `releases.source_commit` is `NOT NULL`, only `length > 0` (looser than the Go validation) | `000001_initial.sql` |
| `releases.image_digest` is `NOT NULL` and must match `sha256:<64 hex>` — container-specific, see [workloads](workloads-and-artifacts.md) | `000001_initial.sql` |
| `repositories.canonical_url` unique per organization; `provider`, `provider_repository_id`, `provider_default_branch` added later | `000001`, `000009` |
| `service_repositories.source_path` forbids absolute paths and `..` (POSIX path rules) | `000007` |
| Repository verification is per link, not per repository (migration `000010` dropped `repositories.verified_at` because one repository can be linked at several source directories) | `000010` |

### API — `platform/api`

| Assumption | Location |
| --- | --- |
| Repository URL must be `https`, host-only, no query/fragment/userinfo, port absent or `443`; trailing `.git` stripped; at least two path segments; GitHub paths lowercased | `management.go` `canonicalRepositoryURL` |
| Source paths are POSIX relative paths, ≤512 characters, no backslashes | `management.go` `normalizeRepositoryPath` |
| Release creation JSON: `source_commit`, `sources[].commit`, `image_digest` | `management.go` (`createRelease`, response types) |
| Commit existence is verified through the single configured `Verifier` | `management.go` (`createRelease`) |

Consequences that matter for the target scenarios:

- A homelab Forgejo at `https://git.home.arpa:3000/...` is **rejected** at link time
  (non-443 port). SSH-style (`git@host:org/repo`), `file://`, `svn://`, `p4://` and
  similar locators are rejected as well.
- Subversion revisions (small integers), Mercurial hashes (40 hex, node ID, but
  local revision numbers are not stable), Perforce changelists (integers) and Fossil
  check-in hashes (SHA1/SHA3) either fail the hex pattern or have different
  identity semantics.
- `DefaultBranch` presumes a branch concept; Perforce has depots/streams, SVN has a
  convention (`trunk`), Fossil has branches but the repository *is* the unit of
  hosting.

### Source-control provider interface — `platform/sourcecontrol`

| Assumption | Location |
| --- | --- |
| `VerifyRepository(url, sourcePath)` and `VerifyCommit(url, commit)` — URL string in, commit string in | `provider.go` |
| One verifier instance injected for the whole process; no routing by provider/host | `api/handler.go` (`sourceControl`) |
| `RepositoryVerification.DefaultBranch` | `provider.go` |
| GitHub implementation fixes API base, redirects, provider name, and parses `owner/repo` from the URL | `githubapp/client.go` (`apiBase`, `parseRepositoryURL`) |
| GitHub Enterprise Server is unreachable (`CheckRedirect` and `apiBase` pin `api.github.com`) | `githubapp/client.go` |

### Worker and release tooling

| Assumption | Location |
| --- | --- |
| Worker re-validates commit as 40/64 hex and image digest as `sha256:` | `platform/worker/worker.go` (`commitPattern`, `digestPattern`) |
| Claim payload fields `source_commit`, `sources[].commit`, `repository_url` | `platform/worker/client.go` `ClaimedJob` |
| Python verifier requires 40 lowercase hex (`COMMIT_PATTERN`) — SHA-256 Git repositories are rejected here though accepted by Go | `tools/release/src/launchpad_release/verify.py` |
| ECR image tag is the Git SHA; version endpoint must report the commit | `publish-image.yml`, `verify.py` |

**Contradiction to note rather than silently resolve:** Go accepts 64-hex (SHA-256
Git) commits; Python's `COMMIT_PATTERN` accepts only 40-hex. A SHA-256 repository
would pass the control plane and fail the deployer.

### What is already provider-neutral (keep it)

- `repositories.provider` and `provider_repository_id` exist and are unique together
  per organization (`000009`) — the beginning of a stable *repository identity*
  separate from the URL.
- Release sources reference the *link* (`service_repository_id`) as it existed at
  release time, and survive unlinking (`ReleaseSource` comment).
- `SourcePath` already lets one repository back several services (monorepo), which
  maps to Subversion paths and Perforce depot paths.
- Credentials are not stored on `Repository` (`model.go` comment).

## 2. Provider-neutral concepts

**[Proposed]** Names deliberately avoid Git-specific words.

| Concept | Definition | Git example | SVN example | Perforce example |
| --- | --- | --- | --- | --- |
| **Repository identity** | Stable, provider-issued ID for a source store, independent of URL changes (rename/transfer) | GitHub numeric repo ID | Repository UUID | Server ID + depot |
| **Repository locator** | How a person or system *addresses* it; provider-interpreted, opaque to the core | `https://host/org/repo` | `https://host/svn/proj` | `ssl:host:1666//depot/proj` |
| **Source reference** | A *mutable* named pointer; input to resolution, **never stored as release identity** | branch, tag | `^/branches/x`, `^/trunk` | stream |
| **Source revision** | An *immutable* identifier of a state of the source, as the SCM defines it | commit hash | revision number (scoped to the repo UUID) | changelist number (scoped to server) |
| **Verified source snapshot** | Result of the provider confirming a revision exists, plus the facts needed to reproduce it | commit exists, tree hash | revision exists | submitted changelist exists |
| **Source path** | A location within the repository, in the provider's path syntax | `services/api` | `/trunk/api` | `//depot/proj/api/...` |
| **Change request** | A proposed change under review, if the SCM has the notion | pull/merge request | none (patch/branch) | shelved changelist / review |
| **Source event** | A normalized notification of something that happened | push, tag | commit | submit |
| **Revision reproducibility** | How firmly the revision pins content | content-addressed (strong) | repo-scoped, mutable by admin ops (weaker) | server-scoped (weaker) |

### Revision reproducibility levels

Not every revision is equally trustworthy for "what exactly did we build?".
**[Proposed]** the provider reports a level that policy can read:

- `content_addressed` — the identifier is a cryptographic hash of content
  (Git, Mercurial changeset node, Fossil check-in). Cannot be silently
  reassigned.
- `repository_scoped` — monotonic numbers valid within one repository/instance
  (SVN, Perforce changelists). Meaning depends on the repository identity;
  obliterate/admin operations can change history.
- `unpinned` — no immutable revision available (generic directory); not eligible for
  production releases.

## 3. What belongs to the adapter

SCM adapters own provider-specific interpretation and validation:

- parsing and canonicalizing a locator (the logic now in `canonicalRepositoryURL`
  and `githubapp.parseRepositoryURL`);
- validating the *syntax* of a revision and source path;
- resolving a reference to a revision;
- verifying existence and path presence;
- turning a webhook/poll result into a normalized source event;
- reporting reproducibility level.

The core keeps: opaque locator string, repository identity (provider + ID), opaque
revision string plus scheme name, normalized path string, reproducibility level, and
verification timestamp.

```go
// illustrative only
type RepositoryLocator struct {
    Provider   string // provider type or connection ID
    Raw        string // as entered
}

type RepositoryIdentity struct {
    Provider   string
    ExternalID string
    Locator    string // adapter-canonical form
}

type SourceRevision struct {
    Scheme string // "git-sha1", "git-sha256", "svn-rev", "p4-change", "hg-node", "fossil-uuid"
    Value  string
}

type VerifiedSnapshot struct {
    Revision        SourceRevision
    Reproducibility Reproducibility // content_addressed | repository_scoped | unpinned
    PathVerified    bool
    VerifiedAt      time.Time
}
```

The core does not parse `Value`; the adapter owns the grammar of each `Scheme`. The
only core invariant: non-empty, bounded length, no control characters, matching a
scheme the adapter claims.

## 4. Incremental migration

Principles: additive, reversible, existing API unchanged until a later explicit
deprecation, one step at a time. **[Proposed]** order:

**Step 0 — Document and test the Git assumptions.** Already tracked by this document.
No code.

**Step 1 — Route by provider, keep the interface.** Replace the single injected
`Verifier` with a small registry (host or connection → verifier). GitHub behavior
unchanged. Unblocks adding a second implementation. Smallest useful change.

**Step 2 — Relax the URL gate behind the adapter.** Move `canonicalRepositoryURL`
behind the adapter so a Forgejo adapter can accept non-443 ports and
subpaths. Keep GitHub's current rules byte-for-byte. Add tests for both.
Port and scheme rules become adapter-specific, not global.

**Step 3 — Add revision *scheme* alongside the existing columns.** Add nullable
`source_revision_scheme` and `source_revision` columns to `release_sources`
(default scheme `git-sha1`/`git-sha256` inferred from length and backfilled from
`source_commit`). Keep `source_commit`, `Commit`, and `SourceCommit` working
(dual-write). Replace the hex `CHECK` with a scheme-conditional check. API accepts
`commit` as today and optionally `revision{scheme,value}`; responses include both.

**Step 4 — Neutral repository identity.** Make `(provider, provider_repository_id)`
the identity the code relies on and `canonical_url` a display/locator field. Today
the unique `(organization_id, provider, provider_repository_id)` index only applies
when the ID is non-empty (`000009` partial index).

**Step 5 — Reproducibility level and policy.** Record it on the verified snapshot;
allow environment policy to require `content_addressed`.

**Step 6 — Source events.** Webhook/poll normalization (see §5), only when a
scenario needs it.

**Step 7 — Deprecate Git-named fields** in the API in a documented version, not
before. **[Open]** whether ever; compatibility cost is low.

Preserved compatibility: the JSON fields `source_commit` and `commit` stay accepted
and returned for Git repositories, so the existing Python tooling, console
(`platform/api/console/app.js`) and worker contracts are unaffected until each
chooses to adopt the neutral fields. The Python SHA-1-only pattern is a separate
Python-side fix **[Open]** for whoever owns `tools/release`.

### Where `ImageDigest` sits

`Release.ImageDigest` is mandatory and OCI-specific. It is addressed in
[workloads and artifacts](workloads-and-artifacts.md); the SCM migration here does
not depend on it, but both steps touch `releases`/`release_sources` and should be
sequenced to avoid two migrations rewriting the same table concurrently.

## 5. Source events and change requests

Today Launchpad receives **no** source events (no webhook endpoint exists
**[Verified]** — routes enumerated in `platform/api/handler.go` and
`management.go`). The deployment pipelines react to GitHub on their own.

**[Proposed]** keep it that way until needed. When needed, normalize to:

```text
SourceEvent { provider, repository_identity, kind: revision_created | reference_moved | change_request_*,
              revision?, reference?, actor_external_id?, event_id, occurred_at }
```

Uses: auto-registering releases, drift detection ("deployed revision is not
reachable from the default reference"), and showing review state. Authentication per
provider (HMAC, OIDC); replay protection per
[deployment coordination](deployment-coordination.md) §6. Change requests are
optional: adapters without them simply never emit those kinds, and the core must
not require them.

## 6. Provider-by-provider notes (not an implementation commitment)

| SCM | Fit | Main differences to handle | Suggested priority |
| --- | --- | --- | --- |
| GitHub | Implemented (verification only) | GHES endpoint support; rate limits | Exists |
| Forgejo / Gitea | Near-identical to GitHub in API shape (REST repo, commits, contents) | Non-443 ports, self-signed TLS (CA configuration), per-instance base URL | Next (needed by scenario D) |
| GitLab | REST with project IDs and nested groups | Nested path segments; project ID as identity | After Forgejo/Gitea |
| Generic Git | No API; `git ls-remote` over HTTPS/SSH | Credentials for transport; no repo ID; weaker verification | Fallback adapter; read-only checks |
| Mercurial | Content-addressed node IDs | Local revision numbers must be rejected | Defer |
| Subversion | Repository-scoped integer revisions | UUID needed for identity; paths are the branches | Defer until a user needs it |
| Perforce Helix Core | Server-scoped changelists, depot paths | Streams vs branches; licensing and server access | Defer |
| Fossil | Hash-addressed check-ins; repository is a single file | Hosting model differs | Defer; justify only on demand |

**Do not implement every provider now.** Justify each by a real scenario. Only GitHub
(exists), Forgejo/Gitea (scenario D) and possibly a generic Git adapter have a
current driver; see the [roadmap](implementation-roadmap.md).

## 7. Risks and open questions

- **Identity of a repository when its URL changes.** Needs the adapter-provided ID
  to be authoritative and `canonical_url` updatable without breaking
  `release_sources`. Currently `release_sources` stores `repository_id`, which is
  good, and also `RepositoryURL` in worker responses (derived at claim time).
- **Semantics of `ReleaseSource` in monorepos with multiple links** to one
  repository: each link is versioned independently today (`UNIQUE (release_id,
  service_repository_id)`). Neutral model should preserve this.
- **Trust in locators supplied by users.** The adapter, not the user, decides how a
  locator maps to a connection and credential; otherwise a user-entered URL could
  steer Launchpad's credentials to an attacker-chosen host (SSRF/credential
  confusion). The current GitHub client avoids this by pinning `apiBase`; any
  configurable base URL must be an administrator-defined connection.
- **Mixed repositories per service.** Existing multi-source releases mix repositories
  for one service; with several SCMs a release could mix schemes. Allowed but each
  source carries its own scheme. **[Open]** whether to restrict.
