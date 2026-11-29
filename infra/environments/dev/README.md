# Launchpad development environment

This root owns Launchpad's image registries, GitHub OIDC provider, both image
publishing roles, and the original API's deployment role in `us-east-1`. Runtime resources belong to the
separate platform and runtime roots. Existing personal repositories and websites
are outside this configuration.

### Second-service registry preparation

`module.status_registry` adds `launchpad/dev/status-api` using the same ECR module
as the original API. The module configures immutable tags, AES256 encryption,
scan-on-push, no forced deletion, and expiration of untagged images after 14 days.
The existing `repository_*` outputs continue to refer to the original API; new
`status_repository_*` outputs expose the second repository separately.

This is configuration awaiting a separately reviewed live plan and apply. The
intended addition is one ECR repository and its lifecycle policy. A real plan must
confirm that scope and any drift before approval; mock tests do not establish it.
No registry-wide scanning setting is managed or changed. Verify scanning coverage
before publishing while preserving other repositories' scanning configuration.

The existing publisher, deployer and task execution permissions remain scoped to
the original API. This addition does not provide a second publishing route or
runtime. The status service's environment binding remains disabled. Publishing
permissions are prepared below; logs and runtime configuration remain future work.

### Second-service publishing identity

`module.status_image_publisher` reuses the existing publisher module with role
name `launchpad-dev-status-image-publisher`. Its policy permits the six image
push/read actions only on `launchpad/dev/status-api`, plus registry authentication.
It grants no image deletion, ECS deployment, or IAM management permissions. The
original publisher and deployer retain their existing scopes and outputs.

Both publisher roles use the existing GitHub OIDC provider and trust the same exact
repository IDs and `main` branch. Separate roles limit their permission scopes;
they do not isolate workflows within that trusted branch. Repository review and
branch protection remain part of the security boundary. This is not team RBAC.

The intended IAM additions are one role and its inline policy. Together with the
unapplied registry addition, the intended status infrastructure is four resources:
repository, lifecycle policy, publisher role, and inline policy. Confirm the real
plan and drift before applying. Mock tests cannot establish effective live access.

After a separately approved apply, `status_image_publisher_role_arn` will provide
the ARN for a future `AWS_STATUS_PUBLISH_ROLE_ARN` GitHub Actions secret. Do not
replace `AWS_PUBLISH_ROLE_ARN`, which belongs to the original API. Actual ARNs must
stay out of public logs and committed files. No secret or workflow is configured
by this change, and merging it does not provision or assume the role.

The policy follows the repository-scoped example in
[AWS ECR push permissions](https://docs.aws.amazon.com/AmazonECR/latest/userguide/image-push-iam.html).

## Local verification without AWS

Run from the repository root:

```sh
terraform fmt -check -recursive infra
(
set -e
export TF_DATA_DIR="$(mktemp -d)"
export AWS_EC2_METADATA_DISABLED=true
trap 'rm -rf "$TF_DATA_DIR"' EXIT
terraform -chdir=infra/environments/dev init -backend=false -input=false -lockfile=readonly
terraform -chdir=infra/environments/dev validate
terraform -chdir=infra/environments/dev test
)
```

The temporary data directory avoids reusing a cached live backend configuration.
It does not alter the working checkout's backend settings. Tests replace AWS with
a mock provider. The account ID in the test is a synthetic
fixture, not deployment configuration. Mock tests cannot verify AWS permissions
or the provider's live account check. The module's separate tests cover its
security settings and lifecycle policy.

## Credentials and account boundary

For future live operations, select your AWS profile through `AWS_PROFILE` in your
shell, not in committed Terraform. Supply the intended account ID separately as
`TF_VAR_expected_account_id`. The provider checks `allowed_account_ids` against
the authenticated account. Confirm the intended ID independently before setting
it; deriving the expected ID blindly from whichever credentials are active defeats
the check. Never commit credentials, actual account IDs, plans, or state.

## State decision

Use a dedicated private S3 bucket with versioning, encryption, public access
blocked, TLS-only access, and narrowly scoped permissions. Use the provisioned
Launchpad backend only after confirming its private local configuration and account
guard. Do not reuse a website bucket. These additions do not modify the backend
or grant access to its state.

The partial S3 backend fixes the state key, region, encryption, and native S3
locking. Copy `backend.hcl.example` to ignored `backend.local.hcl` and fill in
bucket and expected account only after the backend exists. The backend has its
own account guard because provider configuration does not configure the backend.
Use the same selected AWS profile for both. For local checks, `init -backend=false`
with the temporary data directory above supports validation and mocked tests.
Live plans and applies require a separate reviewed operation.

Future backend permissions must cover listing the relevant bucket prefix,
reading/writing the state object, and reading/writing/deleting its `.tflock`
object. State object deletion is not required. Versioning supports recovery;
locking prevents concurrent writers. State and lock files must stay private.

## Shared ECR scanning decision

Read-only discovery found existing repositories with repository-level scan-on-push
settings and a BASIC registry configuration without rules. This root intentionally
has no registry scanning resource: such a resource owns shared account/region
settings and could affect repositories outside Launchpad.

Before deployment, identify the current scanning configuration owner and review
an explicit preservation/migration plan. Keep existing repository behavior and
ensure the Launchpad repository is covered by scan-on-push. Do not apply a
Launchpad-only registry rule that could replace existing coverage. Scanning and
handling findings are deployment prerequisites, not implemented by this PR.

## Next deployment gates

1. Review ownership and preservation of shared scanning configuration.
2. Verify the existing dedicated state backend and narrowly scoped access.
3. Confirm account/profile, configure the backend, and review a real plan.
4. Obtain deployment approval before applying that plan.

References: [S3 backend and locking](https://developer.hashicorp.com/terraform/language/backend/s3),
[ECR scanning](https://docs.aws.amazon.com/AmazonECR/latest/userguide/image-scanning.html).
