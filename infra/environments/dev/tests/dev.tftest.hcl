mock_provider "aws" {}

variables {
  expected_account_id = "123456789012"
}

run "development_repository" {
  command = plan
  assert {
    condition     = output.repository_name == "launchpad/dev/example-api"
    error_message = "Development must use its dedicated Launchpad repository namespace."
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
