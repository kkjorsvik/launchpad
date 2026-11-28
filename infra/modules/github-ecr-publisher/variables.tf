variable "role_name" {
  description = "Name of the IAM role GitHub Actions assumes to push images."
  type        = string
  nullable    = false

  validation {
    condition     = can(regex("^[A-Za-z0-9+=,.@_-]{1,64}$", var.role_name))
    error_message = "Use 1-64 characters from letters, digits, and + = , . @ _ -."
  }
}

variable "oidc_provider_arn" {
  description = "ARN of the account's GitHub Actions IAM OIDC provider (token.actions.githubusercontent.com)."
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
  description = "Numeric immutable GitHub ID of the owner; names can be renamed or reclaimed."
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

variable "branch" {
  description = "The single branch whose workflow runs may assume the role."
  type        = string
  default     = "main"
  nullable    = false

  validation {
    condition     = can(regex("^[A-Za-z0-9][A-Za-z0-9._/-]{0,99}$", var.branch))
    error_message = "Use one exact branch name; wildcards are not allowed."
  }
}

variable "ecr_repository_arn" {
  description = "ARN of the one ECR repository the role may push to."
  type        = string
  nullable    = false

  validation {
    condition     = can(regex("^arn:aws:ecr:[a-z0-9-]+:[0-9]{12}:repository/[a-z0-9._/-]+$", var.ecr_repository_arn))
    error_message = "Supply one exact ECR repository ARN, with no wildcards."
  }
}

variable "tags" {
  description = "Resource tags; do not put secrets or personal information in tags."
  type        = map(string)
  default     = {}
  nullable    = false
}
