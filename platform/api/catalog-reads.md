# Catalog read API — frontend handoff

These additive human read contracts address the catalog/release findings from
PR #98. No new capability grants, provider calls, execution or mutations.
Use existing WorkOS/generic OIDC sessions or supported human bearer tokens;
machine and worker tokens are rejected. JSON responses are no-store.
The organization comes from the configured server, never the request.

## Service detail

`GET /v1/services/{serviceID}`

Returns exactly one object with the **same fields** as an item from the
existing GET /v1/services array:

```json
{
  "id": "svc_example",
  "slug": "website",
  "name": "Personal website",
  "revision": 1,
  "owning_team_id": "team_example",
  "project_id": "prj_example",
  "environment_ids": ["env_home"],
  "requestable_environment_ids": []
}
```

project_id is omitted when no project is associated. Both environment arrays
are present (possibly empty); requestable_environment_ids is the existing
deployment request capability projection, not a new permission or evidence
of deployment authorization. The existing service.view evaluator applies.
An active admin sees services in the configured organization; an active
member sees services owned by a team they can view. An environment grant
alone does not imply visibility. Unknown, foreign and hidden services return
404 not_found, rather than revealing their existence. No query parameters
are accepted.

## Release detail

`GET /v1/services/{serviceID}/releases/{releaseID}`

Returns exactly the same release object as an item of the existing release
list, including all existing compatibility and typed fields:

- id, service_id, source_commit when present, sources array;
- image_digest (legacy compatibility projection), artifacts array;
- created_by, created_at, and machine creator/credential IDs when present.

See [release response contracts](releases.md). This is metadata registration
and attribution, not independent verification of artifact existence or
deployment execution. No new grant or external provider calls are made by a read. A release registered for another service or organization never
resolves on this route. Hidden or missing services/releases return 404.
No query parameters are accepted.

## Release history pagination (opt-in)

`GET /v1/services/{serviceID}/releases` remains the **legacy JSON array**
and exact existing ordering (created_at descending, ID ascending on ties).
No query parameter is required for existing clients.

To opt into pagination, supply limit and/or after:

`GET /v1/services/svc_example/releases?limit=25`

```json
{
  "items": [
    {
      "id": "rel_example",
      "service_id": "svc_example",
      "source_commit": "0123456789abcdef0123456789abcdef01234567",
      "sources": [],
      "image_digest": "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
      "artifacts": [{
        "id": "artifact_example",
        "name": "image",
        "type": "oci-image",
        "digest": "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
        "media_type": "",
        "locator": {}
      }],
      "created_by": "usr_example",
      "created_at": "2026-12-05T18:00:00Z"
    }
  ],
  "next_after": "rel_example"
}
```

The example is a legacy artifact, so media_type is empty and locator is an
empty object. Typed artifacts retain their original media type and locator.

| Parameter | Meaning |
| --- | --- |
| limit | Integer 1–100, default 25 if only after supplied |
| after | Exact next_after string from a previous page of this service |

next_after is null when no further results exist. Items is always an
array, including when empty. Cursor values are opaque to clients (currently
the last returned immutable release ID). URL-encode the value and reuse it
with the same service, e.g. ?limit=25&after=rel_example. Never manufacture
a cursor from a timestamp or another service. Duplicate/empty parameters,
unknown parameters in a pagination request, invalid limits, malformed
cursors and cursors not referencing a release of the selected service
return 400 invalid_query. Legacy requests without limit or after retain the
array; other legacy query values are ignored if syntactically valid.

The repository authorizes service.view within the same repeatable-read
snapshot as the cursor and returned releases. It resolves the cursor to the
immutable release's created_at in the same organization and service, and
uses a keyset query in the exact legacy order, not OFFSET. The database
limits the parent result to limit+1; artifact/source child records are
loaded only for returned rows. The additional row determines next_after.

Pagination does not create a stable cross-request database snapshot:
releases registered later ahead of the cursor appear on a refreshed first
page, while inserts ordered after the cursor may appear in later pages.
Existing immutable releases are not shifted/duplicated by newer releases.
Equal timestamps are ordered by ID ascending. Page size may change on
continuation. Visibility is checked again every request. A hidden or
nonexistent service returns 403 access_denied on list routes (legacy behavior).

## Scoped team/project display metadata

`GET /v1/catalog-metadata`

```json
{
  "teams": [{"id":"team_example","slug":"personal","name":"Personal"}],
  "projects": [{"id":"prj_example","slug":"web","name":"Websites"}]
}
```

Each array returns exactly id, slug, name for distinct records referenced
by visible services in the configured organization; order by ID ascending.
Admins receive only referenced records on this endpoint too; their existing
unrestricted admin directories remain unchanged. Members with no visible
services receive two empty arrays. An unrelated or empty project, unrelated
team, membership records, grants, credentials and hidden services are not
disclosed. A project shared by visible and hidden services may be named,
but no information about other services is returned. A caller cannot look
up a project by arbitrary ID. No query parameters are accepted.

This is justified by the service's existing owning_team_id/project_id
visibility: it resolves labels only, not organizational membership or
enumeration of unrelated resources. No changes to GET /v1/projects
(admin-only) or GET /v1/teams (existing visibility).

## Errors and frontend behavior

All errors are sanitized JSON, e.g. {"error":"not_found"}:

- 401 authentication_required: missing/invalid human credentials or
  unresolved identity; missing tenant/membership on snapshot-based service
  detail, page or directory reads.
- 403 access_denied: active membership/service visibility required on
  lists/directory; inactive snapshot, or denied legacy release listing.
- 404 not_found: missing or hidden service/release on detail routes;
  also an unresolved membership from the release-detail repository (no
  resource data disclosed).
- 400 invalid_query: invalid pagination request/cursor or unsupported
  query parameters on the three new read routes.
- 500 internal_error: sanitized storage failure.
- 503 catalog_read_unavailable: repository adapter does not implement the
  new catalog reads (the PostgreSQL adapter does).

Use current /v1/me for shell context. In the catalog, keep GET /v1/services
for the list and load GET /v1/catalog-metadata for label resolution (or retain
the fallback opaque IDs). For service detail, use GET /v1/services/{id};
load history with explicit limit=25 initially. Follow next_after only while
non-null, reset pagination when the service changes or history is refreshed.
For release detail use the scoped release endpoint instead of downloading
history. Existing admin forms and release/observation links remain unchanged.
A 404 presents the same missing/inaccessible message; do not retry via a
broader administrator route.

No actor name directory is added: a release's user and machine actor IDs
remain visible exactly as before; broader identity data would need a separate
authorization design. No frontend changes are included in this increment.

The new reads reuse the existing full authorization snapshot; only the release
parent/child fetch is page-bounded. Broader catalog pagination, batched child
queries and very-large-tenant authorization optimization are follow-up work.
