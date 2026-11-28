mock_provider "aws" {}

variables {
  role_name              = "launchpad-dev-deployer"
  oidc_provider_arn      = "arn:aws:iam::123456789012:oidc-provider/token.actions.githubusercontent.com"
  github_owner           = "example-owner"
  github_owner_id        = "1111"
  github_repository      = "example-repo"
  github_repository_id   = "2222"
  github_environment     = "dev"
  account_id             = "123456789012"
  cluster_name           = "launchpad-dev"
  service_name           = "launchpad-dev"
  task_definition_family = "launchpad-dev"
  execution_role_arn     = "arn:aws:iam::123456789012:role/launchpad-dev-task-execution"
}

run "trust_requires_the_approved_environment_on_main_of_one_repository" {
  command = plan

  assert {
    condition = jsondecode(aws_iam_role.deployer.assume_role_policy).Statement[0].Condition.StringEquals == {
      "token.actions.githubusercontent.com:aud"                 = "sts.amazonaws.com"
      "token.actions.githubusercontent.com:sub"                 = "repo:example-owner@1111/example-repo@2222:environment:dev"
      "token.actions.githubusercontent.com:repository_owner_id" = "1111"
      "token.actions.githubusercontent.com:repository_id"       = "2222"
      "token.actions.githubusercontent.com:environment"         = "dev"
      "token.actions.githubusercontent.com:ref"                 = "refs/heads/main"
    }
    error_message = "Trust must require the audience, the immutable environment subject, both IDs, the environment, and the main branch."
  }
  assert {
    condition = (
      jsondecode(aws_iam_role.deployer.assume_role_policy).Statement[0].Action == "sts:AssumeRoleWithWebIdentity" &&
      jsondecode(aws_iam_role.deployer.assume_role_policy).Statement[0].Principal.Federated == var.oidc_provider_arn &&
      length(jsondecode(aws_iam_role.deployer.assume_role_policy).Statement) == 1
    )
    error_message = "Only the GitHub OIDC provider may assume the role, via web identity, in one statement."
  }
  assert {
    condition     = !strcontains(aws_iam_role.deployer.assume_role_policy, "*") && !strcontains(aws_iam_role.deployer.assume_role_policy, "StringLike")
    error_message = "Trust must not contain wildcards or pattern conditions."
  }
  assert {
    condition     = aws_iam_role.deployer.max_session_duration == 3600
    error_message = "Credentials should last at most one hour."
  }
}

run "service_access_is_limited_to_one_service_and_our_task_definitions" {
  command = plan

  assert {
    condition = jsondecode(aws_iam_role_policy.deploy.policy).Statement[0] == {
      Sid      = "ReadOneService"
      Effect   = "Allow"
      Action   = "ecs:DescribeServices"
      Resource = "arn:aws:ecs:us-east-1:123456789012:service/launchpad-dev/launchpad-dev"
    }
    error_message = "Reading is limited to the one service."
  }
  assert {
    condition = jsondecode(aws_iam_role_policy.deploy.policy).Statement[1] == {
      Sid      = "UpdateOneServiceToOurTaskDefinitions"
      Effect   = "Allow"
      Action   = "ecs:UpdateService"
      Resource = "arn:aws:ecs:us-east-1:123456789012:service/launchpad-dev/launchpad-dev"
      Condition = {
        ArnEquals = { "ecs:cluster" = "arn:aws:ecs:us-east-1:123456789012:cluster/launchpad-dev" }
        ArnLike   = { "ecs:task-definition" = "arn:aws:ecs:us-east-1:123456789012:task-definition/launchpad-dev:*" }
      }
    }
    error_message = "Updating is limited to the one service, on our cluster, to our task definition family."
  }
}

