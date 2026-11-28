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
