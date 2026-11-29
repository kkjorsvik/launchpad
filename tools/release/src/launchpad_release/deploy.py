"""Plan, apply, verify and, if needed, roll back a release; record the outcome.

Terraform stays the deploy tool. This module wraps it with the guardrails we found
we needed: a plan before any change, bounded time, verification of what is actually
serving, a path back to a known-good digest, and a record of what happened.
"""

import re
import shutil
import signal
import subprocess
import tempfile
import time
from collections.abc import Callable, Sequence
from dataclasses import dataclass, field
from datetime import datetime
from pathlib import Path

from .record import ReleaseRecord, utc_now
from .redact import redact
from .verify import (
    COMMIT_PATTERN,
    DIGEST_PATTERN,
    HealthPaths,
    VerifyResult,
    wait_until_verified,
)

EXIT_OK = 0
EXIT_ROLLED_BACK = 2
EXIT_FAILED = 3
EXIT_REFUSED = 4

_PLAN_LINE = re.compile(r"^Plan: .*$", re.MULTILINE)
_PLAN_FORMAT = re.compile(
    r"^(Plan: [0-9]+ to add, [0-9]+ to change, [0-9]+ to destroy\.|No changes\.)$"
)


@dataclass(frozen=True)
class CommandResult:
    returncode: int
    output: str
    timed_out: bool = False


Runner = Callable[[Sequence[str], float], CommandResult]
Verifier = Callable[..., VerifyResult]


def run_command(
    command: Sequence[str], timeout_s: float, grace_s: float = 60
) -> CommandResult:
    """Run a command with a time limit.

    On timeout the process is interrupted (Terraform stops cleanly on SIGINT and
    releases its state lock) and only killed if it ignores the interrupt.
    """
    process = subprocess.Popen(
        list(command),
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
    )
    try:
        output, _ = process.communicate(timeout=timeout_s)
        return CommandResult(process.returncode, output or "")
    except subprocess.TimeoutExpired:
        process.send_signal(signal.SIGINT)
        try:
            output, _ = process.communicate(timeout=grace_s)
        except subprocess.TimeoutExpired:
            process.kill()
            output, _ = process.communicate()
        code = process.returncode if process.returncode is not None else -9
        return CommandResult(code, output or "", timed_out=True)


@dataclass
class DeployConfig:
    env_dir: Path
    environment: str
    digest: str
    commit: str
    previous_digest: str | None = None
    previous_commit: str | None = None
    apply: bool = False
    plan_timeout_s: float = 300
    apply_timeout_s: float = 1500
    verify_timeout_s: float = 180
    interval_s: float = 2
    stable_rounds: int = 5
    health_paths: HealthPaths = HealthPaths()
    plan_dir: Path | None = None
    expect_plan: str | None = None

    def validate(self) -> None:
        self.health_paths.validate()
        if self.expect_plan is not None and not _PLAN_FORMAT.match(self.expect_plan):
            raise ValueError(
                'expected plan must look like "Plan: 1 to add, 0 to change, '
                '0 to destroy." or "No changes."'
            )
        if not DIGEST_PATTERN.match(self.digest):
            raise ValueError("digest must look like sha256:<64 lowercase hex>")
        if not COMMIT_PATTERN.match(self.commit):
            raise ValueError("commit must be a full 40-character lowercase SHA")
        if (self.previous_digest is None) != (self.previous_commit is None):
            raise ValueError(
                "give both previous digest and previous commit, or neither"
            )
        if self.previous_digest and not DIGEST_PATTERN.match(self.previous_digest):
            raise ValueError("previous digest must look like sha256:<64 lowercase hex>")
        if self.previous_commit and not COMMIT_PATTERN.match(self.previous_commit):
            raise ValueError(
                "previous commit must be a full 40-character lowercase SHA"
            )


def _terraform(env_dir: Path, *args: str) -> list[str]:
    return ["terraform", f"-chdir={env_dir}", *args]


def _tail(output: str, lines: int = 12) -> str:
    return redact("\n".join(output.strip().splitlines()[-lines:]))


def _iso(moment: datetime) -> str:
    return moment.strftime("%Y-%m-%dT%H:%M:%SZ")


@dataclass
class _Step:
    ok: bool
    reason: str = ""
    seconds: float = 0.0
    verification: VerifyResult | None = None
    timings: dict[str, float] = field(default_factory=dict)
    refused: bool = False


