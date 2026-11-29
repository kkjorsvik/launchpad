import copy
import json
from pathlib import Path

import pytest
from test_deploy import NEW_COMMIT, NEW_DIGEST, OLD_COMMIT, OLD_DIGEST, FakeVerifier

from launchpad_release.deploy import (
    EXIT_FAILED,
    EXIT_OK,
    EXIT_REFUSED,
    EXIT_ROLLED_BACK,
    CommandResult,
)
from launchpad_release.ecs_deploy import EcsDeployConfig, ecs_deploy

ACCOUNT = "123456789012"
BASE = f"arn:aws:ecs:us-east-1:{ACCOUNT}:task-definition/launchpad-dev"
OLD_ARN, NEW_ARN = f"{BASE}:5", f"{BASE}:6"
REPO = f"{ACCOUNT}.dkr.ecr.us-east-1.amazonaws.com/launchpad/dev/example-api"


def task_definition(digest=OLD_DIGEST, image=None):
    return {
        "taskDefinitionArn": OLD_ARN,
        "family": "launchpad-dev",
        "revision": 5,
        "status": "ACTIVE",
        "registeredAt": "2026-11-28T05:00:00Z",
        "registeredBy": f"arn:aws:sts::{ACCOUNT}:assumed-role/x/y",
        "requiresAttributes": [{"name": "ecs.capability.x"}],
        "compatibilities": ["EC2", "FARGATE"],
        "cpu": "256",
        "memory": "512",
        "networkMode": "awsvpc",
        "requiresCompatibilities": ["FARGATE"],
        "executionRoleArn": f"arn:aws:iam::{ACCOUNT}:role/launchpad-dev-task-execution",
        "runtimePlatform": {"cpuArchitecture": "X86_64"},
        "containerDefinitions": [
            {"name": "app", "image": image or f"{REPO}@{digest}", "essential": True}
        ],
    }


class FakeAws:
    """A stateful stand-in for the aws CLI's ECS and ELB calls."""

    def __init__(
        self,
        *,
        rollout=("IN_PROGRESS", "COMPLETED"),
        rollback_rollout=("COMPLETED",),
        status="ACTIVE",
        desired=1,
        busy=False,
        image=None,
        register_rc=0,
        current_digest=OLD_DIGEST,
    ):
        self.rollout, self.rollback_rollout = list(rollout), list(rollback_rollout)
        self.status, self.desired, self.busy = status, desired, busy
        self.register_rc = register_rc
        self.tds = {OLD_ARN: task_definition(current_digest, image)}
        self.service_td = OLD_ARN
        self.pending = None
        self.calls, self.updates, self.registered = [], [], None

    def ops(self):
        return [op for op, _ in self.calls]

    def __call__(self, command, timeout_s):
        op = command[4] if command[3] == "ecs" else f"elbv2:{command[4]}"
        self.calls.append((op, command))
        if op == "describe-services":
            return self._describe_service()
        if op == "describe-task-definition":
            arn = command[command.index("--task-definition") + 1]
            return self._ok({"taskDefinition": self.tds[arn], "tags": [{"key": "a"}]})
        if op == "register-task-definition":
            if self.register_rc:
                return CommandResult(self.register_rc, "AccessDeniedException")
            path = command[command.index("--cli-input-json") + 1].removeprefix(
                "file://"
            )
            self.registered = json.loads(Path(path).read_text())
            definition = {
                **self.registered,
                "taskDefinitionArn": NEW_ARN,
                "revision": 6,
            }
            self.tds[NEW_ARN] = definition
            return self._ok({"taskDefinition": definition})
        if op == "update-service":
            arn = command[command.index("--task-definition") + 1]
            self.updates.append(arn)
            script = self.rollout if arn == NEW_ARN else self.rollback_rollout
            self.pending = (arn, list(script))
            return self._ok({})
        if op == "elbv2:describe-load-balancers":
            return self._ok({"LoadBalancers": [{"DNSName": "lb.example.test"}]})
        raise AssertionError(command)

    @staticmethod
    def _ok(data):
        return CommandResult(0, json.dumps(data))

    def _describe_service(self):
        def deployment(role, arn, state, reason=""):
            return {
                "status": role,
                "taskDefinition": arn,
                "rolloutState": state,
                "rolloutStateReason": reason,
            }

        if self.busy:
            deployments = [
                deployment("PRIMARY", self.service_td, "IN_PROGRESS"),
                deployment("ACTIVE", OLD_ARN, "COMPLETED"),
            ]
        elif self.pending is None:
            deployments = [deployment("PRIMARY", self.service_td, "COMPLETED")]
        else:
            arn, states = self.pending
            state = states.pop(0) if len(states) > 1 else states[0]
            if state == "COMPLETED":
                self.service_td, self.pending = arn, None
                deployments = [deployment("PRIMARY", arn, "COMPLETED")]
            elif state == "FAILED":
                self.pending = None
                deployments = [
                    deployment("PRIMARY", arn, "FAILED", "circuit breaker tripped"),
                    deployment("ACTIVE", self.service_td, "COMPLETED"),
                ]
            elif state == "GONE":
                self.pending = None
                deployments = [deployment("PRIMARY", self.service_td, "COMPLETED")]
            else:
                deployments = [
                    deployment("PRIMARY", arn, "IN_PROGRESS"),
                    deployment("ACTIVE", self.service_td, "COMPLETED"),
                ]
        return self._ok(
            {
                "services": [
                    {
                        "status": self.status,
                        "desiredCount": self.desired,
                        "taskDefinition": self.service_td,
                        "deployments": deployments,
                    }
                ]
            }
        )


