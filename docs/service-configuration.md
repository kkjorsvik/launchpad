# Service configuration v1

A service is an independently releasable application with one accountable team.
`launchpad.toml` describes the service; it does not grant access or deploy it.
This first slice provides local validation. Existing build/deployment workflows
still use their current configuration and do not consume the manifest yet.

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

Review the ownership contract, then add a second example and make shared build
and deployment adapters consume this schema. Runtime account/cluster/service
bindings belong to administrator-controlled environment configuration, not to
application-owned manifests. Published image digest and commit remain release
records rather than mutable manifest settings.