run "task_definition_and_role_passing_are_tightly_bounded" {
  command = plan

  assert {
    condition = jsondecode(aws_iam_role_policy.deploy.policy).Statement[2] == {
      Sid      = "TaskDefinitions"
      Effect   = "Allow"
      Action   = ["ecs:DescribeTaskDefinition", "ecs:RegisterTaskDefinition"]
      Resource = "*"
    }
    error_message = "Only describing and registering task definitions may use a wildcard resource, because ECS has no resource-level permissions for them."
  }
  assert {
    condition = jsondecode(aws_iam_role_policy.deploy.policy).Statement[3] == {
      Sid       = "PassOnlyTheExecutionRoleToEcsTasks"
      Effect    = "Allow"
      Action    = "iam:PassRole"
      Resource  = "arn:aws:iam::123456789012:role/launchpad-dev-task-execution"
      Condition = { StringEquals = { "iam:PassedToService" = "ecs-tasks.amazonaws.com" } }
    }
    error_message = "Only the execution role may be passed, and only to ECS tasks."
  }
  assert {
    condition = jsondecode(aws_iam_role_policy.deploy.policy).Statement[4] == {
      Sid      = "FindTheLoadBalancer"
      Effect   = "Allow"
      Action   = "elasticloadbalancing:DescribeLoadBalancers"
      Resource = "*"
    }
    error_message = "The only other permission is a read-only load balancer lookup."
  }
}

run "nothing_else_is_granted" {
  command = plan

  assert {
    condition     = length(jsondecode(aws_iam_role_policy.deploy.policy).Statement) == 5
    error_message = "Exactly five statements are expected."
  }
  assert {
    condition = alltrue([
      !strcontains(aws_iam_role_policy.deploy.policy, "ecs:Create"),
      !strcontains(aws_iam_role_policy.deploy.policy, "ecs:Delete"),
      !strcontains(aws_iam_role_policy.deploy.policy, "ecs:RunTask"),
      !strcontains(aws_iam_role_policy.deploy.policy, "ecr:"),
      !strcontains(aws_iam_role_policy.deploy.policy, "s3:"),
      !strcontains(aws_iam_role_policy.deploy.policy, "iam:Create"),
      !strcontains(aws_iam_role_policy.deploy.policy, "iam:Attach"),
      !strcontains(aws_iam_role_policy.deploy.policy, "iam:Put"),
      !strcontains(aws_iam_role_policy.deploy.policy, "sts:"),
      !strcontains(aws_iam_role_policy.deploy.policy, "ec2:"),
    ])
    error_message = "No create or delete, no task running, no ECR, state, EC2, or IAM-changing permissions."
  }
}

run "custom_environment_and_branch" {
  command = plan
  variables {
    github_environment = "staging"
    branch             = "release"
  }

  assert {
    condition = (
      jsondecode(aws_iam_role.deployer.assume_role_policy).Statement[0].Condition.StringEquals["token.actions.githubusercontent.com:environment"] == "staging" &&
      jsondecode(aws_iam_role.deployer.assume_role_policy).Statement[0].Condition.StringEquals["token.actions.githubusercontent.com:ref"] == "refs/heads/release" &&
      jsondecode(aws_iam_role.deployer.assume_role_policy).Statement[0].Condition.StringEquals["token.actions.githubusercontent.com:sub"] == "repo:example-owner@1111/example-repo@2222:environment:staging"
    )
    error_message = "Environment and branch inputs must change the trust."
  }
}

run "reject_wildcard_environment" {
  command = plan
  variables { github_environment = "*" }
  expect_failures = [var.github_environment]
}

run "reject_wildcard_branch" {
  command = plan
  variables { branch = "*" }
  expect_failures = [var.branch]
}

run "reject_wildcard_service" {
  command = plan
  variables { service_name = "launchpad-*" }
  expect_failures = [var.service_name]
}

run "reject_wildcard_family" {
  command = plan
  variables { task_definition_family = "*" }
  expect_failures = [var.task_definition_family]
}

run "reject_wildcard_cluster" {
  command = plan
  variables { cluster_name = "*" }
  expect_failures = [var.cluster_name]
}

run "reject_wildcard_execution_role" {
  command = plan
  variables { execution_role_arn = "arn:aws:iam::123456789012:role/*" }
  expect_failures = [var.execution_role_arn]
}

run "reject_wildcard_repository_and_owner" {
  command = plan
  variables { github_repository = "*" }
  expect_failures = [var.github_repository]
}

run "reject_non_numeric_ids" {
  command = plan
  variables { github_repository_id = "example-repo" }
  expect_failures = [var.github_repository_id]
}

run "reject_wrong_provider" {
  command = plan
  variables { oidc_provider_arn = "arn:aws:iam::123456789012:oidc-provider/accounts.google.com" }
  expect_failures = [var.oidc_provider_arn]
}

run "reject_bad_account" {
  command = plan
  variables { account_id = "123" }
  expect_failures = [var.account_id]
}
