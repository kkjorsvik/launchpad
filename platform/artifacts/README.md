# Typed release artifacts — increment 1

A release is an immutable source snapshot plus a set of 1–100 named artifacts.
Each has a stable server-assigned ID, unique name within a release, type, SHA-256
digest, media type and non-secret locator. This is catalog metadata; Launchpad
does not build, upload, download, verify existence of, or execute artifacts.

## Initial types

- oci-image: registry host (optional port), repository path (no tag), digest
  and OCI or Docker v2 manifest/index media type. A digest addresses the image.
- static-bundle: ZIP or gzip archive with SHA-256 digest, a bucket, object key
  and non-null version ID. This is the initial versioned object-storage locator;
  it does not select a deployment destination. The digest is of the archive
  bytes, not an ETag or a mutable tree listing.

The closed schemas reject arbitrary fields, URI credentials, signed URLs,
query strings and traversal. Locator values are identity metadata, not a place
to paste secrets. Validation is syntactic, not proof of access or existence.
Future types should add explicit validator cases and media/locator contracts,
not columns on releases or a universal execution interface.

## Compatibility and migration

Migration 000014 backfills every prior release with one OCI artifact named
image, retaining its exact digest. Media type and locator are unknown (empty
string/object); inventing a registry or guessing manifest versus index would
misrepresent historical data. The legacy CreateRelease signature and HTTP DTO
remain unchanged. A database insert trigger also represents old image-only
inserts using the same legacy shape.

ImageDigest stays a non-null compatibility projection: the exact digest for
a single OCI artifact, empty string for static-only or multiple artifacts.
No synthetic digest is created. New internal CreateReleaseWithArtifacts
validates complete typed metadata; unlike legacy creation it requires media
type and locator. API responses remain unchanged; typed details are available
through internal release records. The existing worker still validates the
legacy image field and cannot execute cloud work. A non-image/multi-artifact
claim fails its existing validation; no worker or API changes are made.

Single OCI releases preserve the existing source+digest fingerprint regardless
of locator/media/name, so the legacy path cannot register the same image twice.
Other sets use a versioned, deterministic fingerprint over sorted named
artifact specs and the existing source fingerprint. Artifact order is not
identity. Existing fingerprints and source snapshots are not rewritten.

All artifacts, release, source rows and the existing release.create audit
event commit atomically in the same authorized serializable transaction.
Composite FK scopes artifacts to organization/service/release. Immutable
release and artifact triggers prevent update/delete; fixed artifact count
plus deferred count check prevents later append or partial creation.
The legacy trigger handles existing direct image inserts, while typed writes
insert explicit rows. Privileged database DDL remains operator-controlled.
Historical migration is repeatable through the existing migration ledger.

## Future work

Add a typed API DTO and explicit artifact visibility, while retaining legacy
image creation during transition. Ensure old clients can distinguish unsupported
typed releases (empty compatibility digest) before allowing typed API creation.
Worker/dispatch changes must validate each artifact type and require a trusted
destination and execution capability; do not infer authority from locator.
Artifact verification, additional digest algorithms, provider-specific storage
identity (e.g. account/region), component-to-artifact mapping, retention and
archive format safety belong to subsequent increments. No execution, real
provider calls or new credentials are introduced here.

Ownership: platform/domain release model, platform/artifacts validation/docs,
platform/storage/postgres release persistence, migration 000014 and tests.
API, authentication, startup, worker, packaging, CI and architecture documents
are untouched.
