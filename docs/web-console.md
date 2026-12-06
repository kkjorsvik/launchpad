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
│   ├── register (admin)     #/services/new                        ← increment 4
│   ├── service detail       #/services/{service_id}
│   └── release detail       #/services/{service_id}/releases/{release_id}
├── Deployments              (all signed-in users)
│   ├── list + filters       #/deployments?state=&service_id=&...
│   └── detail + timeline    #/deployments/{observation_id}
├── Catalog                  (admin, existing)
├── Delivery                 (admin, existing)
├── Destinations             (admin)                 ← increment 3
│   ├── inventory            #/destinations?q=
│   ├── register (admin)     #/destinations/new?service_id=&environment_id=
│   ├── detail + revisions   #/destinations/{binding_id}   (revise, disable)
│   └── revise               #/destinations/{binding_id}/edit
├── Providers                (admin)                 #/providers
│   ├── register             #/providers/new
│   └── edit                 #/providers/{connection_id}/edit
├── Machine identities       (admin)                 #/machines
│   ├── create               #/machines/new
│   └── detail               #/machines/{machine_id}   (source, grants, credentials)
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
| Service catalog list | `GET /v1/services` (the server already filters to what the caller may view), `GET /v1/catalog-metadata` for team and project names | member, admin | **done** |
| Service detail | `GET /v1/services/{id}` | member, admin | **done**; 404 for a missing and a hidden service alike |
| Release history | `GET /v1/services/{id}/releases?limit=25&after=` (server keyset pagination; the cursor is followed unchanged and only while non-null) | anyone who can view the service | **done** |
| Release detail and artifacts | `GET /v1/services/{id}/releases/{releaseId}` | anyone who can view the service | **done** |
| Release ↔ deployment links | `GET /v1/deployment-observations?release_id=&service_id=`; `derived.release.id` on each observation | member, admin | **done** |
| Destination inventory | `GET /v1/destination-bindings` (all, disabled included; not paginated) | admin only | **done** |
| Service ↔ environment ↔ destination | `GET /v1/services` (associated environments) beside `GET /v1/destination-bindings?service_id=` | admin only | **done**: on the service page and as "associated environments without a destination" |
| Destination detail and history | `GET /v1/destination-bindings/{id}`, `/revisions?limit&after_revision` | admin only | **done**; revisions oldest first, "changes" computed client-side |
| Provider connections | `GET /v1/provider-connections` | admin only | **done**; references reduced to slot and kind |
| Machine identity reporting | `GET /v1/machine-identities` (`last_used_at`, `last_reported_at`), `/{id}/grants`, `/{id}/credentials` | admin only | **done**; metadata only |
| Register a service | `POST /v1/services` (name, slug, owning team, optional project, environments), `GET /v1/teams`, `GET /v1/projects` | admin | **done** (increment 4) |
| Register, revise, disable a destination | `POST /v1/destination-bindings`, `PUT /v1/destination-bindings/{id}` (with `expected_revision`), `POST /v1/destination-bindings/{id}/disable` | admin | **done** |
| Provider connections: register, edit, disable | `POST`, `PUT /{id}`, `GET /{id}`, `POST /{id}/disable` on `/v1/provider-connections` | admin | **done** |
| Machine identities: create, rename, disable, register source | `POST /v1/machine-identities`, `PUT /{id}`, `POST /{id}/disable`, `PUT /{id}/source` | admin | **done** |
| Machine grants: add, revoke | `POST /v1/machine-identities/{id}/grants`, `POST .../grants/{grantId}/revoke` | admin | **done** |
| Credentials: issue, revoke, rotate | `POST .../credentials`, `POST .../credentials/{credentialId}/revoke`, `POST .../credentials/{credentialId}/rotate` | admin | **done**; the secret is shown once |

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

### Status of the increment 2 findings after PR #99

6. **Resolved**: `GET /v1/services/{id}` and `GET /v1/services/{id}/releases/{releaseId}`. The pages use them, and the list-based workarounds are gone.
7. **Resolved**: opt-in keyset pagination (`limit`, `after`). The console asks for 25, follows `next_after` only while it is non-null, and starts over for a new service.
8. **Resolved for display**: `GET /v1/catalog-metadata` gives the names of the teams and projects the visible services reference, for members too. An ID that is not returned stays an ID.
9. **Still open**: creator names for releases and revisions are IDs.
10. Unchanged.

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

### Found in increment 4 (administrative management)

