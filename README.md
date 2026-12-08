# Launchpad

**See what your pipelines actually deployed, in one place, without changing how
you deploy.**

Launchpad is a self-hosted control plane that records the releases your CI/CD
systems build and the deployments they report. Your pipelines keep building,
deploying and rolling back exactly as they do today. They tell Launchpad what
they did, and Launchpad keeps the history: which release went where, who
reported it, whether it matches a registered release and destination, and what
happened over time.

> **Launchpad observes. It does not deploy.** It does not build, provision,
> dispatch, approve or execute deployments, and it holds no credentials to your
> infrastructure. Everything a pipeline reports is a **claim**. Launchpad stores
> it, correlates it with its own records and says clearly what it has *not*
> verified. Launchpad-controlled cloud execution is disabled in v0.1.

![A deployment in the console: who reported it, what the pipeline claimed, what Launchpad worked out, and that nothing was independently verified](docs/images/console-deployment-detail.png)

*Demonstration data (a fictional organization with synthetic services). The
console follows the operating system's light or dark setting and has a manual
toggle.*

## Contents

- [The problem](#the-problem)
- [Who it is for](#who-it-is-for)
- [How it differs from a CI/CD engine](#how-it-differs-from-a-cicd-engine)
- [Architecture](#architecture)
- [What v0.1 implements](#what-v01-implements)
- [How pipelines report](#how-pipelines-report)
- [A tour of the console](#a-tour-of-the-console)
- [Install and evaluate](#install-and-evaluate)
- [Current limitations](#current-limitations)
- [Direction](#direction)
- [Documentation map](#documentation-map)
- [Legacy tooling and infrastructure examples](#legacy-tooling-and-infrastructure-examples)

## The problem

Once a team has more than a handful of services, the answer to "what is running
where, and how did it get there?" ends up scattered across CI logs, chat
threads and individual memory. Each pipeline knows about its own runs. Nothing
connects them: not the ECS service deployed by one system, the Kubernetes
workload deployed by another and the static site published by a third.

Launchpad is that connecting layer. It gives every service a stable identity,
registers immutable releases (a source commit plus its artifacts) and keeps an
append-only history of the deployments pipelines report against them, so an
engineer can see current and past state across tools without reading six CI
systems.

## Who it is for

- **Small platform or infrastructure teams** that already have working
  pipelines on mixed tooling (for example Woodpecker, GitHub Actions and
  Jenkins) and want one record of delivery activity, not a new deployment tool.
- **Developers** who want to see what their own services have reported, scoped
  to the teams they belong to.
- **Operators** who want to run something small themselves: one control-plane
  process and a PostgreSQL database.

It is **not** for you if you want something to run your deployments, enforce
approvals, discover your infrastructure or give you high availability. Those
are outside v0.1. See [Current limitations](#current-limitations).

## How it differs from a CI/CD engine

| | CI/CD engine (Jenkins, GitHub Actions, Woodpecker, Argo CD, ...) | Launchpad |
| --- | --- | --- |
| Builds and tests code | Yes | No |
| Deploys, rolls back, verifies health | Yes | No. Your pipeline does, and reports what it did. |
| Holds cloud and cluster credentials | Yes | No. It never receives them. |
| Source of truth for | A pipeline's runs | Services, immutable releases and reported deployments across pipelines |
| If it is down | Deployments stop | Deployments continue. A missing report means incomplete history, not a failed deployment. |

Launchpad sits beside your pipelines. The reporter is built so that a failure to
report never has to block a deployment.

## Architecture

```mermaid
flowchart LR
    subgraph ci["Your existing CI/CD (unchanged)"]
        build["Build and test"] --> deploy["Deploy"]
        deploy -.->|"wrapped by"| reporter["launchpad-report"]
    end
    deploy ==> infra[("Your infrastructure<br/>ECS, Kubernetes, S3")]
    reporter -->|"HTTPS and a scoped machine credential:<br/>register release, report events"| api
    subgraph lp["Launchpad (single instance)"]
        api["API and embedded console"] --> db[("PostgreSQL 17")]
    end
    people["Engineers"] -->|"OIDC sign-in"| api
    api -. "never connects" .-> infra
```

Provider-neutral by design:

- **Pipelines.** Anything that can run a command can report. The reporter is a
  standalone client with examples for GitHub Actions, Woodpecker and Jenkins.
  Each machine identity is bound to a registered source (CI system and
  instance), so a report must come from where it claims to.
- **Destinations.** A destination is a typed, revisioned *locator*, such as an
  ECS service, a Kubernetes workload or an S3 prefix. It describes where a
  deployment is expected to go. Launchpad never calls the provider to check it.
- **Artifacts.** Releases carry OCI images and versioned static bundles.
- **People.** Sign-in is through a generic OIDC provider or WorkOS. Access
  follows organization membership, team roles and environment grants.

## What v0.1 implements

Implemented and covered by tests in this repository:

- **Catalog:** teams, projects, services and environments, with stable
  identifiers, service rename and additive environment association.
- **Releases:** immutable source snapshots with typed OCI-image and
  static-bundle artifacts, registered by people or by scoped machine identities.
- **Destinations:** revisioned, disableable ECS, Kubernetes and S3 locators.
  Reports are matched to the exact revision they were made against.
- **Machine identities:** distinct, scoped identities with revocable, expiring
  credentials and rotation. A machine can report; it cannot read or deploy.
- **Observed deployments:** an append-only event history per run, deterministic
  state derivation (succeeded, failed, rolled back, disputed, stale, ...),
  exact replay handling and correlation with registered releases and
  destination revisions.
- **Console:** an embedded web console with role-aware views, guided
  onboarding of a service into observed mode, service, release and deployment
  pages with event timelines, light and dark themes.
- **Reporter:** a standalone `launchpad-report` command-line client.
- **Operations:** single-instance Docker Compose and Kubernetes packaging,
  health and readiness endpoints, structured logs, backup and restore scripts.

Not implemented: running deployments, approvals as an enforced gate,
infrastructure discovery, high availability, federation of identities. See
[the architecture status](docs/architecture/v0.1-status.md) for the exact map
of what exists.

### What "observed" means

Every deployment page separates four kinds of statement, so a reader never has
to guess how much to trust one:

1. **Who reported it:** the authenticated machine identity and source.
2. **What the pipeline reported:** its claims, stored as received.
3. **What Launchpad worked out:** comparisons against its own records, such as
   "matches a registered release" or "no registered release matches".
4. **What Launchpad verified:** in v0.1, nothing. It never checks the real
   destination, and it does not evaluate whether a deployment was authorized.

## How pipelines report

A pipeline reports in three small steps around the deployment command it
already has:

1. **Register the release:** the source commit and the artifact digest the
   pipeline built.
2. **Report the start** of the deployment.
3. **Report the finish** with the result the pipeline observed.

```sh
launchpad-report release register --service "$SERVICE_ID" --input release.json
launchpad-report observation submit --input started.json
./deploy.sh "$IMAGE_DIGEST"            # your existing deployment, unchanged
launchpad-report observation submit --input finished.json
```

In practice you do not write these by hand. The console's **guided onboarding**
walks an administrator through registering the destination, creating a machine
identity, granting it permission to report for exactly that service and
environment, issuing a credential (shown once) and copying a ready-made
reporting step for GitHub Actions, Woodpecker or another CI system. Its last
step waits for the first report to arrive.

![Guided onboarding showing a completed service](docs/images/console-onboarding-complete.png)

The credential belongs in your CI system's secret store, never in a file. A
reporting failure is logged and the deployment carries on. See the
[reporting examples](examples/reporting/README.md) and the
[reporter documentation](platform/reporting/README.md).

## A tour of the console

A grouped sidebar (Workspace, Platform, Administration) on the left, collapsible to icons and a drawer on a phone. Entries
that need an administrator are not shown to members.

| | |
| --- | --- |
| ![Overview](docs/images/console-overview.png)<br>**Overview:** reports, outcomes, release correlation and what needs attention for a 24 hour, 7 day or 30 day window, counted by the server. | ![Services](docs/images/console-services.png)<br>**Services:** owner, environments, latest registered release, latest reported deployment and counts, with team, project, environment and reporting filters. |
| ![Service detail](docs/images/console-service-detail.png)<br>**Service detail:** who owns it, where it is expected to deploy, what was registered and what was reported, per environment, and (for administrators) recording a release or linking a repository. | ![Deployment history](docs/images/console-deployments.png)<br>**Deployments:** a compact list: outcome, service, release and how it compares with registered releases, destination, reporter, flags, received. |
| ![Disputed deployment](docs/images/console-deployment-disputed.png)<br>**A disputed deployment:** reports that disagree are shown as evidence, with markers for what was reported and what Launchpad derived. No verdict is chosen. | ![Event timeline](docs/images/console-deployment-timeline.png)<br>**Event timeline:** two clocks per event, reported and received. |
| ![Registered destinations](docs/images/console-destinations.png)<br>**Destinations:** registered configuration, not an inspection of infrastructure. | ![Guided onboarding](docs/images/console-onboarding-complete.png)<br>**Guided onboarding:** each step reads Launchpad's records, so it can be resumed. |
| ![Reporting diagnostics, complete configuration](docs/images/console-machine-diagnostics.png)<br>**Reporting diagnostics:** current configuration and past reports, kept apart, for one identity, service and environment. A complete configuration does not mean the pipeline is healthy. | ![Credential scope issue](docs/images/console-diagnostics-scope.png)<br>**A credential that lacks a grant added later:** Launchpad says why, and links to the existing pages. It changes nothing itself. |
| ![Source repositories routed through GitHub and Forgejo](docs/images/console-repositories.png)<br>**Source repositories:** each link shows how it is routed and when it was verified. What a person can do comes from the server's per-service capabilities, not their role. | ![Registering a Forgejo connection](docs/images/console-provider-forgejo.png)<br>**Forgejo and Gitea connections:** a base URL and an `env:` token reference, never the token, with what the operator must set up. Registering does not test anything. |
| ![Provider connections](docs/images/console-providers.png)<br>**Providers:** GitHub, Forgejo and Gitea connections, one per installation. A registered connection is not evidence that it works. | |
| ![A retried pipeline run in detail](docs/images/console-deployment-pipeline.png)<br>**Pipeline links:** the pipeline the report named (label, repository, workflow, attempt) and an explicit link that names its host. All of it is reported by the pipeline and none of it is fetched or verified. | ![Pipeline names on a phone](docs/images/console-mobile-pipelines.png) |
| ![Collapsed navigation](docs/images/console-sidebar-collapsed.png)<br>**Collapsed navigation:** icons only, remembered between visits. | ![Dark theme](docs/images/console-deployment-detail-dark.png)<br>**Dark theme:** follows the operating system, with a manual toggle. |

On a phone the sidebar is a drawer, and the deployment list becomes cards that keep every column:

| | |
| --- | --- |
| ![Navigation drawer on a phone](docs/images/console-mobile-navigation.png) | ![Deployment cards on a phone](docs/images/console-mobile-deployments.png) |
| ![Overview on a phone](docs/images/console-mobile-overview.png) | ![Filtered services](docs/images/console-services-filtered.png)<br>**Filtered services** (team and reporting, newest report first), and the Overview in the dark theme: ![Overview, dark](docs/images/console-overview-dark.png) |

*All screenshots show demonstration data: a fictional organization, synthetic
services and reserved example domains. See the [console guide](docs/web-console.md).*

## Install and evaluate

Launchpad runs as one control-plane process and a PostgreSQL 17 database. There
is no managed service.

**Evaluate it safely first.** The disposable smoke test builds the image, starts
a throwaway stack with a stub identity provider and generated secrets, checks
the documented behaviour and removes everything again. It needs Docker (or
Podman with the Docker CLI) with Compose, `curl` and `openssl`, and it reads no
real configuration:

```sh
./packaging/platform/scripts/smoke-test.sh
```

The [operational guide](docs/operational-readiness.md#2-disposable-end-to-end-evaluation-no-real-workloads)
describes a hands-on evaluation with a disposable reporter.

**Run it for real.** Pick one of these (not both against the same database):

- [Docker Compose](packaging/platform/README.md)
- [Kubernetes or K3s](packaging/kubernetes/README.md), with an
  [operator installation guide](docs/operator-k3s-installation.md)

Then follow [first installation and onboarding](docs/first-installation.md) and
the [persistent installation checklist](docs/operator-installation-checklist.md).
Verified reporter archives and checksums are described in the
[distribution guide](packaging/release/README.md).

To build the control plane from source:

```sh
cd platform
go build ./...
```

## Current limitations

Please read these before relying on Launchpad.

- **Observed, not verified.** Launchpad never checks a real destination and
  does not evaluate whether a deployment was authorized. A pipeline can report
  something that is untrue; Launchpad will store it as a claim. Registering a
  release does not prove the artifact exists.
- **Single instance.** One control-plane process, one PostgreSQL database and
  one organization per installation. No high availability, and metrics are
  process-local.
- **Best-effort reporting.** The reporter has short timeouts, and there is no
  offline queue. If Launchpad is unreachable, that deployment's report can be
  missing. A missing or late report is not evidence that a deployment failed.
- **Narrow destination set.** ECS, Kubernetes and S3 locators only. They are
  labels, not discovered or checked resources.
- **No execution.** The approval and job foundation in the codebase is
  experimental and validation-only; it is not a delivery path and the worker
  does nothing with cloud execution disabled.
- **Console rough edges.** The console is being redesigned in stages. The
  navigation, the Overview, the Services pages, the deployment list and the
  evidence markers are new. Projects, Environments, Organization and
  Experimental still run on the older administrator code, the Overview shows
  counts only for a rolling 24 hour, 7 day or 30 day window, and some pages still
  repeat explanatory text. See [Direction](#direction).
- **Release status.** v0.1.0 is released. It is intended for single-instance,
  observed-mode installations; see the [release candidate
  assessment](docs/v0.1-release-candidate.md), the [acceptance
  evidence](docs/v0.1-acceptance-results.md) and the [release
  notes](docs/v0.1.0-release-notes.md). v0.2 development is under way on `main`
  and is not a release: the [v0.2 UX backlog](docs/v0.2-ux-backlog.md) says what
  has landed.

## Direction

The feature set for v0.1 is frozen. Next:

- **v0.2 console redesign.** Under way. Delivered: a grouped, collapsible
  sidebar, a compact deployment list and one shared way of marking what was
  reported, derived, registered or verified (increment 1); an operational
  Overview and service pages built on the dashboard and service summary APIs,
  with team, project, environment and reporting filters (increment 2);
  reporting diagnostics that show what is missing before onboarding is called
  complete (increment 3); and a server-paged, filterable service catalog,
  controls offered by what the server says each account may do, and Forgejo and
  Gitea provider connections with their operator prerequisites explained
  (increment 4); and links to the pipelines that reported deployments, a service page ordered for day-to-day use, and an
  accessibility pass (increment 5). Still to come: moving the remaining administrator pages off the older code. The [v0.2 UX backlog](docs/v0.2-ux-backlog.md) records what is
  proposed, what is done and which items need backend work.
- **Later, not scheduled.** The architecture documents describe managed
  execution, policy enforcement, infrastructure discovery, identity federation
  and high availability as possible future work. None of it exists in v0.1, and
  none of it is a commitment.

## Documentation map

- Using it: [console guide](docs/web-console.md), [first installation and
  onboarding](docs/first-installation.md), [reporting examples](examples/reporting/README.md)
- Operating it: [operational readiness and recovery](docs/operational-readiness.md),
  [Compose](packaging/platform/README.md), [Kubernetes](packaging/kubernetes/README.md),
  [reporter distribution](packaging/release/README.md)
- Understanding it: [current architecture and roadmap](docs/architecture/v0.1-status.md),
  [Go API](docs/go-api.md), [platform data model](docs/platform-data-model.md),
  [platform backend](platform/README.md)
- Verifying it: [release acceptance checklist](docs/v0.1-acceptance.md),
  [console final review](docs/v0.1-console-review.md)
- Developing the console: the [demonstration installation](web/console/scripts/demo/README.md)
  (synthetic data, screenshots, a disposable local stack)

## Legacy tooling and infrastructure examples

The repository also contains earlier delivery tooling and Terraform examples.
They are **separate from the Go control plane** and are not execution
capabilities of Launchpad v0.1. The Python and Terraform material is
validation-only in CI and needs no AWS credentials to test.

- **Local service catalog.** List registered services, declared owners and
  environment configuration from repository manifests, without AWS:

  ```sh
  uv run --project tools/release --locked launchpad-release catalog --repo-root .
  ```

  See the [catalog guide](docs/service-catalog.md) for registration, filters and
  JSON output. Live status is explicitly not checked, and ownership is not
  authorization. Service metadata and ownership are described in
  [service configuration](docs/service-configuration.md) and the
  [ownership model](docs/ownership-model.md). The manifest drives build and
  smoke-test settings; it does not authorize deployments or configure AWS
  destinations. PostgreSQL catalog state is not synchronized with these files.
- **Examples.** [The original API](examples/python-api/README.md) and
  [the status API](examples/status-api/README.md) exercise the same
  manifest-driven Docker CI action. The status API is build-and-test-only.
  [Environment bindings](docs/environment-bindings.md) separate reviewed
  deployment destinations from service manifests.
- **Terraform.** Start with the [private ECR module](infra/modules/ecr/README.md),
  the [development configuration](infra/environments/dev/README.md) and the
  [state bootstrap](infra/bootstrap/state/README.md). They are tested with
  mocked AWS; deployment is deferred.

Technology in this repository: Go (control plane and reporter), TypeScript
(console, no framework), PostgreSQL, Python (legacy tooling), Terraform, GitHub
Actions and Docker.
