provider "aws" {
  region              = "us-east-1"
  allowed_account_ids = [var.expected_account_id]
}

module "api_registry" {
  source          = "../../modules/ecr"
  repository_name = "launchpad/dev/example-api"
  tags = {
    Project     = "launchpad"
    Environment = "dev"
    ManagedBy   = "terraform"
  }
}

# The second service gets its own image storage; the original roles stay API-only.
module "status_registry" {
  source          = "../../modules/ecr"
  repository_name = "launchpad/dev/status-api"
  tags = {
    Project     = "launchpad"
    Environment = "dev"
    ManagedBy   = "terraform"
    Service     = "status-api"
  }
}

# Account-wide trust in GitHub's identity provider. It grants nothing by itself:
# each role must still state which repository and branch may assume it.
resource "aws_iam_openid_connect_provider" "github" {
  url            = "https://token.actions.githubusercontent.com"
  client_id_list = ["sts.amazonaws.com"]

  tags = {
    Project     = "launchpad"
    Environment = "dev"
    ManagedBy   = "terraform"
  }
}

module "image_publisher" {
  source = "../../modules/github-ecr-publisher"

  role_name            = "launchpad-dev-image-publisher"
  oidc_provider_arn    = aws_iam_openid_connect_provider.github.arn
  github_owner         = "kkjorsvik"
  github_owner_id      = var.github_owner_id
  github_repository    = "launchpad"
  github_repository_id = var.github_repository_id
  branch               = "main"
  ecr_repository_arn   = module.api_registry.repository_arn

  tags = {
    Project     = "launchpad"
    Environment = "dev"
    ManagedBy   = "terraform"
  }
}

# Reuse the same repository/main trust boundary with a distinct permission scope.
# This role publishes images only; it grants no ECS or task execution access.
module "status_image_publisher" {
  source = "../../modules/github-ecr-publisher"

  role_name            = "launchpad-dev-status-image-publisher"
  oidc_provider_arn    = aws_iam_openid_connect_provider.github.arn
  github_owner         = "kkjorsvik"
  github_owner_id      = var.github_owner_id
  github_repository    = "launchpad"
  github_repository_id = var.github_repository_id
  branch               = "main"
  ecr_repository_arn   = module.status_registry.repository_arn

  tags = {
    Project     = "launchpad"
    Environment = "dev"
    ManagedBy   = "terraform"
    Service     = "status-api"
  }
}

# CI deploy identity: may only point the one development service at new revisions of
# its own task definition, from the approved GitHub Environment, on main.
module "ecs_deployer" {
  source = "../../modules/github-ecs-deployer"

  role_name              = "launchpad-dev-deployer"
  oidc_provider_arn      = aws_iam_openid_connect_provider.github.arn
  github_owner           = "kkjorsvik"
  github_owner_id        = var.github_owner_id
  github_repository      = "launchpad"
  github_repository_id   = var.github_repository_id
  github_environment     = "dev"
  branch                 = "main"
  account_id             = var.expected_account_id
  region                 = "us-east-1"
  cluster_name           = "launchpad-dev"
  service_name           = "launchpad-dev"
  task_definition_family = "launchpad-dev"
  execution_role_arn     = "arn:aws:iam::${var.expected_account_id}:role/launchpad-dev-task-execution"

  tags = {
    Project     = "launchpad"
    Environment = "dev"
    ManagedBy   = "terraform"
  }
}
