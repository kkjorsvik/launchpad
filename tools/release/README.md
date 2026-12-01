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

**`ecs-deploy`** deploys by pointing an existing ECS service at a new task definition
revision, which is how releases ship once Terraform no longer owns the running image:

```sh
uv run --locked launchpad-release ecs-deploy --cluster launchpad-dev --service launchpad-dev \
  --digest sha256:<new> --commit <new commit SHA> --previous-commit <current commit SHA> --apply
```

It reads the service and its current task definition, registers a new revision that
differs only in the image digest (same repository), updates the service, waits for the
rollout within a time limit, and verifies the commit through the load balancer. On any
failure it points the service back at the previous revision and verifies that, so
rollback is one API call, not a Terraform apply. It refuses (exit 4, nothing changed) if
the service is not ACTIVE, is mid-deployment, has no desired tasks, or is not running a
digest-pinned image. Without `--apply` it only describes. If the digest is already
running it just verifies. Without `--previous-commit`, a rollback is checked for
health only. Revisions it registers carry no tags (the deploy role cannot tag); the
service propagates its own tags to tasks.

**In CI.** `.github/workflows/publish-image.yml` has a `deploy` job that runs after a
publish. It is gated twice: the repository variable `DEPLOY_TO_DEV` must be `true`
(set it only while a development stack is up), and the `dev` GitHub Environment requires
your approval. It assumes the narrowly scoped deploy role (which trusts only that
environment on `main`), finds the commit currently serving so a rollback can be verified,
runs `ecs-deploy --apply`, and writes the result to the job summary. A rolled-back or
refused release fails the job.

`deploy` without `--apply` only plans. Exit codes: 0 verified or planned, 1 verify
failed (`verify`), 2 release failed but the known-good release is verified again,
3 failed and manual attention needed, 4 refused (the plan did not match
`--expect-plan`; nothing was changed), 64 usage error.

**Review, then apply.** Run `deploy` without `--apply`, read the plan, then run it with
`--apply --expect-plan "<the summary you reviewed>"`. If the new plan differs, the tool
refuses before changing anything and does not attempt a rollback, because nothing
changed. The expectation applies to the release, not to the rollback plan.

Design notes:
- A release is verified only after several consecutive rounds that all report the
  expected commit, because during a rolling update both versions answer.
- Terraform runs with a time limit; on timeout it is interrupted (not killed) so it
  releases its state lock.
- Records contain commit, digest, status, durations (total, and per phase: `plan_s`,
  `apply_s`, `verify_s`, with a `rollback_` prefix for the rollback) and the verification
  result, never raw Terraform output; account IDs are redacted. Default directory
  `release-records/` is Git-ignored (mode 0600 files).
- The tool does not check that a digest belongs to a commit; you supply the pair.

Validate a service manifest without deploying:

```sh
uv run --locked launchpad-release validate-service ../../examples/python-api/launchpad.toml --repo-root ../..
```

See [the service configuration contract](../../docs/service-configuration.md).

`service-build-config` exports validated build settings as JSON or GitHub outputs.
It requires `--expected-service` and `--environment` supplied by the workflow; see
the service configuration guide for the build/runtime integration boundary.

`service-deployment-config` checks a manifest against an explicit environment
bindings file and prints the resolved configuration without contacting AWS. See
[environment bindings](../../docs/environment-bindings.md) for commands and limits.

In CI, `ecs-deploy` receives `--expected-image-repository` and `--expected-port`
from the reviewed environment binding and authenticated account. Mismatches in
the running task definition are refused before registering or updating anything.
`service-deployment-config --format delivery-github` refuses runtime contracts
not supported by the current release verifier.

### Service-specific health endpoints

`verify`, `deploy`, and `ecs-deploy` accept `--liveness-path`, `--readiness-path`,
and `--version-path`. Defaults remain `/health`, `/ready`, and `/version`.
For the status API, use `/live`, `/readyz`, and `/release`. Deployments and rollbacks
use the same configured paths; rollback therefore assumes the previous revision
supports the same endpoint contract. A route migration needs a compatibility period.

Each check still requires HTTP 200 and JSON: `status: healthy` for liveness,
`status: ready` for readiness, and the expected `commit` for release identity.
Paths cannot be full URLs or contain query strings, fragments, or control characters.
CI reads them from the reviewed environment binding before obtaining credentials.
The configured container port is checked separately against the running task;
verification uses the service URL and does not append the container port to the ALB URL.

### Image publishing configuration

`service-publish-config MANIFEST --bindings BINDINGS --repo-root ROOT
--expected-service NAME --environment ENV [--format github]` resolves only region
and image repository, including when runtime deployment is disabled. All manifest
and binding consistency checks still apply. This does not provision resources or
authorize publication. The status workflow has a separate explicit publishing gate.
See [the publishing procedure](../../docs/status-image-publishing.md).

### Local service catalog

Run `uv run --project tools/release --locked launchpad-release catalog --repo-root .`
from the repository root. Use `--format json` for structured output or filter by
`--service`, `--owner` and `--environment`. Registration is explicit in
`platform/catalog.toml`. See [the catalog guide](../../docs/service-catalog.md).
The view shows declared ownership and configuration; it never checks live status
or grants permission, and needs no AWS credentials.

### Local read-only catalog API

Run `uv run --project tools/release --locked launchpad-release catalog-api --repo-root .`.
It binds to loopback at `127.0.0.1:8765` and exposes `/health`, `/v1/services`,
and `/v1/services/{name}`. No login, network binding, AWS access or mutation
operations are provided. See [catalog API documentation](../../docs/catalog-api.md).
