resource "aws_ecs_cluster" "this" {
  name = var.name

  # Container Insights adds CloudWatch metric charges; leave it off for dev.
  setting {
    name  = "containerInsights"
    value = "disabled"
  }

  tags = var.tags
}

resource "aws_cloudwatch_log_group" "tasks" {
  name              = var.log_group_name
  retention_in_days = var.log_retention_days

  tags = var.tags
}

# The execution role is what ECS itself uses to start a task: pull the image and
# write logs. It is not the application's identity; the app gets no AWS access.
resource "aws_iam_role" "execution" {
  name                 = "${var.name}-task-execution"
  description          = "ECS starts Launchpad tasks: pull one image repository and write one log group."
  max_session_duration = 3600

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Sid       = "EcsTasksInThisAccount"
      Effect    = "Allow"
      Principal = { Service = "ecs-tasks.amazonaws.com" }
      Action    = "sts:AssumeRole"
      Condition = {
        StringEquals = { "aws:SourceAccount" = var.account_id }
        ArnLike      = { "aws:SourceArn" = "arn:aws:ecs:${var.region}:${var.account_id}:*" }
      }
    }]
  })

  tags = var.tags
}

resource "aws_iam_role_policy" "execution" {
  name = "pull-one-repository-and-write-one-log-group"
  role = aws_iam_role.execution.id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Sid    = "PullImagesFromOneRepository"
        Effect = "Allow"
        Action = [
          "ecr:BatchCheckLayerAvailability",
          "ecr:BatchGetImage",
          "ecr:GetDownloadUrlForLayer",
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
      {
        Sid      = "WriteOneLogGroup"
        Effect   = "Allow"
        Action   = ["logs:CreateLogStream", "logs:PutLogEvents"]
        Resource = "arn:aws:logs:${var.region}:${var.account_id}:log-group:${var.log_group_name}:*"
      },
    ]
  })
}
