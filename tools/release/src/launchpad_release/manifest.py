"""Validate declarative service metadata without executing code or contacting AWS."""

import re
import tomllib
from pathlib import Path
from urllib.parse import urlsplit

_SLUG = re.compile(r"[a-z][a-z0-9]*(?:-[a-z0-9]+)*")


def _table(value: object, fields: set[str], label: str) -> dict:
    if not isinstance(value, dict) or set(value) != fields:
        raise ValueError(f"{label}: expected exactly {', '.join(sorted(fields))}")
    return value


def _slug(value: object, label: str) -> None:
    if not isinstance(value, str) or len(value) > 63 or not _SLUG.fullmatch(value):
        raise ValueError(
            f"{label}: use a lowercase name with single hyphen separators (1–63 characters)"
        )


def _path(base: Path, value: object, label: str) -> Path:
    if not isinstance(value, str) or not value or "\\" in value:
        raise ValueError(f"{label}: use a relative POSIX path")
    path = Path(value)
    if path.is_absolute() or ".." in path.parts:
        raise ValueError(
            f"{label}: absolute paths and parent traversal are not allowed"
        )
    result = (base / path).resolve()
    if not result.is_relative_to(base):
        raise ValueError(f"{label}: resolved path escapes its allowed directory")
    return result


def load_manifest(path: Path, repo_root: Path) -> dict:
    """Return validated metadata. Ownership and environments are requests, not grants."""
    root = repo_root.resolve()
    if not root.is_dir():
        raise ValueError("repo root must be an existing directory")
    try:
        with path.open("rb") as stream:
            data = tomllib.load(stream)
    except (OSError, ValueError) as error:
        raise ValueError("cannot read manifest or invalid TOML") from error
    _table(
        data,
        {
            "schema_version",
            "name",
            "owner",
            "environments",
            "build",
            "runtime",
            "health",
        },
        "manifest",
    )
    if type(data["schema_version"]) is not int or data["schema_version"] != 1:
        raise ValueError("schema_version: only integer version 1 is supported")
    _slug(data["name"], "name")
    _slug(data["owner"], "owner")
    environments = data["environments"]
    if not isinstance(environments, list) or not environments:
        raise ValueError("environments: provide a nonempty list")
    for environment in environments:
        _slug(environment, "environment")
    if len(set(environments)) != len(environments):
        raise ValueError("environments: duplicate names are not allowed")
    build = _table(data["build"], {"context", "dockerfile"}, "build")
    context = _path(root, build["context"], "build.context")
    if not context.is_dir():
        raise ValueError("build.context: directory does not exist")
    dockerfile = _path(context, build["dockerfile"], "build.dockerfile")
    if not dockerfile.is_file():
        raise ValueError("build.dockerfile: file does not exist")
    runtime = _table(data["runtime"], {"port"}, "runtime")
    if type(runtime["port"]) is not int or not 1 <= runtime["port"] <= 65535:
        raise ValueError("runtime.port: use an integer from 1 to 65535")
    health = _table(data["health"], {"liveness", "readiness", "version"}, "health")
    for key, value in health.items():
        if not isinstance(value, str) or not value.startswith("/"):
            raise ValueError(f"health.{key}: use an absolute URL path, not a URL")
        parsed = urlsplit(value)
        if (
            parsed.netloc
            or parsed.scheme
            or "?" in value
            or "#" in value
            or value.startswith("//")
            or "\\" in value
            or any(c.isspace() or ord(c) < 32 or ord(c) == 127 for c in value)
        ):
            raise ValueError(
                f"health.{key}: use a path without host, query, fragment, or whitespace"
            )
    return data


def build_settings(
    path: Path, repo_root: Path, expected_service: str, environment: str
) -> dict[str, str]:
    """Export build inputs only; the caller owns AWS destinations and authorization."""
    data = load_manifest(path, repo_root)
    if data["name"] != expected_service:
        raise ValueError(
            "manifest service does not match the workflow's expected service"
        )
    if environment not in data["environments"]:
        raise ValueError("workflow environment is not requested by this service")
    root = repo_root.resolve()
    context = _path(root, data["build"]["context"], "build.context")
    dockerfile = _path(context, data["build"]["dockerfile"], "build.dockerfile")
    settings = {
        "context": str(context),
        "dockerfile": str(dockerfile),
        "port": str(data["runtime"]["port"]),
        "liveness": data["health"]["liveness"],
        "readiness": data["health"]["readiness"],
        "version": data["health"]["version"],
    }
    # GitHub outputs are line-based. Validate the resolved paths too: a symlink
    # can point to an in-repo name containing characters absent from the manifest.
    if any(any(ord(c) < 32 or ord(c) == 127 for c in v) for v in settings.values()):
        raise ValueError("build settings cannot contain control characters")
    return settings
