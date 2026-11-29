from pathlib import Path

import pytest

from launchpad_release import cli
from launchpad_release.bindings import deployment_settings, load_bindings

ROOT = Path(__file__).resolve().parents[3]


@pytest.fixture
def files(tmp_path):
    binding = tmp_path / "dev.toml"
    binding.write_text((ROOT / "platform/environments/dev.toml").read_text())
    manifest = tmp_path / "launchpad.toml"
    manifest.write_text((ROOT / "examples/python-api/launchpad.toml").read_text())
    return manifest, binding


def resolve(files, name="example-api", environment="dev"):
    manifest, binding = files
    return deployment_settings(manifest, binding, ROOT, name, environment)


def test_existing_service_resolves_without_cloud(files):
    result = resolve(files)
    assert result["repository"] == "launchpad/dev/example-api"
    assert result["service"] == "launchpad-dev"
    assert result["port"] == 8000


def test_second_service_is_present_but_disabled(files, capsys):
    _, binding = files
    assert load_bindings(binding)["services"]["status-api"]["port"] == 9000
    code = cli.main(
        [
            "service-deployment-config",
            str(ROOT / "examples/status-api/launchpad.toml"),
            "--bindings",
            str(binding),
            "--repo-root",
            str(ROOT),
            "--expected-service",
            "status-api",
            "--environment",
            "dev",
        ]
    )
    captured = capsys.readouterr()
    assert code == 64 and captured.out == "" and "disabled" in captured.err


@pytest.mark.parametrize(
    ("old", "new"),
    [
        ('owner = "platform"', 'owner = "other-team"'),
        ("port = 8000", "port = 8080"),
        ('liveness = "/health"', 'liveness = "/different"'),
        ("[services.example-api]", "[services.unknown]"),
        ("enabled = true", "enabled = false"),
        ('environment = "dev"', 'environment = "prod"'),
        ("schema_version = 1", "schema_version = true"),
        ("schema_version = 1", "schema_version = 2"),
        ('runtime = "ecs"', 'runtime = "shell"'),
        ('region = "us-east-1"', 'region = "other"'),
        ("enabled = true", 'enabled = "true"'),
        ('cluster = "launchpad-dev"', 'cluster = "*"'),
        ("port = 8000", "port = true"),
        ('repository = "launchpad/dev/example-api"', 'repository = "other/repo"'),
        ('owner = "platform"', 'owner = "platform"\nrole = "admin"'),
        ("launchpad/dev/status-api", "launchpad/dev/example-api"),
        ('service = "launchpad-status-dev"', 'service = "launchpad-dev"'),
        ('load_balancer = "launchpad-status-dev"', 'load_balancer = "launchpad-dev"'),
        ('liveness = "/health"', 'liveness = "//external"'),
    ],
)
def test_rejects_mismatches_and_unsafe_bindings(files, old, new):
    _, binding = files
    binding.write_text(binding.read_text().replace(old, new))
    with pytest.raises(ValueError):
        resolve(files)


def test_manifest_cannot_claim_another_service(files):
    with pytest.raises(ValueError, match="expected service"):
        resolve(files, name="status-api")


def test_environment_is_explicit(files):
    with pytest.raises(ValueError, match="environment"):
        resolve(files, environment="prod")


def test_manifest_owner_change_does_not_transfer_ownership(files):
    manifest, _ = files
    manifest.write_text(
        manifest.read_text().replace('owner = "platform"', 'owner = "different-team"')
    )
    with pytest.raises(ValueError, match="owner"):
        resolve(files)


def test_parse_error_does_not_echo_contents(files, capsys):
    manifest, binding = files
    binding.write_text("private-example = [")
    assert (
        cli.main(
            [
                "service-deployment-config",
                str(manifest),
                "--bindings",
                str(binding),
                "--repo-root",
                str(ROOT),
                "--expected-service",
                "example-api",
                "--environment",
                "dev",
            ]
        )
        == 64
    )
    captured = capsys.readouterr()
    assert captured.out == "" and "private-example" not in captured.err


