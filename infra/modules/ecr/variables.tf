variable "repository_name" {
  description = "Private ECR repository name; slash-separated namespaces are supported."
  type        = string
  nullable    = false

  validation {
    condition = (
      length(var.repository_name) >= 2 &&
      length(var.repository_name) <= 256 &&
      can(regex("^[a-z][a-z0-9]*(?:[._-][a-z0-9]+)*(?:/[a-z0-9]+(?:[._-][a-z0-9]+)*)*$", var.repository_name))
    )
    error_message = "Use 2–256 lowercase characters, starting with a letter, with optional single . _ - separators or / namespaces."
  }
}

variable "untagged_retention_days" {
  description = "Expire untagged images this many days after push; tagged releases are retained."
  type        = number
  default     = 14
  nullable    = false

  validation {
    condition     = var.untagged_retention_days >= 1 && floor(var.untagged_retention_days) == var.untagged_retention_days
    error_message = "Retention must be a positive whole number of days."
  }
}

variable "tags" {
  description = "Resource tags; do not put secrets or personal information in tags."
  type        = map(string)
  default     = {}
  nullable    = false
}