class Time:
    def __init__(self):
        self.now = 0.0

    def clock(self):
        return self.now

    def sleep(self, seconds):
        self.now += seconds


def config(**overrides):
    values = dict(
        cluster="launchpad-dev",
        service="launchpad-dev",
        environment="dev",
        digest=NEW_DIGEST,
        commit=NEW_COMMIT,
        previous_commit=OLD_COMMIT,
        apply=True,
        rollout_timeout_s=100,
        poll_interval_s=10,
    )
    values.update(overrides)
    return EcsDeployConfig(**values)


def run(cfg, aws, outcomes=None):
    time = Time()
    verifier = FakeVerifier(
        outcomes
        if outcomes is not None
        else {NEW_COMMIT: True, OLD_COMMIT: True, None: True}
    )
    logs = []
    record, code = ecs_deploy(
        cfg,
        runner=aws,
        verify=verifier,
        clock=time.clock,
        sleep=time.sleep,
        log=logs.append,
    )
    return record, code, verifier, logs


def test_describe_only_by_default_changes_nothing():
    aws = FakeAws()
    record, code, verifier, _ = run(config(apply=False), aws)
    assert (record.status, code) == ("planned", EXIT_OK)
    assert aws.ops() == ["describe-services", "describe-task-definition"]
    assert verifier.calls == []
    assert record.plan_summary.startswith("launchpad-dev:5")


def test_successful_deploy_registers_updates_waits_and_verifies():
    aws = FakeAws()
    record, code, verifier, _ = run(config(), aws)
    assert (record.status, code) == ("deployed", EXIT_OK)
    assert aws.updates == [NEW_ARN]
    assert verifier.calls == [NEW_COMMIT]
    assert record.previous_digest == OLD_DIGEST
    assert record.rollback is None and record.failure_reason is None
    assert {"describe_s", "register_s", "update_s", "rollout_s", "verify_s"} <= set(
        record.durations_s
    )


def test_new_revision_changes_only_the_digest_and_drops_read_only_fields():
    aws = FakeAws()
    run(config(), aws)
    payload = aws.registered
    assert payload["containerDefinitions"][0]["image"] == f"{REPO}@{NEW_DIGEST}"
    for dropped in ("taskDefinitionArn", "revision", "status", "registeredAt",
                    "registeredBy", "requiresAttributes", "compatibilities", "tags"):  # fmt: skip
        assert dropped not in payload
    original = copy.deepcopy(task_definition())
    expected = {k: original[k] for k in payload if k != "containerDefinitions"}
    assert {k: payload[k] for k in payload if k != "containerDefinitions"} == expected
    assert payload["family"] == "launchpad-dev"
    assert payload["executionRoleArn"].endswith("launchpad-dev-task-execution")


def test_image_repository_is_never_changed():
    aws = FakeAws()
    run(config(), aws)
    assert aws.registered["containerDefinitions"][0]["image"].startswith(REPO + "@")


def test_same_digest_is_a_no_change_that_still_verifies():
    aws = FakeAws()
    record, code, verifier, _ = run(config(digest=OLD_DIGEST, commit=OLD_COMMIT), aws)
    assert (record.status, code) == ("no_change", EXIT_OK)
    assert "register-task-definition" not in aws.ops() and aws.updates == []
    assert verifier.calls == [OLD_COMMIT]