def test_delivery_outputs_are_explicit_and_cloud_identity_free(files, capsys):
    manifest, binding = files
    assert (
        cli.main(
            [
                "service-deployment-config",
                str(manifest),
                "--bindings",
                str(binding),
                "--repo-root",
                str(ROOT),
                "--expected-service",
                "example-api",
                "--environment",
                "dev",
                "--format",
                "delivery-github",
            ]
        )
        == 0
    )
    output = dict(line.split("=", 1) for line in capsys.readouterr().out.splitlines())
    assert output == {
        "region": "us-east-1",
        "repository": "launchpad/dev/example-api",
        "cluster": "launchpad-dev",
        "service": "launchpad-dev",
        "load_balancer": "launchpad-dev",
        "port": "8000",
        "liveness": "/health",
        "readiness": "/ready",
        "version": "/version",
    }


@pytest.mark.parametrize(
    ("old", "new"),
    [("port = 8000", "port = 9000"), ('liveness = "/health"', 'liveness = "/live"')],
)
def test_consistent_alternate_runtime_exports(files, capsys, old, new):
    manifest, binding = files
    for path in files:
        path.write_text(path.read_text().replace(old, new))
    assert resolve(files)
    assert (
        cli.main(
            [
                "service-deployment-config",
                str(manifest),
                "--bindings",
                str(binding),
                "--repo-root",
                str(ROOT),
                "--expected-service",
                "example-api",
                "--environment",
                "dev",
                "--format",
                "delivery-github",
            ]
        )
        == 0
    )
    captured = capsys.readouterr()
    assert captured.err == ""
    assert ("port=9000" if "port" in old else "liveness=/live") in captured.out


def test_status_binding_exports_its_contract_when_enabled_in_test_copy(files):
    from launchpad_release.bindings import delivery_outputs

    _, binding = files
    binding.write_text(binding.read_text().replace("enabled = false", "enabled = true"))
    settings = deployment_settings(
        ROOT / "examples/status-api/launchpad.toml", binding, ROOT, "status-api", "dev"
    )
    outputs = delivery_outputs(settings)
    assert outputs["port"] == "9000"
    assert outputs["liveness"] == "/live"
    assert outputs["readiness"] == "/readyz"
    assert outputs["version"] == "/release"


def test_publish_disabled_status_exports_only_image_destination(files, capsys):
    from launchpad_release.bindings import publishing_settings

    _, binding = files
    manifest = ROOT / "examples/status-api/launchpad.toml"
    assert publishing_settings(manifest, binding, ROOT, "status-api", "dev") == {
        "region": "us-east-1",
        "repository": "launchpad/dev/status-api",
    }
    with pytest.raises(ValueError, match="disabled"):
        deployment_settings(manifest, binding, ROOT, "status-api", "dev")
    assert (
        cli.main(
            [
                "service-publish-config",
                str(manifest),
                "--bindings",
                str(binding),
                "--repo-root",
                str(ROOT),
                "--expected-service",
                "status-api",
                "--environment",
                "dev",
                "--format",
                "github",
            ]
        )
        == 0
    )
    assert (
        capsys.readouterr().out
        == "region=us-east-1\nrepository=launchpad/dev/status-api\n"
    )


@pytest.mark.parametrize(
    ("old", "new"),
    [
        ('owner = "platform"', 'owner = "other"'),
        ("port = 8000", "port = 9001"),
        ('environment = "dev"', 'environment = "prod"'),
        ("launchpad/dev/example-api", "outside/repository"),
        ("[services.example-api]", "[services.unknown]"),
        ('liveness = "/health"', 'liveness = "/changed"'),
    ],
)
def test_publish_config_preserves_binding_validation(files, old, new):
    from launchpad_release.bindings import publishing_settings

    manifest, binding = files
    binding.write_text(binding.read_text().replace(old, new))
    with pytest.raises(ValueError):
        publishing_settings(manifest, binding, ROOT, "example-api", "dev")
