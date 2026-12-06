# Console context API — frontend contract handoff

Two additive human read routes close the first three gaps in
[the frontend assessment](../../docs/web-console.md). They do not modify
existing management endpoints, session behavior, service visibility or
deployment authorization. No migration or frontend change is required.

## Authentication and transport

Both routes use the existing human authentication middleware: WorkOS and
generic OIDC browser session cookies, or supported human bearer tokens.
They never accept machine credentials, worker tokens, asserted roles,
organization selectors or caller-supplied identity. The server's configured
organization is the tenant. There are no recognized query parameters or
identity/tenant override headers; these inputs do not affect selection.
Responses (including errors) are JSON with Cache-Control: no-store.
Read-only requests do not require CSRF headers; existing mutation CSRF
and authorization checks remain unchanged.

One authoritative repeatable-read authorization snapshot supplies the
principal, organization, membership and visible services/environments.
The same active membership checks as existing management authorization
apply; no additional repository methods, grants or background state.

## GET /v1/me

200 for an active human user with an active, unambiguous membership in
the configured active organization.

Synthetic response:

```json
{
  "user_id": "usr_example",
  "organization": {
    "id": "org_example",
    "slug": "personal",
    "name": "Personal projects"
  },
  "organization_role": "member"
}
```

| Field | Type | Meaning |
| --- | --- | --- |
| user_id | string (nonempty opaque ID) | Internal human user identity, not an IdP subject |
| organization.id | string | Server-configured organization ID |
| organization.slug | string | Organization slug |
| organization.name | string | Human-readable organization name |
| organization_role | "admin" or "member" | Current authoritative organization membership role |

All fields shown are present. This also provides the organization display
metadata; a separate organization endpoint or unrestricted organization
listing would be redundant. No raw bearer/session tokens, credential
references, IdP issuer/subject, email, grants, team roles or user lists are
returned. Continue using the existing /auth/session response for browser
sign-in and already-supported profile display information.

The role is a shell/navigation hint, not an authorization token. Admin
does not imply deployment grants; member may have several service/team
capabilities. Use the existing authorized resource APIs, not role inference,
for individual operations. Re-fetch /v1/me after invitation acceptance,
sign-in or relevant authorization changes.

## GET /v1/environment-metadata

200 for an active human organization member/admin. Returns a **plain JSON
array**, sorted by opaque environment ID, with each ID present at most once:

```json
[
  {"id":"env_home","slug":"home","name":"Homelab"},
  {"id":"env_prod","slug":"prod","name":"Production"}
]
```

Each object has exactly id, slug and name, all strings.

- Administrators: all environments in the configured organization, including
  ones not bound to any service (same visibility as their existing admin list).
- Members: only environments linked via service/environment associations to
  at least one service they can view under the existing service.view
  evaluator. An environment attached to both visible and hidden services
  appears once. An environment attached solely to hidden services (or unbound)
  is omitted. A direct or team environment grant without service visibility
  does not add metadata. Disabled/inactive team membership does not confer
  service visibility. A member with no visible environments receives [].
- No approval policy, grants, destination locators, credentials or service
  associations are returned. Unknown/ambiguous or foreign environment IDs
  do not resolve.

Use this endpoint to populate labels/filter options for all active users.
If an observation references a historical environment not in the response,
fall back to its existing opaque ID; do not probe administrator endpoints.
GET /v1/environments and all environment-management routes remain unchanged
and administrator-only. Neither route grants deployment/request/approval
permissions.

## Error contract (both routes)

| Status | JSON error | Meaning |
| --- | --- | --- |
| 401 | authentication_required | Missing/invalid human authentication, unresolved external identity, missing/foreign/inactive membership omitted by storage, or mismatched principal/organization |
| 403 | access_denied | Authoritative snapshot cannot prove an active valid membership (e.g. suspended user or archived organization) |
| 500 | internal_error | Authentication verifier or snapshot load failed; sanitized, no raw error data |

The existing middleware also fails closed with 503 authentication_unavailable
if no authenticator is available; normal handler construction requires one.
No identity/organization/environment fields are returned in errors. A
suspended membership may appear as 401 because the PostgreSQL snapshot
loader deliberately returns not-found for nonactive membership; this is not
changed. Do not interpret 401 as definitively meaning invitation eligibility.

## Console integration sequence

1. GET /auth/session: determine if browser authentication exists.
2. For authenticated sessions, GET /v1/me: use organization.name in shell
   and organization_role for navigation. On 401, display the existing
   access/invitation path without claiming the user is definitely unlinked;
   on 403 show access denied; on 5xx show a retryable service error. Do not
   retry via GET /v1/users as a role probe.
3. GET /v1/services and GET /v1/environment-metadata to resolve deployment
   view options for both admins and members. Preserve fallback IDs for
   historical observations.
4. Re-fetch context after invitation acceptance. Continue enforcing every
   privileged operation on its original server route; do not enable admin
   features based on a failed request or on cached claims.

This contract is additive and the existing frontend remains unchanged until
its independently reviewed integration. WorkOS and generic OIDC session
fixtures, unit authorization tests and PostgreSQL-backed HTTP tests cover
the new routes.