@pytest.mark.parametrize(
    ("kwargs", "reason"),
    [
        ({"status": "DRAINING"}, "DRAINING"),
        ({"busy": True}, "already in progress"),
        ({"desired": 0}, "no desired tasks"),
        ({"image": f"{REPO}:latest"}, "not pinned by digest"),
    ],
)
def test_unsafe_starting_states_are_refused_without_changes(kwargs, reason):
    aws = FakeAws(**kwargs)
    record, code, _, _ = run(config(), aws)
    assert (record.status, code) == ("refused", EXIT_REFUSED)
    assert reason in record.failure_reason
    assert "register-task-definition" not in aws.ops() and aws.updates == []
    assert record.rollback == {"attempted": False, "reason": "nothing was changed"}


def test_failed_rollout_is_rolled_back_to_the_previous_revision_and_verified():
    aws = FakeAws(rollout=("IN_PROGRESS", "FAILED"))
    record, code, verifier, _ = run(config(), aws)
    assert (record.status, code) == ("rolled_back", EXIT_ROLLED_BACK)
    assert "ECS reported the deployment failed" in record.failure_reason
    assert verifier.calls == [OLD_COMMIT]
    assert record.rollback["verified"] is True
    assert aws.service_td == OLD_ARN


def test_rollback_after_ecs_already_reverted_does_not_update_again():
    aws = FakeAws(rollout=("FAILED",))
    run(config(), aws)
    assert aws.updates == [NEW_ARN]


def test_rollout_that_never_completes_times_out_then_rolls_back():
    aws = FakeAws(rollout=("IN_PROGRESS",))
    record, code, _, _ = run(config(), aws)
    assert code == EXIT_ROLLED_BACK
    assert record.failure_reason == "rollout did not complete within 100s"
    assert aws.updates == [NEW_ARN, OLD_ARN]


def test_deployment_that_vanishes_is_detected_as_an_ecs_rollback():
    aws = FakeAws(rollout=("GONE",))
    record, code, _, _ = run(config(), aws)
    assert code == EXIT_ROLLED_BACK
    assert "ECS rolled the service back" in record.failure_reason


def test_unverified_release_is_rolled_back():
    aws = FakeAws()
    record, code, verifier, _ = run(
        config(), aws, {NEW_COMMIT: False, OLD_COMMIT: True}
    )
    assert (record.status, code) == ("rolled_back", EXIT_ROLLED_BACK)
    assert record.failure_reason.startswith("verification failed:")
    assert verifier.calls == [NEW_COMMIT, OLD_COMMIT]
    assert aws.updates == [NEW_ARN, OLD_ARN]


def test_rollback_without_a_known_commit_checks_health_only():
    aws = FakeAws()
    record, code, verifier, _ = run(
        config(previous_commit=None), aws, {NEW_COMMIT: False, None: True}
    )
    assert code == EXIT_ROLLED_BACK
    assert verifier.calls == [NEW_COMMIT, None]


def test_failed_rollback_is_a_loud_failure():
    aws = FakeAws(rollout=("FAILED",), rollback_rollout=("FAILED",))
    record, code, _, _ = run(config(), aws, {OLD_COMMIT: False, NEW_COMMIT: False})
    assert (record.status, code) == ("failed", EXIT_FAILED)
    assert record.rollback["verified"] is False


def test_a_service_that_stays_unverified_after_rollback_fails():
    aws = FakeAws()
    record, code, _, _ = run(config(), aws, {NEW_COMMIT: False, OLD_COMMIT: False})
    assert (record.status, code) == ("failed", EXIT_FAILED)


def test_register_failure_stops_before_touching_the_service():
    aws = FakeAws(register_rc=254)
    record, code, _, _ = run(config(), aws)
    assert (record.status, code) == ("failed", EXIT_FAILED)
    assert aws.updates == []
    assert record.rollback == {
        "attempted": False,
        "reason": "the service was not changed",
    }
    assert "register-task-definition" in record.failure_reason


def test_record_and_logs_never_contain_the_account_id():
    aws = FakeAws(rollout=("FAILED",))
    record, _, _, logs = run(config(), aws)
    assert ACCOUNT not in json.dumps(record.__dict__, default=str)
    assert all(ACCOUNT not in line for line in logs)


