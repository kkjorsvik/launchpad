# Service configuration v1

A service is an independently releasable application with one accountable team.
`launchpad.toml` describes the service; it does not grant access or deploy it.
The PR Docker build and image publisher consume validated build settings from the
manifest. Deployment/runtime bindings remain independently configured.

See `examples/python-api/launchpad.toml` for a complete example. From the repo root:

```sh
uv run --project tools/release --locked launchpad-release validate-service \
  examples/python-api/launchpad.toml --repo-root .
```

Success prints a brief summary, not the raw manifest. Invalid manifests return 64.
No network calls, Docker builds, shell commands, or AWS operations are performed.

| Field | Meaning |
| --- | --- |
| `schema_version` | Integer 1; unknown versions and fields are rejected |
| `name` | Stable organization-wide service slug; uniqueness is a future catalog check |
| `owner` | Accountable team slug; existence and ownership require future server validation |
| `environments` | Requested deployment destinations; not permission grants |
| `build.context` | Build directory relative to the explicitly supplied repository root |
| `build.dockerfile` | File relative to the build context |
| `runtime.port` | Container listening port, integer 1–65535 |
| `health.liveness` | Path used to check whether the process is alive |
| `health.readiness` | Path used to check whether it can receive traffic |
| `health.version` | Path expected eventually to report release identity |

Names use lowercase letters/digits with single hyphen separators, start with a
letter, and are at most 63 characters. Environment lists cannot be empty or contain
duplicates. Paths must exist and remain inside their permitted directory after
resolving symlinks; absolute paths and parent traversal are rejected. Dockerfiles
must live in the build context. Health fields are paths, not external URLs.

No secret values, cloud account IDs, role ARNs, deployment approvals, arbitrary
shell commands, CPU/memory requests, or identity-provider settings are supported
in v1. Future fields require an explicit schema decision. Validation is not a
secret scanner and cannot prove that an apparently valid string is non-sensitive.

This is a point-in-time local check, not a sandbox for untrusted builds. A future
worker must validate its immutable checkout again and isolate build execution.
The validator does not verify endpoint behavior, image safety, team membership,
service-name uniqueness, or environment authorization. It does not interpolate
variables or execute values.

The example team `platform` is proposed catalog metadata; no team was created by
adding this file. No authentication or permission enforcement is implemented yet.

## Next increment

Add a second example and extract a shared workflow, then connect deployment
adapters to this schema. Runtime account/cluster/service
bindings belong to administrator-controlled environment configuration, not to
application-owned manifests. Published image digest and commit remain release
records rather than mutable manifest settings.


## Build workflow integration

`service-build-config` validates the whole manifest and exports only resolved
build context, Dockerfile, port, and health paths. It requires the workflow's
expected service name and environment; mismatches fail before AWS authentication.
JSON is the default output; `--format github` provides fixed, single-line keys
for GitHub step outputs. Control characters in resolved values are rejected.

```sh
uv run --project tools/release --locked launchpad-release service-build-config \
  examples/python-api/launchpad.toml --repo-root . \
  --expected-service example-api --environment dev
```

Both Docker CI and publishing use those settings for the build and smoke checks.
The Dockerfile must still embed the provided `APP_COMMIT_SHA`; the version endpoint
must return a JSON `commit` field matching the build commit. Container listening
behavior must match the manifest port; declaring a port does not reconfigure the app.
Smoke checks bind only to loopback and use bounded HTTP requests without redirects.

The workflow controls the expected service, AWS region, ECR repository, role, and
GitHub deployment environment. These are not exported from the service manifest.
Ownership and requested environments are metadata, not authorization. Treat values
as data: pass outputs through environment variables and quote shell expansions;
never interpolate manifest values directly into shell code or evaluate them.

The current ECS runtime and release verifier still use port 8000 and the original
health paths. Changing these manifest values does not update infrastructure: keep
them compatible until deployment adapters are connected. This is build integration,
not general multi-service deployment. Publishing remains restricted to main;
changes under tools/release now also trigger it because they affect the build
adapter. Existing-image retries still verify the published digest and skip rebuild.


## Second-service proof

`examples/status-api/launchpad.toml` exercises a different Dockerfile name,
container port, and endpoint paths. Both services call
`.github/actions/build-service` from the Docker jobs in `python-api-ci.yml`.
The existing `Docker Build` check keeps its name; `Second Service Build` checks
the additional example. Each job has read-only repository access and no AWS role.

The shared composite action validates the manifest, builds an image with the
requested commit, allocates a temporary loopback port, checks all declared health
paths, verifies the JSON commit, and removes its container on completion/failure.
The caller checks out the repository and supplies manifest, expected service,
environment, image tag, and commit. Do not grant privileged credentials to builds
of untrusted source code.

Publishing still serves only the original API and has not been moved into this
credential-free action. No new ECR repository or runtime was provisioned. This
proves build reuse; end-to-end multi-service deployment remains a separate task.
