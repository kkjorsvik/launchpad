mock_provider "aws" {}

variables {
  role_name            = "launchpad-dev-image-publisher"
  oidc_provider_arn    = "arn:aws:iam::123456789012:oidc-provider/token.actions.githubusercontent.com"
  github_owner         = "example-owner"
  github_owner_id      = "1111"
  github_repository    = "example-repo"
  github_repository_id = "2222"
  ecr_repository_arn   = "arn:aws:ecr:us-east-1:123456789012:repository/launchpad/dev/example-api"
}

run "trust_is_one_repository_and_branch" {
  command = plan

  assert {
    condition = jsondecode(aws_iam_role.publisher.assume_role_policy).Statement[0].Condition.StringEquals == {
      "token.actions.githubusercontent.com:aud"                 = "sts.amazonaws.com"
      "token.actions.githubusercontent.com:sub"                 = "repo:example-owner@1111/example-repo@2222:ref:refs/heads/main"
      "token.actions.githubusercontent.com:repository_owner_id" = "1111"
      "token.actions.githubusercontent.com:repository_id"       = "2222"
      "token.actions.githubusercontent.com:ref"                 = "refs/heads/main"
    }
    error_message = "Trust must match the audience, the immutable subject, and the exact repository and branch."
  }
  assert {
    condition     = jsondecode(aws_iam_role.publisher.assume_role_policy).Statement[0].Action == "sts:AssumeRoleWithWebIdentity" && jsondecode(aws_iam_role.publisher.assume_role_policy).Statement[0].Principal.Federated == var.oidc_provider_arn
    error_message = "Only the GitHub OIDC provider may assume the role, via web identity."
  }
  assert {
    condition     = !strcontains(aws_iam_role.publisher.assume_role_policy, "*") && !strcontains(aws_iam_role.publisher.assume_role_policy, "StringLike")
    error_message = "Trust must not contain wildcards or pattern conditions."
  }
  assert {
    condition     = aws_iam_role.publisher.max_session_duration == 3600
    error_message = "Credentials should last at most one hour."
  }
}

run "permissions_are_push_to_one_repository" {
  command = plan

  assert {
    condition = jsondecode(aws_iam_role_policy.push.policy).Statement[0].Action == [
      "ecr:BatchCheckLayerAvailability",
      "ecr:BatchGetImage",
      "ecr:CompleteLayerUpload",
      "ecr:InitiateLayerUpload",
      "ecr:PutImage",
      "ecr:UploadLayerPart",
    ]
    error_message = "Push actions must be exactly the documented set."
  }
  assert {
    condition     = jsondecode(aws_iam_role_policy.push.policy).Statement[0].Resource == var.ecr_repository_arn
    error_message = "Push actions must be limited to the one repository ARN."
  }
  assert {
    condition = (
      length(jsondecode(aws_iam_role_policy.push.policy).Statement) == 2 &&
      jsondecode(aws_iam_role_policy.push.policy).Statement[1].Action == "ecr:GetAuthorizationToken" &&
      jsondecode(aws_iam_role_policy.push.policy).Statement[1].Resource == "*"
    )
    error_message = "Only registry login may use a wildcard resource, and it must be the only other statement."
  }
  assert {
    condition     = !strcontains(aws_iam_role_policy.push.policy, "ecr:Delete") && !strcontains(aws_iam_role_policy.push.policy, "iam:")
    error_message = "No delete or IAM permissions."
  }
}

run "custom_branch" {
  command = plan
  variables { branch = "release" }

  assert {
    condition     = jsondecode(aws_iam_role.publisher.assume_role_policy).Statement[0].Condition.StringEquals["token.actions.githubusercontent.com:ref"] == "refs/heads/release"
    error_message = "The branch input must change the trusted ref."
  }
}

run "reject_wildcard_branch" {
  command = plan
  variables { branch = "*" }
  expect_failures = [var.branch]
}

run "reject_wildcard_repository" {
  command = plan
  variables { github_repository = "*" }
  expect_failures = [var.github_repository]
}

run "reject_wildcard_owner" {
  command = plan
  variables { github_owner = "example-*" }
  expect_failures = [var.github_owner]
}

run "reject_non_numeric_repository_id" {
  command = plan
  variables { github_repository_id = "example-repo" }
  expect_failures = [var.github_repository_id]
}

run "reject_non_numeric_owner_id" {
  command = plan
  variables { github_owner_id = "*" }
  expect_failures = [var.github_owner_id]
}

run "reject_wildcard_ecr_arn" {
  command = plan
  variables { ecr_repository_arn = "arn:aws:ecr:us-east-1:123456789012:repository/*" }
  expect_failures = [var.ecr_repository_arn]
}

run "reject_wrong_provider_arn" {
  command = plan
  variables { oidc_provider_arn = "arn:aws:iam::123456789012:oidc-provider/accounts.google.com" }
  expect_failures = [var.oidc_provider_arn]
}

run "reject_bad_role_name" {
  command = plan
  variables { role_name = "bad name*" }
  expect_failures = [var.role_name]
}