18. **There is no endpoint to modify a service or its environment
    associations.** `POST /v1/services` is the only write: environments are
    chosen at registration and cannot be added or removed afterwards, a
    service cannot be renamed, re-owned or deleted, and an environment cannot
    be created from the new pages (it can in the legacy Delivery page). The
    form says so before it is submitted. This blocks onboarding an *existing*
    service whose environments are incomplete.
19. **Provider connections cannot be updated partially.** `PUT` replaces every
    setting including credential references, and the server never returns a
    reference. An edit therefore has to ask for the reference again, and the
    console reduces a saved reference to its kind. A "keep the existing
    reference" option, or a reference that is safe to display, would remove this.
20. **No optimistic concurrency on provider connections** (last write wins),
    unlike destination bindings (`expected_revision`).
21. **Grants cannot be edited or restored.** A revoked grant stays in the list
    and re-granting creates a new one that earlier credentials do not carry. The
    console says so before it revokes.
22. **A machine identity cannot be re-enabled and a source cannot be changed.**
    Both are explained in the confirmation, and disabling requires typing the
    identity's name.
23. **`GET /v1/machine-identities` and its grants and credentials have no
    pagination**, and there is no single-identity read. The detail page finds the
    identity in the list.
24. **Execution connections** exist in the binding contract but no provider has
    the `deployment-execution` capability, so the destination forms offer only
    "None" and say why.
25. **No endpoint tells a pipeline what to configure.** Onboarding can create
    the identity, grants and credential, but the reporting configuration of the
    CI/CD system is outside Launchpad's reach (see the onboarding design).

### Rules the administrative pages follow

- **The server decides.** Every control is hidden for members, and each write is
  a request the server authorizes and validates again. Client checks mirror
  documented rules (slug, 12-digit account ID, credential reference format,
  lifetime) only to explain a mistake early.
- **Disruptive actions ask first** in an accessible modal: it starts on Cancel,
  traps Tab, closes on Escape, lists what changes and what cannot be undone, and
  for a terminal action (disabling a machine identity) requires typing the
  identity's name.
- **Concurrent edits are not overwritten.** A destination revision is sent with
  the revision it was opened at; a 409 says nothing was saved.
- **A credential secret is shown once.** It passes from the issuing or rotating
  response straight into a panel that erases itself when dismissed, when the
  address changes and when the page is hidden. It is never written to storage,
  the address, history state, the title or the console, and the list that
  re-renders afterwards is built from metadata the parser copies field by field.
  If it is lost, revoke and issue another.
- **A credential reference is not a secret, but it is still not shown back.** The
  form rejects text that looks like a key (it contains `-----BEGIN` or spaces)
  before anything is sent, and clears the field after a save.
- **Nothing implies Launchpad touched the outside world.** Messages after saving
  a destination or provider say the form was checked, not the account, cluster,
  GitHub or the credential.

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
- Narrow-viewport behavior on a real device (checked only by emulation), and a screen-reader walkthrough of the new forms, dialogs and one-time secret panel (semantics and focus handling are tested, not audited with assistive technology).
- Clipboard copy of a secret in a browser that denies clipboard access (the panel says so and the secret can be selected by hand).

## Implementation sequence

