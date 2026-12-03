#!/usr/bin/env python3
"""Create non-secret release and observation-header fixtures from build results."""
import argparse
import json
from pathlib import Path


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--target", required=True, type=Path, help="Reviewed target JSON")
    parser.add_argument("--output", required=True, type=Path, help="New directory")
    parser.add_argument("--commit", required=True)
    parser.add_argument("--digest", required=True)
    parser.add_argument("--object-version", help="Immutable archive version (S3 only)")
    args = parser.parse_args()
    target = json.loads(args.target.read_text())
    artifact = target["artifact"]
    artifact["digest"] = args.digest
    if artifact["type"] == "static-bundle":
        if not args.object_version:
            parser.error("static bundles require the actual stored object version")
        artifact["locator"]["version_id"] = args.object_version
    elif args.object_version:
        parser.error("object version is only for static bundles")
    source = {"source_commit": args.commit}
    if target.get("service_repository_id"):
        source = {"sources": [{"service_repository_id": target["service_repository_id"], "commit": args.commit}]}
    args.output.mkdir(mode=0o700)
    (args.output / "release.json").write_text(json.dumps(dict(source, artifacts=[artifact])) + "\n")
    (args.output / "header.json").write_text(json.dumps(target["header"]) + "\n")


if __name__ == "__main__":
    main()
