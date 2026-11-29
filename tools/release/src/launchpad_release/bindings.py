"""Local consistency checks for operator-reviewed environment destinations."""

import re
import tomllib
from pathlib import Path

from .manifest import _slug, _table, load_manifest


def load_bindings(path: Path) -> dict:
    try:
        with path.open("rb") as stream:
            data = tomllib.load(stream)
    except (OSError, ValueError) as error:
        raise ValueError("cannot read bindings or invalid TOML") from error
    _table(data, {"schema_version", "environment", "region", "services"}, "bindings")
    if type(data["schema_version"]) is not int or data["schema_version"] != 1:
        raise ValueError("bindings schema_version must be integer 1")
    _slug(data["environment"], "environment")
    # Initial target intentionally matches the existing deployment, not every AWS region.
    if data["region"] != "us-east-1":
        raise ValueError("bindings v1 supports only the existing us-east-1 target")
    if not isinstance(data["services"], dict) or not data["services"]:
        raise ValueError("services must be a nonempty table")
    repositories, destinations, balancers = set(), set(), set()
    for name, binding in data["services"].items():
        _slug(name, "service name")
        _table(
            binding,
            {
                "owner",
                "enabled",
                "runtime",
                "repository",
                "cluster",
                "service",
                "load_balancer",
                "port",
                "health",
            },
            "service binding",
        )
        _slug(binding["owner"], "owner")
        if type(binding["enabled"]) is not bool:
            raise ValueError("enabled must be a boolean")
        if binding["runtime"] != "ecs":
            raise ValueError("bindings v1 supports only ecs")
        for field in ("cluster", "service", "load_balancer"):
            _slug(binding[field], field)
        if len(binding["load_balancer"]) > 32 or binding["load_balancer"].startswith(
            "internal-"
        ):
            raise ValueError(
                "load_balancer must fit the current ALB naming constraints"
            )
        repository = binding["repository"]
        if (
            not isinstance(repository, str)
            or not re.fullmatch(r"launchpad/[a-z0-9]+(?:[._/-][a-z0-9]+)*", repository)
            or len(repository) > 256
        ):
            raise ValueError(
                "repository must be a Launchpad repository name, not an account URL or wildcard"
            )
        if type(binding["port"]) is not int or not 1 <= binding["port"] <= 65535:
            raise ValueError("port must be an integer from 1 to 65535")
        _table(
            binding["health"], {"liveness", "readiness", "version"}, "binding health"
        )
        for value in binding["health"].values():
            if (
                not isinstance(value, str)
                or not re.fullmatch(r"/(?:[A-Za-z0-9_./~-]*)", value)
                or value.startswith("//")
            ):
                raise ValueError("binding health must contain local URL paths")
        destination = (binding["cluster"], binding["service"])
        if (
            repository in repositories
            or destination in destinations
            or binding["load_balancer"] in balancers
        ):
            raise ValueError(
                "services must not share a repository, ECS service, or load balancer in v1"
            )
        repositories.add(repository)
        destinations.add(destination)
        balancers.add(binding["load_balancer"])
    return data


def _validated_settings(
    manifest: Path,
    bindings: Path,
    repo_root: Path,
    expected_service: str,
    environment: str,
) -> dict:
    service = load_manifest(manifest, repo_root)
    catalog = load_bindings(bindings)
    if service["name"] != expected_service:
        raise ValueError("manifest does not match the expected service")
    if (
        catalog["environment"] != environment
        or environment not in service["environments"]
    ):
        raise ValueError("requested environment does not match manifest and bindings")
    binding = catalog["services"].get(expected_service)
    if binding is None:
        raise ValueError("service has no destination in this environment")
    if binding["owner"] != service["owner"]:
        raise ValueError("manifest owner does not match the reviewed binding")
    if (
        binding["port"] != service["runtime"]["port"]
        or binding["health"] != service["health"]
    ):
        raise ValueError(
            "manifest port or health paths differ from the reviewed runtime contract"
        )
    return {
        "name": expected_service,
        "environment": environment,
        "region": catalog["region"],
        **binding,
    }


def deployment_settings(
    manifest: Path,
    bindings: Path,
    repo_root: Path,
    expected_service: str,
    environment: str,
) -> dict:
    settings = _validated_settings(
        manifest, bindings, repo_root, expected_service, environment
    )
    if not settings["enabled"]:
        raise ValueError(
            "service destination is disabled; provisioning and review are still required"
        )
    return settings


def publishing_settings(
    manifest: Path,
    bindings: Path,
    repo_root: Path,
    expected_service: str,
    environment: str,
) -> dict[str, str]:
    """Resolve image storage only; runtime enablement and publishing gates are separate."""
    settings = _validated_settings(
        manifest, bindings, repo_root, expected_service, environment
    )
    return {key: settings[key] for key in ("region", "repository")}


def delivery_outputs(settings: dict) -> dict[str, str]:
    """Flatten validated deployment settings into fixed workflow outputs."""
    outputs = {
        key: str(settings[key])
        for key in (
            "region",
            "repository",
            "cluster",
            "service",
            "load_balancer",
            "port",
        )
    }
    outputs.update(settings["health"])
    return outputs
