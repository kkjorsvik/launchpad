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
