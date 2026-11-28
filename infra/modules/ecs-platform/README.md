# ECS platform module

The shared pieces a Fargate service needs: an ECS cluster, a CloudWatch log
group with short retention (default 7 days), and a **task execution role**.

- The execution role is what ECS uses to start a task. It can pull images from one
  named ECR repository, log in to the registry (the one wildcard-resource action,
  because AWS cannot scope it), and write to one log group. It has no IAM,
  image-write, or secret permissions.
- Only ECS tasks in the stated account and region may assume it
  (`aws:SourceAccount` and `aws:SourceArn` conditions).
- The application's own identity is separate and is not created here; the example
  API needs no AWS access.
- Container Insights is off, to avoid additional metric charges.

Inputs: `name`, `account_id`, `region`, `ecr_repository_arn`, `log_group_name`,
`log_retention_days`, `tags`. The cluster, group, and role cost nothing while idle.

```sh
terraform -chdir=infra/modules/ecs-platform init -backend=false -input=false -lockfile=readonly
terraform -chdir=infra/modules/ecs-platform validate
terraform -chdir=infra/modules/ecs-platform test
```
