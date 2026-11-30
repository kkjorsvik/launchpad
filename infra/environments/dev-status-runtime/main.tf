provider "aws" {
  region              = "us-east-1"
  allowed_account_ids = [var.expected_account_id]
}

locals {
  tags = {
    Project     = "launchpad"
    Environment = "dev"
    ManagedBy   = "terraform"
    Lifecycle   = "ephemeral"
    Service     = "status-api"
  }

  registry = "${var.expected_account_id}.dkr.ecr.us-east-1.amazonaws.com"
}

# The long-lived foundation is found by name and tag, not by reading its state.
data "aws_vpc" "platform" {
  filter {
    name   = "tag:Name"
    values = ["launchpad-dev"]
  }
  filter {
    name   = "tag:Project"
    values = ["launchpad"]
  }
}

data "aws_subnets" "public" {
  filter {
    name   = "vpc-id"
    values = [data.aws_vpc.platform.id]
  }
  filter {
    name   = "tag:Project"
    values = ["launchpad"]
  }
}

module "service" {
  source = "../../modules/alb-fargate-service"

  name               = "launchpad-status-dev"
  vpc_id             = data.aws_vpc.platform.id
  subnet_ids         = sort(data.aws_subnets.public.ids)
  cluster_name       = "launchpad-dev"
  execution_role_arn = "arn:aws:iam::${var.expected_account_id}:role/launchpad-status-dev-task-execution"
  log_group_name     = "/launchpad/dev/status-api"
  image              = "${local.registry}/launchpad/dev/status-api@${var.image_digest}"
  container_port     = 9000
  health_check_path  = "/live"
  desired_count      = var.desired_count
  container_command  = var.container_command
  alb_ingress_cidrs  = var.alb_ingress_cidrs
  tags               = local.tags
}
