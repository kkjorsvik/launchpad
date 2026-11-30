import json
import shutil
from pathlib import Path

import pytest

from launchpad_release import cli
from launchpad_release.catalog import read_catalog, select_catalog

ROOT = Path(__file__).resolve().parents[3]


@pytest.fixture
def repo(tmp_path):
    for name in ("python-api", "status-api"):
        target = tmp_path / "examples" / name
        target.mkdir(parents=True)
        for filename in (
            "launchpad.toml",
            "Dockerfile" if name == "python-api" else "Containerfile",
        ):
            shutil.copyfile(ROOT / "examples" / name / filename, target / filename)
    (tmp_path / "platform/environments").mkdir(parents=True)
    for filename in ("catalog.toml", "environments/dev.toml"):
        shutil.copyfile(ROOT / "platform" / filename, tmp_path / "platform" / filename)
    return tmp_path


def test_catalog_lists_disabled_service_without_claiming_deployment_or_auth(
    repo, monkeypatch
):
    import socket
    import subprocess

    def forbidden(*args, **kwargs):
        pytest.fail("Catalog must not contact the network or execute commands")

    monkeypatch.setattr(socket, "socket", forbidden)
    monkeypatch.setattr(subprocess, "Popen", forbidden)
    data = read_catalog(repo)
    assert [s["name"] for s in data["services"]] == ["example-api", "status-api"]
    first, second = data["services"]
    assert first["environments"][0]["deployment_enabled"] is True
    assert second["environments"][0]["deployment_enabled"] is False
    assert (
        second["environments"][0]["destination"]["repository"]
        == "launchpad/dev/status-api"
    )
    assert second["port"] == 9000 and second["health"]["version"] == "/release"
    assert all(s["ownership_status"] == "declared" for s in data["services"])
    assert all(
        e["live_status"] == "not_checked"
        for s in data["services"]
        for e in s["environments"]
    )


def test_missing_environment_configuration_is_explicitly_unbound(repo):
    p = repo / "examples/status-api/launchpad.toml"
    p.write_text(
        p.read_text().replace(
            'environments = ["dev"]', 'environments = ["dev", "preview"]'
        )
    )
    data = select_catalog(read_catalog(repo), environment="preview")
    assert len(data["services"]) == 1
    assert data["services"][0]["environments"] == [
        {
            "name": "preview",
            "configuration_status": "unbound",
            "deployment_enabled": None,
            "destination": None,
            "live_status": "not_checked",
        }
    ]


def test_missing_service_binding_is_unbound(repo):
    p = repo / "platform/environments/dev.toml"
    p.write_text(p.read_text().split("[services.status-api]")[0])
    data = select_catalog(read_catalog(repo), service="status-api")
    assert data["services"][0]["environments"][0]["configuration_status"] == "unbound"


def test_filters_do_not_mutate_catalog(repo):
    data = read_catalog(repo)
    assert (
        len(
            select_catalog(
                data, service="status-api", owner="platform", environment="dev"
            )["services"]
        )
        == 1
    )
    assert select_catalog(data, owner="other")["services"] == []
    assert len(data["services"]) == 2


@pytest.mark.parametrize(
    "filters",
    [{"service": "unknown"}, {"environment": "unknown"}, {"owner": "bad owner"}],
)
def test_invalid_filters_fail(repo, filters):
    with pytest.raises(ValueError):
        select_catalog(read_catalog(repo), **filters)


@pytest.mark.parametrize(
    ("filename", "old", "new"),
    [
        ("platform/catalog.toml", "schema_version = 1", "schema_version = true"),
        ("platform/catalog.toml", "example-api =", "wrong-name ="),
        ("platform/catalog.toml", "dev =", "prod ="),
        (
            "platform/environments/dev.toml",
            "[services.status-api]",
            "[services.unknown]",
        ),
        ("platform/environments/dev.toml", 'owner = "platform"', 'owner = "other"'),
        ("platform/environments/dev.toml", "port = 9000", "port = 9001"),
        (
            "platform/environments/dev.toml",
            'version = "/release"',
            'version = "/changed"',
        ),
        (
            "platform/catalog.toml",
            "examples/status-api/launchpad.toml",
            "../outside.toml",
        ),
        (
            "platform/catalog.toml",
            "examples/status-api/launchpad.toml",
            "/tmp/outside.toml",
        ),
    ],
)
def test_catalog_rejects_invalid_registration_and_inconsistent_bindings(
    repo, filename, old, new
):
    p = repo / filename
    p.write_text(p.read_text().replace(old, new))
    with pytest.raises(ValueError):
        read_catalog(repo)


def test_registered_symlink_cannot_escape_repo(repo, tmp_path_factory):
    outside = tmp_path_factory.mktemp("external") / "manifest.toml"
    outside.write_text((repo / "examples/status-api/launchpad.toml").read_text())
    p = repo / "examples/status-api/launchpad.toml"
    p.unlink()
    p.symlink_to(outside)
    with pytest.raises(ValueError, match="escapes"):
        read_catalog(repo)


def test_cli_validates_whole_catalog_before_filtering_and_prints_no_partial_results(
    repo, capsys
):
    p = repo / "examples/status-api/launchpad.toml"
    p.write_text("private-value = [")
    assert (
        cli.main(["catalog", "--repo-root", str(repo), "--service", "example-api"])
        == 64
    )
    output = capsys.readouterr()
    assert output.out == "" and "private-value" not in output.err


def test_cli_table_and_json(repo, capsys):
    base = ["catalog", "--repo-root", str(repo)]
    assert cli.main(base) == 0
    table = capsys.readouterr().out
    assert "DECLARED OWNER" in table and "not checked" in table and "disabled" in table
    assert cli.main([*base, "--format", "json", "--service", "status-api"]) == 0
    data = json.loads(capsys.readouterr().out)
    assert data["source"] == "local_configuration"
    assert (
        len(data["services"]) == 1
        and data["services"][0]["manifest"] == "examples/status-api/launchpad.toml"
    )
    assert cli.main([*base, "--owner", "other"]) == 0
    assert "No matching services." in capsys.readouterr().out
