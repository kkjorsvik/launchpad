# Launchpad

An open-source developer delivery platform. The v0.1 control plane
records immutable release metadata and observes externally executed
deployments. Existing CI/CD systems retain responsibility for builds,
artifact publishing, deployment, verification and recovery.

**Launchpad-controlled cloud execution is disabled.** The repository also
contains separately scoped, legacy delivery tooling and Terraform examples;
these are not execution capabilities of the Go control plane.

## Local service catalog

List registered services, declared owners, and environment configuration without AWS:

```sh
uv run --project tools/release --locked launchpad-release catalog --repo-root .
```

See the [catalog guide](docs/service-catalog.md) for registration, filters and JSON
output. Live status is explicitly not checked; ownership is not authorization.

## Platform core (Go)

The Go control plane provides an embedded web console, PostgreSQL-backed
organization/service catalog, WorkOS and generic OIDC authentication,
provider connections, revisioned trusted destination bindings, immutable typed releases,
scoped machine identities and revocable credentials, and append-only external
deployment observation history. OCI images and static-site bundles are
supported. Services support revision-checked rename and environment
association; historical identities remain stable. Reported outcomes are not independently verified or authorized
deployments. The validation-only worker does not execute deployments.

- [First installation and onboarding](docs/first-installation.md)
- [Operator K3s installation](docs/operator-k3s-installation.md)
- [Docker Compose installation](packaging/platform/README.md)
- [Kubernetes packaging](packaging/kubernetes/README.md)
- [Reporting CLI distribution and checksums](packaging/release/README.md)
- [CI/CD reporting examples](examples/reporting/README.md)
- [Operational readiness and recovery](docs/operational-readiness.md)
- [Current architecture and roadmap](docs/architecture/v0.1-status.md)
- [Release acceptance checklist](docs/v0.1-acceptance.md)
- [Persistent installation checklist](docs/operator-installation-checklist.md)
- [Draft v0.1.0 release notes](docs/v0.1.0-release-notes.md)

From the repository root, build the local binaries:

```sh
cd platform
go build ./...
```

See the [platform backend guide](platform/README.md), [Go API guide](docs/go-api.md)
and [platform data model](docs/platform-data-model.md). Kubernetes and Compose
packaging run a single control-plane instance; neither enables cloud execution.

## Goals

- Reduce repetitive developer and operational tasks
- Standardize CI/CD across multiple services
- Document reproducible infrastructure (external to the control plane)
- Record and correlate independently executed application deployments
- Detect deployment failures and support recovery
- Measure improvements in software delivery

## Technology Stack

- Go (platform API and workers)
- Python
- GitHub Actions
- Docker
- Terraform
- AWS
- Kubernetes (single-instance installation packaging)

## Project Status

v0.1 release-candidate validation is in progress. The platform is intended for
single-instance observed-mode installations, not production HA or managed
execution. The [release candidate assessment](docs/v0.1-release-candidate.md)
records historical validation evidence and outstanding work. The [current
acceptance evidence](docs/v0.1-acceptance-results.md) and checklist identify verification gates before a persistent install
or public release. No version tag or release is implied.

The separately maintained Terraform examples remain validation-only in CI.

Start with the [private ECR module](infra/modules/ecr/README.md).
Validation and mocked tests run without AWS credentials or cloud deployment.

## Development Principles

1. Automate repetitive processes.
2. Prefer simple, maintainable solutions.
3. Design for safe failures and recovery.
4. Keep infrastructure reproducible.
5. Measure improvements rather than assuming them.
6. Document architectural decisions.

The [development configuration](infra/environments/dev/README.md) composes the ECR
module with account checks and a partial remote-state backend. Deployment is deferred.

The [state bootstrap](infra/bootstrap/state/README.md) defines the dedicated private
state bucket. It is tested with mocked AWS; bucket creation is a separate step.

Service metadata and future team ownership are described in
[service configuration](docs/service-configuration.md) and
[ownership model](docs/ownership-model.md). The manifest drives build/smoke-test settings; it does not authorize deployments
or configure AWS destinations.

Two examples now exercise the same manifest-driven Docker CI action:
[the original API](examples/python-api/README.md) and
[the status API](examples/status-api/README.md). The status API is build/test-only;
it has no AWS publishing or deployment binding.

[Environment bindings](docs/environment-bindings.md) separate reviewed deployment
destinations from service manifests. The status API destination is proposed and
disabled. The original delivery workflow resolves bindings before authentication
and checks the running repository/port before ECS changes.