def test_temporary_task_definition_file_is_removed():
    aws = FakeAws()
    run(config(), aws)
    path = next(c for op, c in aws.calls if op == "register-task-definition")
    body = Path(path[path.index("--cli-input-json") + 1].removeprefix("file://"))
    assert not body.exists() and not body.parent.exists()


def test_url_is_taken_from_the_load_balancer_unless_given():
    aws = FakeAws()
    run(config(), aws)
    assert "elbv2:describe-load-balancers" in aws.ops()
    aws2 = FakeAws()
    run(config(url="http://given.example.test"), aws2)
    assert "elbv2:describe-load-balancers" not in aws2.ops()


@pytest.mark.parametrize(
    "overrides",
    [
        {"digest": "latest"},
        {"commit": "abc"},
        {"previous_commit": "abc"},
        {"cluster": "*"},
        {"service": "launchpad-*"},
        {"region": "everywhere"},
        {"url": "ftp://x"},
    ],
)
def test_invalid_inputs_are_rejected_before_anything_runs(overrides):
    aws = FakeAws()
    with pytest.raises(ValueError):
        run(config(**overrides), aws)
    assert aws.calls == []


@pytest.mark.parametrize(
    "repository", [REPO + "-other", REPO.replace(ACCOUNT, "999999999999")]
)
def test_bound_repository_mismatch_refuses_before_writes(repository):
    aws = FakeAws()
    record, code, _, _ = run(config(expected_image_repository=repository), aws)
    assert code == EXIT_REFUSED
    assert "repository" in record.failure_reason
    assert aws.registered is None and aws.updates == []


@pytest.mark.parametrize(
    "mappings",
    [[], [{"containerPort": 9000}], [{"containerPort": 8000, "protocol": "udp"}]],
)
def test_bound_port_mismatch_refuses_before_writes(mappings):
    aws = FakeAws()
    aws.tds[OLD_ARN]["containerDefinitions"][0]["portMappings"] = mappings
    record, code, _, _ = run(
        config(expected_image_repository=REPO, expected_port=8000), aws
    )
    assert code == EXIT_REFUSED
    assert "port" in record.failure_reason
    assert aws.registered is None and aws.updates == []


def test_bound_destination_deploys_and_rolls_back_with_same_guards():
    for outcomes, expected_code in [
        (None, EXIT_OK),
        ({NEW_COMMIT: False, OLD_COMMIT: True}, EXIT_ROLLED_BACK),
    ]:
        aws = FakeAws()
        aws.tds[OLD_ARN]["containerDefinitions"][0]["portMappings"] = [
            {"containerPort": 8000, "protocol": "tcp"}
        ]
        record, code, _, _ = run(
            config(expected_image_repository=REPO, expected_port=8000), aws, outcomes
        )
        assert code == expected_code
        assert (
            aws.registered["containerDefinitions"][0]["image"] == f"{REPO}@{NEW_DIGEST}"
        )
        if expected_code == EXIT_ROLLED_BACK:
            assert aws.updates[-1] == OLD_ARN


@pytest.mark.parametrize(
    "overrides",
    [
        {"expected_port": 0},
        {"expected_port": True},
        {"expected_image_repository": "other/repo"},
    ],
)
def test_invalid_destination_guard_inputs(overrides):
    with pytest.raises(ValueError):
        config(**overrides).validate()


@pytest.mark.parametrize("new_ok", [True, False])
def test_custom_paths_reach_deployment_and_rollback(new_ok):
    from launchpad_release.verify import HealthPaths, VerifyResult

    paths = HealthPaths("/live", "/readyz", "/release")
    calls = []

    def verifier(url, commit, **kwargs):
        calls.append((commit, kwargs["health_paths"]))
        return VerifyResult(new_ok if commit == NEW_COMMIT else True, "test", 1, 0)

    time = Time()
    record, code = ecs_deploy(
        config(health_paths=paths),
        runner=FakeAws(),
        verify=verifier,
        clock=time.clock,
        sleep=time.sleep,
    )
    assert code == (EXIT_OK if new_ok else EXIT_ROLLED_BACK)
    assert calls == (
        [(NEW_COMMIT, paths)] if new_ok else [(NEW_COMMIT, paths), (OLD_COMMIT, paths)]
    )


def test_invalid_health_path_refuses_before_aws():
    from launchpad_release.verify import HealthPaths

    aws = FakeAws()
    with pytest.raises(ValueError, match="local URL paths"):
        run(config(health_paths=HealthPaths(version="//outside.test")), aws)
    assert aws.calls == []
