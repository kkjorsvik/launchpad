output "service_url" {
  description = "Public URL of the development service (HTTP only; no domain or certificate yet)."
  value       = "http://${module.service.alb_dns_name}"
}

output "service_name" {
  description = "ECS service name."
  value       = module.service.service_name
}

output "task_definition_arn" {
  description = "Task definition revision currently deployed."
  value       = module.service.task_definition_arn
}

output "deployed_image_digest" {
  description = "Image digest this stack runs."
  value       = var.image_digest
}
