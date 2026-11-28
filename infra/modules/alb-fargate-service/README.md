# ALB Fargate service module

A public Application Load Balancer in front of one ECS Fargate service. **This
costs money while it exists** (the load balancer bills hourly, plus the task and
its public address); the root that uses it is meant to be created for a working
session and destroyed afterward.

- **Who deploys what.** Terraform creates and destroys the service, and the first
  revision uses the digest you give it. After that, the service ignores changes to its
  task definition (`ignore_changes`): releases are deployed by pointing the service at a
  new revision (`launchpad-release ecs-deploy`, or the CI deploy job). Changing `image`
  here later still registers a new revision, but does not roll it out. Revisions
  registered by CI do not carry the Terraform tags; the service propagates its own tags
  to tasks.
- **Image pinned by digest.** `image` must be `repository@sha256:<digest>`; tags are
  rejected, so what runs is exactly what CI published.
- **Rollback.** The service uses ECS's deployment circuit breaker with rollback,
  keeps old tasks until new ones are healthy (`minimum healthy 100%`), and `apply`
  waits for the service to become steady, failing if it never does. Superseded
  task definition revisions are kept active (`skip_destroy`), so a rollback always
  has a valid previous revision to return to; they cost nothing, but they are not
  removed when the stack is destroyed.
- **Exposure.** The load balancer accepts only TCP 80 from `alb_ingress_cidrs` and
  forwards only to the tasks' security group. Tasks accept the app port only from the
  load balancer's security group and may make only outbound HTTPS (to pull the image
  and write logs, since there is no NAT gateway). Listener is HTTP only: there is
  no certificate or domain yet.
- **Container.** Read-only root filesystem, non-root user from the image, a
  container health check on `health_check_path`, logs to the supplied log group.
  The task has no application role: the app gets no AWS access.
- `container_command` (default none) overrides the container's start command. It exists to
  rehearse failing releases in dev; leave it unset for normal releases.
- Defaults: 0.25 vCPU, 0.5 GB, x86 (matches the published amd64 image), one task.

The VPC, subnets, cluster, log group, and execution role come from the long-lived
platform root. Run the mocked tests with:

```sh
terraform -chdir=infra/modules/alb-fargate-service init -backend=false -input=false -lockfile=readonly
terraform -chdir=infra/modules/alb-fargate-service validate
terraform -chdir=infra/modules/alb-fargate-service test
```
