mock_provider "aws" {}

variables {
  repository_name = "launchpad/example-api"
}

run "secure_defaults" {
  command = plan

  assert {
    condition     = aws_ecr_repository.this.image_tag_mutability == "IMMUTABLE" && !aws_ecr_repository.this.force_delete
    error_message = "Tags must be immutable and nonempty repository deletion must fail."
  }
  assert {
    condition     = one(aws_ecr_repository.this.encryption_configuration).encryption_type == "AES256"
    error_message = "Encryption at rest must be explicit."
  }
  assert {
    condition     = one(aws_ecr_repository.this.image_scanning_configuration).scan_on_push
    error_message = "The repository must scan images on push; the registry has no default coverage."
  }
  assert {
    condition = jsondecode(aws_ecr_lifecycle_policy.this.policy).rules == [{
      rulePriority = 1
      description  = "Expire untagged images after 14 days"
      selection = {
        tagStatus   = "untagged"
        countType   = "sinceImagePushed"
        countUnit   = "days"
        countNumber = 14
      }
      action = { type = "expire" }
    }]
    error_message = "Default cleanup must expire only untagged images after 14 days."
  }
  assert {
    condition     = aws_ecr_lifecycle_policy.this.repository == var.repository_name && output.repository_name == var.repository_name
    error_message = "Policy and output must reference the requested repository."
  }
}

run "custom_inputs" {
  command = plan
  variables {
    repository_name         = "launchpad/test-api"
    untagged_retention_days = 30
    tags                    = { Project = "launchpad" }
  }
  assert {
    condition     = jsondecode(aws_ecr_lifecycle_policy.this.policy).rules[0].selection.countNumber == 30 && aws_ecr_repository.this.tags["Project"] == "launchpad" && output.repository_name == "launchpad/test-api"
    error_message = "Custom name, retention, and tags must be preserved."
  }
}

run "reject_invalid_name" {
  command = plan
  variables { repository_name = "Launchpad/Invalid" }
  expect_failures = [var.repository_name]
}

run "reject_short_name" {
  command = plan
  variables { repository_name = "a" }
  expect_failures = [var.repository_name]
}

run "reject_long_name" {
  command = plan
  variables { repository_name = join("", [for i in range(257) : "a"]) }
  expect_failures = [var.repository_name]
}

run "reject_empty_namespace" {
  command = plan
  variables { repository_name = "launchpad//api" }
  expect_failures = [var.repository_name]
}

run "reject_zero_retention" {
  command = plan
  variables { untagged_retention_days = 0 }
  expect_failures = [var.untagged_retention_days]
}

run "reject_fractional_retention" {
  command = plan
  variables { untagged_retention_days = 1.5 }
  expect_failures = [var.untagged_retention_days]
}
