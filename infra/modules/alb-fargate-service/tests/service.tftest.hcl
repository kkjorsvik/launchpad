mock_provider "aws" {}

variables {
  name               = "launchpad-dev"
  vpc_id             = "vpc-0123456789abcdef0"
  subnet_ids         = ["subnet-0aaaaaaaaaaaaaaaa", "subnet-0bbbbbbbbbbbbbbbb"]
  cluster_name       = "launchpad-dev"
  execution_role_arn = "arn:aws:iam::123456789012:role/launchpad-dev-task-execution"
  log_group_name     = "/launchpad/dev/example-api"
  image              = "123456789012.dkr.ecr.us-east-1.amazonaws.com/launchpad/dev/example-api@sha256:8e229026528ed47ddc89687aa2247206820c4fc179702ab58a58e6f5bbfc04ec"
  alb_ingress_cidrs  = ["0.0.0.0/0"]
}

run "network_exposure_is_minimal" {
  command = plan

  assert {
    condition     = !aws_lb.this.internal && aws_lb.this.load_balancer_type == "application" && aws_lb.this.drop_invalid_header_fields
    error_message = "A public application load balancer that drops invalid headers is expected."
  }
  assert {
    condition = (
      aws_vpc_security_group_ingress_rule.alb_http["0.0.0.0/0"].from_port == 80 &&
      aws_vpc_security_group_ingress_rule.alb_http["0.0.0.0/0"].to_port == 80 &&
      aws_vpc_security_group_ingress_rule.alb_http["0.0.0.0/0"].ip_protocol == "tcp"
    )
    error_message = "The load balancer accepts only TCP port 80 from the allowed range."
  }
  assert {
    condition = (
      aws_vpc_security_group_ingress_rule.task_from_alb.from_port == 8000 &&
      aws_vpc_security_group_ingress_rule.task_from_alb.cidr_ipv4 == null
    )
    error_message = "Tasks accept the app port only from the load balancer's security group, never from a CIDR range."
  }
  assert {
    condition     = aws_vpc_security_group_egress_rule.task_https.from_port == 443 && aws_vpc_security_group_egress_rule.task_https.to_port == 443
    error_message = "Tasks may only make outbound HTTPS connections."
  }
  assert {
    condition     = aws_vpc_security_group_egress_rule.alb_to_tasks.from_port == 8000 && aws_vpc_security_group_egress_rule.alb_to_tasks.cidr_ipv4 == null
    error_message = "The load balancer may only forward to the tasks' security group."
  }
}

run "task_definition_pins_the_digest" {
  command = plan

  assert {
    condition     = jsondecode(aws_ecs_task_definition.this.container_definitions)[0].image == var.image && strcontains(var.image, "@sha256:")
    error_message = "The container image must be the digest-pinned reference."
  }
  assert {
    condition     = jsondecode(aws_ecs_task_definition.this.container_definitions)[0].readonlyRootFilesystem
    error_message = "The container filesystem must be read-only."
  }
  assert {
    condition = (
      jsondecode(aws_ecs_task_definition.this.container_definitions)[0].logConfiguration.options["awslogs-group"] == "/launchpad/dev/example-api" &&
      jsondecode(aws_ecs_task_definition.this.container_definitions)[0].logConfiguration.logDriver == "awslogs"
    )
    error_message = "Logs go to the platform log group."
  }
  assert {
    condition     = aws_ecs_task_definition.this.cpu == "256" && aws_ecs_task_definition.this.memory == "512" && aws_ecs_task_definition.this.network_mode == "awsvpc"
    error_message = "Default size is 0.25 vCPU and 0.5 GB in awsvpc mode."
  }
  assert {
    condition     = one(aws_ecs_task_definition.this.runtime_platform).cpu_architecture == "X86_64" && aws_ecs_task_definition.this.task_role_arn == null
    error_message = "Run on x86 (the published image) and give the application no AWS role."
  }
}

run "service_rolls_back_bad_releases" {
  command = plan

  assert {
    condition     = one(aws_ecs_service.this.deployment_circuit_breaker).enable && one(aws_ecs_service.this.deployment_circuit_breaker).rollback
    error_message = "A failing deployment must stop and roll back."
  }
  assert {
    condition     = aws_ecs_service.this.deployment_minimum_healthy_percent == 100 && aws_ecs_service.this.wait_for_steady_state
    error_message = "Keep the old tasks until the new ones are healthy, and make apply wait for that."
  }
  assert {
    condition     = aws_ecs_service.this.desired_count == 1 && aws_ecs_service.this.launch_type == "FARGATE"
    error_message = "Defaults: one Fargate task."
  }
  assert {
    condition     = aws_ecs_task_definition.this.skip_destroy
    error_message = "Superseded task definition revisions must stay active so a rollback has a valid target."
  }
}

