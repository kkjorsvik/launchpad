output "repository_name" {
  description = "Repository name for future policies and integrations."
  value       = aws_ecr_repository.this.name
}

output "repository_arn" {
  description = "Repository ARN for future narrowly scoped IAM permissions."
  value       = aws_ecr_repository.this.arn
}

output "repository_url" {
  description = "Repository URL for future image tagging and pushes."
  value       = aws_ecr_repository.this.repository_url
}
