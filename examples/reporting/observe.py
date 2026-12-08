#!/usr/bin/env python3
"""Best-effort Launchpad reporting around an existing deployment command.

This example never interprets or executes infrastructure instructions itself.
It executes only the caller's explicit command, and preserves its exit status.
"""
import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys


def timestamp():
    return datetime.now(timezone.utc).isoformat()


def warn(message):
    print("Launchpad reporting: " + message, file=sys.stderr)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--reporter", default="launchpad-report")
    parser.add_argument("--release", required=True, type=Path)
    parser.add_argument("--header", required=True, type=Path)
    parser.add_argument("--evidence-dir", type=Path, help="Optional existing private directory for exact non-secret event bodies")
    parser.add_argument("--run-id", help="Repository/job qualified external run ID; omit for a prepared header")
    parser.add_argument("--attempt", type=int, default=1)
    parser.add_argument("--local-http", action="store_true", help="Disposable loopback tests only")
    parser.add_argument("command", nargs=argparse.REMAINDER)
    args = parser.parse_args()
    command = args.command
    if command and command[0] == "--":
        command = command[1:]
    if not command:
        parser.error("existing deployment command required")

    reporter = [args.reporter, "--timeout", "3s", "--retries", "0"]
    if args.local_http:
        reporter.append("--allow-local-http")
    # Never pass reporting credentials to the existing deployment subprocess.
    deploy_env = {k: v for k, v in os.environ.items()
                  if k not in ("LAUNCHPAD_MACHINE_CREDENTIAL", "LAUNCHPAD_MACHINE_CREDENTIAL_FILE")}
    header = None

    def send(operation, payload):
        try:
            result = subprocess.run(reporter + operation, input=json.dumps(payload),
                                    text=True, capture_output=True, timeout=8)
            if result.returncode != 0:
                warn(f"{operation[0]} not confirmed (exit {result.returncode}); deployment remains independent")
                return None
            response = json.loads(result.stdout)
            if not isinstance(response, dict):
                raise ValueError("unexpected response")
            return response
        except (OSError, ValueError, subprocess.SubprocessError):
            warn(f"{operation[0]} not confirmed; deployment remains independent")
            return None

    def report(event, sequence, result=None):
        if header is None:
            return
        data = {} if result is None else {
            "result": result, "destination_effect": "changed" if result == "succeeded" else "unknown",
        }
        if result == "failed":
            data["failure"] = {"code": "deployment_failed"}
        event_data = {"event_id": event, "sequence": sequence,
                      "kind": "started" if result is None else "finished",
                      "occurred_at": timestamp(), "data": data}
        # One body per event. CLI retry is deliberately zero in this bounded
        # example. Replays must reuse the entire original body, never rebuild it.
        payload = dict(header, events=[event_data])
        if args.evidence_dir:
            try:
                # Evidence is optional; do not turn a storage failure into a
                # deployment failure. Never overwrite a prior event.
                fd = os.open(args.evidence_dir / (event + ".json"), os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
                with os.fdopen(fd, "w") as out:
                    json.dump(payload, out)
                    out.write("\n")
            except OSError:
                warn("could not retain event evidence")
        send(["observation", "submit", "--input", "-"], payload)

    try:
        raw_header = json.loads(args.header.read_text())
        release = json.loads(args.release.read_text())
        service = raw_header["target"]["service"]["id"]
        claims = {"artifacts": [{k: a[k] for k in ("name", "type", "digest")}
                                for a in release["artifacts"]]}
        if "source_commit" in release:
            claims["sources"] = [{"commit": release["source_commit"]}]
        else:
            claims["sources"] = [{"commit": x["commit"]} for x in release["sources"]]
        # Keep the immutable header independent of the registration outcome:
        # known digests and revisions support correlation even after a lost
        # response or conflict; do not infer success or blindly retry a POST.
        if "release" in raw_header:
            # Native preparation can retain reviewed repository URLs, which
            # disambiguate linked releases from historical commit-only ones.
            # Never allow a prebuilt header to change the artifact or commit
            # claims, or introduce a guessed/registration-dependent release ID.
            supplied = raw_header["release"]
            if (not isinstance(supplied, dict) or set(supplied) != {"artifacts", "sources"}
                    or supplied["artifacts"] != claims["artifacts"]
                    or not isinstance(supplied["sources"], list)
                    or len(supplied["sources"]) != len(claims["sources"])):
                raise ValueError("inconsistent prepared release claims")
            for actual, expected in zip(supplied["sources"], claims["sources"]):
                if (not isinstance(actual, dict) or set(actual) - {"commit", "repository_url"}
                        or actual.get("commit") != expected["commit"]
                        or ("repository_url" in actual and not isinstance(actual["repository_url"], str))):
                    raise ValueError("inconsistent prepared source claims")
        else:
            raw_header["release"] = claims
        if args.run_id:
            if "run" in raw_header:
                raise ValueError("prepared run and explicit run ID are mutually exclusive")
            raw_header["run"] = {"id": hashlib.sha256(args.run_id.encode()).hexdigest(),
                                 "attempt": args.attempt}
        elif not isinstance(raw_header.get("run"), dict) or not raw_header["run"].get("id"):
            raise ValueError("prepared run required")
        secret = os.environ.get("LAUNCHPAD_MACHINE_CREDENTIAL")
        if secret and secret in json.dumps([raw_header, release]):
            raise ValueError("credential in reporting metadata")
        header = raw_header
        send(["release", "register", "--service", service, "--input", "-"], release)
        report("start", 1)
    except (OSError, ValueError, TypeError, KeyError):
        header = None
        warn("invalid reporting configuration; deployment remains independent")

    try:
        status = subprocess.run(command, env=deploy_env).returncode
    except OSError:
        status = 127
    report("finish", 2, "succeeded" if status == 0 else "failed")
    return status if status >= 0 else 128 - status


if __name__ == "__main__":
    sys.exit(main())