run "command_is_not_overridden_by_default" {
  command = plan

  assert {
    condition     = !contains(keys(jsondecode(aws_ecs_task_definition.this.container_definitions)[0]), "command")
    error_message = "Normal releases must use the image's own start command."
  }
}

run "command_override_reaches_the_container" {
  command = plan
  variables { container_command = ["python", "-c", "import time; time.sleep(100000)"] }

  assert {
    condition     = jsondecode(aws_ecs_task_definition.this.container_definitions)[0].command == ["python", "-c", "import time; time.sleep(100000)"]
    error_message = "The override must be passed to the container."
  }
  assert {
    condition     = jsondecode(aws_ecs_task_definition.this.container_definitions)[0].image == var.image
    error_message = "Overriding the command must not change the pinned image."
  }
}

run "reject_empty_command" {
  command = plan
  variables { container_command = [] }
  expect_failures = [var.container_command]
}

run "health_check_uses_health_endpoint" {
  command = plan

  assert {
    condition     = one(aws_lb_target_group.this.health_check).path == "/health" && one(aws_lb_target_group.this.health_check).matcher == "200"
    error_message = "The load balancer must check /health and require a 200."
  }
}

run "restricted_ingress_and_zero_tasks" {
  command = plan
  variables {
    alb_ingress_cidrs = ["203.0.113.7/32", "198.51.100.0/24"]
    desired_count     = 0
  }

  assert {
    condition     = length(aws_vpc_security_group_ingress_rule.alb_http) == 2 && aws_ecs_service.this.desired_count == 0
    error_message = "One ingress rule per range, and the service can be stopped by setting zero tasks."
  }
}

run "reject_tag_instead_of_digest" {
  command = plan
  variables { image = "123456789012.dkr.ecr.us-east-1.amazonaws.com/launchpad/dev/example-api:latest" }
  expect_failures = [var.image]
}

run "reject_short_digest" {
  command = plan
  variables { image = "123456789012.dkr.ecr.us-east-1.amazonaws.com/launchpad/dev/example-api@sha256:abc" }
  expect_failures = [var.image]
}

run "reject_single_subnet" {
  command = plan
  variables { subnet_ids = ["subnet-0aaaaaaaaaaaaaaaa"] }
  expect_failures = [var.subnet_ids]
}

run "reject_empty_ingress" {
  command = plan
  variables { alb_ingress_cidrs = [] }
  expect_failures = [var.alb_ingress_cidrs]
}

run "reject_bad_cidr" {
  command = plan
  variables { alb_ingress_cidrs = ["not-a-cidr"] }
  expect_failures = [var.alb_ingress_cidrs]
}

run "reject_privileged_port" {
  command = plan
  variables { container_port = 80 }
  expect_failures = [var.container_port]
}

run "reject_too_many_tasks" {
  command = plan
  variables { desired_count = 10 }
  expect_failures = [var.desired_count]
}

run "reject_long_name" {
  command = plan
  variables { name = "launchpad-dev-this-name-is-too-long" }
  expect_failures = [var.name]
}

run "alternate_service_port_and_health_are_wired_through" {
  command = plan
  variables {
    name               = "launchpad-status-dev"
    container_port     = 9000
    health_check_path  = "/live"
    execution_role_arn = "arn:aws:iam::123456789012:role/launchpad-status-dev-task-execution"
    log_group_name     = "/launchpad/dev/status-api"
    alb_ingress_cidrs  = ["192.0.2.10/32"]
  }
  assert {
    condition     = aws_lb_target_group.this.port == 9000 && one(aws_lb_target_group.this.health_check).path == "/live" && one(aws_ecs_service.this.load_balancer).container_port == 9000
    error_message = "Routing and load balancer checks must use the alternate contract."
  }
  assert {
    condition     = aws_vpc_security_group_ingress_rule.task_from_alb.from_port == 9000 && aws_vpc_security_group_ingress_rule.task_from_alb.to_port == 9000 && aws_vpc_security_group_egress_rule.alb_to_tasks.from_port == 9000 && aws_vpc_security_group_egress_rule.alb_to_tasks.to_port == 9000
    error_message = "Both directions of ALB/task traffic must use the configured port."
  }
  assert {
    condition     = aws_ecs_task_definition.this.execution_role_arn == var.execution_role_arn && aws_ecs_service.this.cluster == var.cluster_name && aws_ecs_task_definition.this.task_role_arn == null
    error_message = "Use the selected execution identity and shared cluster without an application role."
  }
  assert {
    condition     = length(aws_vpc_security_group_ingress_rule.alb_http) == 1 && aws_vpc_security_group_ingress_rule.alb_http["192.0.2.10/32"].cidr_ipv4 == "192.0.2.10/32"
    error_message = "Ingress must stay limited to the explicit caller-selected range."
  }
}
