mock_provider "aws" {}

variables {
  expected_account_id = "123456789012"
}

run "foundation_is_dedicated_and_scoped" {
  command = plan

  assert {
    condition     = output.cluster_name == "launchpad-dev" && output.log_group_name == "/launchpad/dev/example-api"
    error_message = "The cluster and log group must use the Launchpad development names."
  }
  assert {
    condition     = length(output.public_subnet_ids) == 2
    error_message = "Two public subnets are needed for a load balancer."
  }
  assert {
    condition     = jsondecode(module.platform.execution_permissions_policy).Statement[0].Resource == "arn:aws:ecr:us-east-1:123456789012:repository/launchpad/dev/example-api"
    error_message = "Image pulls must be limited to the Launchpad development repository."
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

run "status_identity_is_scoped_without_expanding_original_service" {
  command = plan

  assert {
    condition     = output.status_log_group_name == "/launchpad/dev/status-api" && output.log_group_name == "/launchpad/dev/example-api" && output.cluster_name == "launchpad-dev"
    error_message = "Services must have separate log groups while preserving the existing cluster."
  }
  assert {
    condition     = module.status_identity.execution_role_name == "launchpad-status-dev-task-execution"
    error_message = "The status execution role must have its own name."
  }
  assert {
    condition     = jsondecode(module.status_identity.execution_permissions_policy).Statement[0].Resource == "arn:aws:ecr:us-east-1:123456789012:repository/launchpad/dev/status-api" && jsondecode(module.platform.execution_permissions_policy).Statement[0].Resource == "arn:aws:ecr:us-east-1:123456789012:repository/launchpad/dev/example-api"
    error_message = "Each execution role must pull only its own repository."
  }
  assert {
    condition     = jsondecode(module.status_identity.execution_permissions_policy).Statement[2].Resource == "arn:aws:logs:us-east-1:123456789012:log-group:/launchpad/dev/status-api:*" && jsondecode(module.platform.execution_permissions_policy).Statement[2].Resource == "arn:aws:logs:us-east-1:123456789012:log-group:/launchpad/dev/example-api:*"
    error_message = "Each execution role must write only its own log group."
  }
}
