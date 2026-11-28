locals {
  provider_host = "token.actions.githubusercontent.com"

  # Immutable subject (names paired with numeric IDs) for a job running in an
  # environment. Such a job's subject carries the environment, not the branch.
  subject = "repo:${var.github_owner}@${var.github_owner_id}/${var.github_repository}@${var.github_repository_id}:environment:${var.github_environment}"

  cluster_arn = "arn:aws:ecs:${var.region}:${var.account_id}:cluster/${var.cluster_name}"
  service_arn = "arn:aws:ecs:${var.region}:${var.account_id}:service/${var.cluster_name}/${var.service_name}"
  family_arns = "arn:aws:ecs:${var.region}:${var.account_id}:task-definition/${var.task_definition_family}:*"
}

resource "aws_iam_role" "deployer" {
  name                 = var.role_name
  description          = "GitHub Actions points one ECS service at a new task definition revision."
  max_session_duration = 3600

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Sid       = "GitHubActionsApprovedEnvironment"
      Effect    = "Allow"
      Principal = { Federated = var.oidc_provider_arn }
      Action    = "sts:AssumeRoleWithWebIdentity"
      Condition = {
        StringEquals = {
          "${local.provider_host}:aud"                 = "sts.amazonaws.com"
          "${local.provider_host}:sub"                 = local.subject
          "${local.provider_host}:repository_owner_id" = var.github_owner_id
          "${local.provider_host}:repository_id"       = var.github_repository_id
          "${local.provider_host}:environment"         = var.github_environment
          "${local.provider_host}:ref"                 = "refs/heads/${var.branch}"
        }
      }
    }]
  })

  tags = var.tags
}

resource "aws_iam_role_policy" "deploy" {
  name = "update-one-service"
  role = aws_iam_role.deployer.id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Sid      = "ReadOneService"
        Effect   = "Allow"
        Action   = "ecs:DescribeServices"
        Resource = local.service_arn
      },
      {
        Sid      = "UpdateOneServiceToOurTaskDefinitions"
        Effect   = "Allow"
        Action   = "ecs:UpdateService"
        Resource = local.service_arn
        Condition = {
          ArnEquals = { "ecs:cluster" = local.cluster_arn }
          ArnLike   = { "ecs:task-definition" = local.family_arns }
        }
      },
      {
        # ECS offers no resource-level permissions for these two actions.
        Sid      = "TaskDefinitions"
        Effect   = "Allow"
        Action   = ["ecs:DescribeTaskDefinition", "ecs:RegisterTaskDefinition"]
        Resource = "*"
      },
      {
        Sid      = "PassOnlyTheExecutionRoleToEcsTasks"
        Effect   = "Allow"
        Action   = "iam:PassRole"
        Resource = var.execution_role_arn
        Condition = {
          StringEquals = { "iam:PassedToService" = "ecs-tasks.amazonaws.com" }
        }
      },
      {
        # Read-only; lets the workflow find the service URL. No resource-level support.
        Sid      = "FindTheLoadBalancer"
        Effect   = "Allow"
        Action   = "elasticloadbalancing:DescribeLoadBalancers"
        Resource = "*"
      },
    ]
  })
}
