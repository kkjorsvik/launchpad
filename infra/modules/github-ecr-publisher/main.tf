locals {
  provider_host = "token.actions.githubusercontent.com"

  # GitHub issues an immutable subject for this repository: names are paired
  # with numeric IDs so a renamed or reclaimed name cannot match.
  subject = "repo:${var.github_owner}@${var.github_owner_id}/${var.github_repository}@${var.github_repository_id}:ref:refs/heads/${var.branch}"
}

resource "aws_iam_role" "publisher" {
  name                 = var.role_name
  description          = "GitHub Actions publishes images to one Launchpad ECR repository."
  max_session_duration = 3600

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Sid       = "GitHubActionsMainBranch"
      Effect    = "Allow"
      Principal = { Federated = var.oidc_provider_arn }
      Action    = "sts:AssumeRoleWithWebIdentity"
      Condition = {
        StringEquals = {
          "${local.provider_host}:aud"                 = "sts.amazonaws.com"
          "${local.provider_host}:sub"                 = local.subject
          "${local.provider_host}:repository_owner_id" = var.github_owner_id
          "${local.provider_host}:repository_id"       = var.github_repository_id
          "${local.provider_host}:ref"                 = "refs/heads/${var.branch}"
        }
      }
    }]
  })

  tags = var.tags
}

resource "aws_iam_role_policy" "push" {
  name = "push-to-one-repository"
  role = aws_iam_role.publisher.id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Sid    = "PushImagesToOneRepository"
        Effect = "Allow"
        Action = [
          "ecr:BatchCheckLayerAvailability",
          "ecr:BatchGetImage",
          "ecr:CompleteLayerUpload",
          "ecr:InitiateLayerUpload",
          "ecr:PutImage",
          "ecr:UploadLayerPart",
        ]
        Resource = var.ecr_repository_arn
      },
      {
        # GetAuthorizationToken cannot be limited to a repository.
        Sid      = "RegistryLogin"
        Effect   = "Allow"
        Action   = "ecr:GetAuthorizationToken"
        Resource = "*"
      },
    ]
  })
}
