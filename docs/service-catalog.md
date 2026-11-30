# Local service catalog

The catalog provides a local view of registered services, declared owners and
requested environment configuration. It reads files only: no AWS credentials,
network calls, subprocesses, publishing or deployment are needed.

From the repository root:

```sh
uv run --project tools/release --locked launchpad-release catalog --repo-root .
uv run --project tools/release --locked launchpad-release catalog --repo-root . --service status-api --format json
uv run --project tools/release --locked launchpad-release catalog --repo-root . --owner platform --environment dev
```

The default table shows:

```text
SERVICE      DECLARED OWNER  ENVIRONMENT  DEPLOY CONFIG  LIVE STATUS
example-api  platform        dev          enabled        not checked
status-api   platform        dev          disabled       not checked
```

`enabled` and `disabled` are the reviewed binding's deployment configuration,
not current runtime state. `unbound` means the manifest requests an environment
but the catalog has no corresponding service binding. Every live status is
`not_checked`; the catalog does not infer that a repository or runtime exists.
Owner names are declarations, not verified team membership or permission grants.
Filters are presentation controls, never authorization.

## Registration

`platform/catalog.toml` is the explicit index:

```toml
schema_version = 1

[services]
example-api = "examples/python-api/launchpad.toml"
status-api = "examples/status-api/launchpad.toml"

[environments]
dev = "platform/environments/dev.toml"
```

Use `--catalog PATH` to select another index relative to `--repo-root`. Registered
paths are relative to that same root, not the catalog file. Absolute paths, parent
traversal and symlink escapes are rejected. The catalog never scans arbitrary
folders for configuration and never executes application files.

Names in the index must match their files. Binding services must be registered;
manifest/environment/owner/port/health agreement uses the existing validators,
including for disabled services. Missing bindings remain visible as unbound.
An inconsistent or unreadable registered file fails the command with exit 64 and
no partial output. The entire catalog is validated before filters are applied.

## Output contract

JSON contains `schema_version: 1`, `source: local_configuration` and a `services`
list sorted by service name. Each entry includes name, owner, ownership status,
repository-relative manifest path, port, health paths, and sorted environments.
Each environment reports:

- `configuration_status`: `bound` or `unbound`.
- `deployment_enabled`: boolean for a binding, `null` when unbound.
- `destination`: configured region/runtime/repository/cluster/service/load balancer,
  or `null` when unbound. These are intended destinations, not discovered resources.
- `live_status`: always `not_checked` in this first version.

`--service`, `--owner`, and `--environment` combine as exact-match filters. An
unknown service or environment is an error; an owner with no matches returns an
empty list (or a table message). The environment filter uses environments declared
by registered services. JSON omits absolute local paths and cloud account IDs.

This command is a first reusable catalog reader for a future API/portal. It adds
no server, persistence, login, user/group administration or authorization model.
Live status and enforcement will require separate explicit integrations.
