# Environment bindings v1

A service manifest describes an application. An environment binding describes
where operators intend it to run. Keeping those responsibilities separate avoids
letting application metadata silently select cloud identities or destinations.

Status: the original API publishing/deployment jobs consume these bindings.
Resolution is local consistency checking, not authentication, authorization, or
proof that an AWS resource exists.

## Current example

`platform/environments/dev.toml` contains an explicit `us-east-1` / ECS target:

| Service | Repository | ECS service | Enabled |
| --- | --- | --- | --- |
| example-api | launchpad/dev/example-api | launchpad-dev | true |
| status-api | launchpad/dev/status-api | launchpad-status-dev | false |

The original destination matches the existing implementation. `enabled = true`
means the local checker may resolve it, not that its disposable runtime is up.
The status API names are proposals: its repository, runtime, and permissions have
not been provisioned. It must stay disabled until that work is explicitly reviewed.

Each service entry pins owner team, runtime type, repository name, cluster/service,
load balancer, listening port, and health paths. The port and health fields repeat
the application contract deliberately: changing an application's requirements
must not silently assume its runtime has been reconfigured. Operator review and
future infrastructure adapters must keep both sides aligned.

No account IDs, credentials, role ARNs, or deployment URLs are stored here. The
existing profile/account guard and approved workflow roles remain separate.
Binding schema v1 supports only the existing ECS/us-east-1 target, with one
repository, ECS service destination and load balancer per service. It does not
model shared-ALB routing yet. Shared clusters are allowed.

## Check a destination locally

From the repository root:

```sh
uv run --project tools/release --locked launchpad-release service-deployment-config \
  examples/python-api/launchpad.toml --repo-root . \
  --bindings platform/environments/dev.toml \
  --expected-service example-api --environment dev
```

This prints JSON after validating the whole bindings file and matching the
manifest's service, requested environment, owner, port and health paths. Unknown
fields/versions, malformed inputs, ambiguous destinations, missing services, and
disabled services fail with exit 64 and no JSON output. It performs no network
calls, deploys nothing, and does not read credentials.

Trying the same command for the status API intentionally fails as disabled. The
committed catalog and both positive/negative behavior are exercised by tests.

## Trust and integration boundary

The caller must choose the bindings path and expected service/environment from
trusted configuration. An application request must not supply its own trusted
bindings file or override the destination. A separate directory by itself is not
an access-control boundary: someone able to edit both files can change both.
Future API/worker integration must load bindings from an operator-controlled,
reviewed source, enforce membership/environment rights, pin the reviewed version,
and check the target account and resource identity before acting. IAM remains
the cloud enforcement layer. No new repository protection rules are created here.

An owner mismatch is a consistency error, not an authenticated ownership check.
Flipping enabled to true alone does not create resources or grant permissions.
Changes to this file require review like other platform configuration; existing
GitHub approval gates remain unchanged.

## Next step

Extend runtime adapters for the status API, then prepare explicit Terraform/IAM
changes for its repository and service. Review a real plan
before provisioning and enable the destination only after read-back verification.
Do not infer existing runtime availability from a successful local resolution.


## Original-service delivery integration

Both jobs in publish-image.yml resolve the same checked-out mapping before assuming
AWS credentials. Region/repository and ECS cluster/service/load-balancer names
come from that resolution. The manifest path, expected service, environment,
role secrets, GitHub Environment approval and DEPLOY_TO_DEV gate remain selected
by the reviewed workflow. Bindings changes now trigger publishing on main.

The `--format delivery-github` adapter exports destination fields, port and all
three health paths from the validated binding. The workflow uses the version path
to discover the previous commit, and passes all three paths into deployment and
rollback verification. Existing callers default to /health, /ready and /version.
Health responses must still be HTTP 200 JSON: liveness reports `status: healthy`,
readiness reports `status: ready`, and version reports the expected `commit`.
Only local URL paths are accepted; full URLs, query strings and fragments fail.
The container port remains a task-definition guard, not the public ALB port.

The status service remains disabled. Its alternate paths are now supported by the
verifier, but enabling its binding alone does not create resources, grant IAM
permissions or add a publishing workflow. Those still require separate work.

Before any new task revision is registered, CI supplies `ecs-deploy` with the full
expected ECR repository URL (including the authenticated account and reviewed
region) and required TCP container port. The tool compares both against the live
task definition and refuses mismatches without writes. These optional CLI guards
preserve existing callers; the workflow always supplies them. No extra AWS policy
permissions were added. IAM continues to constrain the configured service.

Changing the workflow and binding files together can change intent; these are not
immutable authorization grants. Review them and keep execution privileges scoped.
The safeguards do not prove ALB routing/health-check configuration matches the
binding; those still require infrastructure review and live verification.

## Publish without enabling runtime

`service-publish-config` performs the same consistency checks but exports only
`region` and `repository` (JSON or `--format github`). It allows a disabled runtime
binding so images can be prepared before creating an ECS service. `enabled` remains
a deployment gate; publishing requires separate workflow and IAM controls.
See [status image publishing](status-image-publishing.md) for the manual workflow,
its off-by-default switch, and the provisioning prerequisites.


## Status runtime implementation (not activated)

The status service's proposed destination is implemented as code in
`infra/environments/dev-status-runtime`, using the shared ALB/Fargate module and a
separate state key. The binding stays disabled. The runtime requires the separate
status execution identity and logs proposed in PR #31. Merging configuration does
not provision those dependencies or authorize live use. See that root's README for
offline checks and the deferred activation prerequisites.
