#!/usr/bin/env python3
"""Internal disposable smoke fixture; never run against an existing installation."""
import argparse
from contextlib import contextmanager
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from datetime import datetime, timedelta, timezone
import ipaddress
import json
import os
from pathlib import Path
import tempfile
import threading
import time
import subprocess
import sys
from urllib.error import HTTPError
from urllib.parse import urlsplit
from urllib.request import (HTTPRedirectHandler, ProxyHandler, Request, build_opener)


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None


@contextmanager
def drop_registration_response(url, service):
    """Private loopback fixture: commit a release, then drop just the reply."""
    states = []
    release_path = f"/v1/machine/services/{service}/releases"
    opener = build_opener(NoRedirect(), ProxyHandler({}))

    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def do_POST(self):
            # Only the two exact machine routes used by this synthetic test.
            if self.path not in (release_path, "/v1/deployment-observations"):
                self.send_error(404)
                return
            length = int(self.headers.get("Content-Length", "0"))
            if not 0 < length <= 128 * 1024:
                self.send_error(400)
                return
            request = Request(url + self.path, data=self.rfile.read(length), method="POST",
                              headers={"Authorization": self.headers["Authorization"],
                                       "Content-Type": "application/json"})
            try:
                with opener.open(request, timeout=5) as response:
                    status, raw = response.status, response.read(2 * 1024 * 1024)
            except HTTPError as error:
                status, raw = error.code, error.read(2 * 1024 * 1024)
            states.append((self.path, status))
            if self.path == release_path and status == 201:
                self.close_connection = True
                return
            self.send_response(status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)

    class Server(ThreadingHTTPServer):
        def handle_error(self, request, client_address):
            # Never print tracebacks/headers from the synthetic proxy.
            pass

    with Server(("127.0.0.1", 0), Handler) as server:
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            yield f"http://127.0.0.1:{server.server_port}", states
        finally:
            server.shutdown()
            thread.join(timeout=5)


