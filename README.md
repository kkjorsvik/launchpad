# Launchpad

An open-source developer delivery platform focused on
automating software builds, infrastructure provisioning,
deployments, verification, and recovery.

## Local service catalog

List registered services, declared owners, and environment configuration without AWS:

```sh
uv run --project tools/release --locked launchpad-release catalog --repo-root .
```

See the [catalog guide](docs/service-catalog.md) for registration, filters and JSON
output. Live status is explicitly not checked; ownership is not authorization.

## Platform core (Go)

The Go platform backend now includes OIDC bearer-token verification, a
PostgreSQL-backed repository, user/team/membership administration, environment
grant administration, deployment requests and approvals, and the deny-by-default
domain authorization evaluator. A local validation-only worker can claim a job
and record that cloud execution is disabled. The local executable binds only to
loopback; the platform worker does not create AWS resources. From the repository
root:

```sh
cd platform
go build ./...
```

See the [platform backend guide](platform/README.md) for local setup and the
[platform data model](docs/platform-data-model.md) for entity relationships.

The existing read API contract is described in the [Go API guide](docs/go-api.md).

## Goals

- Reduce repetitive developer and operational tasks
- Standardize CI/CD across multiple services
- Automate infrastructure provisioning with Terraform
- Provide safe, repeatable application deployments
- Detect deployment failures and support recovery
- Measure improvements in software delivery

## Technology Stack

- Go (platform API and workers)
- Python
- GitHub Actions
- Docker
- Terraform
- AWS
- Kubernetes (future phase)

## Project Status

Milestone 1 foundation complete. Milestone 2: tested Terraform infrastructure modules.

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
