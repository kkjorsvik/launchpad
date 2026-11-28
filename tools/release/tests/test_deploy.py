import json
import sys
from pathlib import Path

import pytest

from launchpad_release.deploy import (
    EXIT_FAILED,
    EXIT_OK,
    EXIT_ROLLED_BACK,
    CommandResult,
    DeployConfig,
    deploy,
    run_command,
)
from launchpad_release.verify import VerifyResult

NEW_COMMIT = "a" * 40
OLD_COMMIT = "b" * 40
NEW_DIGEST = "sha256:" + "1" * 64
OLD_DIGEST = "sha256:" + "2" * 64
PLAN_LINE = "Plan: 1 to add, 1 to change, 1 to destroy."


class FakeTerraform:
    """Scripted stand-in for terraform. Records every command it receives."""

    def __init__(self, apply_results=None, plan_output=PLAN_LINE, plan_rc=0):
        self.calls = []
        self.apply_results = list(apply_results or [CommandResult(0, "ok")])
        self.plan_output = plan_output
        self.plan_rc = plan_rc
        self.plan_dirs = []

    def __call__(self, command, timeout_s):
        sub = command[2]
        self.calls.append((sub, command))
        if sub == "plan":
            self.plan_dirs.append(Path(command[-1].removeprefix("-out=")).parent)
            return CommandResult(self.plan_rc, self.plan_output)
        if sub == "apply":
            return self.apply_results.pop(0)
        if sub == "output":
            return CommandResult(0, "http://lb.example.test\n")
        raise AssertionError(command)

    def subs(self):
        return [sub for sub, _ in self.calls]

    def planned_digests(self):
        return [
            arg.split("=", 2)[2]
            for sub, cmd in self.calls
            if sub == "plan"
            for arg in cmd
            if arg.startswith("-var=image_digest=")
        ]


class FakeVerifier:
    def __init__(self, outcomes):
        self.outcomes = outcomes  # commit -> bool
        self.calls = []

    def __call__(self, url, commit, **kwargs):
        self.calls.append(commit)
        ok = self.outcomes[commit]
        reason = (
            "3 consecutive rounds reported the expected commit"
            if ok
            else ("not verified within 180s (/version: commit=xyz, expected abc)")
        )
        return VerifyResult(ok, reason, 4, 8.0)


class Clock:
    def __init__(self):
        self.now = 0.0

    def __call__(self):
        self.now += 5.0
        return self.now


def config(**overrides):
    values = dict(
        env_dir=Path("env"),
        environment="dev",
        digest=NEW_DIGEST,
        commit=NEW_COMMIT,
        previous_digest=OLD_DIGEST,
        previous_commit=OLD_COMMIT,
        apply=True,
    )
    values.update(overrides)
    return DeployConfig(**values)


def run(cfg, terraform, verifier):
    logs = []
    record, code = deploy(
        cfg, runner=terraform, verify=verifier, clock=Clock(), log=logs.append
    )
    return record, code, logs


def test_dry_run_plans_but_never_applies():
    tf = FakeTerraform()
    record, code, _ = run(config(apply=False), tf, FakeVerifier({}))
    assert (record.status, code) == ("planned", EXIT_OK)
    assert tf.subs() == ["plan"]
    assert record.plan_summary == PLAN_LINE


def test_successful_release_is_applied_then_verified():
    tf, verifier = FakeTerraform(), FakeVerifier({NEW_COMMIT: True})
    record, code, _ = run(config(), tf, verifier)
    assert (record.status, code) == ("deployed", EXIT_OK)
    assert tf.subs() == ["plan", "apply", "output"]
    assert verifier.calls == [NEW_COMMIT]
    assert record.verification["ok"] is True
    assert record.failure_reason is None and record.rollback is None


def test_no_changes_skips_apply_but_still_verifies():
    tf, verifier = (
        FakeTerraform(plan_output="No changes."),
        FakeVerifier({NEW_COMMIT: True}),
    )
    record, code, _ = run(config(), tf, verifier)
    assert (record.status, code) == ("no_change", EXIT_OK)
    assert "apply" not in tf.subs() and verifier.calls == [NEW_COMMIT]


def test_failed_apply_rolls_back_to_known_good_and_verifies_it():
    tf = FakeTerraform(
        apply_results=[CommandResult(1, "circuit breaker"), CommandResult(0, "ok")]
    )
    verifier = FakeVerifier({OLD_COMMIT: True})
    record, code, _ = run(config(), tf, verifier)
    assert (record.status, code) == ("rolled_back", EXIT_ROLLED_BACK)
    assert tf.planned_digests() == [NEW_DIGEST, OLD_DIGEST]
    assert verifier.calls == [OLD_COMMIT]
    assert record.rollback["verified"] is True
    assert record.failure_reason == "apply failed (exit 1)"
    assert "rollback_s" in record.durations_s


