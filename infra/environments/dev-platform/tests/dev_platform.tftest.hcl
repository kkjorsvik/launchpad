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