def _release(
    config: DeployConfig,
    digest: str,
    commit: str,
    plan_dir: Path,
    runner: Runner,
    verify: Verifier,
    clock: Callable[[], float],
    log: Callable[[str], None],
    *,
    summary_sink: list[str],
    apply: bool,
    expect_plan: str | None = None,
) -> _Step:
    """Plan, optionally apply, then verify one digest. Returns the outcome."""
    start = clock()
    plan_file = plan_dir / "release.tfplan"

    timings: dict[str, float] = {}

    def took(name: str, since: float) -> None:
        timings[name] = round(clock() - since, 1)

    log(f"planning {digest[:19]}...")
    phase = clock()
    plan = runner(
        _terraform(
            config.env_dir,
            "plan",
            "-input=false",
            "-no-color",
            f"-var=image_digest={digest}",
            f"-out={plan_file}",
        ),
        config.plan_timeout_s,
    )
    took("plan_s", phase)
    if plan.returncode != 0 or plan.timed_out:
        log(_tail(plan.output))
        why = (
            "plan timed out"
            if plan.timed_out
            else f"plan failed (exit {plan.returncode})"
        )
        return _Step(False, why, clock() - start, timings=timings)
    match = _PLAN_LINE.search(plan.output)
    summary = match.group(0) if match else "No changes."
    summary_sink.append(summary)
    log(summary)

    if expect_plan is not None and summary != expect_plan:
        reason = f'plan differs from the reviewed plan: got "{summary}", expected "{expect_plan}"'
        log(f"REFUSED: {reason}")
        return _Step(False, reason, clock() - start, timings=timings, refused=True)

    if summary != "No changes." and not apply:
        return _Step(True, "planned only", clock() - start, timings=timings)

    if summary != "No changes.":
        log("applying...")
        phase = clock()
        applied = runner(
            _terraform(
                config.env_dir, "apply", "-input=false", "-no-color", str(plan_file)
            ),
            config.apply_timeout_s,
        )
        took("apply_s", phase)
        if applied.timed_out:
            log(_tail(applied.output))
            return _Step(
                False,
                f"apply exceeded {config.apply_timeout_s:g}s and was interrupted",
                clock() - start,
                timings=timings,
            )
        if applied.returncode != 0:
            log(_tail(applied.output))
            return _Step(
                False,
                f"apply failed (exit {applied.returncode})",
                clock() - start,
                timings=timings,
            )

    url_result = runner(
        _terraform(config.env_dir, "output", "-no-color", "-raw", "service_url"), 60
    )
    url = url_result.output.strip()
    if url_result.returncode != 0 or not url.startswith(("http://", "https://")):
        return _Step(
            False, "could not read the service URL", clock() - start, timings=timings
        )

    log(f"verifying commit {commit[:7]}...")
    phase = clock()
    result = verify(
        url,
        commit,
        timeout_s=config.verify_timeout_s,
        interval_s=config.interval_s,
        stable_rounds=config.stable_rounds,
        health_paths=config.health_paths,
    )
    took("verify_s", phase)
    log(("verified: " if result.ok else "NOT verified: ") + result.reason)
    return _Step(
        result.ok,
        "" if result.ok else f"verification failed: {result.reason}",
        clock() - start,
        result,
        timings,
    )


def deploy(
    config: DeployConfig,
    *,
    runner: Runner = run_command,
    verify: Verifier = wait_until_verified,
    clock: Callable[[], float] = time.monotonic,
    now: Callable[[], datetime] = utc_now,
    log: Callable[[str], None] = print,
) -> tuple[ReleaseRecord, int]:
    """Run a release and return (record, exit code)."""
    config.validate()
    started = now()
    t0 = clock()
    own_dir = config.plan_dir is None
    plan_dir = (
        Path(tempfile.mkdtemp(prefix="launchpad-plan-")) if own_dir else config.plan_dir
    )
    assert plan_dir is not None
    plan_dir.mkdir(parents=True, exist_ok=True)
    summaries: list[str] = []
    durations: dict[str, float] = {}
    rollback: dict | None = None
    try:
        step = _release(
            config, config.digest, config.commit, plan_dir, runner, verify, clock, log,
            summary_sink=summaries, apply=config.apply,
            expect_plan=config.expect_plan,
        )  # fmt: skip
        durations["release_s"] = round(step.seconds, 1)
        durations.update(step.timings)

        if step.refused:
            rollback = {"attempted": False, "reason": "nothing was changed"}
            status, failure, code = "refused", step.reason, EXIT_REFUSED
        elif step.ok and not config.apply and step.reason == "planned only":
            status, failure, code = "planned", None, EXIT_OK
        elif step.ok:
            status = (
                "no_change"
                if summaries and summaries[-1] == "No changes."
                else "deployed"
            )
            failure, code = None, EXIT_OK
        elif config.previous_digest and config.previous_commit:
            log(
                f"release failed ({step.reason}); returning to {config.previous_digest[:19]}"
            )
            back = _release(
                config, config.previous_digest, config.previous_commit, plan_dir,
                runner, verify, clock, log, summary_sink=summaries, apply=True,
            )  # fmt: skip
            durations["rollback_s"] = round(back.seconds, 1)
            durations.update({f"rollback_{k}": v for k, v in back.timings.items()})
            rollback = {
                "attempted": True,
                "target_digest": config.previous_digest,
                "verified": back.ok,
                "reason": back.reason or "known-good release verified",
                "verification": back.verification.to_dict()
                if back.verification
                else None,
            }
            failure = step.reason
            status, code = (
                ("rolled_back", EXIT_ROLLED_BACK)
                if back.ok
                else ("failed", EXIT_FAILED)
            )
        else:
            log(
                "release failed and no known-good digest was supplied: manual attention needed"
            )
            rollback = {"attempted": False, "reason": "no known-good digest supplied"}
            status, failure, code = "failed", step.reason, EXIT_FAILED
    finally:
        if own_dir:
            shutil.rmtree(plan_dir, ignore_errors=True)

    durations["total_s"] = round(clock() - t0, 1)
    record = ReleaseRecord(
        environment=config.environment,
        commit=config.commit,
        image_digest=config.digest,
        status=status,
        started_at=_iso(started),
        finished_at=_iso(now()),
        previous_digest=config.previous_digest,
        previous_commit=config.previous_commit,
        plan_summary=summaries[0] if summaries else None,
        expected_plan=config.expect_plan,
        failure_reason=redact(failure) if failure else None,
        durations_s=durations,
        verification=step.verification.to_dict() if step.verification else None,
        rollback=rollback,
    )
    return record, code
