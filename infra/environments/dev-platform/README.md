# Development platform foundation

The long-lived, nearly free base for running Launchpad services: a dedicated VPC
with two public subnets, an ECS cluster, a task log group, and the task execution
role. The load balancer and service that cost money live in a separate, disposable
root so they can be created and destroyed independently.

- State key `launchpad/dev-platform/terraform.tfstate` in the Launchpad state bucket,
  separate from `infra/environments/dev`.
- Requires `expected_account_id` (Git-ignored `local.auto.tfvars`) and
  `backend.local.hcl` (copy `backend.hcl.example`). Neither is committed.
- Creates no NAT gateway, load balancer, or running task.

```sh
terraform -chdir=infra/environments/dev-platform init -backend=false -input=false -lockfile=readonly
terraform -chdir=infra/environments/dev-platform validate
terraform -chdir=infra/environments/dev-platform test
```

## Status API execution prerequisites

`module.status_identity` uses the cluster-free `ecs-service-identity` module for
`launchpad-status-dev-task-execution` and `/launchpad/dev/status-api` (seven-day
retention). It can pull only `launchpad/dev/status-api` and write only that log group.
The existing platform module, cluster, API role and log group retain their addresses
and permissions. New `status_execution_role_arn` and `status_log_group_name` outputs
will be consumed by a later runtime configuration.

This adds configuration for three resources: execution role, inline policy and log
group. No live plan/apply has been performed for this addition. A separately reviewed
live plan must confirm additions and drift before apply. It does not grant the
publisher deployment permissions, add a task role, or enable the status runtime.

For local tests on a checkout already configured with a real backend, use a fresh
temporary Terraform data directory to avoid cached backend credential lookups:

```sh
(
set -e
export TF_DATA_DIR="$(mktemp -d)"
export AWS_EC2_METADATA_DISABLED=true
trap 'rm -rf "$TF_DATA_DIR"' EXIT
terraform -chdir=infra/environments/dev-platform init -backend=false -input=false -lockfile=readonly
terraform -chdir=infra/environments/dev-platform validate
terraform -chdir=infra/environments/dev-platform test
)
```
