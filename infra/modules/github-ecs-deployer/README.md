# GitHub Actions ECS deployer role

An IAM role that an approved GitHub Actions deploy job can assume, with short-lived
OIDC credentials, to point **one** ECS service at a new task definition revision.
No AWS access keys are stored in GitHub.

## Who may assume it

Only a job that satisfies every condition: this repository (immutable owner and
repository IDs), the named **GitHub Environment** (where required approvals are
enforced), the `main` branch, and the AWS STS audience. For a job in an environment
GitHub's subject carries the environment, so trust checks the immutable subject
`repo:<owner>@<id>/<repo>@<id>:environment:<name>` plus the `environment` and `ref`
claims. If GitHub's token differs, assumption fails closed.

## What it may do

| Permission | Limited to |
|---|---|
| `ecs:DescribeServices` | the one service |
| `ecs:UpdateService` | the one service, on the named cluster, to task definitions of the named family |
| `ecs:DescribeTaskDefinition`, `ecs:RegisterTaskDefinition` | `*` (ECS has no resource-level permissions for these) |
| `iam:PassRole` | the one task execution role, only to `ecs-tasks.amazonaws.com` |
| `elasticloadbalancing:DescribeLoadBalancers` | `*`, read-only, to find the service URL |

It cannot create or delete load balancers, services, clusters, or security groups; run
tasks; touch ECR, S3 or the Terraform state; or change IAM.

**Known limit:** because `RegisterTaskDefinition` cannot be scoped, a compromised
workflow on `main` could register a task definition with a different image. The damage
is bounded by the pass-role limit (only the execution role; no task role exists), the
single-service update limit, and the Environment approval.

Variables reject wildcards in names. Sessions last at most one hour. The mocked tests
prove the policy documents, not that AWS accepts them or that GitHub's real token
matches; a real workflow run verifies that.

```sh
terraform -chdir=infra/modules/github-ecs-deployer init -backend=false -input=false -lockfile=readonly
terraform -chdir=infra/modules/github-ecs-deployer validate
terraform -chdir=infra/modules/github-ecs-deployer test
```
