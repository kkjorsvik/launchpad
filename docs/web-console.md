# Web console (v0.1 frontend)

This document is the frontend assessment for Launchpad v0.1: what the console
is, how it is built, which screens map to which API endpoints, what the API
does not yet offer, and the order in which the remaining screens should land.
It describes what exists on this branch, not aspirations. Every endpoint named
here is one the Go control plane serves today; the console invents none and
mocks none.

## Starting point

- The Go control plane embeds a console from `platform/api/console/` and serves
  it under `/console/` (`//go:embed` of exactly `index.html`, `app.js`,
  `styles.css`) with a strict CSP (`script-src 'self'; style-src 'self'`).
  There is no SPA fallback, so the console uses hash routing.
- Before this change the console was one hand-written administrator page. Members
  who signed in saw a dead end ("for administrators"), and nothing showed
  deployment observations.
- Authentication is a sealed HttpOnly session cookie (WorkOS or generic OIDC)
  with a `launchpad_csrf` double-submit cookie and Origin check on mutations.
  The browser never holds a bearer token.

## Technology decision

No UI framework was introduced. The console stays dependency-light:

| Choice | Why |
| --- | --- |
| TypeScript (strict) | Contract drift between the Go API and the UI is the main risk; types plus runtime validators catch it. |
| esbuild → three committed files | The Go binary embeds exactly three files. The build emits them, so **no Go change is needed**. |
| Vitest + jsdom | Fast tests of the real `index.html` and real modules against a stubbed `fetch`. |
| No framework | CSP forbids inline script/style, the surface is a handful of tables and detail pages, and every dependency is supply-chain exposure. Revisit when forms and live editing dominate. |
| DOM helper `h()` with no HTML-string path | Text is always set as text, so API data cannot become markup. |

Dev dependencies are pinned exactly, `ignore-scripts=true`, and audited in CI.
The generated files are committed; CI fails if they differ from a fresh build.

## Information architecture

```
Console
├── Overview                 (admin, existing)
├── Services                 (all signed-in users)   ← increment 2
│   ├── catalog list         #/services?q=
│   ├── service detail       #/services/{service_id}
│   └── release detail       #/services/{service_id}/releases/{release_id}
├── Deployments              (all signed-in users)
│   ├── list + filters       #/deployments?state=&service_id=&...
│   └── detail + timeline    #/deployments/{observation_id}
├── Catalog                  (admin, existing)
├── Delivery                 (admin, existing)
├── Destinations             (admin)                 ← increment 3
│   ├── inventory            #/destinations?q=
│   └── detail + revisions   #/destinations/{binding_id}
├── Providers                (admin)                 #/providers
├── Machine identities       (admin)                 #/machines
│   └── detail               #/machines/{machine_id}
└── Organization & access    (admin, existing)
```

The role comes from `GET /v1/me` (`organization_role`), which also supplies the
organization name shown in the header. The old probe of `/v1/users` is gone. The
role only chooses what to offer: the platform pages are hidden from members
because their endpoints answer 403, and the server authorizes every request
whatever the UI shows.

Sign-in has five outcomes, kept distinct:

| `/auth/session` | `/v1/me` | Shown |
| --- | --- | --- |
| 401 | not called | Sign in |
| 200 | 401 | Invitation form. The wording does not claim the person is unlinked: the server returns 401 for a missing, foreign or suspended membership alike. |
| 200 | 403 | "Access denied", no retry |
| 200 | 5xx, network or unexpected body | "Could not complete the request" with **Try again**. This is neither signed out nor denied. |
| 200 | 200 | The console, as `admin` or `member`. An unknown role fails closed as an unexpected response. |

## Route inventory and API mapping

