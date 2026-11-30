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
  alb_ingress_cidrs   = ["192.0.2.10/32"]
  image_digest        = "sha256:8e229026528ed47ddc89687aa2247206820c4fc179702ab58a58e6f5bbfc04ec"
}

run "runs_the_pinned_image_in_the_platform" {
  command = plan

  assert {
    condition     = jsondecode(module.service.container_definitions)[0].image == "123456789012.dkr.ecr.us-east-1.amazonaws.com/launchpad/dev/status-api@sha256:8e229026528ed47ddc89687aa2247206820c4fc179702ab58a58e6f5bbfc04ec"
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

run "status_service_contract" {
  command = plan

  assert {
    condition     = output.service_name == "launchpad-status-dev"
    error_message = "The status service must have its own destination name."
  }
  assert {
    condition     = jsondecode(module.service.container_definitions)[0].portMappings[0].containerPort == 9000 && strcontains(jsondecode(module.service.container_definitions)[0].healthCheck.command[1], "http://127.0.0.1:9000/live")
    error_message = "Use the status API's listening port and liveness endpoint."
  }
  assert {
    condition     = jsondecode(module.service.container_definitions)[0].logConfiguration.options["awslogs-group"] == "/launchpad/dev/status-api"
    error_message = "Status logs must be isolated from original API logs."
  }
  assert {
    condition     = jsondecode(module.service.container_definitions)[0].readonlyRootFilesystem && !can(jsondecode(module.service.container_definitions)[0].command)
    error_message = "Keep a read-only filesystem and the image's normal command."
  }
}
