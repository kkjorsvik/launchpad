# Releases and typed artifacts API

A release is an immutable source snapshot plus 1–100 named, typed artifacts
(storage model: `platform/artifacts/README.md`). **Registering a release only
records metadata.** Launchpad does not build, upload, download, verify the
existence of, or execute artifacts, and cloud execution remains disabled. There
are no endpoints to modify or delete a release or an artifact.

| Method and path | Purpose | Who |
| --- | --- | --- |
| `POST /v1/services/{serviceID}/releases` | Register a release (`201`) | Active owner/developer of the owning team, or organization admin (`manage_service`) |
| `GET /v1/services/{serviceID}/releases` | List releases with artifacts (`200`) | Anyone who can view the service |

## Registering a release

A request names the source, then **exactly one** of two artifact forms.

**Source** (unchanged): either `source_commit` (full 40/64-hex commit, only for
services with no linked repositories) or `sources` (one entry per linked
repository: `{"service_repository_id", "commit"}`), never both. Commits are
lower-cased. With `sources`, every commit is verified through the configured
read-only source-control provider and the verified repository snapshot is
stored with the release, exactly as before.

**Legacy form** (image only): `"image_digest": "sha256:<64 hex>"`. Behavior is
unchanged: one OCI image named `image`, with no media type or locator.

**Typed form**: `"artifacts": [ ... ]`, each element a closed object:

| Field | Rules |
| --- | --- |
| `name` | `^[a-z0-9][a-z0-9_-]{0,62}$`, unique within the release |
| `type` | `oci-image` or `static-bundle` (anything else: `unsupported_artifact_type`) |
| `digest` | `sha256:<64 lowercase hex>`; the digest of the image manifest/index, or of the archive bytes |
| `media_type` | `oci-image`: `application/vnd.oci.image.manifest.v1+json`, `...image.index.v1+json`, `application/vnd.docker.distribution.manifest.v2+json`, `...manifest.list.v2+json`. `static-bundle`: `application/zip` or `application/gzip` |
| `locator` | `oci-image`: exactly `registry` (host[:port]) and `repository` (path, no tag, no digest). `static-bundle`: exactly `bucket`, `key`, `version_id` (a real object version, never `null`) |

Unknown fields are rejected, so `id` (server-assigned) and anything resembling a
credential cannot be supplied. Locators are identity, not access: registries
with `user:password@`, tags, `@sha256:` suffixes, URLs, query strings, presigned
or signed URLs, traversal segments and extra keys are all refused before
anything is stored or any source-control call is made. Validation is syntactic;
it does not prove the artifact exists or that Launchpad can reach it.

### When both forms are supplied

`image_digest` together with `artifacts` is **always** rejected with
`400 ambiguous_release_artifacts`, even when they agree and even when one is
empty. Launchpad never merges or reconciles them. `null` counts as absent, so
`{"image_digest": null, "artifacts": [...]}` is a typed request and
`{"image_digest": "...", "artifacts": null}` is a legacy request. Supplying
neither is `400 invalid_release`. An empty `artifacts` list is
`400 invalid_release_artifacts`.

### Examples

Legacy image-only (unchanged):

```sh
curl -sS -X POST "$API/v1/services/$SVC/releases" -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"source_commit":"0123456789abcdef0123456789abcdef01234567",
       "image_digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}'
```

Image plus static bundle with verified repository sources:

```sh
curl -sS -X POST "$API/v1/services/$SVC/releases" -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{
    "sources": [{"service_repository_id": "link_123", "commit": "0123456789abcdef0123456789abcdef01234567"}],
    "artifacts": [
      {"name": "app", "type": "oci-image",
       "digest": "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
       "media_type": "application/vnd.oci.image.manifest.v1+json",
       "locator": {"registry": "registry.example.com", "repository": "acme/app"}},
      {"name": "site", "type": "static-bundle",
       "digest": "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
       "media_type": "application/zip",
       "locator": {"bucket": "acme-artifacts", "key": "site/1.2.3/site.zip", "version_id": "3sL4kqtJlcpXroDTDmJ"}}
    ]}'
```

