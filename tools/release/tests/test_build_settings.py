import json
from pathlib import Path

import pytest

from launchpad_release import cli
from launchpad_release.manifest import build_settings

EXAMPLE = Path(__file__).resolve().parents[3] / "examples/python-api/launchpad.toml"


@pytest.fixture
def service(tmp_path):
    context = tmp_path / "apps/another api"
    context.mkdir(parents=True)
    (context / "Containerfile").write_text("FROM scratch\n")
    manifest = tmp_path / "launchpad.toml"
    manifest.write_text(
        EXAMPLE.read_text()
        .replace("examples/python-api", "apps/another api")
        .replace("Dockerfile", "Containerfile")
        .replace("example-api", "another-api")
        .replace("8000", "9000")
        .replace("/health", "/alive")
        .replace("/ready", "/available")
        .replace("/version", "/release")
    )
    return manifest, tmp_path


def test_exports_alternate_paths_port_and_health(service):
    path, root = service
    settings = build_settings(path, root, "another-api", "dev")
    assert settings == {
        "context": str(root / "apps/another api"),
        "dockerfile": str(root / "apps/another api/Containerfile"),
        "port": "9000",
        "liveness": "/alive",
        "readiness": "/available",
        "version": "/release",
    }


@pytest.mark.parametrize(
    ("expected", "environment"), [("other", "dev"), ("another-api", "prod")]
)
def test_workflow_binding_mismatch_emits_nothing(
    service, expected, environment, capsys
):
    path, root = service
    assert (
        cli.main(
            [
                "service-build-config",
                str(path),
                "--repo-root",
                str(root),
                "--expected-service",
                expected,
                "--environment",
                environment,
                "--format",
                "github",
            ]
        )
        == 64
    )
    assert capsys.readouterr().out == ""


def test_json_and_github_exports_match(service, capsys):
    path, root = service
    args = [
        "service-build-config",
        str(path),
        "--repo-root",
        str(root),
        "--expected-service",
        "another-api",
        "--environment",
        "dev",
    ]
    assert cli.main(args) == 0
    data = json.loads(capsys.readouterr().out)
    assert cli.main([*args, "--format", "github"]) == 0
    assert (
        dict(line.split("=", 1) for line in capsys.readouterr().out.splitlines())
        == data
    )
    assert not {"owner", "environments", "role", "repository", "account"} & data.keys()


def test_output_injection_through_resolved_symlink_is_rejected(service):
    path, root = service
    context = root / "apps/another api"
    malicious = context / "file\nport=1234"
    malicious.write_text("FROM scratch\n")
    dockerfile = context / "Containerfile"
    dockerfile.unlink()
    dockerfile.symlink_to(malicious)
    with pytest.raises(ValueError, match="control characters"):
        build_settings(path, root, "another-api", "dev")


def test_shell_text_is_data_not_executed(service):
    path, root = service
    context = root / "apps/another api"
    name = "$(touch OWNED);Containerfile"
    (context / name).write_text("FROM scratch\n")
    path.write_text(path.read_text().replace("Containerfile", name))
    settings = build_settings(path, root, "another-api", "dev")
    assert settings["dockerfile"] == str(context / name)
    assert not (root / "OWNED").exists()
