"""Verify that a running service is the release we meant to deploy.

During a rolling update both the old and the new version answer, alternating, so
one passing request proves nothing. A release is only verified after several
consecutive passing rounds that all report the expected commit.
"""

import json
import re
import time
import urllib.error
import urllib.request
from collections.abc import Callable
from dataclasses import dataclass, field

COMMIT_PATTERN = re.compile(r"^[0-9a-f]{40}$")
DIGEST_PATTERN = re.compile(r"^sha256:[0-9a-f]{64}$")


@dataclass(frozen=True)
class HealthPaths:
    liveness: str = "/health"
    readiness: str = "/ready"
    version: str = "/version"

    def validate(self) -> None:
        for path in (self.liveness, self.readiness, self.version):
            if (
                not isinstance(path, str)
                or not re.fullmatch(r"/[A-Za-z0-9_./~-]*", path)
                or path.startswith("//")
            ):
                raise ValueError("health endpoints must be local URL paths")


Fetch = Callable[[str, float], tuple[int, str]]


@dataclass(frozen=True)
class EndpointResult:
    name: str
    ok: bool
    detail: str


@dataclass
class VerifyResult:
    ok: bool
    reason: str
    attempts: int
    elapsed_s: float
    last_results: list[EndpointResult] = field(default_factory=list)

    def to_dict(self) -> dict:
        return {
            "ok": self.ok,
            "reason": self.reason,
            "attempts": self.attempts,
            "elapsed_s": round(self.elapsed_s, 1),
            "last_results": [
                {"endpoint": r.name, "ok": r.ok, "detail": r.detail}
                for r in self.last_results
            ],
        }


def http_fetch(url: str, timeout: float) -> tuple[int, str]:
    """GET a URL; return (status, body). Raises OSError-family errors on failure."""
    request = urllib.request.Request(url, headers={"User-Agent": "launchpad-release"})
    try:
        with urllib.request.urlopen(request, timeout=timeout) as response:  # noqa: S310
            return response.status, response.read(65536).decode("utf-8", "replace")
    except urllib.error.HTTPError as error:
        return error.code, error.read(65536).decode("utf-8", "replace")


def _json_field(body: str, key: str) -> str | None:
    try:
        value = json.loads(body).get(key)
    except (ValueError, AttributeError):
        return None
    return value if isinstance(value, str) else None


def check_once(
    base_url: str,
    expected_commit: str | None,
    fetch: Fetch = http_fetch,
    timeout: float = 5,
    *,
    health_paths: HealthPaths = HealthPaths(),
) -> list[EndpointResult]:
    """Check the three endpoints once; never raises for network trouble.

    With no expected commit, the version endpoint reports some commit, which is
    shown in the result: used after a rollback to a release whose commit is unknown.
    """
    health_paths.validate()
    results = []
    expectations = [
        (health_paths.liveness, "status", "healthy"),
        (health_paths.readiness, "status", "ready"),
        (health_paths.version, "commit", expected_commit),
    ]
    for path, key, expected in expectations:
        try:
            status, body = fetch(base_url + path, timeout)
        except (OSError, ValueError) as error:
            results.append(EndpointResult(path, False, f"no response ({error})"))
            continue
        if status != 200:
            results.append(EndpointResult(path, False, f"HTTP {status}"))
            continue
        actual = _json_field(body, key)
        if expected is None:
            ok = bool(actual) and actual != "unknown"
            detail = f"{key}={actual}" if ok else f"{key}={actual or 'missing'}"
            results.append(EndpointResult(path, ok, detail))
        elif actual == expected:
            results.append(EndpointResult(path, True, f"{key}={actual}"))
        else:
            shown = "missing" if actual is None else actual
            results.append(
                EndpointResult(path, False, f"{key}={shown}, expected {expected}")
            )
    return results


def wait_until_verified(
    base_url: str,
    expected_commit: str | None,
    *,
    health_paths: HealthPaths = HealthPaths(),
    timeout_s: float = 180,
    interval_s: float = 2,
    stable_rounds: int = 5,
    fetch: Fetch = http_fetch,
    clock: Callable[[], float] = time.monotonic,
    sleep: Callable[[float], None] = time.sleep,
) -> VerifyResult:
    """Poll until `stable_rounds` consecutive rounds pass, or the deadline passes."""
    health_paths.validate()
    if expected_commit is not None and not COMMIT_PATTERN.match(expected_commit):
        raise ValueError("expected commit must be a full 40-character lowercase SHA")
    if not base_url.startswith(("http://", "https://")):
        raise ValueError("url must start with http:// or https://")
    if stable_rounds < 1 or interval_s <= 0 or timeout_s <= 0:
        raise ValueError("stable_rounds, interval_s and timeout_s must be positive")

    base_url = base_url.rstrip("/")
    start = clock()
    attempts = 0
    streak = 0
    results: list[EndpointResult] = []
    while True:
        attempts += 1
        results = check_once(
            base_url, expected_commit, fetch, health_paths=health_paths
        )
        streak = streak + 1 if all(r.ok for r in results) else 0
        elapsed = clock() - start
        if streak >= stable_rounds:
            reason = f"{streak} consecutive rounds reported the expected commit"
            return VerifyResult(True, reason, attempts, elapsed, results)
        if elapsed + interval_s > timeout_s:
            failing = [f"{r.name}: {r.detail}" for r in results if not r.ok]
            reason = (
                f"not verified within {timeout_s:g}s ("
                + ("; ".join(failing) if failing else f"only {streak} stable rounds")
                + ")"
            )
            return VerifyResult(False, reason, attempts, elapsed, results)
        sleep(interval_s)
