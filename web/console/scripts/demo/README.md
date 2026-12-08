# Demonstration installation

A disposable, local Launchpad installation filled with **synthetic** data. Use it
to develop the console against realistic pages, to capture screenshots, and to
demonstrate Launchpad without touching a real installation.

Everything is disposable: loopback ports only, generated secrets in a private
state directory, its own compose project, a throwaway identity provider. It never
reads `production.env`, `local.env` or any real configuration, never touches
another compose project, and `down` removes everything it created.

```sh
web/console/scripts/demo/demo.sh up            # build and start PostgreSQL, a throwaway Keycloak and the platform
web/console/scripts/demo/demo.sh seed          # fill it with synthetic data through the public API
web/console/scripts/demo/demo.sh credentials   # console URL and the throwaway logins
web/console/scripts/demo/demo.sh down          # remove containers, volumes, network, image and state
```

**Needs:** Docker (or Podman's Docker CLI) with Compose, `curl`, `openssl` and
Node 22 or later. Screenshots also need Chromium or Chrome. The first `up` pulls
the Keycloak image (`quay.io/keycloak/keycloak`), so it needs network access once.

## Commands

| Command | What it does |
| --- | --- |
| `up` | Builds the platform from this checkout, starts PostgreSQL 17, a throwaway Keycloak and the platform, and bootstraps the organization. Safe to run again. |
| `seed` | Creates the synthetic data (below). Refuses to run if the installation already has services. |
| `reseed` | Wipes the database, bootstraps again and seeds. Use it to get back to a known state. |
| `reset` | Wipes the database and bootstraps again, without seeding (an empty installation). |
| `rebuild` | Rebuilds the platform image from this checkout and restarts it, **keeping the data**. |
| `credentials` | Prints the console URL and the logins. |
| `shots [--out DIR] [--set readme\|extended\|all]` | Captures screenshots. |
| `status`, `logs` | Containers and readiness; recent logs. |
| `down` | Removes everything, including the state directory and the image it built, and checks nothing is left. |
| `audit --axe FILE` | Checks every captured page with the axe-core file you name, and for horizontal overflow; writes `audit.json`. Adds nothing to the repository. |
| `selftest` | Runs the whole process on a separate compose project and state directory, verifies the result and cleans up. |

Settings: `LAUNCHPAD_DEMO_FILLER_SERVICES` (0 to 200, default 0) adds quiet sandbox
services so the catalog has more than one page (`selftest` uses 30); `LAUNCHPAD_DEMO_DIR` (state directory, default
`${XDG_STATE_HOME:-~/.local/state}/launchpad-demo`) and `LAUNCHPAD_DEMO_PROJECT`
(compose project name, default `lp-demo`).

## What it creates

All of it comes from [`lib/plan.mjs`](lib/plan.mjs) and is created through
Launchpad's documented API, as an administrator or as a machine identity. Nothing
is written to the database directly.

- **An organization** "Acme Platform (demo)", with an administrator (`avery`), a
  team developer (`morgan`) and a team viewer (`riley`), both on the Storefront team, so
  the controls each account is offered can be compared. The member is
  invited and accepts through the real invitation flow.
- **Three teams, three projects, three environments** (development, staging,
  production) and **six services**.
- **Destinations**: Kubernetes workloads across three clusters (`dev-k8s`,
  `staging-k8s`, `prod-east-k8s`) and an S3 website.
- **Source control**: a GitHub, a Forgejo and a Gitea provider connection (reserved
  `example.test` hosts, `env:` references to variables that are deliberately **not** set,
  nothing on any allowlist) and four repository links, routed through each kind and one
  left on the original GitHub routing. Verifying a link therefore answers "not
  configured", which shows what an operator still has to do.
- **Seven diagnostic identities** left in known states (a missing release grant, a release grant added after the
  credential was issued, a revoked credential, a revoked reporting grant, separate release and report credentials, a
  second identity for a pair another already reports for, and a disabled identity), so the reporting diagnostics and
  guided onboarding can be seen with incomplete setups. They never report a deployment, and their secrets are discarded.
  An *expired* credential cannot be seeded because the API accepts only a future expiry.
- **Five reporting identities** for **Woodpecker** and **GitHub Actions**, each
  with release and reporting grants and a credential (one about to expire).
- **Releases** (OCI images and static bundles) and **nineteen deployment
  observations**: succeeded, **failed**, **rolled back**, no change, **in
  progress**, **disputed** (two finishing reports that disagree) and one
  **unmatched release** (reported but never registered). Most carry a **pipeline
  reference** with a link on the reporting system's own host (Woodpecker and GitHub
  Actions), three do not (as before the field existed), and one pipeline run was tried
  twice (attempt 2).
- **One service left un-onboarded**, so the first-time and empty states can be
  seen and the guided onboarding can be walked by hand.
- Event times are relative to when you seed, and always inside the platform's
  15 minute late-report window, so no "late report" flag appears.

