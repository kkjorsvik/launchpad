output "role_arn" {
  description = "Role ARN for the GitHub Actions deploy job to assume."
  value       = aws_iam_role.deployer.arn
}

output "role_name" {
  description = "Role name."
  value       = aws_iam_role.deployer.name
}

output "assume_role_policy" {
  description = "Trust policy JSON, for review: who may assume the role."
  value       = aws_iam_role.deployer.assume_role_policy
}

output "permissions_policy" {
  description = "Permissions policy JSON, for review: what the role may do."
  value       = aws_iam_role_policy.deploy.policy
}
