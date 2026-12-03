#!/usr/bin/env python3
"""Internal disposable smoke fixture; never run against an existing installation."""
import argparse
from datetime import datetime, timedelta, timezone
import ipaddress
import json
import os
import subprocess
import sys
from urllib.error import HTTPError
from urllib.parse import urlsplit
from urllib.request import (HTTPRedirectHandler, ProxyHandler, Request, build_opener)


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None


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
    events = api("GET", "/v1/deployment-observations/" + result["observation_id"] + "/events")
    if len(events["items"]) != 3:
        raise RuntimeError("duplicate or missing events")
    api("POST", machine_path + "/credentials/" + issued["credential"]["id"] + "/revoke", expected=200)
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
