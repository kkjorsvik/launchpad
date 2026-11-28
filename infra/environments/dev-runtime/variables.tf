variable "expected_account_id" {
  description = "Intended AWS account ID, supplied locally; prevents using a different account by mistake."
  type        = string
  nullable    = false
  validation {
    condition     = can(regex("^[0-9]{12}$", var.expected_account_id))
    error_message = "Supply the intended 12-digit AWS account ID."
  }
}

variable "image_digest" {
  description = "Digest of the published image to run, e.g. sha256:<64 hex>. Tags are never used."
  type        = string
  nullable    = false
  validation {
    condition     = can(regex("^sha256:[a-f0-9]{64}$", var.image_digest))
    error_message = "Supply an image digest in the form sha256:<64 lowercase hex characters>."
  }
}

variable "desired_count" {
  description = "Number of running tasks; 0 stops the service while keeping the stack."
  type        = number
  default     = 1
  nullable    = false
}

variable "alb_ingress_cidrs" {
  description = "IPv4 ranges allowed to reach the load balancer on port 80."
  type        = list(string)
  default     = ["0.0.0.0/0"]
  nullable    = false
}

variable "container_command" {
  description = "Optional override of the container start command, to rehearse a failing release. Leave null normally."
  type        = list(string)
  default     = null
}