def test_apply_timeout_is_reported_and_rolled_back():
    tf = FakeTerraform(
        apply_results=[
            CommandResult(130, "interrupted", timed_out=True),
            CommandResult(0, ""),
        ]
    )
    record, code, _ = run(
        config(apply_timeout_s=900), tf, FakeVerifier({OLD_COMMIT: True})
    )
    assert code == EXIT_ROLLED_BACK
    assert record.failure_reason == "apply exceeded 900s and was interrupted"


def test_unverified_release_is_rolled_back():
    tf = FakeTerraform(apply_results=[CommandResult(0, ""), CommandResult(0, "")])
    verifier = FakeVerifier({NEW_COMMIT: False, OLD_COMMIT: True})
    record, code, _ = run(config(), tf, verifier)
    assert (record.status, code) == ("rolled_back", EXIT_ROLLED_BACK)
    assert record.failure_reason.startswith("verification failed:")
    assert verifier.calls == [NEW_COMMIT, OLD_COMMIT]


def test_failed_rollback_is_a_loud_failure():
    tf = FakeTerraform(apply_results=[CommandResult(1, ""), CommandResult(1, "")])
    record, code, _ = run(config(), tf, FakeVerifier({}))
    assert (record.status, code) == ("failed", EXIT_FAILED)
    assert record.rollback["verified"] is False


def test_failure_without_known_good_digest_needs_manual_attention():
    tf = FakeTerraform(apply_results=[CommandResult(1, "")])
    record, code, logs = run(
        config(previous_digest=None, previous_commit=None), tf, FakeVerifier({})
    )
    assert (record.status, code) == ("failed", EXIT_FAILED)
    assert record.rollback == {
        "attempted": False,
        "reason": "no known-good digest supplied",
    }
    assert any("manual attention" in line for line in logs)


def test_plan_failure_stops_before_any_change():
    tf = FakeTerraform(plan_rc=1, plan_output="Error: boom")
    record, code, _ = run(
        config(previous_digest=None, previous_commit=None), tf, FakeVerifier({})
    )
    assert code == EXIT_FAILED and "apply" not in tf.subs()
    assert record.failure_reason == "plan failed (exit 1)"


def test_record_contains_no_raw_output_or_account_ids():
    tf = FakeTerraform(
        apply_results=[CommandResult(1, "arn:aws:ecs:us-east-1:123456789012:x")]
    )
    record, _, logs = run(
        config(previous_digest=None, previous_commit=None), tf, FakeVerifier({})
    )
    text = json.dumps(record.__dict__, default=str)
    assert "123456789012" not in text
    assert all("123456789012" not in line for line in logs)


def test_temporary_plan_directory_is_removed():
    tf = FakeTerraform()
    run(config(apply=False), tf, FakeVerifier({}))
    assert not tf.plan_dirs[0].exists()


def test_supplied_plan_directory_is_kept(tmp_path):
    tf = FakeTerraform()
    run(config(apply=False, plan_dir=tmp_path / "plans"), tf, FakeVerifier({}))
    assert (tmp_path / "plans").exists()


@pytest.mark.parametrize(
    "overrides",
    [
        {"digest": "latest"},
        {"digest": "sha256:abc"},
        {"commit": "abc"},
        {"previous_digest": None},
        {"previous_commit": None},
        {"previous_digest": "nope"},
        {"previous_commit": "nope"},
    ],
)
def test_invalid_inputs_are_rejected_before_anything_runs(overrides):
    tf = FakeTerraform()
    with pytest.raises(ValueError):
        run(config(**overrides), tf, FakeVerifier({}))
    assert tf.calls == []


def test_run_command_captures_output():
    result = run_command([sys.executable, "-c", "print('hi')"], 10)
    assert (result.returncode, result.output.strip(), result.timed_out) == (
        0,
        "hi",
        False,
    )


def test_run_command_interrupts_on_timeout():
    result = run_command(
        [sys.executable, "-c", "import time; time.sleep(30)"], 0.5, grace_s=10
    )
    assert result.timed_out and result.returncode != 0


def test_run_command_kills_a_process_that_ignores_the_interrupt():
    code = "import signal,time; signal.signal(signal.SIGINT, signal.SIG_IGN); time.sleep(30)"
    result = run_command([sys.executable, "-c", code], 0.5, grace_s=0.5)
    assert result.timed_out and result.returncode == -9
