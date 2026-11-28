mock_provider "aws" {}

variables {
  name               = "launchpad-dev"
  account_id         = "123456789012"
  ecr_repository_arn = "arn:aws:ecr:us-east-1:123456789012:repository/launchpad/dev/example-api"
  log_group_name     = "/launchpad/dev/example-api"
}

run "cluster_and_logs" {
  command = plan

  assert {
    condition     = aws_ecs_cluster.this.name == "launchpad-dev" && one(aws_ecs_cluster.this.setting).value == "disabled"
    error_message = "The cluster is named as requested with Container Insights off."
  }
  assert {
    condition     = aws_cloudwatch_log_group.tasks.name == "/launchpad/dev/example-api" && aws_cloudwatch_log_group.tasks.retention_in_days == 7
    error_message = "Logs go to the requested group and expire after seven days by default."
  }
}

run "execution_role_trust" {
  command = plan

  assert {
    condition = jsondecode(output.execution_assume_role_policy).Statement[0] == {
      Sid       = "EcsTasksInThisAccount"
      Effect    = "Allow"
      Principal = { Service = "ecs-tasks.amazonaws.com" }
      Action    = "sts:AssumeRole"
      Condition = {
        StringEquals = { "aws:SourceAccount" = "123456789012" }
        ArnLike      = { "aws:SourceArn" = "arn:aws:ecs:us-east-1:123456789012:*" }
      }
    }
    error_message = "Only ECS tasks in this account may assume the execution role."
  }
}

run "execution_role_permissions" {
  command = plan

  assert {
    condition = jsondecode(output.execution_permissions_policy).Statement[0].Action == [
      "ecr:BatchCheckLayerAvailability",
      "ecr:BatchGetImage",
      "ecr:GetDownloadUrlForLayer",
    ] && jsondecode(output.execution_permissions_policy).Statement[0].Resource == var.ecr_repository_arn
    error_message = "Image pulls are limited to the one repository."
  }
  assert {
    condition     = jsondecode(output.execution_permissions_policy).Statement[1].Action == "ecr:GetAuthorizationToken" && jsondecode(output.execution_permissions_policy).Statement[1].Resource == "*"
    error_message = "Only registry login may use a wildcard resource."
  }
  assert {
    condition = (
      jsondecode(output.execution_permissions_policy).Statement[2].Action == ["logs:CreateLogStream", "logs:PutLogEvents"] &&
      jsondecode(output.execution_permissions_policy).Statement[2].Resource == "arn:aws:logs:us-east-1:123456789012:log-group:/launchpad/dev/example-api:*" &&
      length(jsondecode(output.execution_permissions_policy).Statement) == 3
    )
    error_message = "Logging is limited to the one log group, with no other statements."
  }
  assert {
    condition     = !strcontains(output.execution_permissions_policy, "iam:") && !strcontains(output.execution_permissions_policy, "ecr:Put") && !strcontains(output.execution_permissions_policy, "secretsmanager")
    error_message = "No IAM, image-write, or secret permissions."
  }
}

run "custom_retention" {
  command = plan
  variables { log_retention_days = 30 }

  assert {
    condition     = aws_cloudwatch_log_group.tasks.retention_in_days == 30
    error_message = "Supported retention values pass through."
  }
}

run "reject_unsupported_retention" {
  command = plan
  variables { log_retention_days = 10 }
  expect_failures = [var.log_retention_days]
}

run "reject_wildcard_ecr_arn" {
  command = plan
  variables { ecr_repository_arn = "arn:aws:ecr:us-east-1:123456789012:repository/*" }
  expect_failures = [var.ecr_repository_arn]
}

run "reject_bad_account" {
  command = plan
  variables { account_id = "123" }
  expect_failures = [var.account_id]
}

run "reject_bad_log_group" {
  command = plan
  variables { log_group_name = "no-leading-slash" }
  expect_failures = [var.log_group_name]
}

run "reject_bad_name" {
  command = plan
  variables { name = "bad name" }
  expect_failures = [var.name]
}
