"""Deploy by pointing an ECS service at a new task definition revision.

Used where Terraform no longer owns which image runs (the service ignores task
definition changes). The flow is: read the service, register a new revision that
differs only in the image digest, point the service at it, wait for the rollout,
verify what is actually serving, and on any failure point the service back at the
previous revision. Everything external goes through the injected runner, which is
how the failure paths are tested without AWS.
"""

import copy
import json
import re
import shutil
import tempfile
import time
from collections.abc import Callable
from dataclasses import dataclass
from datetime import datetime
from pathlib import Path

from .deploy import (
    EXIT_FAILED,
    EXIT_OK,
    EXIT_REFUSED,
    EXIT_ROLLED_BACK,
    Runner,
    Verifier,
    _iso,
    run_command,
)
from .record import ReleaseRecord, utc_now
from .redact import redact
from .verify import COMMIT_PATTERN, DIGEST_PATTERN, HealthPaths, wait_until_verified

# The fields RegisterTaskDefinition accepts; everything else describe-task-definition
# returns (ARN, revision, status, timestamps...) must be dropped. Tags are left out
# on purpose: the deploy role cannot tag, and the service propagates its own tags.
REGISTER_FIELDS = (
    "family",
    "taskRoleArn",
    "executionRoleArn",
    "networkMode",
    "containerDefinitions",
    "volumes",
    "placementConstraints",
    "requiresCompatibilities",
    "cpu",
    "memory",
    "pidMode",
    "ipcMode",
    "ephemeralStorage",
    "runtimePlatform",
)

_PINNED_IMAGE = re.compile(r"^(?P<repo>[^@\s]+)@(?P<digest>sha256:[0-9a-f]{64})$")


class _Stop(Exception):  # noqa: N818
    """A step failed; carries a plain-language reason."""


@dataclass
class EcsDeployConfig:
    cluster: str
    service: str
    environment: str
    digest: str
    commit: str
    expected_image_repository: str | None = None
    expected_port: int | None = None
    region: str = "us-east-1"
    previous_commit: str | None = None
    load_balancer_name: str | None = None
    url: str | None = None
    apply: bool = False
    aws_timeout_s: float = 60
    rollout_timeout_s: float = 600
    verify_timeout_s: float = 180
    poll_interval_s: float = 10
    interval_s: float = 2
    stable_rounds: int = 5
    health_paths: HealthPaths = HealthPaths()

    def validate(self) -> None:
        self.health_paths.validate()
        if self.expected_image_repository is not None and not re.fullmatch(
            r"[0-9]{12}\.dkr\.ecr\.[a-z0-9-]+\.amazonaws\.com/[a-z0-9]+(?:[._/-][a-z0-9]+)*",
            self.expected_image_repository,
        ):
            raise ValueError(
                "expected image repository must be a complete private ECR repository URL"
            )
        if self.expected_port is not None and (
            type(self.expected_port) is not int or not 1 <= self.expected_port <= 65535
        ):
            raise ValueError("expected port must be an integer from 1 to 65535")
        if not DIGEST_PATTERN.match(self.digest):
            raise ValueError("digest must look like sha256:<64 lowercase hex>")
        if not COMMIT_PATTERN.match(self.commit):
            raise ValueError("commit must be a full 40-character lowercase SHA")
        if self.previous_commit and not COMMIT_PATTERN.match(self.previous_commit):
            raise ValueError(
                "previous commit must be a full 40-character lowercase SHA"
            )
        for name, value in (("cluster", self.cluster), ("service", self.service)):
            if not re.fullmatch(r"[A-Za-z][A-Za-z0-9_-]{0,254}", value):
                raise ValueError(f"{name} must be one exact name, with no wildcards")
        if not re.fullmatch(r"[a-z]{2}-[a-z]+-[0-9]", self.region):
            raise ValueError("region must look like us-east-1")
        if self.url is not None and not self.url.startswith(("http://", "https://")):
            raise ValueError("url must start with http:// or https://")


class _Aws:
    def __init__(
        self, config: EcsDeployConfig, runner: Runner, log: Callable[[str], None]
    ):
        self.config, self.runner, self.log = config, runner, log

    def call(self, *args: str) -> dict:
        command = ["aws", "--region", self.config.region, *args, "--output", "json"]
        result = self.runner(command, self.config.aws_timeout_s)
        label = " ".join(args[:2])
        if result.timed_out:
            raise _Stop(f"aws {label} timed out after {self.config.aws_timeout_s:g}s")
        if result.returncode != 0:
            tail = redact("\n".join(result.output.strip().splitlines()[-6:]))
            self.log(tail)
            raise _Stop(f"aws {label} failed (exit {result.returncode})")
        try:
            return json.loads(result.output) if result.output.strip() else {}
        except ValueError as error:
            raise _Stop(f"aws {label} returned unreadable output") from error

    def service(self) -> dict:
        data = self.call(
            "ecs",
            "describe-services",
            "--cluster",
            self.config.cluster,
            "--services",
            self.config.service,
        )
        services = data.get("services") or []
        if not services:
            raise _Stop("the service was not found")
        return services[0]


