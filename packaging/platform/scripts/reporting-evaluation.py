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
def drop_reporting_responses(url, service):
    """Private loopback fixture: commit a release and first observation, drop their replies."""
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
            if status == 201 and (self.path == release_path or (self.path == "/v1/deployment-observations" and len(states) == 2)):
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
            or observed["authorization_assessment"] != "not_evaluated" or observed["verified"]
            or "reference" in observed["reported"]["run"]):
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
            site_source = ({"system": "woodpecker", "instance": "ci.example.test"} if dest_type == "kubernetes"
                           else {"system": "github-actions", "instance": "github.example.test"})
            api("PUT", path + "/source", site_source)
            grants = [create(path + "/grants", {"capability": "release.register", "service_id": site})["id"],
                      create(path + "/grants", {"capability": "deployment.observation.report",
                             "service_id": site, "environment_id": environment})["id"]]
            token = create(path + "/credentials", {"grant_ids": grants,
                           "expires_at": (now + timedelta(hours=1)).isoformat()})
            child_env = dict(env, LAUNCHPAD_MACHINE_CREDENTIAL=token["secret"])
            target = json.loads((examples / ("kubernetes-target.json" if dest_type == "kubernetes" else "s3-target.json")).read_text())
            target["header"].update(source=site_source, target={"service": {"id": site}, "environment": {"id": environment}},
                                    destination={"type": dest_type, "locator": site_locator},
                                    binding={"id": bound["id"], "revision": bound["revision"]})
            target["artifact"] = artifact
            target_file = root / "target.json"
            target_file.write_text(json.dumps(target))
            output = root / dest_type
            output.mkdir(mode=0o700)
            if dest_type == "kubernetes":
                child_env.update(CI_COMMIT_SHA="b" * 40, CI_REPO="owner/site",
                                 CI_PIPELINE_NUMBER="42", CI_WORKFLOW_NAME="release",
                                 CI_PIPELINE_URL="https://ci.example.test/repos/7/pipeline/42")
                expected_url = child_env["CI_PIPELINE_URL"]
            else:
                child_env.update(GITHUB_SHA="b" * 40, GITHUB_REPOSITORY="owner/site",
                                 GITHUB_REPOSITORY_ID="7", GITHUB_RUN_ID="123", GITHUB_RUN_NUMBER="42",
                                 GITHUB_WORKFLOW="release", GITHUB_JOB="deploy",
                                 GITHUB_SERVER_URL="https://github.example.test", GITHUB_RUN_ATTEMPT="1")
                expected_url = "https://github.example.test/owner/site/actions/runs/123"

            def pipeline(run_id, status, child_environment, attempt=1, lane="deploy", digest=artifact["digest"]):
                evidence = output / run_id
                preparation_env = dict(child_environment)
                if dest_type == "kubernetes":
                    preparation_env["CI_PIPELINE_RERUNS"] = str(attempt - 1)
                else:
                    preparation_env["GITHUB_RUN_ATTEMPT"] = str(attempt)
                cmd = [reporter, "prepare", site_source["system"], "--target", str(target_file),
                       "--output", str(evidence), "--job", lane, "--digest", digest]
                if dest_type == "aws-s3":
                    cmd += ["--object-version", "v1"]
                subprocess.run(cmd, env=preparation_env, check=True, capture_output=True, timeout=5)
                result = subprocess.run([sys.executable, str(example), "--reporter", reporter, "--local-http",
                                         "--release", str(evidence / "release.json"), "--header", str(evidence / "header.json"),
                                         "--evidence-dir", str(evidence), "--", sys.executable, "-c",
                                         "import os,sys; assert 'LAUNCHPAD_MACHINE_CREDENTIAL' not in os.environ; "
                                         "assert 'LAUNCHPAD_MACHINE_CREDENTIAL_FILE' not in os.environ; "
                                         "sys.exit(int(sys.argv[1]))", str(status)],
                                        env=preparation_env, text=True, capture_output=True, timeout=35)
                if result.returncode != status or child_environment["LAUNCHPAD_MACHINE_CREDENTIAL"] in result.stdout + result.stderr:
                    raise RuntimeError("pipeline status or credential boundary violated")

            success = "website-success-" + dest_type
            failure = "website-failed-" + dest_type
            if dest_type == "kubernetes":
                # Lose the release and first observation replies after their
                # transactions commit; neither changes the deployment result.
                with drop_reporting_responses(url, site) as (proxy, requests):
                    pipeline(success, 0, dict(child_env, LAUNCHPAD_API_URL=proxy))
                    if requests != [(f"/v1/machine/services/{site}/releases", 201),
                                    ("/v1/deployment-observations", 201), ("/v1/deployment-observations", 201)]:
                        raise RuntimeError("uncertain registration was retried or observations were lost")
                replay = subprocess.run([reporter, "--allow-local-http", "--retries", "0", "observation", "submit",
                                         "--input", str(output / success / "start.json")],
                                        env=child_env, text=True, capture_output=True, timeout=10)
                if replay.returncode != 0 or not json.loads(replay.stdout)["replayed"]:
                    raise RuntimeError("uncertain observation could not be replayed")
            else:
                pipeline(success, 0, child_env)
            # A rerun has the same external run key but distinct attempt.
            pipeline(failure, 17, child_env, attempt=2)
            # A second deployment lane in the same pipeline attempt has a
            # distinct identity. Neither one overwrites the original run.
            pipeline("website-second-lane", 0, child_env, lane="second")
            replay = subprocess.run([reporter, "--allow-local-http", "--retries", "0", "observation", "submit",
                                     "--input", str(output / failure / "finish.json")],
                                    env=child_env, text=True, capture_output=True, timeout=10)
            if replay.returncode != 0 or not json.loads(replay.stdout)["replayed"]:
                raise RuntimeError("exact template event replay failed")
            listing = api("GET", "/v1/deployment-observations?service_id=" + site)
            if sorted(x["derived"]["state"] for x in listing["items"]) != ["failed", "succeeded", "succeeded"]:
                raise RuntimeError("website observation history differs from deployment results")
            keys = [(x["reported"]["run"]["id"], x["reported"]["run"]["attempt"]) for x in listing["items"]]
            if len(set(keys)) != 3 or len({key[0] for key in keys}) != 2 or sorted(key[1] for key in keys) != [1, 1, 2]:
                raise RuntimeError("pipeline rerun or lane identity lost")
            for observed in listing["items"]:
                if (observed["derived"]["release"]["match"] != "matched"
                        or observed["derived"]["binding"]["reference"]["revision"] != bound["revision"]
                        or observed["reported"]["run"]["reference"]["url"] != expected_url
                        or observed["reported"]["run"]["reference"]["number"] != "42"
                        or observed["verified"] or observed["authorization_assessment"] != "not_evaluated"):
                    raise RuntimeError("website pipeline metadata or correlation failed")
            # An observation-only credential cannot register the next artifact,
            # but must still report an independently successful deployment.
            report_only = create(path + "/credentials", {"grant_ids": [grants[1]],
                                 "expires_at": (now + timedelta(hours=1)).isoformat()})
            pipeline("website-release-refused", 0, dict(child_env, LAUNCHPAD_MACHINE_CREDENTIAL=report_only["secret"]),
                     lane="refused", digest="sha256:" + "e" * 64)
            listing = api("GET", "/v1/deployment-observations?service_id=" + site)
            unmatched = [x for x in listing["items"] if x["derived"]["release"]["match"] == "unmatched"]
            if len(listing["items"]) != 4 or len(unmatched) != 1 or unmatched[0]["derived"]["state"] != "succeeded":
                raise RuntimeError("refused registration suppressed successful deployment evidence")
            # A real fixture credential must only be used on disposable loopback.
            pipeline("website-unavailable-" + dest_type, 0,
                     dict(child_env, LAUNCHPAD_API_URL="http://127.0.0.1:1"), lane="unavailable")
            api("POST", path + "/credentials/" + token["credential"]["id"] + "/revoke")
            pipeline("website-revoked-" + dest_type, 21, child_env, lane="revoked")
            if dest_type == "kubernetes":
                short = create(path + "/credentials", {"grant_ids": grants,
                               "expires_at": (datetime.now(timezone.utc) + timedelta(seconds=3)).isoformat()})
                time.sleep(3.2)
                pipeline("website-expired", 0, dict(child_env, LAUNCHPAD_MACHINE_CREDENTIAL=short["secret"]), lane="expired")
            if len(api("GET", "/v1/deployment-observations?service_id=" + site)["items"]) != 4:
                raise RuntimeError("unexpected observations from unavailable/revoked reporter")
    print("native Woodpecker and GitHub Actions pipeline wrappers: references, reruns, lanes, correlation, uncertain responses, refused/duplicate registration, outage, failure, expiration and revocation verified")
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
