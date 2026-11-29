import json

import pytest

from launchpad_release import cli
from launchpad_release.record import ReleaseRecord

COMMIT = "a" * 40
DIGEST = "sha256:" + "1" * 64


def test_verify_exit_code_follows_result(monkeypatch, capsys):
    from launchpad_release.verify import VerifyResult

    monkeypatch.setattr(
        cli, "wait_until_verified", lambda *a, **k: VerifyResult(True, "ok", 1, 0.0)
    )
    assert cli.main(["verify", "--url", "http://x", "--commit", COMMIT]) == 0
    assert json.loads(capsys.readouterr().out)["ok"] is True

    monkeypatch.setattr(
        cli, "wait_until_verified", lambda *a, **k: VerifyResult(False, "no", 1, 0.0)
    )
    assert cli.main(["verify", "--url", "http://x", "--commit", COMMIT]) == 1


def test_usage_errors_exit_64(capsys):
    code = cli.main(["verify", "--url", "ftp://x", "--commit", COMMIT])
    assert code == 64 and "error:" in capsys.readouterr().err


def test_deploy_writes_a_record_and_passes_the_exit_code(monkeypatch, tmp_path, capsys):
    seen = {}

    def fake_deploy(config, log):
        seen["apply"] = config.apply
        record = ReleaseRecord(
            environment="dev",
            commit=COMMIT,
            image_digest=DIGEST,
            status="rolled_back",
            started_at="2026-11-28T05:00:00Z",
            finished_at="2026-11-28T05:02:00Z",
        )
        return record, 2

    monkeypatch.setattr(cli, "deploy", fake_deploy)
    code = cli.main(
        ["deploy", "--env-dir", "env", "--digest", DIGEST, "--commit", COMMIT,
         "--record-dir", str(tmp_path)]
    )  # fmt: skip
    assert code == 2 and seen["apply"] is False
    assert len(list(tmp_path.glob("release-*-rolled_back.json"))) == 1
    assert "rolled_back: record written" in capsys.readouterr().err


def test_apply_flag_is_required_to_change_anything(monkeypatch, tmp_path):
    flags = []

    def fake_deploy(config, log):
        flags.append(config.apply)
        raise ValueError("stop here")

    monkeypatch.setattr(cli, "deploy", fake_deploy)
    base = ["deploy", "--env-dir", "e", "--digest", DIGEST, "--commit", COMMIT]
    cli.main(base)
    cli.main([*base, "--apply"])
    assert flags == [False, True]


def test_module_help_runs():
    with pytest.raises(SystemExit) as exit_info:
        cli.main(["--help"])
    assert exit_info.value.code == 0


def test_expect_plan_flag_reaches_the_config(monkeypatch, tmp_path):
    seen = []

    def fake_deploy(config, log):
        seen.append(config.expect_plan)
        raise ValueError("stop here")

    monkeypatch.setattr(cli, "deploy", fake_deploy)
    base = ["deploy", "--env-dir", "e", "--digest", DIGEST, "--commit", COMMIT]
    cli.main(base)
    cli.main([*base, "--expect-plan", "No changes."])
    assert seen == [None, "No changes."]


def test_ecs_deploy_flags_reach_the_config(monkeypatch, tmp_path):
    seen = {}

    def fake_ecs_deploy(config, log):
        seen["config"] = config
        record = ReleaseRecord(
            environment="dev",
            commit=COMMIT,
            image_digest=DIGEST,
            status="deployed",
            started_at="2026-11-28T05:00:00Z",
            finished_at="2026-11-28T05:02:00Z",
        )
        return record, 0

    monkeypatch.setattr(cli, "ecs_deploy", fake_ecs_deploy)
    base = ["ecs-deploy", "--cluster", "c", "--service", "s", "--digest", DIGEST,
            "--commit", COMMIT]  # fmt: skip
    assert cli.main([*base, "--record-dir", str(tmp_path / "one")]) == 0
    assert seen["config"].apply is False and seen["config"].previous_commit is None
    extra = [
        "--expected-image-repository",
        "123456789012.dkr.ecr.us-east-1.amazonaws.com/launchpad/dev/example-api",
        "--liveness-path",
        "/live",
        "--readiness-path",
        "/readyz",
        "--version-path",
        "/release",
        "--expected-port",
        "8000",
        "--apply",
        "--previous-commit",
        "b" * 40,
        "--record-dir",
        str(tmp_path / "two"),
    ]
    assert cli.main([*base, *extra]) == 0
    assert seen["config"].apply is True and seen["config"].previous_commit == "b" * 40
    assert seen["config"].expected_port == 8000
    assert seen["config"].health_paths.version == "/release"
    assert seen["config"].health_paths.liveness == "/live"
    assert seen["config"].health_paths.readiness == "/readyz"
    assert (
        seen["config"].expected_image_repository
        == "123456789012.dkr.ecr.us-east-1.amazonaws.com/launchpad/dev/example-api"
    )
    assert len(list((tmp_path / "one").glob("release-*-deployed.json"))) == 1
    assert len(list((tmp_path / "two").glob("release-*-deployed.json"))) == 1


def test_verify_custom_paths_reach_verifier(monkeypatch):
    from launchpad_release.verify import HealthPaths, VerifyResult

    seen = []

    def verifier(*args, **kwargs):
        seen.append(kwargs["health_paths"])
        return VerifyResult(True, "ok", 1, 0)

    monkeypatch.setattr(cli, "wait_until_verified", verifier)
    assert (
        cli.main(
            [
                "verify",
                "--url",
                "http://x",
                "--commit",
                COMMIT,
                "--liveness-path",
                "/live",
                "--readiness-path",
                "/readyz",
                "--version-path",
                "/release",
            ]
        )
        == 0
    )
    assert seen == [HealthPaths("/live", "/readyz", "/release")]
