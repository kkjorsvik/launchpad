mock_provider "aws" {}

override_data {
  target          = data.aws_vpc.platform
  override_during = plan
  values          = { id = "vpc-0123456789abcdef0" }
}

override_data {
  target          = data.aws_subnets.public
  override_during = plan
  values          = { ids = ["subnet-0bbbbbbbbbbbbbbbb", "subnet-0aaaaaaaaaaaaaaaa"] }
}

variables {
  expected_account_id = "123456789012"
  image_digest        = "sha256:8e229026528ed47ddc89687aa2247206820c4fc179702ab58a58e6f5bbfc04ec"
}

run "runs_the_pinned_image_in_the_platform" {
  command = plan

  assert {
    condition     = jsondecode(module.service.container_definitions)[0].image == "123456789012.dkr.ecr.us-east-1.amazonaws.com/launchpad/dev/example-api@sha256:8e229026528ed47ddc89687aa2247206820c4fc179702ab58a58e6f5bbfc04ec"
    error_message = "The service must run the Launchpad repository's image pinned by the supplied digest."
  }
  assert {
    condition     = output.deployed_image_digest == var.image_digest
    error_message = "The deployed digest must be reported."
  }
}

run "reject_a_tag_instead_of_a_digest" {
  command = plan
  variables { image_digest = "latest" }
  expect_failures = [var.image_digest]
}

run "reject_invalid_account" {
  command = plan
  variables { expected_account_id = "invalid" }
  expect_failures = [var.expected_account_id]
}
