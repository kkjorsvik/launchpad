# Private ECR module

Milestone 2 starts with one private repository and one lifecycle policy. No AWS
resources have been deployed. Terraform 1.15.9 is the development baseline;
mock tests require Terraform >= 1.7. No upgrade is needed. OpenTofu compatibility
has not been tested.

## Design

- Immutable tags preserve the link between a release tag and its image.
- Explicit AES256 encryption uses ECR-managed encryption without a separate KMS key.
- `force_delete = false` prevents deleting a repository that still contains images.
  This does not prevent deletion of an empty repository.
- Only untagged images expire, 14 days after push by default. Tagged releases are
  retained for rollback; they still need a deliberate future retention strategy.
  An untagged image can still be used by digest: review this policy before deployment.
- `scan_on_push = true` enables basic scanning for this repository only. It does not
  create or change the account/region registry scanning configuration, which may be
  shared with other repositories and is managed outside this module. Registry-level
  rules or enhanced scanning are separate decisions, as is how findings block releases.
- No repository policy, IAM credentials, backend, or provider configuration is
  embedded. A future root module supplies the AWS provider and region.

## Verify locally (no AWS credentials)

From the repository root:

```sh
terraform fmt -check -recursive infra
terraform -chdir=infra/modules/ecr init -backend=false -input=false -lockfile=readonly
terraform -chdir=infra/modules/ecr validate
terraform -chdir=infra/modules/ecr test
```

Initialization downloads the provider; it does not provision resources. The
committed lock file pins its version and checksums for reproducible CI tests.
Every test uses a mocked AWS provider and `command = plan`. These tests verify
configuration and validation rules, not live AWS permissions or service behavior.
Do not run `apply` during this milestone.

## Module interface

| Input | Default | Purpose |
| --- | --- | --- |
| `repository_name` | required | Lowercase repository name, optionally namespaced |
| `untagged_retention_days` | `14` | Positive whole number of days after push |
| `tags` | `{}` | Non-sensitive resource tags |

Outputs: `repository_name`, `repository_arn`, and `repository_url`.

Future root-module usage (documentation only):

```hcl
provider "aws" {
  region = "us-east-2"
}

module "api_registry" {
  source          = "../../modules/ecr"
  repository_name = "launchpad/example-api"
  tags            = { Project = "launchpad" }
}
```

The relative source assumes a root at `infra/environments/dev`. There is no
executable deployment root yet. Before adding one, decide account/region,
registry scanning, least-privilege access, and protected remote state storage.
Terraform state maps resource addresses to real objects and can contain sensitive
values; state, plans, variable files, and credentials must stay out of Git.

References: [Terraform mock tests](https://developer.hashicorp.com/terraform/language/tests/mocking),
[ECR repository resource](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/ecr_repository),
[ECR scanning](https://docs.aws.amazon.com/AmazonECR/latest/userguide/image-scanning.html).