def evaluate(url, reporter):
    parts = urlsplit(url)
    if (parts.scheme != "http" or not ipaddress.ip_address(parts.hostname).is_loopback
            or parts.username or parts.password or parts.path or parts.query or parts.fragment):
        raise ValueError("disposable loopback API required")
    # The parent smoke harness generates this token against its private IdP.
    admin = os.environ["LAUNCHPAD_SMOKE_ADMIN_TOKEN"]
    opener = build_opener(NoRedirect(), ProxyHandler({}))

    def api(method, path, body=None, expected=200):
        payload = json.dumps(body).encode() if body is not None else None
        request = Request(url + path, method=method, data=payload,
                          headers={"Authorization": "Bearer " + admin,
                                   "Content-Type": "application/json"})
        try:
            with opener.open(request, timeout=10) as response:
                if response.status != expected:
                    raise RuntimeError("unexpected API status")
                raw = response.read(2 * 1024 * 1024 + 1)
                if len(raw) > 2 * 1024 * 1024:
                    raise RuntimeError("response too large")
                return json.loads(raw)
        except HTTPError as error:
            raise RuntimeError(f"unexpected API status {error.code}") from None

    def create(path, body):
        return api("POST", path, body, 201)

    team = create("/v1/teams", {"slug": "evaluation", "name": "Evaluation"})["id"]
    environment = create("/v1/environments", {"slug": "evaluation", "name": "Evaluation",
                                                "approval_policy": "not_required"})["id"]
    service = create("/v1/services", {"slug": "evaluation-site", "name": "Evaluation site",
                                         "owning_team_id": team, "environment_ids": [environment]})["id"]
    service_path = "/v1/services/" + service
    original = api("GET", service_path)
    renamed = api("PUT", service_path, {"expected_revision": original["revision"], "name": "Renamed evaluation site"})
    extra = create("/v1/environments", {"slug": "additional", "name": "Additional",
                                         "approval_policy": "not_required"})["id"]
    associated = api("POST", service_path + "/environments",
                     {"expected_revision": renamed["revision"], "environment_id": extra})
    if (associated["id"] != service or associated["slug"] != original["slug"]
            or associated["name"] != "Renamed evaluation site"
            or associated["revision"] != original["revision"] + 2
            or set(associated["environment_ids"]) != {environment, extra}):
        raise RuntimeError("service lifecycle projection mismatch")
    print("service rename and environment association verified")
    locator = {"cluster_id": "evaluation-cluster", "namespace": "sites",
               "workload_kind": "deployment", "workload_name": "example"}
    binding = create("/v1/destination-bindings", {"service_id": service,
                     "environment_id": environment, "destination_type": "kubernetes",
                     "locator": locator, "enabled": True})
    machine = create("/v1/machine-identities", {"name": "Evaluation reporter"})["id"]
    machine_path = f"/v1/machine-identities/{machine}"
    source = {"system": "ci", "instance": "disposable-smoke"}
    api("PUT", machine_path + "/source", source)
    release_grant = create(machine_path + "/grants", {"capability": "release.register",
                           "service_id": service})["id"]
    report_grant = create(machine_path + "/grants", {"capability": "deployment.observation.report",
                          "service_id": service, "environment_id": environment})["id"]
    now = datetime.now(timezone.utc)
    issued = create(machine_path + "/credentials", {"grant_ids": [release_grant, report_grant],
                     "expires_at": (now + timedelta(hours=1)).isoformat()})
    credential = issued["secret"]
    # Never print or pass either credential as an argument. Exclude the admin
    # token and any ambient reporter file setting from the child environment.
    env = dict(os.environ)
    for key in ("LAUNCHPAD_SMOKE_ADMIN_TOKEN", "LAUNCHPAD_MACHINE_CREDENTIAL_FILE"):
        env.pop(key, None)
    env.update(LAUNCHPAD_API_URL=url, LAUNCHPAD_MACHINE_CREDENTIAL=credential)

    def report(*args, payload=None, expected=0):
        child = subprocess.run([reporter, "--allow-local-http", "--retries", "0", *args],
                               input=json.dumps(payload) if payload is not None else "",
                               env=env, text=True, capture_output=True, timeout=30)
        if child.returncode != expected:
            raise RuntimeError(f"unexpected reporter exit {child.returncode}")
        if credential in child.stdout or credential in child.stderr or admin in child.stdout or admin in child.stderr:
            raise RuntimeError("credential reflected")
        if expected:
            if child.stdout or not isinstance(json.loads(child.stderr), dict):
                raise RuntimeError("invalid reporter error")
            return {}
        if child.stderr:
            raise RuntimeError("unexpected reporter diagnostics")
        return json.loads(child.stdout)

    identity = report("identity")
    if identity["organization_id"] != "smoke" or identity["machine_identity_id"] != machine:
        raise RuntimeError("not the disposable smoke identity")
    release = {"source_commit": "a" * 40, "artifacts": [
        {"name": "site", "type": "static-bundle", "digest": "sha256:" + "b" * 64,
         "media_type": "application/zip",
         "locator": {"bucket": "synthetic-bucket", "key": "site.zip", "version_id": "v1"}}]}
    created = report("release", "register", "--service", service, "--input", "-", payload=release)
    report("release", "register", "--service", service, "--input", "-", payload=release, expected=73)
    occurred = now.isoformat()
    header = {"schema": 1, "source": source, "run": {"id": "synthetic-success", "attempt": 1},
              "kind": "deploy", "target": {"service": {"id": service}, "environment": {"id": environment}},
              "release": {"id": created["id"]},
              "destination": {"type": "kubernetes", "locator": locator},
              "binding": {"id": binding["id"], "revision": binding["revision"]}}
    for command, event_id, sequence, extra in [
        ("start", "start", "1", []), ("progress", "progress", "2", ["--stage", "rollout"]),
        ("complete", "finish", "3", [])]:
        args = ("observation", command, "--header", "-", "--event-id", event_id,
                "--sequence", sequence, "--occurred-at", occurred, *extra)
        result = report(*args, payload=header)
    if result["state"] != "succeeded":
        raise RuntimeError("wrong successful state")
    if not report(*args, payload=header)["replayed"]:
        raise RuntimeError("report replay was not recognized")

    for run_id, command, state in [("synthetic-failure", "fail", "failed"),
                                   ("synthetic-restoration", "rollback", "rolled_back")]:
        other = dict(header, run={"id": run_id})
        outcome = report("observation", command, "--header", "-", "--event-id", "finish",
                         "--sequence", "1", "--occurred-at", occurred, "--failure-code", "health",
                         payload=other)
        if outcome["state"] != state:
            raise RuntimeError("wrong terminal state")

    observed = api("GET", "/v1/deployment-observations/" + result["observation_id"])
    if (observed["derived"]["state"] != "succeeded" or observed["derived"]["event_count"] != 3
            or observed["derived"]["binding"]["reference"]["revision"] != binding["revision"]
            or observed["authorization_assessment"] != "not_evaluated" or observed["verified"]):
        raise RuntimeError("wrong derived observation")
    moved = dict(locator, workload_name="new-example")
    latest = api("PUT", "/v1/destination-bindings/" + binding["id"],
                 {"expected_revision": binding["revision"], "destination_type": "kubernetes",
                  "locator": moved, "enabled": True})
    prior = api("GET", "/v1/deployment-observations/" + result["observation_id"])
    if (latest["revision"] != binding["revision"] + 1 or latest["locator"] != moved
            or prior["derived"]["binding"] != observed["derived"]["binding"]):
        raise RuntimeError("historical binding correlation changed")
    print("historical destination revision preserved after binding edit")
    events = api("GET", "/v1/deployment-observations/" + result["observation_id"] + "/events")
    if len(events["items"]) != 3:
        raise RuntimeError("duplicate or missing events")
    # Exercise the reusable observed-mode wrapper, not just individual CLI
    # commands, against the actual API with each workload's distinct scope.
    examples = Path(__file__).resolve().parents[3] / "examples/reporting"
    example = examples / "observe.py"
    with tempfile.TemporaryDirectory() as temp:
        root = Path(temp)
        for dest_type, site_locator, artifact in [
            ("kubernetes", locator, {"name": "image", "type": "oci-image",
             "digest": "sha256:" + "c" * 64, "media_type": "application/vnd.oci.image.manifest.v1+json",
             "locator": {"registry": "registry.example.com", "repository": "personal/site"}}),
            ("aws-s3", {"account_id": "123456789012", "region": "us-east-1",
                        "bucket": "synthetic-site", "prefix": "www"},
             {"name": "site", "type": "static-bundle", "digest": "sha256:" + "d" * 64,
              "media_type": "application/zip", "locator": {
                 "bucket": "synthetic-artifacts", "key": "site/v1.zip", "version_id": "v1"}}),
        ]:
            site = create("/v1/services", {"slug": "site-" + dest_type, "name": "Personal website " + dest_type,
                          "owning_team_id": team, "environment_ids": [environment]})["id"]
            bound = create("/v1/destination-bindings", {"service_id": site,
                           "environment_id": environment, "destination_type": dest_type,
                           "locator": site_locator, "enabled": True})
            mid = create("/v1/machine-identities", {"name": "Website reporter " + dest_type})["id"]
            path = "/v1/machine-identities/" + mid
            api("PUT", path + "/source", source)
            grants = [create(path + "/grants", {"capability": "release.register", "service_id": site})["id"],
                      create(path + "/grants", {"capability": "deployment.observation.report",
                             "service_id": site, "environment_id": environment})["id"]]
            token = create(path + "/credentials", {"grant_ids": grants,
                           "expires_at": (now + timedelta(hours=1)).isoformat()})
            child_env = dict(env, LAUNCHPAD_MACHINE_CREDENTIAL=token["secret"])
            target = json.loads((examples / ("kubernetes-target.json" if dest_type == "kubernetes" else "s3-target.json")).read_text())
            target["header"].update(source=source, target={"service": {"id": site}, "environment": {"id": environment}},
                                    destination={"type": dest_type, "locator": site_locator},
                                    binding={"id": bound["id"], "revision": bound["revision"]})
            target["artifact"] = artifact
            target_file = root / "target.json"
            target_file.write_text(json.dumps(target))
            output = root / dest_type
            cmd = [sys.executable, str(examples / "prepare.py"), "--target", str(target_file), "--output", str(output),
                   "--commit", "b" * 40, "--digest", artifact["digest"]]
            if dest_type == "aws-s3":
                cmd += ["--object-version", "v1"]
            subprocess.run(cmd, check=True, capture_output=True, timeout=5)

            def pipeline(run_id, status, child_environment):
                evidence = output / run_id
                evidence.mkdir(mode=0o700)
                result = subprocess.run([sys.executable, str(example), "--reporter", reporter, "--local-http",
                                         "--release", str(output / "release.json"), "--header", str(output / "header.json"),
                                         "--run-id", run_id, "--evidence-dir", str(evidence), "--", sys.executable, "-c",
                                         "import os,sys; assert 'LAUNCHPAD_MACHINE_CREDENTIAL' not in os.environ; "
                                         "sys.exit(int(sys.argv[1]))", str(status)],
                                        env=child_environment, text=True, capture_output=True, timeout=35)
                if result.returncode != status or child_environment["LAUNCHPAD_MACHINE_CREDENTIAL"] in result.stdout + result.stderr:
                    raise RuntimeError("pipeline status or credential boundary violated")

            if dest_type == "kubernetes":
                # Lose the 201 after PostgreSQL commits. The wrapper must
                # neither repeat registration nor guess a release ID.
                with drop_registration_response(url, site) as (proxy, requests):
                    pipeline("website-success-" + dest_type, 0, dict(child_env, LAUNCHPAD_API_URL=proxy))
                    if requests != [(f"/v1/machine/services/{site}/releases", 201),
                                    ("/v1/deployment-observations", 201), ("/v1/deployment-observations", 201)]:
                        raise RuntimeError("uncertain registration was retried or observations were lost")
            else:
                pipeline("website-success-" + dest_type, 0, child_env)
            # A duplicate registration is not treated as success, but the
            # subsequent observation can correlate from known claims.
            pipeline("website-failed-" + dest_type, 17, child_env)
            replay = subprocess.run([reporter, "--allow-local-http", "--retries", "0", "observation", "submit",
                                     "--input", str(output / ("website-failed-" + dest_type) / "finish.json")],
                                    env=child_env, text=True, capture_output=True, timeout=10)
            if replay.returncode != 0 or not json.loads(replay.stdout)["replayed"]:
                raise RuntimeError("exact template event replay failed")
            listing = api("GET", "/v1/deployment-observations?service_id=" + site)
            if sorted(x["derived"]["state"] for x in listing["items"]) != ["failed", "succeeded"]:
                raise RuntimeError("website observation history differs from deployment results")
            for observed in listing["items"]:
                if observed["derived"]["release"]["match"] != "matched" or observed["derived"]["binding"]["reference"]["revision"] != bound["revision"]:
                    raise RuntimeError("website release or destination correlation failed")
            # A real credential must not be sent to arbitrary hosts; only
            # numeric loopback is allowed even in tests.
            pipeline("website-unavailable-" + dest_type, 0, dict(child_env, LAUNCHPAD_API_URL="http://127.0.0.1:1"))
            api("POST", path + "/credentials/" + token["credential"]["id"] + "/revoke")
            pipeline("website-revoked-" + dest_type, 21, child_env)
            if dest_type == "kubernetes":
                short = create(path + "/credentials", {"grant_ids": grants,
                               "expires_at": (datetime.now(timezone.utc) + timedelta(seconds=3)).isoformat()})
                time.sleep(3.2)
                pipeline("website-expired", 0, dict(child_env, LAUNCHPAD_MACHINE_CREDENTIAL=short["secret"]))
            if len(api("GET", "/v1/deployment-observations?service_id=" + site)["items"]) != 2:
                raise RuntimeError("unexpected observations from unavailable/revoked reporter")
    print("observed-mode Kubernetes and S3 pipeline wrappers: correlation, lost registration response, duplicate release, outage, failure, expiration and revocation verified")
    replacement = api("POST", machine_path + "/credentials/" + issued["credential"]["id"] + "/rotate",
                      {"expires_at": (datetime.now(timezone.utc) + timedelta(hours=1)).isoformat()}, 201)
    report("identity", expected=77)
    old_secret = credential
    credential = replacement["secret"]
    env["LAUNCHPAD_MACHINE_CREDENTIAL"] = credential
    if credential == old_secret or report("identity")["machine_identity_id"] != machine:
        raise RuntimeError("rotation did not preserve identity")
    credentials = api("GET", machine_path + "/credentials")
    if any(secret in json.dumps(credentials) for secret in (credential, old_secret)):
        raise RuntimeError("credential exposed in list")
    api("POST", machine_path + "/credentials/" + replacement["credential"]["id"] + "/revoke", expected=200)
    report("identity", expected=77)
    print("synthetic release, successful/failed/restored observations, replay and revocation verified")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--url", required=True)
    parser.add_argument("--reporter", required=True)
    args = parser.parse_args()
    try:
        evaluate(args.url, args.reporter)
    except (ValueError, KeyError, RuntimeError, OSError, subprocess.SubprocessError):
        # A fixture response can contain the issuance secret: never print
        # exceptions, payloads or captured process output.
        print("disposable reporting evaluation failed", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
