import json
import threading
import urllib.error
import urllib.request

import pytest

from launchpad_release.catalog_api import serve

ROOT = __import__("pathlib").Path(__file__).resolve().parents[3]


@pytest.fixture
def api():
    server = serve(ROOT, port=0)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    yield f"http://127.0.0.1:{server.server_port}"
    server.shutdown()
    server.server_close()
    thread.join(timeout=2)


def request(url, method="GET"):
    req = urllib.request.Request(url, method=method)
    try:
        response = urllib.request.urlopen(req, timeout=2)
    except urllib.error.HTTPError as error:
        response = error
    with response:
        return response.status, response.headers, json.loads(response.read())


def test_health_is_json_and_no_store(api):
    status, headers, data = request(api + "/health")
    assert status == 200 and data == {"ok": True}
    assert headers["Cache-Control"] == "no-store"
    assert headers["X-Content-Type-Options"] == "nosniff"


def test_list_filter_and_detail(api):
    status, _, data = request(api + "/v1/services?environment=dev")
    assert status == 200 and [x["name"] for x in data["services"]] == [
        "example-api",
        "status-api",
    ]
    status, _, data = request(api + "/v1/services/status-api")
    assert status == 200 and data["owner"] == "platform"
    assert data["environments"][0]["deployment_enabled"] is False
    assert data["environments"][0]["live_status"] == "not_checked"


@pytest.mark.parametrize(
    "url",
    [
        "/missing",
        "/v1/services/not-real",
        "/v1/services/status-api?owner=x",
        "/v1/services?unknown=x",
        "/v1/services?owner=platform&owner=other",
        "/v1/services?service=%2Fetc",
        "/health?debug=true",
    ],
)
def test_invalid_and_unknown_routes(api, url):
    status, _, data = request(api + url)
    assert status in (400, 404)
    assert "error" in data


@pytest.mark.parametrize("method", ["POST", "PUT", "PATCH", "DELETE"])
def test_all_mutating_methods_are_rejected(api, method):
    status, _, data = request(api + "/v1/services", method)
    assert status == 405 and data["error"] == "read-only API"


def test_server_refuses_non_loopback_bind_and_bad_port():
    with pytest.raises(ValueError, match="loopback"):
        serve(ROOT, host="0.0.0.0")
    with pytest.raises(ValueError, match="port"):
        serve(ROOT, port=70000)


def test_catalog_errors_are_sanitized(api, tmp_path):
    server = serve(tmp_path, port=0)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        status, _, data = request(f"http://127.0.0.1:{server.server_port}/v1/services")
        assert status == 400
        assert "Traceback" not in json.dumps(data) and str(tmp_path) not in json.dumps(
            data
        )
    finally:
        server.shutdown()
        server.server_close()
        thread.join(timeout=2)
