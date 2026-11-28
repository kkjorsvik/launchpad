# Launchpad development environment

This root configuration calls the ECR module for `launchpad/dev/example-api`
in `us-east-1`. It defines only a new repository and its lifecycle policy.
It does not import or manage existing repositories, EC2, networking, or websites.
No deployment has been performed.

## Local verification without AWS

Run from the repository root:

```sh
terraform fmt -check -recursive infra
terraform -chdir=infra/environments/dev init -backend=false -input=false -lockfile=readonly
terraform -chdir=infra/environments/dev validate
terraform -chdir=infra/environments/dev test
```

Tests replace AWS with a mock provider. The account ID in the test is a synthetic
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
blocked, TLS-only access, and narrowly scoped permissions. Provision and review
that bucket separately before using this root against AWS. Do not reuse a website
bucket. This PR does not provision the bucket or grant permissions.

The partial S3 backend fixes the state key, region, encryption, and native S3
locking. Copy `backend.hcl.example` to ignored `backend.local.hcl` and fill in
bucket and expected account only after the backend exists. The backend has its
own account guard because provider configuration does not configure the backend.
Use the same selected AWS profile for both. Backend initialization for live work
is deferred; `init -backend=false` above only supports validation and mocked tests.
Do not use `plan` or `apply` yet.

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
2. Provision the dedicated state backend and narrowly scoped access separately.
3. Confirm account/profile, configure the backend, and review a real plan.
4. Obtain deployment approval before applying that plan.

References: [S3 backend and locking](https://developer.hashicorp.com/terraform/language/backend/s3),
[ECR scanning](https://docs.aws.amazon.com/AmazonECR/latest/userguide/image-scanning.html).