| Screen / route | Endpoints used | Who | Status |
| --- | --- | --- | --- |
| Sign in | `GET /auth/session`, redirect to `/auth/login?return_to=` | anyone | done |
| Sign out | existing logout control | signed in | done (legacy) |
| Accept invitation | `POST /v1/invitations/accept` | unlinked | done; now re-detects role afterwards |
| Deployments list | `GET /v1/deployment-observations` (+ filters, `next_after`), `GET /v1/services` | member, admin | **done** |
| Deployment detail | `GET /v1/deployment-observations/{id}` | member, admin | **done** |
| Event timeline | `GET /v1/deployment-observations/{id}/events` | member, admin | **done** |
| Console context | `GET /v1/me`, `GET /v1/environment-metadata` | member, admin | **done** (increment 3); replaces the `/v1/users` probe and the administrator-only environment list |
| Overview, people, teams, invitations | `/v1/users`, `/v1/invitations`, `/v1/teams`, `/v1/projects` | admin | existing, unchanged |
| Service registration, projects, releases, bindings, environments | `/v1/services`, `/v1/projects`, `/v1/environments`, `/v1/destination-bindings`, `/v1/services/{id}/releases` | admin | existing legacy forms, unchanged |
| Machine identities, grants, credentials | `/v1/machine-identities…` (see `platform/api/machine-identities.md`) | admin | **not yet in the console** |
| Service catalog list | `GET /v1/services` (the server already filters to what the caller may view), `GET /v1/teams` | member, admin | **done** |
| Service detail | `GET /v1/services` (found in the list: there is no single-service endpoint), `GET /v1/teams`, `GET /v1/projects` (admin) | member, admin | **done** |
| Release history | `GET /v1/services/{id}/releases` | anyone who can view the service | **done** |
| Release detail and artifacts | the same list, filtered client-side (no single-release endpoint, as `platform/api/releases.md` states) | anyone who can view the service | **done** |
| Release ↔ deployment links | `GET /v1/deployment-observations?release_id=&service_id=`; `derived.release.id` on each observation | member, admin | **done** |
| Destination inventory | `GET /v1/destination-bindings` (all, disabled included; not paginated) | admin only | **done** |
| Service ↔ environment ↔ destination | `GET /v1/services` (associated environments) beside `GET /v1/destination-bindings?service_id=` | admin only | **done**: on the service page and as "associated environments without a destination" |
| Destination detail and history | `GET /v1/destination-bindings/{id}`, `/revisions?limit&after_revision` | admin only | **done**; revisions oldest first, "changes" computed client-side |
| Provider connections | `GET /v1/provider-connections` | admin only | **done**; references reduced to slot and kind |
| Machine identity reporting | `GET /v1/machine-identities` (`last_used_at`, `last_reported_at`), `/{id}/grants`, `/{id}/credentials` | admin only | **done**; read-only, metadata only |

## API capability matrix against the v0.1 priorities

| # | Priority | API support | Console |
| --- | --- | --- | --- |
| 1 | Authentication / session | Complete (cookie session, CSRF, invitation). No `/v1/me`. | Done |
| 2 | Organization context & navigation | `GET /v1/me` returns the organization and the caller's role (not their teams). | **Done**: role and organization name from `/v1/me` |
| 3 | Service catalog with details | List exists; there is no single-service endpoint, so detail is built from the list. | **Done** (list, detail, ownership, environments) |
| 4 | Environments & destinations | Environment names come from `/v1/environment-metadata` for everyone. Destination bindings, with revisions, are administrator-only. | **Done** for administrators (inventory, detail, history); members see environment names only |
| 5 | Release history & artifacts | Releases are served per service as a plain, unpaginated array with typed artifacts. | **Done** (history, detail, OCI and static-bundle artifacts) |
| 6 | Deployment observations & timelines | Complete and the most mature contract. | **Done** |
| 7 | Machine identity & credentials | Complete; secret is returned once at issuance. | **Read-only done** (reporting status, grants, credential metadata). Issue, rotate and revoke are not built, so no secret can reach the console. |
| 8 | Service registration & admin workflows | Complete for admins. | Legacy forms retained |

## How evidence is presented

Each observation is split into four panels with different headings, colours and
explanations, and the labels never blur:

1. **Authenticated reporter**: who sent it (machine identity, reporting
   system). Says the sender held a valid credential, not that the content is true.
2. **Reported by the pipeline**: claims stored as received.
3. **Derived by Launchpad**: computed from Launchpad's own records (release
   match, binding comparison, flags, receipt times).
4. **Independently verified**: always empty in v0.1, and says so explicitly
   ("Nothing. Launchpad has not independently checked…").

Every page states that deployments were observed, not executed, and that
authorization was not evaluated. Timelines show the reporter's clock and
Launchpad's receipt time separately.

Secrets: the console never renders a machine credential secret. The
credential screen, when it lands, may show a secret only in the response to the
issuing request and must not persist it.

## API gaps and findings

None block this increment. They are recorded for a separate backend task; the
Go code was not changed.

1. ~~No `GET /v1/me`.~~ **Resolved** by `GET /v1/me` (adopted in increment 3).
   It still returns no teams, so "which teams am I in" is only answerable
   through `GET /v1/teams`.
2. ~~Members cannot read environments.~~ **Resolved** by
   `GET /v1/environment-metadata` (adopted in increment 3).
3. **`/v1/users` provisioning returns 503** (`identity_provisioning_unavailable`)
   unless the IdP integration supports it; invitations are the working path
   for generic OIDC.
4. **Event list is capped** (the console requests 200 per page) and paged with
   `next_after`; the timeline says when more exist.
5. ~~No organization display name.~~ **Resolved**: `GET /v1/me` carries it, and
   the header shows it.

### Found in increment 2 (services and releases)

6. **No single-service or single-release endpoint.** Both pages are derived
   from list responses. A hidden or absent service is indistinguishable, so
   the page says "does not exist, or you do not have access".
7. **The release list is unpaginated.** The console sorts it newest first and
   shows ten at a time, but the server returns every release in one response.
   A cursor and `limit` like the observation list would bound this.
8. **A member's team list is only their own teams.** A member sees the owning
   team's name for services their team owns and the team ID otherwise. Project
   names are administrator-only, so members see a project ID.