## Release object

```json
{
  "id": "rel_…", "service_id": "svc_…",
  "source_commit": "0123…4567",
  "sources": [ { "id": "…", "service_repository_id": "…", "repository_id": "…", "repository_url": "…", "source_path": ".", "commit": "…" } ],
  "image_digest": "sha256:aaaa…",
  "artifacts": [
    { "id": "art_…", "name": "app", "type": "oci-image", "digest": "sha256:aaaa…",
      "media_type": "application/vnd.oci.image.manifest.v1+json",
      "locator": { "registry": "registry.example.com", "repository": "acme/app" } }
  ],
  "created_by": "usr_…", "created_at": "…"
}
```

- `artifacts[].id` is the server-assigned, immutable identity. `digest` is the
  content identity. Artifacts are returned in registration order.
- Releases created before typed artifacts have one artifact named `image` with
  the original digest, `"media_type": ""` and `"locator": {}`: the registry and
  manifest type were never recorded and are not guessed.
- Duplicates: a release is identified by its source snapshot and its artifact
  set (order does not matter). Re-registering the same one returns
  `409 conflict`. A typed release with a single OCI image has the same identity
  as the legacy form, so the same source and image digest cannot be registered
  twice by either route.

## Compatibility decisions

- **`image_digest` is kept** and is the compatibility projection: the digest of
  the release's single OCI image, or `""` for static-only and multi-artifact
  releases. Old clients that read only `image_digest` can therefore tell, by the
  empty value, that a release has a shape they do not understand.
- **`artifacts` is additive** and always present on every release response.
- **Releases with no single OCI image cannot be deployed.** Existing deployment
  requests are validated by a worker that understands one image digest only.
  `POST /v1/services/{id}/deployment-requests` therefore returns
  `422 release_not_deployable` for such releases, before anything is queued.
  Releases from the legacy form, and typed releases with exactly one OCI image,
  behave exactly as before. Nothing is enabled for the new artifact types.
- **Console:** the releases table shows artifact names and types when there is no
  image digest, and the deployment-request picker offers only deployable releases.
- **Body size:** typed requests may be up to 128 KiB (100 artifacts with maximal
  locators exceed the 16 KiB used elsewhere). Requests without `artifacts` keep
  the original 16 KiB limit.

## Errors

`{"error": "<code>"}`; messages never echo request content.

| Status | Code | Meaning |
| --- | --- | --- |
| 400 | `invalid_request_body` | Not JSON, unknown field, trailing data, or over the size limit |
| 400 | `ambiguous_release_artifacts` | Both `image_digest` and `artifacts` were supplied |
| 400 | `unsupported_artifact_type` | An artifact `type` is missing or not supported |
| 400 | `invalid_release_artifacts` | Any other typed artifact rule failed (names, digest, media type, locator, count) |
| 400 | `invalid_release` | No artifact form, bad legacy digest, or bad `source_commit` |
| 400 | `invalid_release_sources` | `sources` do not match the service's linked repositories |
| 401 / 403 | `authentication_required` / `access_denied` | As for every management route |
| 404 | `not_found` | Unknown service |
| 409 | `conflict` | Duplicate release |
| 422 | `release_not_deployable` | (deployment requests) release has no single OCI image |
| 422 | `repository_unavailable` and other source-control codes | Commit verification failed |
| 503 | `typed_releases_unavailable` | The configured repository adapter does not support typed releases |
| 503 | `source_control_not_configured` | `sources` were sent but no source-control provider is configured |

## Limitations

- Existence, reachability and authenticity of artifacts are not checked.
- Only `oci-image` and `static-bundle` exist; new types need domain validators.
- There is no endpoint to fetch a single release; list and filter client-side.
- Typed releases other than a single OCI image have no execution path. Future
  execution must pin artifact IDs and digests and require a trusted destination
  binding (`destination-bindings.md`); nothing here infers authority from a locator.
