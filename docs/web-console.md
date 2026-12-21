# Web console

> **v0.2, increment 1 (application shell and developer navigation).** The sidebar, the page layout, the compact
> deployment table, the shared evidence language and the dashboard building blocks described in
> [Application shell and navigation](#application-shell-and-navigation-v02) replace the v0.1 horizontal navigation. The rest
> of this document describes how the console is built and which endpoints it uses; where it still mentions the v0.1
> Catalog or Delivery pages, read the table in that section.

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
├── WORKSPACE
│   ├── Overview                 (admin)   #/overview            recent reports, the places to start
│   ├── Services                 (all)     #/services
│   │   ├── catalog list         #/services?q=
│   │   ├── register (admin)     #/services/new
│   │   ├── service detail       #/services/{service_id}         + record a release, source repositories (admin)
│   │   └── release detail       #/services/{service_id}/releases/{release_id}
│   ├── Deployments              (all)     #/deployments?state=&service_id=&...
│   │   └── detail + timeline    #/deployments/{observation_id}
│   └── Onboarding               (admin)   #/onboarding, #/onboarding/{service_id}?environment_id=&machine_id=
├── PLATFORM                     (admin)
│   ├── Destinations             #/destinations, /new, /{binding_id}, /{binding_id}/edit
│   ├── Providers                #/providers, /new, /{connection_id}/edit
│   └── Machine identities       #/machines, /new, /{machine_id}
└── ADMINISTRATION               (admin)
    ├── Projects                 #/projects
    ├── Environments             #/environments
    ├── Organization and access  #/organization       people, teams, invitations
    └── Experimental delivery configuration   #/experimental   validation-only requests, environment access grants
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

## Application shell and navigation (v0.2)

The v0.1 console had ten horizontal tabs, two generations of pages (Catalog and Delivery beside Services and
Destinations) and wide tables. The shell is now a top bar (organization, theme, session) and a **grouped sidebar**:
Workspace, Platform and Administration (above). Entries exist only for functionality that exists.

**Sidebar.** Links carry the router's addresses, so they open normally in a new tab; a plain click is handled in place.
On a desktop the sidebar collapses to an icon rail (the choice is remembered in `localStorage` under
`launchpad.console.nav`; icons get a tooltip and the labels stay available to assistive technology). On a screen up to
900 px wide it is an off-canvas **drawer** opened from a menu button: focus moves into it, Tab stays inside it, Escape,
the close button and the backdrop close it and return focus to the menu button, and the page behind it is `inert`.
Administrator-only entries are hidden for members and a group with no visible entry loses its heading. The server still
enforces access on every request. The behaviour is in `src/ui/shell.ts`, the markup in `index.html`, the layout in
`src/styles/shell.css`.

**Old addresses.** `#/catalog` now opens Services and `#/delivery` opens Environments, and the address bar is corrected
without adding a history entry. Everything else keeps its address.

**Where the v0.1 pages went.**

| v0.1 page and function | Now |
| --- | --- |
| Catalog: projects | **Administration, Projects** |
| Catalog: service list and registration | **Workspace, Services** (the Services page already did both; the older duplicate is no longer shown) |
| Catalog: record a release, source repositories | **Services**, on a service's page: **Record a release** and **Source repositories** open the same forms below it (administrators) |
| Delivery: environments | **Administration, Environments** |
| Delivery: environment access (request, approve, logs, secrets capabilities) | **Experimental delivery configuration** |
| Delivery and Catalog: validation-only deployment requests | **Experimental delivery configuration**, with a service picker. They are not part of observed mode. |
| Organization and access | **Administration, Organization and access** (unchanged) |

Nothing was removed from the server or from authorization. The older Catalog service list and register form are still in
the HTML only because `src/legacy/console.js` binds to them; no page shows them, and they go when that code is replaced.
The Catalog table's team, project and environment filters and its sorting are back on the Services page (see
[Operational overview and service pages](#operational-overview-and-service-pages-v02)).

**Experimental delivery configuration** keeps the experimental, validation-only request flow apart from normal deployment
observation. Its page says that Launchpad does not deploy, that nothing on it is part of observed mode, and that cloud
execution is disabled. Only this page uses an environment's approval policy and the request and approve capabilities;
observed-mode reporting uses machine identities and their grants. The backend routes and their authorization are unchanged.

### Deployment list

One fixed-width table that fits its column at normal widths, without horizontal scrolling: **Outcome**, **Service**
(with the environment beneath), **Release** (artifact, short digest and how it compares with registered releases),
**Destination** (one line), **Reporter** (the CI system and a short run ID), **Flags** and **Received**. Run IDs and
digests are shortened with the complete value on hover, on the deployment page and with a copy control there. Filters
and "Load more" are unchanged. When the content column is narrower than 900 px (the layout uses a container query, so it
depends on the room left by the sidebar, not on the screen) each row becomes a card that keeps every column, with a label
on each value; the table's ARIA roles are set explicitly so assistive technology still announces a table.

### Evidence language

One vocabulary for where a value comes from, in `src/ui/evidence.ts`, used by the list, the detail page and the overview:

| Marker | Means |
| --- | --- |
| **Reporter** | who sent the reports (an authenticated machine identity); not proof the content is true |
| **Reported** | a claim from the external pipeline, stored as received |
| **Derived** | computed by Launchpad from its own records; the destination is not inspected |
| **Registered** | configuration an administrator registered; not checked against infrastructure |
| **Verified** | confirmed by Launchpad against the real destination. In v0.1 and v0.2 increment 1 there is nothing here. |
| **Authorization: Not evaluated** | Launchpad did not authorize or approve the deployment and has not assessed whether it was authorized |
| **Matched / Unmatched / Ambiguous / ...** | how a reported release compares with registered releases; an unmatched release is never created from a claim |
| **Stale**, **Disputed** | an unfinished run with no report for 24 hours (unknown, not failed); reports that disagree (no verdict is chosen) |

The explanation is shown once per page, behind a "Key to the markers" disclosure on the list and a "What this means"
disclosure in each evidence panel, instead of in every panel and row. An outcome pill is read out as "Reported
outcome: Succeeded", and no row or panel presents a reported success as verified runtime health.

### Dashboard building blocks

`src/ui/dashboard.ts` provides `metricCard` and `metricGrid`, `statusSummary` (a proportional bar whose legend, with counts
and shares, is the accessible content), `chartFrame` (a figure whose text alternative is required), `activityList`,
`dashPanel` and `loadPanel` (loading, empty and error-with-retry states, and cancellation). They fetch nothing and take
no invented values. `src/ui/operational.ts` adds what the operational summaries need: `outcomeSegments` and
`correlationSegments`, `share` (a dash, never 0% or 100%, for a zero denominator, and rounded down), `rangeTabs`,
`dailyChart` (an SVG bar chart whose numbers are also a table), `barList` and `summaryProblem`. Bars are sized with SVG
attributes, not inline styles, because the content security policy forbids inline styles. Test fixtures are labelled as
demonstration data and live only under `test/`.

## Operational overview and service pages (v0.2)

The Overview and the Services pages now read the server's own summaries instead of computing anything in the browser.
The API is [`platform/api/operational-summaries.md`](../platform/api/operational-summaries.md).

**Overview** (`#/overview`, `src/pages/overview/index.ts`) calls `GET /v1/dashboard/summary?range=24h|7d|30d` once. The
range is in the address (`#/overview?range=30d`; 7d is the default and is left out). It shows:

- the **catalog** numbers, which are not windowed: visible services, associated environments, registered destinations
  (disabled ones included) and services that have never reported;
- the **window** numbers: reports received, reported succeeded, reported failed and in progress;
- **Needs attention**, with counts and links for failed, disputed, rolled back, refused, stale and unmatched reports and for
  services that never reported, and a clear "nothing needs attention" state;
- the ten **most recent reports**, **reported outcomes** (all eight, summing to the total), **release correlation**
  (matched and the four ways of not matching), **activity by day** (UTC days, explicit zero days, with a table), and
  **reporting systems** and **destination types**.

Counting follows the backend: one count per immutable observation run, by when Launchpad first received it, at the run's
current outcome. **Stale is a subset of in-progress**, so it is shown as a note on In progress and never added again.
Every number is labelled as reports; the page never says uptime, availability or health, and a share of "reported
succeeded" says it is a claim. **Drill-downs reproduce the window exactly.** Every link from the Overview to Deployments carries
`since=<window start>` (inclusive) and `until=<window end>` (exclusive), the server's own first-receipt bounds. "Did not match a
registered release" uses `release_match=not_matched`, the aggregate (never the single `unmatched` category, which is shown
as a part of it); the destination-type breakdown links with `destination_type=` (what the report said, not the registered
destination); each non-empty day in the daily table links to that UTC day clamped to the window, so the first and last
(partial) days are exact. The Deployments filter form has fields for all of these, and applying the form leaves a time the
person did not touch exactly as it was (the inputs show minutes; a window has seconds). Late events can still change a run's
outcome after the dashboard was read, so a count and the list behind it can differ by what arrived since.

**Members** now get the Overview. `GET /v1/dashboard/summary` is authorization-aware (an administrator sees every
authorized service, a member their teams' services), so the page asks the same question of everyone and requests no
administrator-only endpoint. The old organization counts and the administration shortcuts, which come from administrator
endpoints, are hidden for members. States handled: no visible services (an empty state that differs for administrators and
members), a window with no reports (zeros and "No reports in this window", not fake outcomes), 403 (the account has no
active membership: no retry), 503 `operational_summary_unavailable` (the installation's storage does not implement summaries:
the rest of the console still works), and any other failure with a retry.

**Services** (`#/services`, `src/pages/services/list.ts`) reads `GET /v1/service-summaries` one bounded page (25) at a time and
shows, per service: owner (team and project), environments with their current destination type, the latest registered
release, the latest reported deployment (outcome, environment, time) or a **Never reported** marker, and the counts for the
range.

*The server does the work.* Search (a literal substring of name or slug), owning team, project (or "No project"), environment
and reporting (`ever` or `never`, all-time and independent of the range), and the nine documented sort orders, are sent to
the server, which applies them to the whole visible catalog **before** paging and returns the **exact total**. The page shows
"Showing 25 of 87 services", or "12 matching services" when filtered, and a **Show more services** button that follows the
server's cursor to the end: there is no page limit of the console's own. The cursor is opaque. It is sent back unchanged, never
read, and is only valid for the query that produced it, so changing a filter, the sort or the range always starts again from the
first page (an old cursor would be refused with 400). If the next page fails, what was loaded stays and the failure sits in the
footer with a retry; if the server no longer accepts the cursor, the page says the catalog changed and offers **Reload the
list**. Several quick changes cannot interleave: an answer to an older query is ignored. An empty catalog is shown as such, not
as a filter that matched nothing, and a filter value from the address that the console does not know stays visible, marked "from
the address", with the server's empty answer.

*Address and history.* The filters, sort (`sort=failed_desc`) and range are in the address. Typing in the search box waits for
a pause, replaces one history entry, and Enter searches at once; choosing a filter, a sort or a range adds an entry, so **Back**
and **Forward** step through them and redraw the list from the address. The controls update in place, so keyboard focus stays
where it was. Addresses the earlier console wrote (`reporting=reported`, `sort=received`) still work.

**Service detail** (`#/services/{id}`) adds, above the existing Details, Manage, Releases, Deployments and Destinations
sections:

- **At a glance**: who owns it, where it is expected to deploy, the latest registered release, the latest reported
  deployment and its outcome, whether it ever reported, and the counts for the last 7 days;
- **Environments**: one card per associated environment with the *expected destination* (registered configuration:
  type, revision, enabled) and the *latest reported deployment* (outcome, reporter, how it compared with registered
  releases, and which destination revision it was reported against) kept apart, plus links to the environment's reports, the
  latest report, the reported release and, for administrators, the destination settings or registering one.

Both read one `GET /v1/service-summaries?service_id=` request, so the page does not page the catalog. The same request carries
the service's **capabilities**, which decide which controls exist (next section). If it fails, only those
two blocks show an error with a retry. Nothing is labelled "currently running": registered means Launchpad was told it
exists, reported means a CI/CD system said it deployed, and neither is checked against the running system. Service
management, repository configuration and onboarding actions keep working as before, now offered by capability.

### What a person may do with a service: capabilities, not roles

Each service in `GET /v1/service-summaries` carries six booleans the server evaluated from the same snapshot as the summary.
The console shows a control only when its boolean is true, and **never infers one from the organization role**:

| Control | Capability |
| --- | --- |
| Rename (Manage this service) | `rename` |
| Associate an environment | `associate_environment` |
| Link, verify and unlink repositories | `manage_repository_associations` |
| Route a repository through a provider connection | `manage_repository_provider_connection` |
| Record a release | `register_release` |
| Onboard into observed mode; register or open a destination | `manage_trusted_destinations` |

An administrator gets all six, an owner or developer of the owning team gets rename, repositories and releases, and a viewer gets
none. A visible action can still be refused if a permission or the service changed after the page was read, and the server's answer
is shown as what it is (a refused unlink, a stale revision) without retrying. If the projection cannot be read, no management control is
offered and the page says what could not be determined, even for an administrator.

### Source repositories

A service page has a **Source repositories** section (it replaces the v0.1 panel, which spoke only of GitHub). Each link shows its
address (as text: the console never navigates to an address a person typed), source directory, **routing** (the original GitHub
routing, or the connection it is routed through and that connection's base URL), and **verification** (when, by which provider,
default branch). Administrators can route a link through a provider connection (only enabled connections that can verify sources are
offered; the API has no call that removes an assignment, so the confirmation says so). **Verify** asks the link's provider to confirm
the repository, its default branch and the source directory. The result is shown as exactly that: it says nothing about builds or
deployments, and "registered" or "assigned" never reads as "tested". Failures are explained for the provider the link uses (see below).

**A linked repository changes how releases are registered.** The server refuses a release that sends only a bare commit for a service that has linked repositories (`invalid_release_sources`): it must name each link as a source. The section and the reporter instructions say so; the reporter's target file takes the link's ID as `service_repository_id`.

## Source-control providers: GitHub, Forgejo and Gitea

`Providers` registers **provider connections**. GitHub is unchanged. **Forgejo** and **Gitea** connections
([`platform/providers/SELF_HOSTED_SCM.md`](../platform/providers/SELF_HOSTED_SCM.md)) hold exactly two things:

- the **installation base URL**: the root of the installation, not its API address; HTTPS, a lowercase host, an optional port and an
  optional clean subpath, with no trailing slash, query, fragment or user information. The form checks it by the server's own rule
  and explains each mistake; repositories must be linked with that same origin and path;
- an **access token reference**: `env:NAME`, the name of an environment variable of the Launchpad process. Files are not supported
  for these providers, and **the token itself is never requested, accepted or shown**: a pasted token is refused as "not a
  reference", and a saved reference is never displayed or kept by this console (the administrator API returns it; the console
  discards it on read).

The provider of an existing connection cannot be changed. Register **one connection per installation**; the form warns when another
connection of the same kind already uses the address, and the list is grouped by kind with each address visible.

Saving checks form only. A connection that passes still verifies nothing until the **operator** has: set the token in the process
environment, pinned the connection's exact base URL in the credential allowlist, added any private certificate authority to the
process's trust store (`SSL_CERT_FILE` / `SSL_CERT_DIR`; verification cannot be turned off), and restarted Launchpad. The form and
every self-hosted card carry that checklist, with the allowlist entry as copyable text (identifiers only, no secret; the reference is a
placeholder because the console deliberately never keeps a saved reference). The console cannot see any of it, so it does not claim a connection works: the
list says so, and the result of **Verify** on a link is the only evidence. With the setup missing, verification answers "not
configured" and the page names what the operator must do. Other answers are explained in provider terms: an address outside the
installation's base URL, a repository the token cannot read (`read:repository`), a server that cannot be reached or whose certificate
is not trusted (private CA, restart).

### API gaps and limits

- **No way to unassign a link's provider connection**: only to replace it. The console says so before assigning.
- **No per-connection view of links**: a connection page cannot list the repositories routed through it, because the API has no
  such query. Routing is shown on each service.
- **No visibility into operator setup** (token present, allowlist, trust store): it is described, never inspected.
- **Cursors are not a frozen snapshot**: renames, new reports and window expiry can move a service between pages; reload to reconcile.
- **Sorts that need history** (`last_received`, `failed`) are the server's cost to compute; the console only asks for them.

### API gaps found

Resolved since increment 2: server-side service filters and sorting with an exact total, the `release_match` and `destination_type`
observation filters, an `until` bound, and per-service capabilities. Still open:

- **No per-day or per-environment trend** in the service summary: the daily chart is organization-wide only.
- **Counts and lists can drift**: a report that arrives after the dashboard was read can change a run's outcome, or appear in a
  list a count did not include.
- **The catalog is not a frozen snapshot** across pages (see above).

## Reporting diagnostics (v0.2)

The reporting diagnostic answers one question for an administrator: *what do Launchpad's records say about this machine
identity reporting for this service and environment?* It reads `GET /v1/machine-identities/{id}/reporting-diagnostics`
([API](../platform/api/reporting-diagnostics.md)), which is read-only and administrator-only. The component is
`src/ui/diagnostics.ts` and it is used in two places: the guided onboarding and the machine identity page.

**Two parts that are never mixed.**

- **Current configuration** (marked *registered*): the persisted records at one instant. Service and environment
  association; the registered destination and whether it is enabled; the machine identity's status; its registered source;
  the release-registration grant; the observation-reporting grant; credential scope coverage (how many active credentials
  cover reporting, how many cover releases, how many cover both in *one* credential); and credential lifecycle (active,
  expired, revoked, eligible to authenticate). Each row is marked OK, Fix or Note with a word, not only a colour.
- **Historical reporting evidence** (marked *reported*): the latest accepted report from this identity for this exact
  service and environment, read from the identity's whole history rather than a window of recent reports; the release
  correlation and destination reference as they were when it arrived, with the current destination revision beside them
  when it differs; and the identity's last authentication and last accepted report anywhere. A later change to a grant or
  a destination does not rewrite it, and the section says so.

**What it does not claim.** "Complete" means the stored configuration satisfies a single-credential release-and-report
workflow. It does not mean the pipeline is healthy, connected, reachable or verified, and the wording never says so.
Launchpad cannot see which secret is installed in a pipeline, whether the runner can reach it, whether a request was
refused, or why a report did not arrive; the component states this, and does not guess a cause from a report that is
unmatched or missing. Observation-only and split-credential setups can be intentional, so a configuration that is not the
single-credential workflow is guidance, not a failure.

**Guidance.** Each issue code has a title, an explanation and links to existing pages; nothing is created, granted, issued,
rotated or changed from the diagnostic. The notable cases:

| Situation | What the page says |
| --- | --- |
| Missing grant | Which grant, and what follows: without the release grant, releases cannot be registered and reports show as unmatched. |
| Revoked grant | Different from "never granted". Adding it again does not restore the credentials that carried the old one. |
| Credential lacks a scope | A credential holds only the grants it was issued with. Adding a grant later, or rotating, does not extend it: issue a new credential, update the pipeline's secret, then revoke the old one. |
| Separate credentials per scope | A note, not a failure: fine if the pipeline uses one credential for releases and another for reports; the reviewed wrapper uses one for both. |
| Expired or revoked credentials | Counts and per-credential state, and that a new credential is needed. |
| Disabled identity | It cannot be re-enabled: create a new identity. |
| Missing or disabled destination | Links to register one, or to revise it. |

**Onboarding.** The workflow replaced its newest-25-reports search with the diagnostics. Once an identity and an
environment are settled it reads the diagnostics for exactly that pair (again after every change, and every ten seconds
while it waits for the first report). The last two steps are done only when the identity's own history shows an accepted
report; if it has never reported but another identity has, the page says so and links to that report, using one exact
request for the pair's newest report. A failed read is shown as unknown, never as "nothing reported". Onboarding is called
**complete only when a report has arrived and the stored configuration is complete**: a report from a half-configured
setup (for example, no release grant) shows a warning with the open items instead. A **Configuration check** section shows
the full diagnostic. Resumability and the one-time secret panel are unchanged.

**Machine identity page.** Administrators get a *Reporting diagnostics* section with a service picker and an environment
picker filled from data they can already read (the visible services and their associated environments). With nothing in the
address it suggests the first environment the identity holds an active reporting grant for. The choice is in the address
(`#/machines/{id}?service_id=&environment_id=`). Credentials show state, the grants each carries, and expiry ("Expires in 5
days" in a warning colour inside 14 days). Record IDs are short in lists with the full value as a tooltip and on copy; the
identity's own page keeps the full ID. Credential metadata is unchanged: no secret, verifier or reference.

**Reporting instructions.** The reporter configuration was checked against `platform/reporting/README.md` and
`examples/reporting`. What changed: the release grant is "recommended", not "optional" (the wrapper registers a release
before it reports, and without the grant that registration is refused and the report is recorded as unmatched); the check
command (`launchpad-report identity`) is described as authenticating and showing the registered source without testing any
grant; and a **Prerequisite checks and troubleshooting** disclosure was added for the CI system the identity is registered
for, with the reporter's exit statuses (64, 65, 73, 75, 77, 130) and Woodpecker and GitHub Actions specifics (secret
visibility, variables versus secrets, forks, run keys on restart, the source instance). It claims nothing about the
installed credential.

**Not covered.** An expired credential cannot be seeded in the demonstration installation (the API accepts only a future
expiry), so expiry is covered by unit tests. The diagnostic lists one page of up to 100 credentials and says when more
exist; the counts always cover all of them.

## External pipelines, service workspace and accessibility (v0.2)

### Pipeline references

A report can carry `reported.run.reference` ([API](../platform/api/deployment-observations.md#external-pipeline-navigation-v02)):
repository, run number, optional workflow, label and link. The console shows it wherever a deployment appears and the data is
available:

- **Deployment list and a service's deployment table**: the pipeline's name (its label, or `repository #number`), then workflow and
  attempt, the reporting system, and an explicit link whose text names the host (`Open on ci.example.test ↗`). The complete opaque
  run ID is the tooltip of the name.
- **Deployment detail**: every field (pipeline, repository, run number, workflow, attempt, job, link), the complete opaque run ID
  with a copy control, and a plain statement of what none of it proves.
- **Overview recent activity and a service's environment cards**: the summary APIs do not carry the reference, so the console
  reads the same runs once (one bounded list for the Overview window, at most one read per environment on a service page) and adds
  the pipeline to the rows it finds. A row it does not find, or a read that fails, simply shows no pipeline and never an error.
- **Reports without a reference** (anything reported before the field existed, and pipelines that do not send it) look exactly as
  they did, and the detail page says the report carries none.

Everything about a pipeline is **reported evidence**. The console never fetches, previews, embeds or navigates to the address on
its own, and it does not say a run exists, succeeded or is running. A link is offered only when the address is HTTPS, has no
credentials, query, fragment, escapes, dot or empty segments or non-default port, **and is on exactly the host the reporting
system was registered with** (`identity.source.instance`). Anything else, including an address on another host, is shown as
text with the reason and never as a link. The anchor opens a new tab with `noopener noreferrer`, and its accessible name says it
leaves for an external site. Labels are text, never markup. The run number is display metadata and is never used to infer
identity: a run's identity is its run ID plus its attempt, so a retry is a separate observation with its own outcome.

### Service page as a workspace

The sections follow the day-to-day order: at a glance, environments, deployments, releases, source repositories, destinations,
then details and management. A row of buttons under the title (**On this page**) moves the reader and keyboard focus to a section
(buttons, because the address is the router's); each section heading takes focus without becoming a tab stop. Environment cards
carry the latest reported deployment with its pipeline, the expected destination and the correlation, side by side but labelled
apart; an account that may manage destinations also gets **Reporting setup and checks**, which opens the guided onboarding
(whose configuration check is the diagnostic) for that environment. Repeated disclaimers were reduced to one short statement per
region.

### Accessibility and browsers

Checked with axe-core on 107 pages (every README and review screenshot: administrator, developer and viewer, light and dark,
desktop, tablet and 390 px) and for horizontal overflow; the run is `demo.sh audit --axe path/to/axe.min.js` and adds nothing to
the repository. What it found and what changed:

| Finding | Change |
| --- | --- |
| Colour contrast on secondary text in 101 pages (336 elements): the "faint" and "muted" tokens, the eyebrow and the footer were 2.4 to 4.4 : 1 | Tokens darkened (light) and lightened (dark) to at least 4.5 : 1 on every page and card surface, with a test that computes it |
| Heading levels skipped (Providers cards, Destinations, the allowlist entry) | Levels corrected |
| Empty table headers in the older administrator tables | Action columns are named "Actions" for assistive technology |
| A table that scrolls sideways could not be reached by keyboard | A table wider than its container becomes a focusable, named region while it overflows, and is released when it fits |
| After **Show more** the pressed button was replaced and focus was lost | Focus moves to the first new row (services and deployments) |
| The browser asked for `/favicon.ico` and got a 404 | The page declares an inline icon (the CSP allows `data:` images) |

Firefox 161 and Chromium were driven through the same walkthrough (25 checks: roles, filters and history, pipeline links, the service
workspace, providers, the narrow layout and the drawer with its focus handling, dark mode, axe), and both pass. **WebKit was not
exercised**: the only WebKit build available needs system libraries this machine does not have, and no WebKit-based browser is
installed. It is the one engine not covered, and there was no screen-reader testing and no real phone.

## Route inventory and API mapping

| Screen / route | Endpoints used | Who | Status |
| --- | --- | --- | --- |
| Sign in | `GET /auth/session`, redirect to `/auth/login?return_to=` | anyone | done |
| Sign out | existing logout control | signed in | done (legacy) |
| Accept invitation | `POST /v1/invitations/accept` | unlinked | done; now re-detects role afterwards |
| Deployments list | `GET /v1/deployment-observations` (+ filters, `next_after`), `GET /v1/services` | member, admin | **done** |
| Deployment detail | `GET /v1/deployment-observations/{id}` (including the optional `reported.run.reference`) | member, admin | **done** |
| Event timeline | `GET /v1/deployment-observations/{id}/events` | member, admin | **done** |
| Console context | `GET /v1/me`, `GET /v1/environment-metadata` | member, admin | **done** (increment 3); replaces the `/v1/users` probe and the administrator-only environment list |
| Overview, people, teams, invitations | `/v1/users`, `/v1/invitations`, `/v1/teams`, `/v1/projects` | admin | existing, unchanged |
| Service registration, projects, releases, bindings, environments | `/v1/services`, `/v1/projects`, `/v1/environments`, `/v1/destination-bindings`, `/v1/services/{id}/releases` | admin | existing legacy forms, unchanged |
| Overview | `GET /v1/dashboard/summary?range=` | member, admin (the server scopes the numbers) | **done** (v0.2 increment 2) |
| Service catalog list | `GET /v1/service-summaries?range=&limit=25&after=&search=&team_id=&project_id=&environment_id=&reporting=&sort=` (server-side filter, sort, page and total), `GET /v1/catalog-metadata` for team and project names | member, admin | **done** (v0.2 increments 2 and 4) |
| Repository links | `GET/POST /v1/services/{id}/repositories`, `DELETE .../{linkId}`, `POST .../{linkId}/verify`, `PUT .../{linkId}/provider-connection` (administrator) | by service capability | **done** (increment 4) |
| Service detail | `GET /v1/services/{id}`, `GET /v1/service-summaries?service_id=` (also the capabilities) | member, admin | **done**; 404 for a missing and a hidden service alike |
| Rename a service | `PUT /v1/services/{id}` with `expected_revision` and `name` | offered to administrators, and to members with a note (the console cannot tell a team developer from a viewer); the server decides | **done** (increment 6) |
| Associate an environment | `POST /v1/services/{id}/environments` with `expected_revision` and `environment_id` | administrators only | **done**, on the service page and in onboarding step 2. There is no removal control |
| Service destinations | `GET /v1/services/{id}/destination-bindings` (reduced: type, state, revision, workload labels) | member, admin | **done** (increment 5); the same labels for both roles |
| Registered destination at an observation's revision | `GET /v1/services/{id}/destination-bindings/{bindingId}/revisions/{revision}`, using only the observation's own `derived.service_id` and `derived.binding.reference` | member, admin | **done** (increment 5); never the current revision |
| Release history | `GET /v1/services/{id}/releases?limit=25&after=` (server keyset pagination; the cursor is followed unchanged and only while non-null) | anyone who can view the service | **done** |
| Release detail and artifacts | `GET /v1/services/{id}/releases/{releaseId}` | anyone who can view the service | **done** |
| Release ↔ deployment links | `GET /v1/deployment-observations?release_id=&service_id=`; `derived.release.id` on each observation | member, admin | **done** |
| Destination inventory | `GET /v1/destination-bindings?limit=&after=` plus `service_id`, `environment_id`, `enabled` filters applied by the server | admin only | **done**; keyset-paged |
| Guided onboarding | reads: `GET /v1/services/{id}`, `/v1/destination-bindings?service_id=`, `/v1/machine-identities` with each `/{id}/grants` and `/{id}/credentials`, `/v1/machine-identities/{id}/reporting-diagnostics` for the chosen identity and environment (and `/v1/deployment-observations?service_id=&environment_id=&limit=1` only when that identity has never reported, to see whether another has); writes: the existing destination, identity, source, grant and credential routes | admin only | **done** (increment 5) |
| Service ↔ environment ↔ destination | `GET /v1/services/{id}` (associated environments) beside `GET /v1/services/{id}/destination-bindings` | member, admin | **done**: on the service page, one row per associated environment |
| Destination detail and history | `GET /v1/destination-bindings/{id}`, `/revisions?limit&after_revision` | admin only | **done**; revisions oldest first, "changes" computed client-side |
| Provider connections | `GET /v1/provider-connections` | admin only | **done**; references reduced to slot and kind |
| Machine identity reporting | `GET /v1/machine-identities` (`last_used_at`, `last_reported_at`), `/{id}/grants`, `/{id}/credentials` | admin only | **done**; metadata only |
| Reporting diagnostics | `GET /v1/machine-identities/{id}/reporting-diagnostics?service_id=&environment_id=&limit=100` | admin only | **done** (v0.2 increment 3); on the machine page and in onboarding |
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
4. **Independent checks** show the latest [Argo CD result](argo-evidence.md)
   and any earlier confirmation when the latest check is inconclusive or
   different. A legacy report explains why exact verification is unavailable.

Every page states that deployments were observed, not executed, and that
authorization was not evaluated, once and briefly: the one-line banner, the
markers described under [Evidence language](#evidence-language), and a
disclosure for the long explanation, rather than a paragraph in every panel.
Timelines show the reporter's clock and Launchpad's receipt time separately.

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

### Status of the increment 3 findings after PR #102

11. **Resolved for reading**: `GET /v1/services/{id}/destination-bindings` and the exact-revision read give anyone who can view a service its registered destinations as workload labels (the account, cluster and bucket are withheld). Management is still administrator-only, which is why onboarding is too.
12. **Resolved**: the administrator inventory has keyset pagination. The console always sends `limit` and follows `next_after` with the same filters.
13. **Resolved for the service page**: the per-service read replaces the join with the full inventory. The inventory page no longer lists "environments without a destination", because with pages that would be a guess; it appears on each service's page and in onboarding.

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

### Found in increment 5 (guided onboarding)

26. **An existing service still cannot gain an environment.** The onboarding
    workflow stops at step 2 for a service with no environments and says so, in
    one isolated component (`environment-limitation.ts`). A separate backend
    workstream is expected to provide the contract; when it lands, that component
    is the only thing replaced.
27. **Progress needs N+1 reads.** To find which identity already reports for a
    service and environment, the workflow reads the identity list and then each
    identity's grants (and credentials, for those with a grant for the service).
    A "machine identities with a grant for service X" read would replace that.
    It reads at most 100 identities and says so.
28. **Nothing serves a reporter configuration.** The target file and CI snippet are
    assembled in the console from documented contracts (`platform/reporting`,
    `examples/reporting`) and the destination's full locator. The artifact
    locators in the target file are placeholders only the pipeline owner can fill.
    A server-described reporter configuration would remove the duplication.
29. **A lost secret cannot be detected.** If the page is closed before the secret
    is copied, the credential exists but nobody holds it, and no API says whether
    a secret was ever retrieved. The workflow then shows the credential as issued
    and points to rotate or revoke.
30. **The full locator is administrator-only**, and the reporter header needs it,
    so only administrators can generate the configuration even though members can
    now see the labels.
31. **Providers' "used by" has no server filter.** `execution_connection_id` is not
    a filter on the inventory, so that page reads every page, up to a limit, and
    says when it stopped early.
32. **The observation list has no "first report" read.** The workflow asks for the
    newest report for the service and environment (`limit=1`), which proves one
    exists but is not literally the first.

### Found in increment 6 (service lifecycle and completion)

Non-blocking; candidates for v0.2. The Go code was not changed.

33. **The console cannot tell whether the caller may rename a service.** Only team owners can list team members, so a developer cannot learn their own role, and a viewer looks the same. Members are therefore offered the rename with an honest note and the server decides. A `can_manage` flag on the service detail (or the caller's team roles in `/v1/me`) would let the console show the control only to those it works for.
34. **A run records the identity that reported it, but not the credential.** Completion is tied to the chosen identity through the run; the credential is read from the run's events, and the page says "not established" when they cannot be read or are not among the identity's credentials listed.
35. **There is no way to remove an environment from a service**, by design in this release (the lifecycle handoff). No control exists. The historical consumers (destinations, scoped grants, runs) are why it needs its own lifecycle.
36. **No reviewed ECS reporting example exists.** The ECS guidance is labelled as going beyond `examples/reporting`. A reviewed template, or a supported reporter for ECS, would remove the qualification.
37. **Progress and the poll read the newest 25 reports** for the service and environment, so a matching report older than that, behind more than 25 reports from other identities, would not be seen until it is. The completion cannot say "first" in the strict sense.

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
- **A stale edit never overwrites.** Service rename and association send the revision they read; a 409 saves nothing, shows the current state and keeps the draft.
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
- Whether a team developer can rename a service is unknown to the console (finding 33); it was verified for an administrator and for a member who is refused.
- Keyboard and screen-reader behavior of the new disclosures and dialogs is covered by semantics and focus tests, and a keyboard walkthrough in the previous increments, not by assistive-technology testing.
- The generated CI snippets are adapted from the reviewed templates and checked by tests for content and shape only: they have not been run in a real GitHub Actions, Woodpecker or Jenkins pipeline.
- The ECS example has no template in `examples/reporting`; it reuses the Kubernetes shape with an OCI artifact and `./ci/deploy-ecs` as the placeholder deployment command.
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
4. **Done (PR #103)**: the scoped catalog reads and keyset pagination from
   PR #99, and administrative management on the existing write APIs: services,
   destinations, provider connections, machine identities, grants and
   credentials, with confirmations and one-time secret display.
5. **Done (PR #105)**: the service-scoped destination reads and the exact-revision
   read from PR #102, the paginated destination inventory, destination forms for
   all three destination types, and the guided onboarding workflow with reporter
   configuration.
6. **This increment (the last planned before v0.1 evaluation)**: the service
   lifecycle contract (rename, environment association, revisions), association
   inside onboarding, completion tied to the reporting identity, corrected
   reporter guidance, and a polish pass (page titles, focus, a skip link, common
   tasks on the overview, pointers between older and newer pages).
7. After v0.1 evaluation: port the remaining legacy admin forms (teams, projects, environments,
   invitations, deployment requests) to typed modules and retire `src/legacy`.
8. Revisit a UI framework if forms outgrow the helper.

## Guided onboarding into observed mode

**Goal.** Take a service that already exists in Launchpad, for one environment, to
the point where Launchpad receives its CI/CD system's deployment reports and the
administrator sees the first one arrive. "Observed mode" means Launchpad records
and correlates what the pipeline reports. It never runs, approves or verifies the
deployment, and the existing deployment keeps working exactly as it does.

**Where.** `#/onboarding` (choose a service) and `#/onboarding/{serviceId}`, also
linked from the services list and each service's page. Administrators only: every
write behind it is administrator-only on the server, so a member gets an
explanation and no request is made.

**The steps.** A step is *done* only when a persisted record proves it, so the
workflow is the checklist `onboardingProgress()` computes from what the server
returns, drawn as a stepper plus one panel per step:

| # | Step | Done when | What the panel offers |
| --- | --- | --- | --- |
| 1 | Service | the route names one | link to the service; `#/onboarding` chooses, or registers a new one |
| 2 | Environment | one of the service's own environments is chosen (recorded in the address) | a selector. A single environment is chosen automatically. **A service with none is blocked** with an explanation (finding 26) |
| 3 | Destination | an *enabled* destination exists for the pair | the destination form for ECS, Kubernetes or S3, or the existing one shown. A disabled one links to revise |
| 4 | Machine identity | an active identity with a source is chosen, or the one that already reports for the pair is unambiguous | a selector of existing identities, a form to create one with its CI source, or the source form for one that lacks it |
| 5 | Grants | an active report grant for exactly this service and environment | adds only the missing grants: the report grant and the optional release grant |
| 6 | Credential | an active, unexpired credential carries the report grant | the issue form, or the existing credentials listed. The secret is shown once |
| 7 | Reporter configuration | the first report arrived (Launchpad cannot see the pipeline) | copyable, non-secret configuration |
| 8 | First report | a report exists for this service and environment | "Check now", and an automatic check every ten seconds while open |

**Resuming and avoiding duplicates.**

- Nothing about progress is stored in the browser. The chosen environment and
  identity live in the address; everything else is read from the server on every
  visit, so a reload, a second administrator or another browser lands on the same
  step.
- Opening the page never writes. Each step creates only what its records show is
  missing: a destination that exists is reused, an existing identity can be chosen
  instead of created, an identity that already reports for the pair is picked up
  automatically (when it is the only one), only missing grants are added, and a
  credential is not issued while an active one already carries the grant.
- A name that matches an existing identity is refused client-side, because the
  server does not require unique names and a second identity is almost always a
  retry.
- **A failed read never looks like an empty one.** If the service, its
  destinations or the identity list cannot be read, the page shows an error and no
  creation form. If one identity's grants or credentials cannot be read, nothing is
  created for that identity until a reload succeeds.
- **Partial failures are recoverable.** If the identity is created but its source
  is not, the new identity is selected and asks only for its source; the message
  says not to create another. If the first grant succeeds and the second fails, the
  page reloads and a retry adds only the missing one. A duplicate destination is
  refused by the server (409) and "Reload progress" adopts the existing one.

**Associating an environment (step 2, increment 6).** For a service with no environment the step is no longer blocked: it offers the same association form as the service page, with the same confirmation, and a service that has environments offers "Associate another environment". The form sends the service's revision. If it is stale, nothing is saved, the service is read again and the message says so (a stale revision is refused even when the environment is already there, and the console never retries on the person's behalf). After success the directory and the onboarding records are re-read and the new environment is chosen. If no environment exists in the organization, the step says to create one in Delivery.

**What completion establishes (increment 6).** A run records its service, its environment and the machine identity that reported it, so completion requires a report for this service and environment **from the chosen identity**. A report from a different identity leaves step 8 open and is called out ("does not show that this identity's credential works"). Which credential sent it is an event-level fact: the page reads the run's events and says either that every event used a credential of this identity, that some did, or that it is not established. It never says more. The check, and the ten-second poll, read the newest 25 reports for the pair. A report is still receipt, not success.

**Reporter guidance and ECS (increment 6).** Step 7 now lists prerequisites (a reviewed `launchpad-report`, `prepare.py` and `observe.py` copied from `examples/reporting` into the pipeline's repository, because the paths are relative to the checkout and Launchpad does not serve them, and the existing deployment steps unchanged). ECS is a supported destination type but has no reviewed example, so its output is labelled as going beyond them: the template shape is reused, `./ci/deploy-ecs` is a placeholder for the person's own step, `launchpad-release` (which executes deployments) must not be used, the digest must be the one the task definition runs, and nothing has been checked against ECS.

**Reporter configuration (step 7).** Generated from the destination's type, the
service and environment IDs, the pinned binding revision and the identity's
registered source. It follows `platform/reporting/README.md` and
`examples/reporting`:

- a target file (`ci/launchpad-target.json`) in the shape `prepare.py` reads, with
  an OCI-image artifact for Kubernetes and ECS or a static-bundle artifact for S3.
  The artifact locators are `REPLACE_` placeholders and the page lists them;
- a CI step for the identity's registered system (GitHub Actions, Woodpecker,
  Jenkins, or plain shell), built around the real `prepare.py` and `observe.py`
  wrapper and the pipeline's own deployment command;
- the two variables, with `LAUNCHPAD_MACHINE_CREDENTIAL` shown as "set in the CI
  secret store" and no value; and `launchpad-report identity` as the check to run
  before relying on any of it.

The generator takes no credential argument, so no credential can appear in any
generated text, and there is no download: only copy buttons. The credential's
secret is never written to storage, the address, history, the title or the console.

**Reporting never has to block a deployment.** The wrapper reports around the
deployment command and returns that command's own exit status. If reporting cannot
be prepared it unsets the credential and runs the deployment as before. If
Launchpad is unreachable or refuses the credential, the deployment still runs, and
a missing report means incomplete history, not a failed deployment. The page says
this in step 7.

**Destination types.** The destination forms (standalone and in onboarding) now
support all three types the server accepts, with each type's own locator fields and
checks that mirror `platform/destinations/validate.go`: ECS (account, region,
cluster, service), Kubernetes (cluster ID, namespace, workload kind and name) and S3
(account, region, bucket, prefix, where empty is the bucket root and is called out
as broader).

**Registered versus verified.** Destination information is labelled registered
configuration everywhere it appears. The service page and the observation page show
only the server's reduced workload labels, which are not the exact locator, and say
that Launchpad has not verified the infrastructure. An observation page shows the
registered destination **at the exact revision the report referenced**, from the
exact-revision read. It never asks for the current destination, never lists the
service's destinations, and when the exact revision cannot be read says so instead
of substituting anything. A report that referenced no binding makes no destination
request.

**Tested scenarios** (`test/onboarding-workflow.test.ts`, against a fake backend
that keeps state, and the live suite against a real server): from nothing; each
destination type; reuse of an existing destination, identity, grants and
credential; a disabled destination; a name clash; interruption between identity and
source and between two grants; a duplicate destination created meanwhile; failed
reads at every critical record; an unreadable identity; the secret hold and its
erasure; resume at each of six states; a service with no environment; completion by
manual check and by the ten-second poll; a member; and the server refusing the
administrator reads.

## Light and dark theme

The console follows the operating system's light/dark setting. A **Theme** button in
the top bar cycles Auto (follow the OS, the default), Light and Dark. A Light or Dark
choice is remembered in the browser's `localStorage` (`launchpad.console.theme`);
choosing Auto again removes it. Nothing about the choice is sent to the server.

- Palette: `src/styles/theme.css` defines every color as a `light-dark(light, dark)`
  token. `color-scheme` selects the side: it follows the OS by default and is pinned
  by `data-theme="light|dark"` on `<html>`. Stylesheets use the tokens, not hex values;
  a few decorative accent stripes are the exception. Add a color as a token with both values.
- Logic: `src/lib/theme.ts`, started first in `main.ts`. It also keeps the
  `theme-color` meta tag in step. `test/theme.test.ts` covers it and checks that every
  `var(--token)` is defined and carries both schemes.
- Limitation: the CSP forbids inline script and the Go server embeds exactly three
  files, so the stored choice is applied when `app.js` runs. Someone who pinned a theme
  that differs from their OS may see a brief flash of the other theme on load.
  Removing it needs a small blocking script served as a fourth embedded file.
- Browser support: `light-dark()` needs a 2024-or-later browser (Chrome/Edge 123,
  Firefox 120, Safari 17.5).

## Final v0.1 review and the v0.2 backlog

Before the first public release the console was reviewed end to end against a
disposable demonstration installation (administrator, member and returning
operator personas, both themes, empty, error and narrow-viewport states). The
[console review](v0.1-console-review.md) records the method, what was not
covered and thirteen findings. It found no release-blocking console defect. Two
of its findings were resolved afterwards: F4 (a duplicate DOM id between the
Services page and the legacy Catalog page) and F13 (the legacy "Request a
deployment" form, now collapsed under an **Experimental** label that says plainly
that Launchpad does not deploy). The missing repository `LICENSE` is an operator
decision and is still open.

The [v0.2 UX backlog](v0.2-ux-backlog.md) turns the findings into
recommendations, and says for each whether the existing APIs are enough or
backend work is needed. The v0.1 feature set stays frozen.

The screenshots in the repository `README.md` and in `docs/images/` show
synthetic demonstration data only (a fictional organization, reserved example
domains and the documentation account number `123456789012`), at a fixed
1280 by 800 viewport.

### Demonstration installation

`web/console/scripts/demo/demo.sh` starts a disposable local installation
(PostgreSQL, a throwaway Keycloak and the platform built from your checkout),
fills it with synthetic data through the public API (six services, Kubernetes and
S3 destinations, Woodpecker and GitHub Actions reporters, succeeded, failed,
rolled-back, in-progress and unmatched observations), captures the screenshots
and removes everything it created. Use it to develop the console against
realistic pages, to regenerate `docs/images/` and to demonstrate Launchpad.
It is documented in [its README](../web/console/scripts/demo/README.md) and checked
by `demo.sh selftest` and by unit tests that run with `npm test`.

### The experimental deployment-request interface

The **Experimental delivery configuration** page (under Administration) holds the **Validation-only deployment requests**
form and the environment access grants. It is the interface to the experimental request foundation, and it is **not part
of observed mode**:

- The page says so at the top: Launchpad does not deploy; a request follows the environment's approval policy and, once
  eligible, becomes a job for a local validation-only worker; nothing is deployed and cloud execution stays disabled.
- Only this page uses an environment's **approval policy** and the **request** and **approve** capabilities of
  environment access grants. Observed-mode reporting does not: it uses machine identities and their `release.register`
  and `deployment.observation.report` grants. Environments themselves are created on the **Environments** page.
- The release panel under a service on the Services page no longer carries the request form.
- The backend routes and their authorization are unchanged; only how the console presents them changed. To see what
  pipelines have deployed use **Deployments**; to connect a pipeline use **Onboarding**.

## Verifying

Local checks (from `web/console`): `npm ci && npm run check`.

Against a real control plane: `web/console/scripts/live-contract.sh` starts the
real server and PostgreSQL in containers, seeds seven observation scenarios,
releases, a provider connection, and a destination binding with a three-revision
history through the public API, and runs the opt-in contract test against it,
then removes everything it started.

The live suite also walks a complete onboarding against the real server for a
Kubernetes, an S3 and an ECS service: it creates the destination, identity, source,
grant and credential, computes the checklist from the real records, completes the
reporter's generated header and sends it with the issued credential, and checks that
the server accepts it, matches the pinned binding revision, and that the checklist
then completes. It also reads the exact historical revision of a destination that
has been revised and disabled, and checks that it is not the current one.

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

The additive [console context API handoff](../platform/api/console-context.md) and the [catalog read API](../platform/api/catalog-reads.md) addressed gaps 1, 2, 5, 6, 7 and 8; the console now uses them (increments 3 and 4). The findings that are still open (9, and 14 to 32 apart from those marked resolved) are the input to the next backend increment.
