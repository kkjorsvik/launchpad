variable "name" {
  description = "Name prefix for the network resources."
  type        = string
  nullable    = false

  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{1,40}$", var.name))
    error_message = "Use 2-41 lowercase letters, digits, and hyphens, starting with a letter."
  }
}

variable "cidr_block" {
  description = "Private IPv4 range for the VPC; each public subnet takes a /24 from it."
  type        = string
  default     = "10.42.0.0/16"
  nullable    = false

  validation {
    condition     = can(cidrhost(var.cidr_block, 0)) && can(regex("^(10|172|192)\\.", var.cidr_block)) && tonumber(split("/", var.cidr_block)[1]) >= 16 && tonumber(split("/", var.cidr_block)[1]) <= 20
    error_message = "Use a private-range CIDR with a /16 to /20 mask."
  }
}

variable "availability_zones" {
  description = "Availability zones for the public subnets; at least two for a load balancer."
  type        = list(string)
  default     = ["us-east-1a", "us-east-1b"]
  nullable    = false

  validation {
    condition     = length(var.availability_zones) >= 2 && length(var.availability_zones) <= 4 && length(distinct(var.availability_zones)) == length(var.availability_zones)
    error_message = "Supply two to four distinct availability zones."
  }
}

variable "tags" {
  description = "Resource tags; do not put secrets or personal information in tags."
  type        = map(string)
  default     = {}
  nullable    = false
}