def _wait_rollout(
    aws: _Aws,
    arn: str,
    clock: Callable[[], float],
    sleep: Callable[[float], None],
    log: Callable[[str], None],
) -> tuple[bool, str]:
    """Wait until the service runs `arn` as its only, completed deployment."""
    config = aws.config
    start = clock()
    while True:
        service = aws.service()
        deployments = service.get("deployments", [])
        target = next((d for d in deployments if d.get("taskDefinition") == arn), None)
        if target is not None:
            state = target.get("rolloutState")
            if state == "FAILED":
                why = redact(target.get("rolloutStateReason", ""))[:200]
                return False, f"ECS reported the deployment failed ({why})"
            if state == "COMPLETED" and len(deployments) == 1:
                return True, ""
        elif (
            clock() - start > 30
            and service.get("taskDefinition") != arn
            and len(deployments) == 1
            and deployments[0].get("rolloutState") == "COMPLETED"
        ):
            return False, "ECS rolled the service back to its previous revision"
        if clock() - start >= config.rollout_timeout_s:
            return (
                False,
                f"rollout did not complete within {config.rollout_timeout_s:g}s",
            )
        log("waiting for the rollout...")
        sleep(config.poll_interval_s)


def _service_url(aws: _Aws) -> str:
    config = aws.config
    if config.url:
        return config.url
    name = config.load_balancer_name or config.service
    data = aws.call("elbv2", "describe-load-balancers", "--names", name)
    balancers = data.get("LoadBalancers") or []
    dns = balancers[0].get("DNSName") if balancers else None
    if not dns:
        raise _Stop("could not find the load balancer's address")
    return f"http://{dns}"


def ecs_deploy(
    config: EcsDeployConfig,
    *,
    runner: Runner = run_command,
    verify: Verifier = wait_until_verified,
    clock: Callable[[], float] = time.monotonic,
    sleep: Callable[[float], None] = time.sleep,
    now: Callable[[], datetime] = utc_now,
    log: Callable[[str], None] = print,
) -> tuple[ReleaseRecord, int]:
    """Run an ECS release and return (record, exit code)."""
    config.validate()
    aws = _Aws(config, runner, log)
    started, t0 = now(), clock()
    durations: dict[str, float] = {}
    verification = None
    rollback: dict | None = None
    summary = None
    previous_digest: str | None = None
    failure: str | None = None
    status, code = "failed", EXIT_FAILED

    def timed(name: str, since: float) -> None:
        durations[name] = round(clock() - since, 1)

    changed = False
    previous_arn = ""
    try:
        phase = clock()
        service = aws.service()
        timed("describe_s", phase)
        previous_arn = service.get("taskDefinition", "")
        deployments = service.get("deployments", [])
        if service.get("status") != "ACTIVE":
            raise _Stop(f"refused: service is {service.get('status')}, not ACTIVE")
        if len(deployments) != 1 or deployments[0].get("rolloutState") != "COMPLETED":
            raise _Stop("refused: a deployment is already in progress")
        if not service.get("desiredCount"):
            raise _Stop("refused: the service has no desired tasks")

        current = aws.call(
            "ecs", "describe-task-definition", "--task-definition", previous_arn
        )
        definition = current.get("taskDefinition") or {}
        containers = definition.get("containerDefinitions") or []
        if len(containers) != 1:
            raise _Stop(
                "refused: expected exactly one container in the task definition"
            )
        match = _PINNED_IMAGE.match(containers[0].get("image", ""))
        if not match:
            raise _Stop("refused: the running image is not pinned by digest")
        if (
            config.expected_image_repository is not None
            and match.group("repo") != config.expected_image_repository
        ):
            raise _Stop(
                "refused: running image repository differs from the reviewed binding"
            )
        if config.expected_port is not None and not any(
            mapping.get("containerPort") == config.expected_port
            and mapping.get("protocol", "tcp") == "tcp"
            for mapping in containers[0].get("portMappings", [])
        ):
            raise _Stop(
                "refused: running container port differs from the reviewed binding"
            )
        previous_digest = match.group("digest")
        family, revision = (
            definition.get("family", "?"),
            definition.get("revision", "?"),
        )
        summary = (
            f"{family}:{revision} ({previous_digest[:19]}) -> {config.digest[:19]}"
        )
        log(summary)

        if previous_digest == config.digest:
            verification = _verify_current(
                aws, verify, config, config.commit, log, timed, clock
            )
            ok = verification.ok
            status, code = ("no_change", EXIT_OK) if ok else ("failed", EXIT_FAILED)
            failure = None if ok else f"verification failed: {verification.reason}"
            raise _Done
        if not config.apply:
            status, code = "planned", EXIT_OK
            raise _Done

        payload = {
            k: copy.deepcopy(definition[k]) for k in REGISTER_FIELDS if k in definition
        }
        payload["containerDefinitions"][0]["image"] = (
            f"{match.group('repo')}@{config.digest}"
        )
        workdir = Path(tempfile.mkdtemp(prefix="launchpad-taskdef-"))
        try:
            body = workdir / "taskdef.json"
            body.write_text(json.dumps(payload), encoding="utf-8")
            body.chmod(0o600)
            phase = clock()
            log("registering the new revision...")
            registered = aws.call(
                "ecs", "register-task-definition", "--cli-input-json", f"file://{body}"
            )
            timed("register_s", phase)
        finally:
            shutil.rmtree(workdir, ignore_errors=True)
        new = registered.get("taskDefinition") or {}
        new_arn = new.get("taskDefinitionArn")
        if not new_arn:
            raise _Stop("registering the task definition returned no ARN")
        summary = f"{family}:{revision} -> {family}:{new.get('revision', '?')}"
        log(summary)

        phase = clock()
        changed = True
        log("pointing the service at the new revision...")
        aws.call(
            "ecs", "update-service", "--cluster", config.cluster,
            "--service", config.service, "--task-definition", new_arn,
        )  # fmt: skip
        timed("update_s", phase)

        phase = clock()
        ok, reason = _wait_rollout(aws, new_arn, clock, sleep, log)
        timed("rollout_s", phase)
        if not ok:
            raise _Stop(reason)
        verification = _verify_current(
            aws, verify, config, config.commit, log, timed, clock
        )
        if not verification.ok:
            raise _Stop(f"verification failed: {verification.reason}")
        status, code = "deployed", EXIT_OK
    except _Done:
        pass
    except _Stop as stop:
        failure = str(stop)
        if failure.startswith("refused: "):
            failure = failure.removeprefix("refused: ")
            rollback = {"attempted": False, "reason": "nothing was changed"}
            status, code = "refused", EXIT_REFUSED
        elif not changed:
            rollback = {"attempted": False, "reason": "the service was not changed"}
            status, code = "failed", EXIT_FAILED
        else:
            log(
                f"release failed ({failure}); pointing the service back at {previous_arn.split('/')[-1]}"
            )
            rollback, ok = _roll_back(
                aws, verify, config, previous_arn, clock, sleep, log, durations
            )
            status, code = (
                ("rolled_back", EXIT_ROLLED_BACK) if ok else ("failed", EXIT_FAILED)
            )

    durations["total_s"] = round(clock() - t0, 1)
    record = ReleaseRecord(
        environment=config.environment,
        commit=config.commit,
        image_digest=config.digest,
        status=status,
        started_at=_iso(started),
        finished_at=_iso(now()),
        previous_digest=previous_digest,
        previous_commit=config.previous_commit,
        plan_summary=redact(summary) if summary else None,
        failure_reason=redact(failure) if failure else None,
        durations_s=durations,
        verification=verification.to_dict() if verification else None,
        rollback=rollback,
    )
    return record, code


