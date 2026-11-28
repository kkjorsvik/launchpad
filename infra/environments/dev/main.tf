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
