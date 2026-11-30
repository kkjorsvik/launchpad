# Status API runtime configuration

This root prepares the status API's disposable runtime using the existing
`alb-fargate-service` module. It is code for review, not a deployed environment.
Current project direction is code/tests/PRs only: do not run a live plan, apply,
publish or deployment as part of this work.

| Setting | Value |
| --- | --- |
| Existing VPC and cluster | launchpad-dev |
| Service, task family and load balancer | launchpad-status-dev |
| Image repository | launchpad/dev/status-api |
| Container port / liveness | 9000 /live |
| Release verifier readiness / version | /readyz /release |
| Execution role | launchpad-status-dev-task-execution |
| Log group | /launchpad/dev/status-api |
| Independent state key | launchpad/dev-status-runtime/terraform.tfstate |

It references the execution role and logs proposed in PR #31; this root does not
create them. The original API runtime and its state key are unchanged. The shared
module supplies the load balancer, service, task definition and security rules.
No additional cluster or application AWS task role is created by this configuration.
The container image must be supplied by digest. No current live digest is baked in.

## Offline verification

From the repository root:

```sh
(
set -e
export TF_DATA_DIR="$(mktemp -d)"
export AWS_EC2_METADATA_DISABLED=true
trap 'rm -rf "$TF_DATA_DIR"' EXIT
terraform fmt -check -recursive infra
terraform -chdir=infra/environments/dev-status-runtime init -backend=false -input=false -lockfile=readonly
terraform -chdir=infra/environments/dev-status-runtime validate
terraform -chdir=infra/environments/dev-status-runtime test
)
```

Tests use a mocked AWS provider and synthetic account/network/digest inputs. They
verify the image destination, service name, logs and alternate health contract.
Shared-module tests cover port propagation to routing and security groups, selected
execution identity and explicit ingress. They do not prove live IAM or networking.

## Future activation prerequisites

Activation is deferred until the user explicitly resumes cloud work. It requires:

- Reviewed and provisioned status execution role/logs from PR #31.
- A reviewed image digest, with scan findings remediated or explicitly addressed.
- Locally supplied `expected_account_id`, `image_digest`, and `alb_ingress_cidrs`.
  Ingress has no default; the operator must deliberately select allowed IPv4 ranges.
- A separately reviewed backend configuration for this root's unique state key.
  Never copy the original runtime's initialized backend data or saved plans here.
- Review of a real plan and explicit approval before resource creation.

Do not enable the status deployment binding or grant CI deployment rights merely
because these files are merged. The Terraform root does not read that binding's
`enabled` field; it is not an apply safeguard. Explicit approval governs live use.
A task count of zero still leaves load-balancer resources and related charges.
This remains an HTTP-only demonstration; TLS/domain setup is future work.

Once activated later, `service_url` supports checks with `/live`, `/readyz`, and
`/release`; use the release tool's configured endpoint flags. The shared module
ignores service task-definition drift so deployments can select new revisions
without Terraform reverting them. Terraform creates the initial runtime; future
CI delivery still needs its own reviewed role and workflow.
