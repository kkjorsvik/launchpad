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
└── Organization & access    (admin, existing)
```

Roles are **inferred**, because the API has no "who am I" endpoint:
`/v1/services` 401 → authenticated but not yet a Launchpad user (invitation
form); `/v1/users` 200 → administrator; 403 → member. The role badge says so in
its tooltip. This is a convenience for choosing what to show. The server
authorizes every request; hiding a page is never the control.

## Route inventory and API mapping

| Screen / route | Endpoints used | Who | Status |
| --- | --- | --- | --- |
| Sign in | `GET /auth/session`, redirect to `/auth/login?return_to=` | anyone | done |
| Sign out | existing logout control | signed in | done (legacy) |
| Accept invitation | `POST /v1/invitations/accept` | unlinked | done; now re-detects role afterwards |
| Deployments list | `GET /v1/deployment-observations` (+ filters, `next_after`), `GET /v1/services` | member, admin | **done** |
| Deployment detail | `GET /v1/deployment-observations/{id}` | member, admin | **done** |
| Event timeline | `GET /v1/deployment-observations/{id}/events` | member, admin | **done** |
| Environment names | `GET /v1/environments` | admin only | done; members see IDs |
| Overview, people, teams, invitations | `/v1/users`, `/v1/invitations`, `/v1/teams`, `/v1/projects` | admin | existing, unchanged |
| Service registration, projects, releases, bindings, environments | `/v1/services`, `/v1/projects`, `/v1/environments`, `/v1/destination-bindings`, `/v1/services/{id}/releases` | admin | existing legacy forms, unchanged |
| Machine identities, grants, credentials | `/v1/machine-identities…` (see `platform/api/machine-identities.md`) | admin | **not yet in the console** |
| Service catalog list | `GET /v1/services` (the server already filters to what the caller may view), `GET /v1/teams` | member, admin | **done** |
| Service detail | `GET /v1/services` (found in the list: there is no single-service endpoint), `GET /v1/teams`, `GET /v1/projects` (admin) | member, admin | **done** |
| Release history | `GET /v1/services/{id}/releases` | anyone who can view the service | **done** |
| Release detail and artifacts | the same list, filtered client-side (no single-release endpoint, as `platform/api/releases.md` states) | anyone who can view the service | **done** |
| Release ↔ deployment links | `GET /v1/deployment-observations?release_id=&service_id=`; `derived.release.id` on each observation | member, admin | **done** |

## API capability matrix against the v0.1 priorities

| # | Priority | API support | Console |
| --- | --- | --- | --- |
| 1 | Authentication / session | Complete (cookie session, CSRF, invitation). No `/v1/me`. | Done |
| 2 | Organization context & navigation | Single organization per install; no endpoint returning the organization name or the caller's role/teams. | Partial: role inferred, navigation role-aware |
| 3 | Service catalog with details | List exists; there is no single-service endpoint, so detail is built from the list. | **Done** (list, detail, ownership, environments) |
| 4 | Environments & destinations | Environments are admin-only to read. Destination bindings are created via `/v1/destination-bindings`; read access for members was not assessed. | Names for admins; IDs for members |
| 5 | Release history & artifacts | Releases are served per service as a plain, unpaginated array with typed artifacts. | **Done** (history, detail, OCI and static-bundle artifacts) |
| 6 | Deployment observations & timelines | Complete and the most mature contract. | **Done** |
| 7 | Machine identity & credentials | Complete; secret is returned once at issuance. | Not built |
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

1. **No `GET /v1/me`.** Role is inferred by probing `/v1/users`. A direct
   endpoint (subject, organization role, teams) would remove the probe and the
   unlinked/member heuristics.
2. **Members cannot read environments.** Deployments show environment IDs to
   members. Exposing id/slug/name read-only to anyone who can view a service
   in it would fix this.
3. **`/v1/users` provisioning returns 503** (`identity_provisioning_unavailable`)
   unless the IdP integration supports it; invitations are the working path
   for generic OIDC.
4. **Event list is capped** (the console requests 200 per page) and paged with
   `next_after`; the timeline says when more exist.
5. **No endpoint was found that returns the organization's display name**
   (not exhaustively searched), so the header does not show it.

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

### Dependencies on the parallel backend work

The console deliberately has no workaround for these; each degrades to an ID
with an explanation and is isolated in one place (`src/api/directory.ts`), so
adopting the new endpoints does not touch the pages:

| Codex work | What the console does today | What changes when it lands |
| --- | --- | --- |
| Current-user context | Infers `admin`/`member` by probing `/v1/users` | `detectSession` reads it; the probe goes away |
| Member-visible environment metadata | Members see environment IDs and a count | `loadDirectory` loads names for members; pages already render a name when the directory has one |
| Organization display metadata | No organization name in the header | Header shows it |

## Unknowns

- Behavior against WorkOS in a real tenant (verified with generic OIDC only).
- Performance with thousands of observations (list is cursor-paged; not load-tested).
- Real CI reporters' payload variety beyond the seven scenarios in the live
  contract test.
- Accessibility audit with assistive technology (semantic markup and focus
  handling follow the existing console; not formally audited).

## Implementation sequence

1. **Done (PR #96)**: TypeScript/esbuild/Vitest foundation, shell with
   role-aware navigation and hash routing, Deployments list/detail/timeline,
   member experience, CI.
2. **This increment**: service catalog list and detail, release history and
   detail, OCI and static-bundle artifact metadata, release↔deployment links
   (read-only, member and admin).
3. Environment and destination visibility (admin read; members as the API allows).
4. Machine identity and credential administration (one-time secret display).
5. Port the remaining legacy admin forms to typed modules and retire
   `src/legacy`.
6. Revisit a UI framework if forms outgrow the helper.

## Verifying

Local checks (from `web/console`): `npm ci && npm run check`.

Against a real control plane: `web/console/scripts/live-contract.sh` starts the
real server and PostgreSQL in containers, seeds seven observation scenarios
through the public API, and runs the opt-in contract test against it, then
removes everything it started.

Visual verification in a browser needs a signed-in session. This branch was
checked with a disposable stack (real `launchpad-platform` + PostgreSQL + a
mock OIDC provider on localhost) in admin and member sessions.

## Backend contract follow-up

The additive [console context API handoff](../platform/api/console-context.md) addresses the first, second and fifth API gaps above. The assessment describes the frontend as shipped in PR #96; frontend adoption is separate.
