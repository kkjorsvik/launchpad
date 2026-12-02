# Source control independence review

Status: current behavior documented for architectural planning. No schema, API,
or provider contracts are changed by this review.

## Current assumptions

| Area | Current behavior | Portability concern |
| --- | --- | --- |
| Revision identifiers | `domain.ValidateReleaseSource` accepts exactly 40 or 64 hexadecimal characters. API `source_commit`/`commit`, worker records, and `release_sources.source_commit` use Git commit terminology. The legacy `releases.source_commit` SQL constraint only requires a nonempty value. | Excludes SVN numeric revisions, Perforce changelists, and other identifiers; assumes Git SHA-1/SHA-256 forms in current domain validation and linked-release storage. |
| Repository identity | An internal `RepositoryID` is organization-scoped. A normalized HTTPS URL is unique per organization. Optional `provider`, `provider_repository_id`, and `provider_default_branch` fields capture verification metadata. | URL parsing/canonicalization is in the HTTP API and has a GitHub-specific case fold. Provider identity is an unconstrained string, while external IDs are assumed to be comparable within an organization/provider pair. |
| References and branches | The model stores a provider default branch as a string. Release records store commits, not branch or tag references. GitHub verification checks a source directory against the default branch. | No durable provider-neutral source-reference type exists. Branch/tag names are mutable and must not be used as release identity; adapters need to resolve them to immutable revisions. |
| Paths | `source_path` is a normalized, slash-separated, repository-relative directory. The API uses POSIX path cleaning; SQL rejects absolute paths and `..` segments. GitHub verification walks directory components. | This is suitable for Git tree directories, but does not describe every SCM path namespace (notably Perforce depot paths). Keep it explicitly scoped to a source snapshot directory if generalized. |
| Revisions and provenance | A linked release snapshots internal repository/link IDs, canonical URL, source path, and commit. The GitHub adapter checks that the commit exists and matches the returned SHA. | Git object IDs are treated as reproducible revision identities. Launchpad does not capture a content-addressed source archive/tree snapshot, and the current verifier checks directory existence on the default branch rather than at the submitted release revision. |
| Provider interface and authentication | `sourcecontrol.Verifier` accepts repository URL/path and a commit string. The only implementation is a GitHub App client using installation tokens and GitHub REST endpoints. | The interface name is broad but its operations and result (`DefaultBranch`) are Git-shaped. Authentication and URL interpretation live in the GitHub adapter, which is the right ownership boundary to preserve. |
| Events | No SCM webhook/event contract is present. | There is no current event model to migrate. Future adapters should normalize only events needed by platform behavior and retain provider event IDs for deduplication. |
| Change requests and approvals | Launchpad has deployment request and environment approval records. There is no pull request, merge request, review, or SCM change-request model. | Deployment approval must stay distinct from code review; any future SCM review integration should use a separate source-control concept. |

Relevant code includes `platform/domain/release.go`, `platform/domain/model.go`,
`platform/api/management.go`, `platform/sourcecontrol/provider.go`,
`platform/sourcecontrol/githubapp/client.go`,
`platform/storage/postgres/migrations/000007_service_repositories.sql`,
`000008_release_sources.sql`, and `000009_repository_verification.sql`.

## Incremental migration path

1. Keep current Git behavior and API responses stable while GitHub is the only
   adapter. Continue using internal repository IDs in relationships and never
   make a provider URL the database foreign key.
2. When another provider is implemented, move URL parsing, canonical identity,
   revision validation, reference resolution, and source-path interpretation
   into provider adapters. Keep shared code responsible for authorization,
   service links, audit records, and release lifecycle.
3. Introduce a small provider-neutral source revision value at the domain edge:
   identify the provider and carry its opaque immutable revision value. Do not
   validate a universal hash length or assume every SCM has branches, tags, or
   Git trees. Keep symbolic references separate and resolve them before release
   creation.
4. Evolve release provenance additively. Preserve `source_commit` for existing
   Git clients during a compatibility period, while new source records carry a
   provider-qualified revision and the repository/link snapshot. Do not infer
   old Git revisions for non-Git sources or rewrite historical release records.
5. Add SCM events or change-request/review concepts only when a concrete
   integration needs them. Keep them separate from Launchpad deployment
   approvals and make provider event delivery idempotent.

This is a sequencing recommendation, not a proposal to build a universal SCM
framework now. The current internal IDs, service-to-repository links, and
provider-owned GitHub authentication leave room for that incremental change.
The opaque-revision direction also accommodates Mercurial and Fossil identifiers
without requiring their formats to match Git.
