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
├── Deployments              (all signed-in users)   ← new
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
| Service catalog detail, release history, artifact detail | `/v1/services…` | member, admin | **not yet built** |

## API capability matrix against the v0.1 priorities

| # | Priority | API support | Console |
| --- | --- | --- | --- |
| 1 | Authentication / session | Complete (cookie session, CSRF, invitation). No `/v1/me`. | Done |
| 2 | Organization context & navigation | Single organization per install; no endpoint returning the organization name or the caller's role/teams. | Partial: role inferred, navigation role-aware |
| 3 | Service catalog with details | List exists; per-service detail composition needs several calls. | Legacy list only |
| 4 | Environments & destinations | Environments are admin-only to read. Destination bindings are created via `/v1/destination-bindings`; read access for members was not assessed. | Names for admins; IDs for members |
| 5 | Release history & artifacts | Releases are served per service. | Not built (next) |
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

## Unknowns

- Behavior against WorkOS in a real tenant (verified with generic OIDC only).
- Performance with thousands of observations (list is cursor-paged; not load-tested).
- Real CI reporters' payload variety beyond the seven scenarios in the live
  contract test.
- Accessibility audit with assistive technology (semantic markup and focus
  handling follow the existing console; not formally audited).

## Implementation sequence

1. **This PR**: TypeScript/esbuild/Vitest foundation, shell with role-aware
   navigation and hash routing, Deployments list/detail/timeline, member
   experience, CI.
2. Service catalog detail with release history and immutable artifact detail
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
