output "role_arn" {
  description = "Role ARN for the GitHub Actions workflow to assume."
  value       = aws_iam_role.publisher.arn
}

output "role_name" {
  description = "Role name."
  value       = aws_iam_role.publisher.name
}

output "assume_role_policy" {
  description = "Trust policy JSON, for review: who may assume the role."
  value       = aws_iam_role.publisher.assume_role_policy
}

output "permissions_policy" {
  description = "Permissions policy JSON, for review: what the role may do."
  value       = aws_iam_role_policy.push.policy
}
