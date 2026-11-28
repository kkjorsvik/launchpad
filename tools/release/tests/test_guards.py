import pytest
from test_deploy import (
    NEW_COMMIT,
    NEW_DIGEST,
    OLD_COMMIT,
    OLD_DIGEST,
    PLAN_LINE,
    CommandResult,
    FakeTerraform,
    FakeVerifier,
    config,
)

from launchpad_release.deploy import (
    EXIT_FAILED,
    EXIT_OK,
    EXIT_REFUSED,
    EXIT_ROLLED_BACK,
    deploy,
)


class World:
    """A clock that only moves when a fake command or check 'takes time'."""

    def __init__(self):
        self.now = 0.0

    def __call__(self):
        return self.now


class TimedTerraform(FakeTerraform):
    def __init__(self, world, spend, **kwargs):
        super().__init__(**kwargs)
        self.world, self.spend = world, spend

    def __call__(self, command, timeout_s):
        self.world.now += self.spend[command[2]]
        return super().__call__(command, timeout_s)


class TimedVerifier(FakeVerifier):
    def __init__(self, world, seconds, outcomes):
        super().__init__(outcomes)
        self.world, self.seconds = world, seconds

    def __call__(self, url, commit, **kwargs):
        self.world.now += self.seconds
        return super().__call__(url, commit, **kwargs)


def run(cfg, terraform, verifier, clock):
    logs = []
    record, code = deploy(
        cfg, runner=terraform, verify=verifier, clock=clock, log=logs.append
    )
    return record, code, logs


def test_matching_plan_proceeds_and_is_recorded():
    tf, verifier = FakeTerraform(), FakeVerifier({NEW_COMMIT: True})
    record, code, _ = run(config(expect_plan=PLAN_LINE), tf, verifier, World())
    assert (record.status, code) == ("deployed", EXIT_OK)
    assert record.expected_plan == PLAN_LINE


def test_differing_plan_is_refused_before_anything_changes():
    tf = FakeTerraform(plan_output="Plan: 11 to add, 0 to change, 0 to destroy.")
    record, code, logs = run(
        config(expect_plan=PLAN_LINE), tf, FakeVerifier({}), World()
    )
    assert (record.status, code) == ("refused", EXIT_REFUSED)
    assert tf.subs() == ["plan"]
    assert "plan differs from the reviewed plan" in record.failure_reason
    assert "11 to add" in record.failure_reason and "1 to add" in record.failure_reason
    assert any(line.startswith("REFUSED") for line in logs)


def test_refusal_never_triggers_a_rollback_even_with_a_known_good_digest():
    tf = FakeTerraform(plan_output="Plan: 0 to add, 0 to change, 5 to destroy.")
    record, code, _ = run(
        config(expect_plan=PLAN_LINE), tf, FakeVerifier({OLD_COMMIT: True}), World()
    )
    assert code == EXIT_REFUSED
    assert tf.planned_digests() == [NEW_DIGEST]
    assert OLD_DIGEST not in tf.planned_digests()
    assert record.rollback == {"attempted": False, "reason": "nothing was changed"}


def test_dry_run_also_reports_a_differing_plan():
    tf = FakeTerraform(plan_output="Plan: 2 to add, 0 to change, 0 to destroy.")
    record, code, _ = run(
        config(apply=False, expect_plan=PLAN_LINE), tf, FakeVerifier({}), World()
    )
    assert (record.status, code) == ("refused", EXIT_REFUSED)


def test_expecting_no_changes_matches_a_no_change_plan():
    tf, verifier = (
        FakeTerraform(plan_output="No changes."),
        FakeVerifier({NEW_COMMIT: True}),
    )
    record, code, _ = run(config(expect_plan="No changes."), tf, verifier, World())
    assert (record.status, code) == ("no_change", EXIT_OK)


def test_the_rollback_plan_is_not_held_to_the_release_expectation():
    # The release plan matches, apply fails, rollback plan has a different shape.
    class Shapes(FakeTerraform):
        def __call__(self, command, timeout_s):
            result = super().__call__(command, timeout_s)
            if command[2] == "plan" and OLD_DIGEST in " ".join(command):
                return CommandResult(0, "Plan: 1 to add, 0 to change, 1 to destroy.")
            return result

    tf = Shapes(apply_results=[CommandResult(1, ""), CommandResult(0, "")])
    record, code, _ = run(
        config(expect_plan=PLAN_LINE), tf, FakeVerifier({OLD_COMMIT: True}), World()
    )
    assert (record.status, code) == ("rolled_back", EXIT_ROLLED_BACK)


@pytest.mark.parametrize(
    "bad",
    ["", "Plan: many", "plan: 1 to add, 1 to change, 1 to destroy.", "No change."],
)
def test_malformed_expectation_is_rejected_before_anything_runs(bad):
    tf = FakeTerraform()
    with pytest.raises(ValueError):
        run(config(expect_plan=bad), tf, FakeVerifier({}), World())
    assert tf.calls == []


def test_phase_durations_are_recorded_for_a_release():
    world = World()
    tf = TimedTerraform(world, {"plan": 3, "apply": 60, "output": 1})
    verifier = TimedVerifier(world, 10, {NEW_COMMIT: True})
    record, _, _ = run(config(), tf, verifier, world)
    assert record.durations_s == {
        "plan_s": 3.0,
        "apply_s": 60.0,
        "verify_s": 10.0,
        "release_s": 74.0,
        "total_s": 74.0,
    }


def test_rollback_phase_durations_are_recorded_separately():
    world = World()
    tf = TimedTerraform(
        world,
        {"plan": 3, "apply": 60, "output": 1},
        apply_results=[CommandResult(1, ""), CommandResult(0, "")],
    )
    verifier = TimedVerifier(world, 10, {OLD_COMMIT: True})
    record, code, _ = run(config(), tf, verifier, world)
    assert code == EXIT_ROLLED_BACK
    durations = record.durations_s
    assert (durations["plan_s"], durations["apply_s"]) == (3.0, 60.0)
    assert "verify_s" not in durations  # the failed release never reached verify
    assert (
        durations["rollback_plan_s"],
        durations["rollback_apply_s"],
        durations["rollback_verify_s"],
    ) == (3.0, 60.0, 10.0)
    assert durations["rollback_s"] == 74.0 and durations["total_s"] == 137.0


def test_failed_verification_still_records_how_long_it_took():
    world = World()
    tf = TimedTerraform(world, {"plan": 2, "apply": 30, "output": 1})
    verifier = TimedVerifier(world, 40, {NEW_COMMIT: False})
    record, _, _ = run(
        config(previous_digest=None, previous_commit=None), tf, verifier, world
    )
    assert record.durations_s["verify_s"] == 40.0
    assert record.status == "failed"


def test_exit_codes_are_distinct():
    codes = {EXIT_OK, EXIT_ROLLED_BACK, EXIT_FAILED, EXIT_REFUSED}
    assert len(codes) == 4
