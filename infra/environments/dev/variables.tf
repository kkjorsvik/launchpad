variable "expected_account_id" {
  description = "Intended AWS account ID, supplied locally; prevents using a different account by mistake."
  type        = string
  nullable    = false
  validation {
    condition     = can(regex("^[0-9]{12}$", var.expected_account_id))
    error_message = "Supply the intended 12-digit AWS account ID."
  }
}

variable "github_owner_id" {
  description = "Numeric immutable GitHub ID of the repository owner, supplied locally."
  type        = string
  nullable    = false
}

variable "github_repository_id" {
  description = "Numeric immutable GitHub ID of this repository, supplied locally."
  type        = string
  nullable    = false
}