1. **Done (PR #96)**: TypeScript/esbuild/Vitest foundation, shell with
   role-aware navigation and hash routing, Deployments list/detail/timeline,
   member experience, CI.
2. **Done (PR #98)**: service catalog list and detail, release history and
   detail, OCI and static-bundle artifact metadata, release↔deployment links
   (read-only, member and admin).
3. **Done (PR #100)**: console context from `/v1/me` and
   `/v1/environment-metadata`; administrator views of destinations (with
   revision history), provider connections and machine identity reporting
   status; links between services, destinations and deployments.
4. **This increment**: the scoped catalog reads and keyset pagination from
   PR #99, and administrative management on the existing write APIs: services,
   destinations, provider connections, machine identities, grants and
   credentials, with confirmations and one-time secret display. Reusable form,
   dialog, secret-panel and stepper components, and the onboarding design below.
5. The guided onboarding workflow itself.
6. Port the remaining legacy admin forms (teams, projects, environments,
   invitations, deployment requests) to typed modules and retire `src/legacy`.
7. Revisit a UI framework if forms outgrow the helper.

## Guided onboarding into observed mode (design)

**Goal.** Take a service that already exists in Launchpad and get it to the
point where Launchpad receives its CI/CD system's deployment reports, and the
administrator can see the first one arrive. "Observed mode" means Launchpad
records and correlates what the pipeline reports. It never runs the deployment.

**Status.** Designed here, not built as a page. This increment ships the parts
the workflow reuses, so the workflow increment is mostly composition:

| Reusable part | Where | Used by onboarding for |
| --- | --- | --- |
| `onboardingProgress(facts)` | `src/pages/onboarding/model.ts` | The checklist: derives each step's state from records Launchpad already returns. Pure and tested. |
| `stepper()` | `src/ui/steps.ts` | A labelled ordered list that says each state in words and marks the next step with `aria-current="step"`. |
| form fields, `formBlock`, `validateFields` | `src/ui/forms.ts` | Every input, with labels, hints, errors and double-submit protection. |
| `confirmAction()` | `src/ui/dialog.ts` | Confirming the steps that cannot be undone. |
| `secretPanel()` | `src/ui/secret.ts` | The credential step. |
| write functions and validators | `src/api/writes.ts`, `src/lib/validation.ts` | Creating each record. |
| destination, grant and credential forms | `src/pages/destinations/form.ts`, `src/pages/machines/actions.ts` | Embedded steps, not rewritten. |

**The steps**, in order. A step is *done* only when a record proves it:

| # | Step | Done when | Written with |
| --- | --- | --- | --- |
| 1 | Choose the service | one is chosen | read: `GET /v1/services` |
| 2 | Associate its environments | the service has at least one | cannot be done for an existing service (finding 18); the step explains this and links to registering a new service |
| 3 | Register a destination for each environment | every environment has an *enabled* binding | `POST /v1/destination-bindings` |
| 4 | Create a machine identity with a source | an active identity with a source exists | `POST /v1/machine-identities`, `PUT .../source` |
| 5 | Grant it reporting for exactly those environments | an active `deployment.observation.report` grant per environment | `POST .../grants` |
| 6 | Issue a scoped credential | an active, unexpired credential carries those grants | `POST .../credentials` (secret shown once) |
| 7 | Configure the pipeline to report | the first report arrived (Launchpad cannot see the pipeline's configuration) | none: instructions only |
| 8 | Confirm the first reported deployment | an observation exists for the service | read: `GET /v1/deployment-observations?service_id=` |

**Rules for the workflow.**

- It is resumable and stateless in the browser: progress is recomputed from the
  server's records on every visit, so a refresh, a second administrator or a
  different browser sees the same state. Nothing about progress is stored locally.
- Each step offers *only* its action and can be left and returned to. Steps that
  already hold records are shown as done, with a link to the record.
- The credential step shows the secret exactly as the credentials page does, and
  the next step does not start until the person says it is stored. Navigating away
  erases it; recovery is revoke and re-issue.
- Step 7 gives instructions, not a generator: the API has no endpoint that
  describes a reporter's configuration, and the console will not invent one. It
  would link to `platform/api/deployment-observations.md`.
- Step 8 states what it proves: Launchpad *received a report*. It says nothing
  about whether the deployment worked or about the pipeline's health.
- A step that Launchpad cannot perform or verify says so. "Registered" is never
  presented as "working".

**Open questions for the backend** (none block the design): a way to add an
environment to an existing service (finding 18); a read of a service's
destinations that members can use; per-grant last-report times, so step 5 can
show *which* environment has not reported yet; and a documented reporter
configuration shape that Launchpad can serve.

## Verifying

Local checks (from `web/console`): `npm ci && npm run check`.

Against a real control plane: `web/console/scripts/live-contract.sh` starts the
real server and PostgreSQL in containers, seeds seven observation scenarios,
releases, a provider connection, and a destination binding with a three-revision
history through the public API, and runs the opt-in contract test against it,
then removes everything it started.

The live suite also exercises the write bodies the pages send (service,
destination create/revise/stale revise/disable, provider create/update/disable,
machine identity, source, grant, credential issue/rotate/revoke) and walks the
release history through the server's keyset pagination. Its seeded data is
disposable, so it creates real records and leaves nothing behind.

Visual verification in a browser needs a signed-in session. This branch was
checked with a disposable stack (real `launchpad-platform` + PostgreSQL + a
mock OIDC provider on localhost) in admin and member sessions. A narrow viewport
could not be produced in the test browser; narrow layouts were checked by
constraining the page to 420px and applying the stylesheet's own narrow-screen
rules, which is an emulation, not a device.

## Backend contract follow-up

The additive [console context API handoff](../platform/api/console-context.md) and the [catalog read API](../platform/api/catalog-reads.md) addressed gaps 1, 2, 5, 6, 7 and 8; the console now uses them (increments 3 and 4). The findings numbered 9 onward, and 11 to 25 in particular, are the input to the next backend increment.
