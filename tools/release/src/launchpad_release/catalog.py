"""Read a registered, local-only service catalog. No resource discovery or auth."""

import tomllib
from pathlib import Path

from .bindings import load_bindings, publishing_settings
from .manifest import _path, _slug, _table, load_manifest


def _registered_path(root: Path, value: object) -> Path:
    if isinstance(value, str) and any(ord(c) < 32 or ord(c) == 127 for c in value):
        raise ValueError("catalog paths cannot contain control characters")
    return _path(root, value, "catalog path")


def read_catalog(repo_root: Path, catalog: str = "platform/catalog.toml") -> dict:
    root = repo_root.resolve()
    if not root.is_dir():
        raise ValueError("repo root must be an existing directory")
    try:
        with _registered_path(root, catalog).open("rb") as stream:
            index = tomllib.load(stream)
    except (OSError, ValueError) as error:
        raise ValueError("cannot read catalog or invalid catalog path/TOML") from error
    _table(index, {"schema_version", "services", "environments"}, "catalog")
    if type(index["schema_version"]) is not int or index["schema_version"] != 1:
        raise ValueError("catalog schema_version must be integer 1")
    if not isinstance(index["services"], dict) or not index["services"]:
        raise ValueError("catalog services must be a nonempty table")
    if not isinstance(index["environments"], dict):
        raise ValueError("catalog environments must be a table")

    services = {}
    manifests = {}
    for name, path in sorted(index["services"].items()):
        _slug(name, "registered service")
        manifest = _registered_path(root, path)
        data = load_manifest(manifest, root)
        if data["name"] != name:
            raise ValueError("registered service name differs from its manifest")
        services[name], manifests[name] = data, manifest

    environments = {}
    for name, path in sorted(index["environments"].items()):
        _slug(name, "registered environment")
        binding_path = _registered_path(root, path)
        bindings = load_bindings(binding_path)
        if bindings["environment"] != name:
            raise ValueError("registered environment differs from its binding file")
        for service in bindings["services"]:
            if service not in services:
                raise ValueError(
                    "environment binding references an unregistered service"
                )
            # Preserve all existing agreement checks, including disabled bindings.
            publishing_settings(manifests[service], binding_path, root, service, name)
        environments[name] = bindings

    entries = []
    for name, service in services.items():
        targets = []
        for environment in sorted(service["environments"]):
            config = environments.get(environment)
            binding = config["services"].get(name) if config else None
            targets.append(
                {
                    "name": environment,
                    "configuration_status": "bound" if binding else "unbound",
                    "deployment_enabled": binding["enabled"] if binding else None,
                    "destination": {
                        "region": config["region"],
                        **{
                            key: binding[key]
                            for key in (
                                "runtime",
                                "repository",
                                "cluster",
                                "service",
                                "load_balancer",
                            )
                        },
                    }
                    if binding
                    else None,
                    "live_status": "not_checked",
                }
            )
        entries.append(
            {
                "name": name,
                "owner": service["owner"],
                "ownership_status": "declared",
                "manifest": str(manifests[name].relative_to(root)),
                "port": service["runtime"]["port"],
                "health": service["health"],
                "environments": targets,
            }
        )
    return {"schema_version": 1, "source": "local_configuration", "services": entries}


def select_catalog(
    data: dict,
    *,
    service: str | None = None,
    owner: str | None = None,
    environment: str | None = None,
) -> dict:
    for value in (service, owner, environment):
        if value is not None:
            _slug(value, "catalog filter")
    if service and service not in {s["name"] for s in data["services"]}:
        raise ValueError("unknown catalog service")
    if environment and environment not in {
        e["name"] for s in data["services"] for e in s["environments"]
    }:
        raise ValueError("unknown catalog environment")
    selected = []
    for entry in data["services"]:
        if (service and entry["name"] != service) or (
            owner and entry["owner"] != owner
        ):
            continue
        targets = [
            e
            for e in entry["environments"]
            if not environment or e["name"] == environment
        ]
        if targets:
            selected.append({**entry, "environments": targets})
    return {**data, "services": selected}


def catalog_table(data: dict) -> str:
    rows = [
        ("SERVICE", "DECLARED OWNER", "ENVIRONMENT", "DEPLOY CONFIG", "LIVE STATUS")
    ]
    for entry in data["services"]:
        for target in entry["environments"]:
            state = (
                "unbound"
                if target["deployment_enabled"] is None
                else "enabled"
                if target["deployment_enabled"]
                else "disabled"
            )
            rows.append(
                (entry["name"], entry["owner"], target["name"], state, "not checked")
            )
    widths = [max(len(row[i]) for row in rows) for i in range(len(rows[0]))]
    table = "\n".join(
        "  ".join(cell.ljust(widths[i]) for i, cell in enumerate(row)).rstrip()
        for row in rows
    )
    if len(rows) == 1:
        table += "\nNo matching services."
    return (
        table
        + "\n\nLocal configuration only. Ownership is declared; deployment and access are not verified."
    )
