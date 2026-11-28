# Development runtime (disposable)

The costly, short-lived part of Launchpad's development environment: a load
balancer, its security groups, a task definition pinned to an image digest, and an
ECS service. Create it for a session, verify the release, then destroy it.

- Finds the long-lived foundation (`infra/environments/dev-platform`) by name and tag;
  it does not read that state.
- Own state key `launchpad/dev-runtime/terraform.tfstate`, so destroying it never
  touches the foundation, the image repository, or CI access.
- Required local, Git-ignored inputs: `expected_account_id` and `image_digest`
  (`local.auto.tfvars`) and `backend.local.hcl` (copy `backend.hcl.example`).
- `desired_count = 0` stops the tasks but keeps the load balancer billing; destroy
  the stack to stop that cost.
- HTTP only and open to the internet by default (`alb_ingress_cidrs`); the API exposes
  only `/health`, `/ready`, and `/version`.

```sh
terraform -chdir=infra/environments/dev-runtime init -backend=false -input=false -lockfile=readonly
terraform -chdir=infra/environments/dev-runtime validate
terraform -chdir=infra/environments/dev-runtime test
```
