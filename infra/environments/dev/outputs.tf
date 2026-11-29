output "repository_name" {
  description = "Launchpad development repository name."
  value       = module.api_registry.repository_name
}
output "repository_arn" {
  description = "Repository ARN for future scoped access."
  value       = module.api_registry.repository_arn
}
output "repository_url" {
  description = "Image push destination for future CI."
  value       = module.api_registry.repository_url
}
output "image_publisher_role_arn" {
  description = "Role the main-branch publish workflow assumes."
  value       = module.image_publisher.role_arn
}
output "ecs_deployer_role_arn" {
  description = "Role the approved deploy job assumes."
  value       = module.ecs_deployer.role_arn
}

output "status_repository_name" {
  description = "Status API repository name; publishing access is configured separately."
  value       = module.status_registry.repository_name
}

output "status_repository_arn" {
  description = "Status API repository ARN for future service-scoped permissions."
  value       = module.status_registry.repository_arn
}

output "status_repository_url" {
  description = "Status API image destination; no publisher is granted access by this output."
  value       = module.status_registry.repository_url
}

output "status_image_publisher_role_arn" {
  description = "Status API publisher role ARN for a separately configured GitHub Actions secret."
  value       = module.status_image_publisher.role_arn
}