It is all invented. Hostnames use the reserved `example.test` domain and
`github.com`, the AWS account is the documentation example `123456789012`,
people use `@example.test` addresses, and digests and commits are derived from
fixed strings. Credentials and passwords are generated fresh for every
installation. A unit test fails if a real-looking host, account number, address
or key is added to this directory.

## For frontend development

The console is embedded in the platform binary, so a change shows up after you
rebuild the bundle and the image:

```sh
cd web/console
npm run build                                   # writes platform/api/console/
scripts/demo/demo.sh rebuild                  # rebuilds the image and restarts the platform; data is kept
```

Sign in with `demo.sh credentials`: use `avery` to see the administrator console
and `morgan` (in a private window) to see what a team member sees. Run `reseed`
to get back to the starting data. The committed bundle must be up to date before
you open a pull request (`npm run build:check`).

## For screenshots

```sh
web/console/scripts/demo/demo.sh shots --out docs/images
```

- **`--set readme`** (default) writes the images the root `README.md` uses, with the same
  names: `console-overview.png`, `console-services.png` and so on (thirteen: eleven wide,
  including a dark one, a disputed deployment and the collapsed sidebar, and two phone views).
  **`--set extended`** adds review pages: the shell (the collapsed sidebar in dark, keyboard
  focus in the navigation, the drawer closing on Escape, a tablet width, a phone width), the
  administration pages, the experimental page, an old address that redirects, the service panels
  for recording a release and linking a repository, a filtered list, machine identities,
  onboarding, an un-onboarded service, a failed deployment, empty and not-found states and a
  team member's view. **`--set all`** writes both.
- Every wide image is 1280 by 800 and every phone image 390 by 844, in light theme, with
  a dark variant here and there. The viewport and the theme are emulated, so the result does
  not depend on the size of your browser window.
- Chromium or Chrome is found on your `PATH`, or set `CHROMIUM=/path/to/binary`.
  In a container or as root add `LAUNCHPAD_DEMO_CHROMIUM_FLAGS=--no-sandbox`.
- **Secret guard.** Before saving an image the tool reads the rendered page text
  and refuses to save it if it contains a generated password or any issued
  credential secret.
- **Still look at every image before committing it.** The guard cannot recognise
  everything. The images are labelled by the organization name in the header,
  "Acme Platform (demo)".
- Dates in the images are the day you capture them.

## For demonstrations

`up`, `seed`, `credentials`, then open the console URL. Walk the guided
onboarding with the un-onboarded **Notifications service**: register its
destination, create an identity, grant, issue a credential and read the generated
reporter configuration. Issued credentials are real credentials on this
disposable installation only; the seeded ones are kept (mode 0600) in the state
directory as `machine-secrets.json`, so a reporter can be pointed at the loopback
URL for a live demonstration (see the [reporter](../../../../platform/reporting/README.md)
documentation for loopback use). They are never printed.

## How it works

| File | Role |
| --- | --- |
| `demo.sh` | Lifecycle: configuration, compose, readiness, cleanup. |
| `lib/plan.mjs` | The synthetic data. Pure, deterministic and unit tested. |
| `lib/api.mjs` | Browser-style sign-in through Keycloak and API calls as a session or a machine identity. |
| `seed.mjs` | Creates the plan through the API. |
| `lib/shots-spec.mjs`, `shots.mjs` | Which pages to capture, and the headless Chromium runner (DevTools protocol, no dependencies). |
| `verify.mjs` | Checks a seeded installation against the plan, and screenshots for shape. Used by `selftest`. |

The stack reuses the packaging that already exists (`packaging/platform/compose.yaml`
and the Keycloak overlay used by the OIDC interoperability test); nothing in
`packaging/` is changed. The state directory holds the generated configuration,
passwords and issued credentials, mode 0700.

## Tests

- `npm test` in `web/console` runs `test/demo-tooling.test.ts`: the plan is
  consistent and covers every case above, observation requests are well formed
  and repeatable, everything is synthetic, and the screenshot specs are stable.
  These tests need no running installation and run in the Web Console CI.
- `demo.sh selftest` is the end-to-end check: it brings up its own stack, seeds,
  verifies the result against the plan through the API, captures the screenshots
  (if a browser is available), reseeds to prove it is repeatable, tears
  everything down and checks nothing is left behind. It needs containers and a
  network connection for the first Keycloak pull, so it is **not** part of CI.

## Limits

- Local and single-machine. It is not a load test, a security test or a model of
  a production installation, and the throwaway Keycloak is not a supported
  identity provider setup.
- The Keycloak overlay runs the identity provider in the platform's network
  namespace and keeps its data in memory, so a restart of the identity provider
  forgets the member (`reseed` restores it).
- Rootless Podman and Docker Engine are both expected to work; only rootless
  Podman has been exercised by the maintainers of this tooling so far.
