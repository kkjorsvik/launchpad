#!/usr/bin/env python3
"""Release-candidate fixture: exercise a real workload only in the owned K3s smoke cluster."""
import argparse
from datetime import datetime, timedelta, timezone
import ipaddress
import json
import os
from pathlib import Path
import re
import subprocess
import sys
from urllib.parse import urlsplit
from urllib.request import Request, ProxyHandler, build_opener

IMAGE_DIGEST = "sha256:66a6306db78bf2dbf3487f293aa8d6990d8e506fdffab9cc43fe422becf886e4"
IMAGE = "docker.io/library/busybox@" + IMAGE_DIGEST


def timestamp():
    return datetime.now(timezone.utc).isoformat()


def exercise(args):
    origin = urlsplit(args.url)
    if (origin.scheme != "http" or not ipaddress.ip_address(origin.hostname).is_loopback
            or origin.path or origin.query or origin.fragment or origin.username or origin.password):
        raise ValueError("disposable loopback API required")
    if not re.fullmatch(r"k3d-lp-kube-[0-9a-f]{12}", args.context):
        raise ValueError("disposable harness context required")
    kubeconfig = Path(os.environ["KUBECONFIG"])
    if kubeconfig.name != "kubeconfig" or kubeconfig.parent.resolve() != Path(args.work).resolve():
        raise ValueError("disposable harness kubeconfig required")
    kubectl = ["kubectl", "--kubeconfig", str(kubeconfig), "--context", args.context,
               "--namespace", "launchpad-evaluation"]
    env = dict(os.environ)
    admin = env.pop("LAUNCHPAD_SMOKE_ADMIN_TOKEN")
    env.pop("LAUNCHPAD_MACHINE_CREDENTIAL", None)
    env.pop("LAUNCHPAD_MACHINE_CREDENTIAL_FILE", None)
    opener = build_opener(ProxyHandler({}))

    def api(method, path, body=None, status=200):
        req = Request(args.url + path, method=method,
                      data=json.dumps(body).encode() if body is not None else None,
                      headers={"Authorization": "Bearer " + admin, "Content-Type": "application/json"})
        with opener.open(req, timeout=10) as response:
            if response.status != status:
                raise RuntimeError("API status mismatch")
            return json.load(response)

    def create(path, body):
        return api("POST", path, body, 201)

    def kube(*command, payload=None, expected=0, timeout=90):
        result = subprocess.run(kubectl + list(command), env=env, input=payload,
                                capture_output=True, text=True, timeout=timeout)
        if (expected == 0) != (result.returncode == 0):
            raise RuntimeError("external workload command had unexpected status")
        return result.stdout

    team = create("/v1/teams", {"slug": "rc-workload", "name": "RC workload"})["id"]
    environment = create("/v1/environments", {"slug": "rc", "name": "Release candidate",
                                               "approval_policy": "not_required"})["id"]
    service = create("/v1/services", {"slug": "rc-site", "name": "RC website",
                                       "owning_team_id": team, "environment_ids": [environment]})["id"]
    locator = {"cluster_id": "rc-disposable", "namespace": "launchpad-evaluation",
               "workload_kind": "deployment", "workload_name": "rc-site"}
    binding = create("/v1/destination-bindings", {"service_id": service, "environment_id": environment,
                     "destination_type": "kubernetes", "locator": locator, "enabled": True})
    machine = create("/v1/machine-identities", {"name": "RC external reporter"})["id"]
    path = "/v1/machine-identities/" + machine
    source = {"system": "ci", "instance": "rc-disposable"}
    api("PUT", path + "/source", source)
    grants = [create(path + "/grants", {"capability": "release.register", "service_id": service})["id"],
              create(path + "/grants", {"capability": "deployment.observation.report", "service_id": service,
                                       "environment_id": environment})["id"]]
    credential = create(path + "/credentials", {"grant_ids": grants,
                          "expires_at": (datetime.now(timezone.utc) + timedelta(hours=1)).isoformat()})
    reporter_env = dict(env, LAUNCHPAD_API_URL=args.url, LAUNCHPAD_MACHINE_CREDENTIAL=credential["secret"])

    def report(*command, data, expected=0):
        result = subprocess.run([args.reporter, "--allow-local-http", "--retries", "0", *command],
                                input=json.dumps(data), env=reporter_env, capture_output=True,
                                text=True, timeout=15)
        if result.returncode != expected or credential["secret"] in result.stdout + result.stderr:
            raise RuntimeError("reporter result mismatch")
        return json.loads(result.stdout) if expected == 0 else None

    artifact = {"name": "web", "type": "oci-image", "digest": IMAGE_DIGEST,
                "media_type": "application/vnd.oci.image.manifest.v1+json",
                "locator": {"registry": "docker.io", "repository": "library/busybox"}}
    # This is the fixture repository revision, not BusyBox source provenance.
    # The artifact is a pinned third-party runtime; no repository link is asserted.
    release_data = {"source_commit": args.revision, "artifacts": [artifact]}
    release = report("release", "register", "--service", service, "--input", "-", data=release_data)
    report("release", "register", "--service", service, "--input", "-", data=release_data, expected=73)
    unrelated = create("/v1/services", {"slug": "rc-unrelated", "name": "Unrelated service",
                       "owning_team_id": team, "environment_ids": [environment]})["id"]
    report("release", "register", "--service", unrelated, "--input", "-", data=release_data, expected=77)
    assert api("GET", "/v1/services/" + unrelated + "/releases") == []

    def manifest(healthy):
        # A real HTTP workload, with a deliberately invalid readiness path
        # in the failed revision. No cloud/privileged access or real secrets.
        return {"apiVersion": "apps/v1", "kind": "Deployment", "metadata": {"name": "rc-site"},
                "spec": {"replicas": 1, "strategy": {"type": "Recreate"},
                         "selector": {"matchLabels": {"app": "rc-site"}},
                         "template": {"metadata": {"labels": {"app": "rc-site", "rc-variant": "healthy" if healthy else "broken"}},
                                      "spec": {"automountServiceAccountToken": False, "terminationGracePeriodSeconds": 2,
                                               "securityContext": {"runAsNonRoot": True, "runAsUser": 65532,
                                                                   "runAsGroup": 65532, "fsGroup": 65532,
                                                                   "seccompProfile": {"type": "RuntimeDefault"}},
                                               "containers": [{"name": "web", "image": IMAGE,
                                                   "command": ["sh", "-c", "echo 'release-candidate' > /www/index.html; exec httpd -f -p 8080 -h /www"],
                                                   "readinessProbe": {"httpGet": {"path": "/" if healthy else "/absent", "port": 8080},
                                                                      "periodSeconds": 2, "failureThreshold": 1},
                                                   "securityContext": {"allowPrivilegeEscalation": False, "readOnlyRootFilesystem": True,
                                                                       "capabilities": {"drop": ["ALL"]}},
                                                   "resources": {"requests": {"cpu": "10m", "memory": "8Mi"},
                                                                 "limits": {"cpu": "100m", "memory": "32Mi"}},
                                                   "volumeMounts": [{"name": "web", "mountPath": "/www"}]}],
                                               "volumes": [{"name": "web", "emptyDir": {"sizeLimit": "1Mi"}}]}}}}

    def deploy(healthy):
        kube("apply", "-f", "-", payload=json.dumps(manifest(healthy)))
        if healthy:
            kube("rollout", "status", "deployment/rc-site", "--timeout=90s", timeout=100)
        else:
            kube("rollout", "status", "deployment/rc-site", "--timeout=20s", expected=1, timeout=30)
            state = json.loads(kube("get", "deployment/rc-site", "-o", "json"))
            assert state["status"].get("readyReplicas", 0) == 0
        variant = "healthy" if healthy else "broken"
        pods = json.loads(kube("get", "pods", "-l", "app=rc-site,rc-variant=" + variant, "-o", "json"))["items"]
        active = [p for p in pods if not p["metadata"].get("deletionTimestamp")]
        assert len(active) == 1 and active[0]["status"]["phase"] == "Running"
        assert active[0]["status"]["containerStatuses"][0]["ready"] == healthy
        pod = "pod/" + active[0]["metadata"]["name"]
        assert kube("exec", pod, "--", "wget", "-qO-", "http://127.0.0.1:8080/").strip() == "release-candidate"
        if not healthy:
            kube("exec", pod, "--", "wget", "-qO-", "http://127.0.0.1:8080/absent", expected=1)

    def header(run):
        return {"schema": 1, "source": source, "run": {"id": run}, "kind": "deploy",
                "target": {"service": {"id": service}, "environment": {"id": environment}},
                "release": {"id": release["id"], "artifacts": [{"name": "web", "type": "oci-image", "digest": IMAGE_DIGEST}],
                            "sources": [{"commit": args.revision}]},
                "destination": {"type": "kubernetes", "locator": locator},
                "binding": {"id": binding["id"], "revision": binding["revision"]}}

    def event(run, command, sequence, *extra):
        args2 = ("observation", command, "--header", "-", "--event-id", "start" if sequence == 1 else "finish",
                 "--sequence", str(sequence), "--occurred-at", timestamp(), *extra)
        result = report(*args2, data=header(run))
        return args2, result

    event("rc-success", "start", 1)
    deploy(True)
    _, success = event("rc-success", "complete", 2)
    assert success["state"] == "succeeded"
    event("rc-failure", "start", 1)
    deploy(False)
    _, failure = event("rc-failure", "fail", 2, "--failure-code", "readiness")
    assert failure["state"] == "failed"
    deploy(True)
    event("rc-rollback", "start", 1)
    deploy(False)
    deploy(True)
    replay, restored = event("rc-rollback", "rollback", 2, "--failure-code", "readiness")
    assert restored["state"] == "rolled_back"
    assert report(*replay, data=header("rc-rollback"))["replayed"]

    views = api("GET", "/v1/deployment-observations?service_id=" + service)["items"]
    assert sorted(x["derived"]["state"] for x in views) == ["failed", "rolled_back", "succeeded"]
    for view in views:
        assert view["derived"]["release"]["id"] == release["id"]
        assert view["derived"]["event_count"] == 2
        assert view["derived"]["binding"]["reference"]["revision"] == binding["revision"]
        assert len(api("GET", "/v1/deployment-observations/" + view["id"] + "/events")["items"]) == 2
        assert view["verified"] == [] and view["authorization_assessment"] == "not_evaluated"
    releases = api("GET", "/v1/services/" + service + "/releases")
    assert len(releases) == 1 and releases[0]["id"] == release["id"]
    assert releases[0]["source_commit"] == args.revision
    assert releases[0]["artifacts"][0]["digest"] == IMAGE_DIGEST
    assert releases[0]["created_by_machine_id"] == machine
    assert releases[0]["created_by_credential_id"] == credential["credential"]["id"]
    api("POST", path + "/credentials/" + credential["credential"]["id"] + "/revoke")
    report(*replay, data=header("rc-rollback"), expected=77)
    # Verify successful mutation attribution and no duplicate audit for replay.
    query = """SELECT action, count(*) FROM audit_events
      WHERE machine_actor_id IN (SELECT id FROM machine_identities WHERE name = 'RC external reporter')
      GROUP BY action ORDER BY action"""
    audit = kube("exec", "deployment/launchpad-evaluation-postgres", "--", "psql", "-U", "launchpad",
                 "-d", "launchpad", "-At", "-c", query)
    for line in ("release.create|1", "deployment_observation.run.created|3", "deployment_observation.run.finished|3"):
        assert line in audit.splitlines()
    print("PASS: real restricted Kubernetes HTTP workload, digest-pinned release, failed readiness, restoration, replay, revocation and machine audit history")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for arg in ("url", "reporter", "context", "work", "revision"):
        parser.add_argument("--" + arg, required=True)
    try:
        exercise(parser.parse_args())
    except (ValueError, RuntimeError, KeyError, OSError, AssertionError, subprocess.SubprocessError):
        print("RC real-delivery fixture failed (sensitive output suppressed)", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
