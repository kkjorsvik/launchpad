variable "name" {
  description = "Name prefix for the load balancer, service, and related resources (max 20 characters)."
  type        = string
  nullable    = false

  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{1,19}$", var.name))
    error_message = "Use 2-20 lowercase letters, digits, and hyphens, starting with a letter."
  }
}

variable "vpc_id" {
  description = "VPC the service runs in."
  type        = string
  nullable    = false
}

variable "subnet_ids" {
  description = "Public subnets in at least two availability zones for the load balancer and tasks."
  type        = list(string)
  nullable    = false

  validation {
    condition     = length(var.subnet_ids) >= 2
    error_message = "A load balancer needs subnets in at least two availability zones."
  }
}

variable "cluster_name" {
  description = "Existing ECS cluster to run the service in."
  type        = string
  nullable    = false
}

variable "execution_role_arn" {
  description = "Task execution role used by ECS to pull the image and write logs."
  type        = string
  nullable    = false

  validation {
    condition     = can(regex("^arn:aws:iam::[0-9]{12}:role/[A-Za-z0-9+=,.@_/-]+$", var.execution_role_arn))
    error_message = "Supply an IAM role ARN."
  }
}

variable "log_group_name" {
  description = "Existing CloudWatch log group for container logs."
  type        = string
  nullable    = false
}

variable "region" {
  description = "AWS region of the service."
  type        = string
  default     = "us-east-1"
  nullable    = false
}

variable "image" {
  description = "Image reference pinned by digest (repository@sha256:...). Tags are rejected so what runs is exactly what was published."
  type        = string
  nullable    = false

  validation {
    condition     = can(regex("^[a-z0-9][a-z0-9.-]*(:[0-9]+)?/[a-z0-9._/-]+@sha256:[a-f0-9]{64}$", var.image))
    error_message = "Use an image pinned by digest: registry/repository@sha256:<64 hex characters>."
  }
}

variable "container_port" {
  description = "Port the container listens on."
  type        = number
  default     = 8000
  nullable    = false

  validation {
    condition     = var.container_port >= 1024 && var.container_port <= 65535 && floor(var.container_port) == var.container_port
    error_message = "Use a whole unprivileged port from 1024 to 65535."
  }
}

variable "health_check_path" {
  description = "HTTP path the load balancer and container check for liveness."
  type        = string
  default     = "/health"
  nullable    = false

  validation {
    condition     = can(regex("^/[A-Za-z0-9/_.-]*$", var.health_check_path))
    error_message = "Use an absolute path such as /health."
  }
}

variable "cpu" {
  description = "Task CPU units (256 = 0.25 vCPU)."
  type        = number
  default     = 256
  nullable    = false

  validation {
    condition     = contains([256, 512, 1024], var.cpu)
    error_message = "Use 256, 512, or 1024 CPU units for this module."
  }
}

variable "memory" {
  description = "Task memory in MiB; must be a Fargate-valid pair with cpu."
  type        = number
  default     = 512
  nullable    = false

  validation {
    condition     = contains([512, 1024, 2048], var.memory)
    error_message = "Use 512, 1024, or 2048 MiB for this module."
  }
}

variable "desired_count" {
  description = "Number of running tasks; 0 stops the service without deleting it."
  type        = number
  default     = 1
  nullable    = false

  validation {
    condition     = var.desired_count >= 0 && var.desired_count <= 4 && floor(var.desired_count) == var.desired_count
    error_message = "Use a whole number from 0 to 4."
  }
}

variable "alb_ingress_cidrs" {
  description = "IPv4 ranges allowed to reach the load balancer on port 80."
  type        = list(string)
  nullable    = false

  validation {
    condition     = length(var.alb_ingress_cidrs) > 0 && alltrue([for c in var.alb_ingress_cidrs : can(cidrhost(c, 0))])
    error_message = "Supply at least one valid IPv4 CIDR range."
  }
}

variable "tags" {
  description = "Resource tags; do not put secrets or personal information in tags."
  type        = map(string)
  default     = {}
  nullable    = false
}

variable "container_command" {
  description = "Optional override of the container's start command. Leave null in normal use; set it only to rehearse a failing release."
  type        = list(string)
  default     = null

  validation {
    condition     = var.container_command == null ? true : length(var.container_command) > 0
    error_message = "Supply at least one command element, or leave it null."
  }
}
