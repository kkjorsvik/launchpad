import json
import threading
from http.server import BaseHTTPRequestHandler, HTTPServer

import pytest

from launchpad_release.verify import (
    HealthPaths,
    check_once,
    http_fetch,
    wait_until_verified,
)

NEW = "a" * 40
OLD = "b" * 40


def body(**fields):
    return json.dumps(fields)


def responder(version_commit=NEW, health=200, ready=200):
    def fetch(url, timeout):
        if url.endswith("/health"):
            return health, body(status="healthy")
        if url.endswith("/ready"):
            return ready, body(status="ready")
        return 200, body(version="0.1.0", commit=version_commit)

    return fetch


class FakeTime:
    def __init__(self):
        self.now = 0.0

    def clock(self):
        return self.now

    def sleep(self, seconds):
        self.now += seconds


def verify(fetch, **kwargs):
    fake = FakeTime()
    return wait_until_verified(
        "http://example.test",
        NEW,
        fetch=fetch,
        clock=fake.clock,
        sleep=fake.sleep,
        **kwargs,
    )


def test_all_endpoints_pass():
    results = check_once("http://x", NEW, responder())
    assert all(r.ok for r in results)


def test_wrong_commit_fails_only_version():
    results = {r.name: r for r in check_once("http://x", NEW, responder(OLD))}
    assert results["/health"].ok and results["/ready"].ok
    assert not results["/version"].ok
    assert "expected" in results["/version"].detail


def test_http_error_status_reported():
    results = {r.name: r for r in check_once("http://x", NEW, responder(health=503))}
    assert results["/health"].detail == "HTTP 503"


def test_network_error_is_a_failed_check_not_an_exception():
    def broken(url, timeout):
        raise ConnectionRefusedError("refused")

    results = check_once("http://x", NEW, broken)
    assert not any(r.ok for r in results)
    assert "no response" in results[0].detail


def test_non_json_body_fails():
    results = check_once("http://x", NEW, lambda url, timeout: (200, "<html>"))
    assert not any(r.ok for r in results)


def test_verified_after_stable_rounds():
    result = verify(responder(), stable_rounds=3, interval_s=1, timeout_s=30)
    assert result.ok and result.attempts == 3


def test_old_version_never_verifies_and_times_out_with_reason():
    result = verify(responder(OLD), stable_rounds=3, interval_s=2, timeout_s=10)
    assert not result.ok
    assert "not verified within 10s" in result.reason
    assert "/version" in result.reason


def test_alternating_old_and_new_does_not_count_as_stable():
    state = {"n": 0}

    def alternating(url, timeout):
        if url.endswith("/version"):
            state["n"] += 1
            commit = NEW if state["n"] % 2 else OLD
            return 200, body(commit=commit)
        return responder()(url, timeout)

    result = verify(alternating, stable_rounds=3, interval_s=1, timeout_s=20)
    assert not result.ok


def test_streak_resets_after_a_failure_then_recovers():
    state = {"n": 0}

    def flaky(url, timeout):
        if url.endswith("/health"):
            state["n"] += 1
            if state["n"] == 3:
                return 500, "{}"
        return responder()(url, timeout)

    result = verify(flaky, stable_rounds=3, interval_s=1, timeout_s=30)
    # rounds 1-2 pass, round 3 fails and resets the streak, rounds 4-6 pass
    assert result.ok and result.attempts == 6


@pytest.mark.parametrize("commit", ["abc", "A" * 40, "g" * 40, ""])
def test_invalid_commit_rejected(commit):
    with pytest.raises(ValueError):
        wait_until_verified("http://x", commit, fetch=responder())


def test_invalid_url_rejected():
    with pytest.raises(ValueError):
        wait_until_verified("ftp://x", NEW, fetch=responder())


class Handler(BaseHTTPRequestHandler):
    def do_GET(self):  # noqa: N802
        if self.path == "/missing":
            self.send_response(404)
            self.end_headers()
            self.wfile.write(b'{"detail":"nope"}')
            return
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b'{"status":"healthy"}')

    def log_message(self, *args):
        pass


@pytest.fixture
def server():
    httpd = HTTPServer(("127.0.0.1", 0), Handler)
    thread = threading.Thread(target=httpd.serve_forever, daemon=True)
    thread.start()
    yield f"http://127.0.0.1:{httpd.server_port}"
    httpd.shutdown()


def test_http_fetch_real_server(server):
    assert http_fetch(server + "/health", 5) == (200, '{"status":"healthy"}')
    status, _ = http_fetch(server + "/missing", 5)
    assert status == 404


def test_http_fetch_connection_refused_raises_oserror():
    with pytest.raises(OSError):
        http_fetch("http://127.0.0.1:1/health", 1)


@pytest.mark.parametrize(
    "bad", ["https://evil.test/x", "//evil.test", "", "/x?y=1", "/x\n", "/x#y"]
)
def test_invalid_paths_fail_before_fetch(bad):
    def unexpected(*args):
        pytest.fail("invalid path must not cause a request")

    with pytest.raises(ValueError, match="local URL paths"):
        verify(unexpected, health_paths=HealthPaths(version=bad))


@pytest.mark.parametrize("failure", [None, "wrong_commit", "unhealthy", "not_ready"])
def test_custom_paths_preserve_response_and_commit_checks(failure):
    seen = []
    responses = {
        "/live": body(status="broken" if failure == "unhealthy" else "healthy"),
        "/readyz": body(status="waiting" if failure == "not_ready" else "ready"),
        "/release": body(commit=OLD if failure == "wrong_commit" else NEW),
    }

    def fetch(url, timeout):
        path = url.removeprefix("http://example.test")
        seen.append(path)
        return 200, responses[path]

    result = verify(
        fetch,
        health_paths=HealthPaths("/live", "/readyz", "/release"),
        stable_rounds=2,
        interval_s=1,
        timeout_s=3,
    )
    assert result.ok == (failure is None)
    assert seen == ["/live", "/readyz", "/release"] * result.attempts


def test_shared_paths_do_not_drop_health_expectations():
    results = check_once(
        "http://x",
        NEW,
        lambda *a: (200, body(commit=NEW)),
        health_paths=HealthPaths("/probe", "/probe", "/probe"),
    )
    assert len(results) == 3
    assert not all(r.ok for r in results)


def test_real_status_service_verifies_with_its_manifest(monkeypatch):
    import importlib.util
    import tomllib
    from pathlib import Path

    service = Path(__file__).resolve().parents[3] / "examples/status-api"
    spec = importlib.util.spec_from_file_location(
        "status_service", service / "server.py"
    )
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    paths = HealthPaths(
        **tomllib.loads((service / "launchpad.toml").read_text())["health"]
    )
    monkeypatch.setenv("APP_COMMIT_SHA", NEW)
    httpd = HTTPServer(("127.0.0.1", 0), module.Handler)
    thread = threading.Thread(target=httpd.serve_forever, daemon=True)
    thread.start()
    try:
        result = wait_until_verified(
            f"http://127.0.0.1:{httpd.server_port}",
            NEW,
            health_paths=paths,
            stable_rounds=1,
        )
        assert result.ok
    finally:
        httpd.shutdown()
        httpd.server_close()
        thread.join()
