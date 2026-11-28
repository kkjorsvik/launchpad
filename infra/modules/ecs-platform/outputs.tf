output "cluster_name" {
  description = "ECS cluster name."
  value       = aws_ecs_cluster.this.name
}

output "cluster_arn" {
  description = "ECS cluster ARN."
  value       = aws_ecs_cluster.this.arn
}

output "log_group_name" {
  description = "CloudWatch log group name for task logs."
  value       = aws_cloudwatch_log_group.tasks.name
}

output "execution_role_arn" {
  description = "Task execution role ARN for task definitions."
  value       = aws_iam_role.execution.arn
}

output "execution_assume_role_policy" {
  description = "Trust policy JSON, for review."
  value       = aws_iam_role.execution.assume_role_policy
}

output "execution_permissions_policy" {
  description = "Permissions policy JSON, for review."
  value       = aws_iam_role_policy.execution.policy
}
