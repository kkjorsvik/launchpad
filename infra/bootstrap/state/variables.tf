variable "expected_account_id" {
  description = "Intended AWS account ID, supplied locally and independently verified."
  type        = string
  nullable    = false
  validation {
    condition     = can(regex("^[0-9]{12}$", var.expected_account_id))
    error_message = "Supply the intended 12-digit AWS account ID."
  }
}

variable "bucket_suffix" {
  description = "Locally chosen unique suffix; lowercase letters and digits only. No account ID or personal details."
  type        = string
  nullable    = false
  validation {
    condition     = can(regex("^[a-z0-9]{8,24}$", var.bucket_suffix))
    error_message = "Use 8–24 lowercase letters or digits for the unique bucket suffix."
  }
}
