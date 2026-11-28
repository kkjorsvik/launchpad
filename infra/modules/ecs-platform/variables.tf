variable "name" {
  description = "Name for the ECS cluster and prefix for related resources."
  type        = string
  nullable    = false

  validation {
    condition     = can(regex("^[a-zA-Z][a-zA-Z0-9-]{1,40}$", var.name))
    error_message = "Use 2-41 letters, digits, and hyphens, starting with a letter."
  }
}

variable "account_id" {
  description = "AWS account ID that owns the cluster; used to restrict who may use the execution role."
  type        = string
  nullable    = false

  validation {
    condition     = can(regex("^[0-9]{12}$", var.account_id))
    error_message = "Supply a 12-digit AWS account ID."
  }
}

variable "region" {
  description = "AWS region of the cluster."
  type        = string
  default     = "us-east-1"
  nullable    = false

  validation {
    condition     = can(regex("^[a-z]{2}-[a-z]+-[0-9]$", var.region))
    error_message = "Supply a region such as us-east-1."
  }
}

variable "ecr_repository_arn" {
  description = "ARN of the one ECR repository tasks may pull images from."
  type        = string
  nullable    = false

  validation {
    condition     = can(regex("^arn:aws:ecr:[a-z0-9-]+:[0-9]{12}:repository/[a-z0-9._/-]+$", var.ecr_repository_arn))
    error_message = "Supply one exact ECR repository ARN, with no wildcards."
  }
}

variable "log_group_name" {
  description = "CloudWatch log group the tasks write to."
  type        = string
  nullable    = false

  validation {
    condition     = can(regex("^/[a-zA-Z0-9/_.-]{3,100}$", var.log_group_name))
    error_message = "Use a path-style name such as /launchpad/dev/example-api."
  }
}

variable "log_retention_days" {
  description = "Days to keep logs; short retention keeps cost and exposure small."
  type        = number
  default     = 7
  nullable    = false

  validation {
    condition     = contains([1, 3, 5, 7, 14, 30, 60, 90], var.log_retention_days)
    error_message = "Use a retention value CloudWatch Logs supports: 1, 3, 5, 7, 14, 30, 60, or 90 days."
  }
}

variable "tags" {
  description = "Resource tags; do not put secrets or personal information in tags."
  type        = map(string)
  default     = {}
  nullable    = false
}
