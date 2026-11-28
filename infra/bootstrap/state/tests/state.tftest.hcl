mock_provider "aws" {
  mock_resource "aws_s3_bucket" {
    defaults = {
      id  = "launchpad-tfstate-testonly123"
      arn = "arn:aws:s3:::launchpad-tfstate-testonly123"
    }
  }
}

variables {
  expected_account_id = "123456789012"
  bucket_suffix       = "testonly123"
}

run "bucket_protections" {
  command = plan
  assert {
    condition     = output.bucket_name == "launchpad-tfstate-testonly123" && !aws_s3_bucket.state.force_destroy
    error_message = "Use the dedicated name and never automatically empty the state bucket."
  }
  assert {
    condition = (
      aws_s3_bucket_public_access_block.state.block_public_acls &&
      aws_s3_bucket_public_access_block.state.block_public_policy &&
      aws_s3_bucket_public_access_block.state.ignore_public_acls &&
      aws_s3_bucket_public_access_block.state.restrict_public_buckets
    )
    error_message = "Every public-access block must be enabled."
  }
  assert {
    condition     = one(aws_s3_bucket_ownership_controls.state.rule).object_ownership == "BucketOwnerEnforced"
    error_message = "ACLs must be disabled."
  }
  assert {
    condition     = one(aws_s3_bucket_versioning.state.versioning_configuration).status == "Enabled"
    error_message = "State version history must be enabled."
  }
  assert {
    condition     = one(one(aws_s3_bucket_server_side_encryption_configuration.state.rule).apply_server_side_encryption_by_default).sse_algorithm == "AES256"
    error_message = "SSE-S3 encryption must be explicit."
  }
}

run "tls_policy" {
  command = plan
  override_resource {
    override_during = plan
    target          = aws_s3_bucket.state
    values = {
      id  = "launchpad-tfstate-testonly123"
      arn = "arn:aws:s3:::launchpad-tfstate-testonly123"
    }
  }
  assert {
    condition = jsondecode(aws_s3_bucket_policy.state.policy) == {
      Version = "2012-10-17"
      Statement = [{
        Sid       = "DenyInsecureTransport"
        Effect    = "Deny"
        Principal = "*"
        Action    = "s3:*"
        Resource  = ["arn:aws:s3:::launchpad-tfstate-testonly123", "arn:aws:s3:::launchpad-tfstate-testonly123/*"]
        Condition = { Bool = { "aws:SecureTransport" = "false" } }
      }]
    }
    error_message = "Deny insecure transport on both bucket and objects without granting access."
  }
}

run "reject_invalid_account" {
  command = plan
  variables { expected_account_id = "wrong-account" }
  expect_failures = [var.expected_account_id]
}

run "reject_unsafe_suffix" {
  command = plan
  variables { bucket_suffix = "Invalid.Name" }
  expect_failures = [var.bucket_suffix]
}

run "reject_short_suffix" {
  command = plan
  variables { bucket_suffix = "short" }
  expect_failures = [var.bucket_suffix]
}

run "reject_long_suffix" {
  command = plan
  variables { bucket_suffix = "abcdefghijklmnopqrstuvwxyz" }
  expect_failures = [var.bucket_suffix]
}
