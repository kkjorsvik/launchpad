mock_provider "aws" {}

variables {
  expected_account_id  = "123456789012"
  github_owner_id      = "1111"
  github_repository_id = "2222"
}

override_resource {
  target          = module.api_registry.aws_ecr_repository.this
  override_during = plan
  values = {
    arn = "arn:aws:ecr:us-east-1:123456789012:repository/launchpad/dev/example-api"
  }
}

override_resource {
  target          = aws_iam_openid_connect_provider.github
  override_during = plan
  values = {
    arn = "arn:aws:iam::123456789012:oidc-provider/token.actions.githubusercontent.com"
  }
}

override_resource {
  target          = module.status_registry.aws_ecr_repository.this
  override_during = plan
  values = {
    arn = "arn:aws:ecr:us-east-1:123456789012:repository/launchpad/dev/status-api"
  }
}

run "development_repository" {
  command = plan
  assert {
    condition     = output.repository_name == "launchpad/dev/example-api"
    error_message = "Development must use its dedicated Launchpad repository namespace."
  }
}

run "publisher_trusts_only_this_repository_main" {
  command = plan
  assert {
    condition     = jsondecode(module.image_publisher.assume_role_policy).Statement[0].Condition.StringEquals["token.actions.githubusercontent.com:sub"] == "repo:kkjorsvik@1111/launchpad@2222:ref:refs/heads/main"
    error_message = "The publish role must trust only this repository's main branch."
  }
  assert {
    condition     = jsondecode(module.image_publisher.permissions_policy).Statement[0].Resource == "arn:aws:ecr:us-east-1:123456789012:repository/launchpad/dev/example-api"
    error_message = "The publish role must be limited to the Launchpad development repository."
  }
  assert {
    condition     = aws_iam_openid_connect_provider.github.url == "https://token.actions.githubusercontent.com" && aws_iam_openid_connect_provider.github.client_id_list == toset(["sts.amazonaws.com"])
    error_message = "The provider must be GitHub's, with only the AWS STS audience."
  }
}

run "deployer_trusts_only_the_approved_environment_and_one_service" {
  command = plan
  assert {
    condition     = jsondecode(module.ecs_deployer.assume_role_policy).Statement[0].Condition.StringEquals["token.actions.githubusercontent.com:sub"] == "repo:kkjorsvik@1111/launchpad@2222:environment:dev"
    error_message = "The deploy role must trust only the dev environment of this repository."
  }
  assert {
    condition     = jsondecode(module.ecs_deployer.permissions_policy).Statement[1].Resource == "arn:aws:ecs:us-east-1:123456789012:service/launchpad-dev/launchpad-dev"
    error_message = "The deploy role may update only the development service."
  }
  assert {
    condition     = jsondecode(module.ecs_deployer.permissions_policy).Statement[3].Resource == "arn:aws:iam::123456789012:role/launchpad-dev-task-execution"
    error_message = "The deploy role may pass only the execution role."
  }
}

run "reject_invalid_account" {
  command = plan
  variables { expected_account_id = "invalid" }
  expect_failures = [var.expected_account_id]
}

run "reject_short_account" {
  command = plan
  variables { expected_account_id = "123" }
  expect_failures = [var.expected_account_id]
}

run "status_repository_is_separate_without_expanding_existing_roles" {
  command = plan

  assert {
    condition     = output.status_repository_name == "launchpad/dev/status-api" && output.status_repository_name != output.repository_name
    error_message = "The status API must have its own repository, leaving the original repository unchanged."
  }
  assert {
    condition     = jsondecode(module.image_publisher.permissions_policy).Statement[0].Resource == "arn:aws:ecr:us-east-1:123456789012:repository/launchpad/dev/example-api"
    error_message = "Adding image storage must not expand the existing publisher's repository scope."
  }
  assert {
    condition     = jsondecode(module.ecs_deployer.permissions_policy).Statement[1].Resource == "arn:aws:ecs:us-east-1:123456789012:service/launchpad-dev/launchpad-dev"
    error_message = "Adding image storage must not expand the existing deployer's service scope."
  }
}

run "status_publisher_trusts_repository_main_and_shared_provider" {
  command = plan

  assert {
    condition = jsondecode(module.status_image_publisher.assume_role_policy).Statement[0].Condition.StringEquals == {
      "token.actions.githubusercontent.com:aud"                 = "sts.amazonaws.com"
      "token.actions.githubusercontent.com:sub"                 = "repo:kkjorsvik@1111/launchpad@2222:ref:refs/heads/main"
      "token.actions.githubusercontent.com:repository_owner_id" = "1111"
      "token.actions.githubusercontent.com:repository_id"       = "2222"
      "token.actions.githubusercontent.com:ref"                 = "refs/heads/main"
    }
    error_message = "Status publishing must retain the exact repository IDs, audience and main branch trust."
  }
  assert {
    condition     = jsondecode(module.status_image_publisher.assume_role_policy).Statement[0].Principal.Federated == aws_iam_openid_connect_provider.github.arn
    error_message = "Status publishing must reuse the existing GitHub OIDC provider."
  }
  assert {
    condition     = module.status_image_publisher.role_name == "launchpad-dev-status-image-publisher" && module.status_image_publisher.role_name != module.image_publisher.role_name
    error_message = "Status publishing needs its own role without replacing the original publisher."
  }
}

run "status_publisher_permissions_are_status_images_only" {
  command = plan

  assert {
    condition = jsondecode(module.status_image_publisher.permissions_policy).Statement == [
      {
        Sid    = "PushImagesToOneRepository"
        Effect = "Allow"
        Action = [
          "ecr:BatchCheckLayerAvailability",
          "ecr:BatchGetImage",
          "ecr:CompleteLayerUpload",
          "ecr:InitiateLayerUpload",
          "ecr:PutImage",
          "ecr:UploadLayerPart",
        ]
        Resource = "arn:aws:ecr:us-east-1:123456789012:repository/launchpad/dev/status-api"
      },
      {
        Sid      = "RegistryLogin"
        Effect   = "Allow"
        Action   = "ecr:GetAuthorizationToken"
        Resource = "*"
      },
    ]
    error_message = "Status publisher must grant only the exact status repository push/read actions and registry login, with no IAM, ECS or delete grants."
  }
  assert {
    condition     = jsondecode(module.image_publisher.permissions_policy).Statement[0].Resource == "arn:aws:ecr:us-east-1:123456789012:repository/launchpad/dev/example-api"
    error_message = "The original API publisher must retain its original repository scope."
  }
}
