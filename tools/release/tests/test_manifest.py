from pathlib import Path

import pytest

from launchpad_release import cli
from launchpad_release.manifest import load_manifest

EXAMPLE = Path(__file__).resolve().parents[3] / "examples/python-api/launchpad.toml"


@pytest.fixture
def manifest(tmp_path):
    context = tmp_path / "examples/python-api"
    context.mkdir(parents=True)
    (context / "Dockerfile").write_text("FROM scratch\n")
    path = tmp_path / "launchpad.toml"
    path.write_text(EXAMPLE.read_text())
    return path, tmp_path


def test_valid_manifest_and_cli(manifest, capsys):
    path, root = manifest
    assert load_manifest(path, root)["runtime"]["port"] == 8000
    assert cli.main(["validate-service", str(path), "--repo-root", str(root)]) == 0
    assert "declared owner: platform" in capsys.readouterr().out


@pytest.mark.parametrize(
    ("old", "new"),
    [
        ("schema_version = 1", "schema_version = 2"),
        ("schema_version = 1", "schema_version = true"),
        ('owner = "platform"', 'owner = "Platform"'),
        ('owner = "platform"', 'owner = ""'),
        ('owner = "platform"', 'owner = "platform"\nrole = "admin"'),
        ('environments = ["dev"]', "environments = []"),
        ('environments = ["dev"]', 'environments = ["dev", "dev"]'),
        ('environments = ["dev"]', "environments = [3]"),
        ("port = 8000", "port = true"),
        ("port = 8000", "port = 0"),
        ("port = 8000", "port = 65536"),
        ("port = 8000", "port = 1.5"),
        ('context = "examples/python-api"', 'context = "../outside"'),
        ('context = "examples/python-api"', 'context = "/tmp"'),
        ('context = "examples/python-api"', 'context = "missing"'),
        ('dockerfile = "Dockerfile"', 'dockerfile = "../Dockerfile"'),
        ('dockerfile = "Dockerfile"', 'dockerfile = "missing"'),
        ('liveness = "/health"', 'liveness = "https://example.com/health"'),
        ('liveness = "/health"', 'liveness = "//example.com/health"'),
        ('liveness = "/health"', 'liveness = "/health?token=example"'),
        ('liveness = "/health"', 'liveness = "/health#part"'),
        ('liveness = "/health"', 'liveness = "/health check"'),
    ],
)
def test_invalid_inputs_fail_closed(manifest, old, new):
    path, root = manifest
    path.write_text(path.read_text().replace(old, new))
    with pytest.raises(ValueError):
        load_manifest(path, root)


def test_symlink_cannot_escape_context(manifest):
    path, root = manifest
    dockerfile = root / "examples/python-api/Dockerfile"
    outside = root / "outside.Dockerfile"
    outside.write_text("FROM scratch\n")
    dockerfile.unlink()
    dockerfile.symlink_to(outside)
    with pytest.raises(ValueError, match="escapes"):
        load_manifest(path, root)


def test_build_context_symlink_cannot_escape_repo(manifest, tmp_path_factory):
    path, root = manifest
    external = tmp_path_factory.mktemp("external")
    (root / "external").symlink_to(external, target_is_directory=True)
    path.write_text(path.read_text().replace("examples/python-api", "external"))
    with pytest.raises(ValueError, match="escapes"):
        load_manifest(path, root)


def test_invalid_toml_does_not_echo_contents(manifest, capsys):
    path, root = manifest
    path.write_text("example-secret-not-to-echo = [")
    assert cli.main(["validate-service", str(path), "--repo-root", str(root)]) == 64
    error = capsys.readouterr().err
    assert "invalid TOML" in error
    assert "example-secret-not-to-echo" not in error


def test_missing_file_returns_usage_error(tmp_path, capsys):
    assert (
        cli.main(
            [
                "validate-service",
                str(tmp_path / "missing"),
                "--repo-root",
                str(tmp_path),
            ]
        )
        == 64
    )
    assert "error:" in capsys.readouterr().err
