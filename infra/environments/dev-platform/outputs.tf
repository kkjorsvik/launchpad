output "vpc_id" {
  description = "Launchpad development VPC."
  value       = module.network.vpc_id
}

output "public_subnet_ids" {
  description = "Public subnets for the load balancer and tasks."
  value       = module.network.public_subnet_ids
}

output "cluster_name" {
  description = "ECS cluster for Launchpad development services."
  value       = module.platform.cluster_name
}

output "cluster_arn" {
  description = "ECS cluster ARN."
  value       = module.platform.cluster_arn
}

output "log_group_name" {
  description = "Task log group."
  value       = module.platform.log_group_name
}

output "execution_role_arn" {
  description = "Role ECS uses to start tasks."
  value       = module.platform.execution_role_arn
}

output "status_execution_role_arn" {
  description = "Role ECS will use to start status API tasks."
  value       = module.status_identity.execution_role_arn
}

output "status_log_group_name" {
  description = "Separate status API task log group."
  value       = module.status_identity.log_group_name
}