class _Done(Exception):  # noqa: N818
    """Normal early exit (planned, or nothing to do)."""


def _verify_current(aws, verify, config, commit, log, timed, clock, prefix=""):
    phase = clock()
    url = _service_url(aws)
    log(f"verifying {'commit ' + commit[:7] if commit else 'health'}...")
    result = verify(
        url,
        commit,
        timeout_s=config.verify_timeout_s,
        interval_s=config.interval_s,
        stable_rounds=config.stable_rounds,
        health_paths=config.health_paths,
    )
    timed(f"{prefix}verify_s", phase)
    log(("verified: " if result.ok else "NOT verified: ") + result.reason)
    return result


def _roll_back(aws, verify, config, previous_arn, clock, sleep, log, durations):
    """Point the service back at the previous revision and verify it."""
    start = clock()
    info: dict = {"attempted": True, "target": previous_arn.split("/")[-1]}

    def timed(name: str, since: float) -> None:
        durations[name] = round(clock() - since, 1)

    try:
        service = aws.service()
        deployments = service.get("deployments", [])
        already = (
            service.get("taskDefinition") == previous_arn
            and len(deployments) == 1
            and deployments[0].get("rolloutState") == "COMPLETED"
        )
        if already:
            log("the service is already on the previous revision")
        else:
            aws.call(
                "ecs", "update-service", "--cluster", aws.config.cluster,
                "--service", aws.config.service, "--task-definition", previous_arn,
            )  # fmt: skip
            phase = clock()
            ok, reason = _wait_rollout(aws, previous_arn, clock, sleep, log)
            timed("rollback_rollout_s", phase)
            if not ok:
                raise _Stop(reason)
        result = _verify_current(
            aws, verify, config, config.previous_commit, log, timed, clock, "rollback_"
        )
        info["verified"] = result.ok
        info["reason"] = "known-good release verified" if result.ok else result.reason
        info["verification"] = result.to_dict()
        ok = result.ok
    except _Stop as stop:
        info["verified"] = False
        info["reason"] = redact(str(stop))
        ok = False
    durations["rollback_s"] = round(clock() - start, 1)
    return info, ok
