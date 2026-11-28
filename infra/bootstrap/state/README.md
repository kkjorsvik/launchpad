# Terraform state bucket bootstrap

This separate root prepares a dedicated state bucket in `us-east-1`. This milestone
writes and tests configuration only: no live plan, apply, or AWS changes.
Terraform 1.15.9 and the locked AWS provider 6.74.0 remain the baseline.

## Why a separate root?

The development root needs an S3 bucket before its backend can initialize.
This bootstrap root creates that bucket and initially uses local state. Keeping
it separate avoids making application teardown responsible for state storage.
It manages six resources: the bucket, public-access block, ownership controls,
versioning, encryption configuration, and a TLS-only bucket policy.

## Protections and limits

- All four Block Public Access settings are enabled; ACLs are disabled with
  `BucketOwnerEnforced`. Access must come from appropriate IAM permissions.
- Default SSE-S3 (AES256) encryption protects stored objects without managing a
  separate KMS key. The bucket policy denies non-HTTPS requests for bucket and objects.
- Versioning preserves previous state versions. No lifecycle rule expires them.
  Version history is a recovery aid, not protection against every privileged deletion.
- `force_destroy = false` prevents Terraform from automatically emptying the bucket.
- `prevent_destroy = true` rejects Terraform plans that destroy or replace the
  bucket while this resource block remains present. It does not prevent direct
  AWS deletion or protect the bucket if the resource block is removed.
- No public Allow policy, IAM roles, or access grants are created. Existing account
  administrators may still have access. Scoped operator/CI permissions must be
  reviewed separately before deployment; this is not complete IAM isolation.
- State locking is enabled by the development S3 backend, not by a bucket resource.
  S3 Object Lock is deliberately not configured: Terraform must delete lock files.

## Inputs and output

`expected_account_id` is required and checked by the AWS provider against the
active account. `bucket_suffix` is a required 8–24 character lowercase alphanumeric
suffix. The name is `launchpad-tfstate-<suffix>`. Choose the real suffix locally;
global availability is not verified by mocked tests. Outputs expose name and region.
Do not use account IDs or personal details in bucket names; names are not secrets.
Select credentials using `AWS_PROFILE` locally, never in committed configuration.

## Verify without AWS

From the repository root:

```sh
terraform fmt -check -recursive infra
terraform -chdir=infra/bootstrap/state init -backend=false -input=false -lockfile=readonly
terraform -chdir=infra/bootstrap/state validate
terraform -chdir=infra/bootstrap/state test
```

Tests use a mocked AWS provider and plan-only runs. They verify configuration,
policy structure, and input rejection; they do not verify live IAM enforcement,
bucket-name availability, or Terraform's deletion behavior. The literal
`prevent_destroy` rule also requires code review.

## Local state handling before any future deployment

Local state is not encrypted by Terraform. Before the first live operation, use
an encrypted local disk, restrict the directory to your user, set a restrictive
file-creation mask (`umask 077`), and choose a protected backup location outside
Git. State and backup files are already ignored by this repository; ignoring a
file is not encryption or a backup. Do not copy state into PRs or CI artifacts.

After a separately approved bucket creation, verify all bucket protections before
using it. Preserve the bootstrap state and a protected backup. A later reviewed
change can migrate bootstrap state to the bucket under a separate key such as
`launchpad/bootstrap/terraform.tfstate`; do not reuse the development key. Verify
the migrated state before removing local copies. No migration is part of this PR.

Before that creation, review narrowly scoped bootstrap permissions, confirm the
account and unique suffix, and inspect a real saved plan. Creation requires a
separate approval. This directory does not change ECR scanning or existing workloads.

## Cost

Mocked tests incur no AWS usage. Once deployed, S3 charges apply for stored state
versions and requests; versions accumulate because this configuration does not
expire them. Review [S3 pricing](https://aws.amazon.com/s3/pricing/) before deployment.

References: [S3 security](https://docs.aws.amazon.com/AmazonS3/latest/userguide/security-best-practices.html),
[versioning](https://docs.aws.amazon.com/AmazonS3/latest/userguide/Versioning.html),
[Terraform lifecycle limits](https://developer.hashicorp.com/terraform/language/meta-arguments/lifecycle).
