# launchpad-release

Deploy a pinned image digest, verify what is actually serving, roll back to a
known-good digest on failure, and write a release record. Standard library only.

Terraform stays the deploy tool; this wraps it with the guardrails the failure
experiments showed we need.

```sh
uv run --locked launchpad-release verify --url http://HOST --commit <40-char SHA>

uv run --locked launchpad-release deploy \
  --env-dir ../../infra/environments/dev-runtime \
  --digest sha256:<new> --commit <new commit SHA> \
  --previous-digest sha256:<known good> --previous-commit <known-good SHA> \
  --apply
```

`deploy` without `--apply` only plans. Exit codes: 0 verified or planned, 1 verify
failed (`verify`), 2 release failed but the known-good release is verified again,
3 failed and manual attention needed, 64 usage error.

Design notes:
- A release is verified only after several consecutive rounds that all report the
  expected commit, because during a rolling update both versions answer.
- Terraform runs with a time limit; on timeout it is interrupted (not killed) so it
  releases its state lock.
- Records contain commit, digest, status, durations and the verification result, never
  raw Terraform output; account IDs are redacted. Default directory
  `release-records/` is Git-ignored (mode 0600 files).
- The tool does not check that a digest belongs to a commit; you supply the pair.
