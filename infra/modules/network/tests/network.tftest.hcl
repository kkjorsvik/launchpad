mock_provider "aws" {}

variables {
  name = "launchpad-dev"
}

run "defaults" {
  command = plan

  assert {
    condition     = aws_vpc.this.cidr_block == "10.42.0.0/16" && aws_vpc.this.enable_dns_support && aws_vpc.this.enable_dns_hostnames
    error_message = "The VPC must use the default private range with DNS enabled."
  }
  assert {
    condition     = length(aws_subnet.public) == 2 && aws_subnet.public[0].cidr_block == "10.42.0.0/24" && aws_subnet.public[1].cidr_block == "10.42.1.0/24"
    error_message = "Two /24 public subnets are expected."
  }
  assert {
    condition     = aws_subnet.public[0].availability_zone != aws_subnet.public[1].availability_zone
    error_message = "Subnets must be in different availability zones."
  }
  assert {
    condition     = !aws_subnet.public[0].map_public_ip_on_launch && !aws_subnet.public[1].map_public_ip_on_launch
    error_message = "Addresses must be requested explicitly, not given by default."
  }
  assert {
    condition     = one([for r in aws_route_table.public.route : r.cidr_block]) == "0.0.0.0/0"
    error_message = "The only route should be the default route to the internet gateway."
  }
}

run "exposes_two_public_subnet_ids" {
  command = plan

  assert {
    condition     = length(output.public_subnet_ids) == 2
    error_message = "Two public subnet IDs must be exposed."
  }
}

run "custom_range_and_zones" {
  command = plan
  variables {
    cidr_block         = "10.7.0.0/16"
    availability_zones = ["us-east-1c", "us-east-1d", "us-east-1a"]
  }

  assert {
    condition     = length(aws_subnet.public) == 3 && aws_subnet.public[2].cidr_block == "10.7.2.0/24"
    error_message = "Subnets must follow the supplied zones and range."
  }
}

run "reject_single_zone" {
  command = plan
  variables { availability_zones = ["us-east-1a"] }
  expect_failures = [var.availability_zones]
}

run "reject_duplicate_zones" {
  command = plan
  variables { availability_zones = ["us-east-1a", "us-east-1a"] }
  expect_failures = [var.availability_zones]
}

run "reject_public_range" {
  command = plan
  variables { cidr_block = "8.8.0.0/16" }
  expect_failures = [var.cidr_block]
}

run "reject_tiny_range" {
  command = plan
  variables { cidr_block = "10.0.0.0/28" }
  expect_failures = [var.cidr_block]
}

run "reject_bad_name" {
  command = plan
  variables { name = "Bad Name" }
  expect_failures = [var.name]
}
