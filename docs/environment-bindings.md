# Environment bindings v1

A service manifest describes an application. An environment binding describes
where operators intend it to run. Keeping those responsibilities separate avoids
letting application metadata silently select cloud identities or destinations.

Status: local consistency checks only. Existing publishing/deployment jobs do not
consume bindings yet. Nothing in this file is authentication, authorization, or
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

Connect read-only publishing/deployment configuration adapters to these bindings,
then prepare explicit Terraform/IAM changes for the status API. Review a real plan
before provisioning and enable the destination only after read-back verification.
Do not infer existing runtime availability from a successful local resolution.
