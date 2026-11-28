variable "expected_account_id" {
  description = "Intended AWS account ID, supplied locally; prevents using a different account by mistake."
  type        = string
  nullable    = false
  validation {
    condition     = can(regex("^[0-9]{12}$", var.expected_account_id))
    error_message = "Supply the intended 12-digit AWS account ID."
  }
}
