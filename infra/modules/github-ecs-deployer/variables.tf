variable "role_name" {
  description = "Name of the IAM role a GitHub Actions deploy job assumes."
  type        = string
  nullable    = false

  validation {
    condition     = can(regex("^[A-Za-z0-9+=,.@_-]{1,64}$", var.role_name))
    error_message = "Use 1-64 characters from letters, digits, and + = , . @ _ -."
  }
}

variable "oidc_provider_arn" {
  description = "ARN of the account's GitHub Actions IAM OIDC provider."
  type        = string
  nullable    = false

  validation {
    condition     = can(regex("^arn:aws:iam::[0-9]{12}:oidc-provider/token\\.actions\\.githubusercontent\\.com$", var.oidc_provider_arn))
    error_message = "Supply the ARN of the GitHub Actions OIDC provider."
  }
}

variable "github_owner" {
  description = "GitHub user or organization login that owns the repository."
  type        = string
  nullable    = false

  validation {
    condition     = can(regex("^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$", var.github_owner))
    error_message = "Use a GitHub login: letters, digits, and hyphens, up to 39 characters, with no wildcards."
  }
}

variable "github_owner_id" {
  description = "Numeric immutable GitHub ID of the owner."
  type        = string
  nullable    = false

  validation {
    condition     = can(regex("^[1-9][0-9]{0,19}$", var.github_owner_id))
    error_message = "Supply the numeric GitHub owner ID."
  }
}

variable "github_repository" {
  description = "GitHub repository name, without the owner."
  type        = string
  nullable    = false

  validation {
    condition     = can(regex("^[A-Za-z0-9._-]{1,100}$", var.github_repository))
    error_message = "Use a repository name: letters, digits, . _ - only, with no wildcards."
  }
}

variable "github_repository_id" {
  description = "Numeric immutable GitHub ID of the repository."
  type        = string
  nullable    = false

  validation {
    condition     = can(regex("^[1-9][0-9]{0,19}$", var.github_repository_id))
    error_message = "Supply the numeric GitHub repository ID."
  }
}

variable "github_environment" {
  description = "Name of the GitHub Environment the deploy job must run in (where approvals are enforced)."
  type        = string
  nullable    = false

  validation {
    condition     = can(regex("^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$", var.github_environment))
    error_message = "Use one exact environment name; wildcards are not allowed."
  }
}

variable "branch" {
  description = "The single branch whose workflow runs may deploy."
  type        = string
  default     = "main"
  nullable    = false

  validation {
    condition     = can(regex("^[A-Za-z0-9][A-Za-z0-9._/-]{0,99}$", var.branch))
    error_message = "Use one exact branch name; wildcards are not allowed."
  }
}

variable "account_id" {
  description = "AWS account ID that owns the cluster and service."
  type        = string
  nullable    = false

  validation {
    condition     = can(regex("^[0-9]{12}$", var.account_id))
    error_message = "Supply a 12-digit AWS account ID."
  }
}

variable "region" {
  description = "AWS region of the cluster and service."
  type        = string
  default     = "us-east-1"
  nullable    = false

  validation {
    condition     = can(regex("^[a-z]{2}-[a-z]+-[0-9]$", var.region))
    error_message = "Supply a region such as us-east-1."
  }
}

variable "cluster_name" {
  description = "ECS cluster the service runs in."
  type        = string
  nullable    = false

  validation {
    condition     = can(regex("^[a-zA-Z][a-zA-Z0-9_-]{0,254}$", var.cluster_name))
    error_message = "Use one exact cluster name; wildcards are not allowed."
  }
}

variable "service_name" {
  description = "The one ECS service this role may update."
  type        = string
  nullable    = false

  validation {
    condition     = can(regex("^[a-zA-Z][a-zA-Z0-9_-]{0,254}$", var.service_name))
    error_message = "Use one exact service name; wildcards are not allowed."
  }
}

variable "task_definition_family" {
  description = "Task definition family the service may be pointed at."
  type        = string
  nullable    = false

  validation {
    condition     = can(regex("^[a-zA-Z][a-zA-Z0-9_-]{0,254}$", var.task_definition_family))
    error_message = "Use one exact family name; wildcards are not allowed."
  }
}

variable "execution_role_arn" {
  description = "The one task execution role this role may pass to ECS."
  type        = string
  nullable    = false

  validation {
    condition     = can(regex("^arn:aws:iam::[0-9]{12}:role/[A-Za-z0-9+=,.@_-]+$", var.execution_role_arn))
    error_message = "Supply one exact IAM role ARN, with no wildcards."
  }
}

variable "tags" {
  description = "Resource tags; do not put secrets or personal information in tags."
  type        = map(string)
  default     = {}
  nullable    = false
}
