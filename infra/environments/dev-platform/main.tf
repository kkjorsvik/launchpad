provider "aws" {
  region              = "us-east-1"
  allowed_account_ids = [var.expected_account_id]
}

locals {
  tags = {
    Project     = "launchpad"
    Environment = "dev"
    ManagedBy   = "terraform"
  }

  # The repository is owned by the dev root; its ARN is deterministic, so no lookup
  # or cross-state dependency is needed.
  ecr_repository_arn = "arn:aws:ecr:us-east-1:${var.expected_account_id}:repository/launchpad/dev/example-api"
}

module "network" {
  source = "../../modules/network"

  name = "launchpad-dev"
  tags = local.tags
}

module "platform" {
  source = "../../modules/ecs-platform"

  name               = "launchpad-dev"
  account_id         = var.expected_account_id
  region             = "us-east-1"
  ecr_repository_arn = local.ecr_repository_arn
  log_group_name     = "/launchpad/dev/example-api"
  log_retention_days = 7
  tags               = local.tags
}

# The status service shares the existing cluster, but has its own pull/log scope.
module "status_identity" {
  source = "../../modules/ecs-service-identity"

  name               = "launchpad-status-dev"
  account_id         = var.expected_account_id
  region             = "us-east-1"
  ecr_repository_arn = "arn:aws:ecr:us-east-1:${var.expected_account_id}:repository/launchpad/dev/status-api"
  log_group_name     = "/launchpad/dev/status-api"
  log_retention_days = 7
  tags               = merge(local.tags, { Service = "status-api" })
}