9. **Creator names are not resolvable for members.** A release records only a
   user ID or a machine identity ID. Resolving those needs the (administrator-only)
   user and machine-identity lists, so the console shows the IDs.
10. **Which release a deployment was matched to is Launchpad's derived claim**,
    taken from `derived.release.id`; the console labels it that way and does
    not present it as verified.

### Found in increment 3 (platform engineering views)

Recorded for a subsequent backend increment; the Go code was not changed.

11. **Every platform read is administrator-only.** Destination bindings,
    provider connections and machine identities answer 403 to members, so
    members have no view of where their services are registered to deploy.
    A member-safe read of "the destination registered for a service I can
    view" (type and locator, no connection or actor detail) would let
    members see what a deployment report is compared against.
12. **`GET /v1/destination-bindings` is not paginated** and has no
    `service_id` list shape beyond a filter, so the inventory loads all of
    them. The revision history is paginated (`limit`, `after_revision`).
13. **No "bindings with their environments" or "services with their bindings"
    read.** The console joins `GET /v1/services` (associated environments)
    with the binding list to show environments that have no destination.
14. **Binding revisions record user IDs only.** Names for `created_by` and
    `updated_by` would need the user list (administrator-only and not
    joined by the API), so the console shows IDs.
15. **No single machine identity, provider connection or binding-by-service
    endpoint for lists.** The machine detail page finds its identity in the
    list. There is no per-identity "reports received" count or per-grant last
    report time, only `last_reported_at` on the identity.
16. **Provider connections have no health or last-checked field**, by design
    (the API never contacts the provider). The console therefore shows
    configuration completeness only, and says it is not a connection test.
17. **A member cannot be created with a bearer token against WorkOS or OIDC
    without an interactive session**, so the live contract script verifies
    only administrator reads. The member boundary (`/v1/me`, scoped
    environment metadata, 403 on every administrator read) was checked
    through a real cookie session in a browser.

What the platform pages do **not** claim:

- A registered destination is configuration. Launchpad has not inspected the
  account, cluster or service, and shows no runtime health for it. "Enabled"
  means acceptable for new work, not checked.
- A provider connection was validated for form when saved. It is not a
  connectivity or permission test, and credential references are shown as slot
  and kind only (never the file path or variable name).
- "Last reported" is when Launchpad last accepted an event from an identity.
  It is receipt, not pipeline health, and is separate from "last authenticated".
- Credential secrets exist only in the response that issues or rotates a
  credential. The console calls neither route, and its credential parser
  copies a fixed set of metadata fields, so a secret cannot be displayed.

### Dependencies on the parallel backend work

All three have landed (PR #97) and are adopted in increment 3:

| Backend work | Adopted as |
| --- | --- |
| Current-user context | `detectSession` reads `GET /v1/me`; the `/v1/users` probe is removed |
| Member-visible environment metadata | `detectSession` loads `GET /v1/environment-metadata` for everyone; it feeds the directory, so members see names. If it fails the console falls back to IDs and says so. |
| Organization display metadata | The header shows `organization.name` from `/v1/me` |

## Unknowns

- Behavior against WorkOS in a real tenant (verified with generic OIDC only).
- Performance with thousands of observations (list is cursor-paged; not load-tested).
- Real CI reporters' payload variety beyond the seven scenarios in the live
  contract test.
- Accessibility audit with assistive technology (semantic markup and focus
  handling follow the existing console; not formally audited).
- Platform pages with very large inventories (bindings and machine identities are unpaginated server-side and rendered in full).

## Implementation sequence

1. **Done (PR #96)**: TypeScript/esbuild/Vitest foundation, shell with
   role-aware navigation and hash routing, Deployments list/detail/timeline,
   member experience, CI.
2. **Done (PR #98)**: service catalog list and detail, release history and
   detail, OCI and static-bundle artifact metadata, release↔deployment links
   (read-only, member and admin).
3. **This increment**: console context from `/v1/me` and
   `/v1/environment-metadata`; administrator views of destinations (with
   revision history), provider connections and machine identity reporting
   status; links between services, destinations and deployments.
4. Machine identity and credential administration (issue, rotate, revoke; one-time secret display).
5. Port the remaining legacy admin forms to typed modules and retire
   `src/legacy`.
6. Revisit a UI framework if forms outgrow the helper.

## Verifying

Local checks (from `web/console`): `npm ci && npm run check`.

Against a real control plane: `web/console/scripts/live-contract.sh` starts the
real server and PostgreSQL in containers, seeds seven observation scenarios,
releases, a provider connection, and a destination binding with a three-revision
history through the public API, and runs the opt-in contract test against it,
then removes everything it started.

Visual verification in a browser needs a signed-in session. This branch was
checked with a disposable stack (real `launchpad-platform` + PostgreSQL + a
mock OIDC provider on localhost) in admin and member sessions.

## Backend contract follow-up

The additive [console context API handoff](../platform/api/console-context.md) addresses the first, second and fifth API gaps above. The assessment describes the frontend as shipped in PR #96; frontend adoption is separate.
