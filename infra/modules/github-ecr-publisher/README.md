# GitHub Actions ECR publisher role

An IAM role that a GitHub Actions workflow can assume, with short-lived OIDC
credentials, to push images to **one** ECR repository. No AWS access keys are
stored in GitHub. Nothing here is deployed by this module alone; a root module
supplies the provider and the account's GitHub OIDC provider.

## What it grants

- **Who may assume it:** only workflow runs of one repository on one exact branch
  (default `main`). Trust checks the token audience (`sts.amazonaws.com`), the
  subject, the repository ID, the owner ID, and the ref. Pull requests, forks,
  tags, and other branches do not match.
- **What it may do:** push-related actions on the one repository ARN
  (`BatchCheckLayerAvailability`, `BatchGetImage`, `CompleteLayerUpload`,
  `InitiateLayerUpload`, `PutImage`, `UploadLayerPart`) plus
  `ecr:GetAuthorizationToken` on `*`, because that action cannot be limited to a
  repository. No delete, no IAM, no other repository, no other service.
- Sessions last at most one hour.

## Design notes

- GitHub issues an immutable subject for this repository, built from names plus
  numeric IDs (`repo:<owner>@<owner id>/<repo>@<repo id>:ref:refs/heads/<branch>`).
  A role trusting names alone would never match, and names can be renamed or
  reclaimed. Supply the numeric IDs from the GitHub API
  (`gh api repos/<owner>/<repo> --jq '.id, .owner.id'`).
- Variables reject wildcards in the repository, owner, branch, and ECR ARN.
- This does not stop a malicious change on `main` from pushing an image. The
  repository's pull-request and required-check rules are the control for that.
- Tag immutability on the repository prevents overwriting an existing tag.

## Inputs and outputs

Inputs: `role_name`, `oidc_provider_arn`, `github_owner`, `github_owner_id`,
`github_repository`, `github_repository_id`, `branch` (default `main`),
`ecr_repository_arn`, `tags`. Outputs: `role_arn`, `role_name`,
`assume_role_policy`, `permissions_policy` (the last two for plan review).

## Tests

```sh
terraform -chdir=infra/modules/github-ecr-publisher init -backend=false -input=false -lockfile=readonly
terraform -chdir=infra/modules/github-ecr-publisher validate
terraform -chdir=infra/modules/github-ecr-publisher test
```

Tests use a mocked provider: they prove the policy documents, not that AWS accepts
them or that GitHub's real token matches. That is verified by a real workflow run.

References: [GitHub OIDC in IAM](https://docs.aws.amazon.com/IAM/latest/UserGuide/id_roles_create_for-idp_oidc.html),
[ECR push permissions](https://docs.aws.amazon.com/AmazonECR/latest/userguide/image-push-iam.html).
