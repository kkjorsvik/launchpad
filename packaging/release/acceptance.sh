#!/usr/bin/env bash
# Rehearse installation from a locally generated, verified distribution.
# No publishing, tags, external clusters or existing database credentials.
set -euo pipefail
umask 077
cd "$(dirname "$0")/../.."
[[ $# -le 1 ]] || { echo 'usage: acceptance.sh [committed-ref]' >&2; exit 64; }
case "${DOCKER_HOST:-unix:///var/run/docker.sock}" in
  unix:///*) ;;
  *) echo 'acceptance requires a local Unix container socket' >&2; exit 64 ;;
esac
# Reject non-default Docker context selection rather than risk a remote engine;
# Podman callers must likewise use their local engine, never a remote connection.
[[ -z "${DOCKER_CONTEXT:-}" && -z "${CONTAINER_HOST:-}" && -z "${CONTAINER_CONNECTION:-}" ]] || {
  echo 'unset remote engine/context selections before acceptance' >&2; exit 64;
}
if docker context show >/dev/null 2>&1; then
  [[ "$(docker context show)" == default ]] || { echo 'default local Docker context required' >&2; exit 64; }
fi
revision="$(git rev-parse --verify --end-of-options "${1:-HEAD}^{commit}")"
version=v0.1.0 # synthetic build metadata; not a Git tag
work="$(mktemp -d)"
trap 'rm -rf -- "$work"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
python3 packaging/release/build.py build --version "$version" --ref "$revision" --output "$work/dist"
python3 packaging/release/build.py verify "$work/dist" --native-smoke
python3 - "$work" "$version" "$revision" <<'PY'
import json
from pathlib import Path
import platform
import sys
import tarfile
import zipfile
work, version, revision = Path(sys.argv[1]), sys.argv[2], sys.argv[3]
dist = work / "dist"
manifest = json.loads((dist / "release-manifest.json").read_text())
assert manifest["version"] == version and manifest["revision"] == revision
arch = {"x86_64": "amd64", "aarch64": "arm64"}.get(platform.machine())
if platform.system() != "Linux" or arch is None:
    raise SystemExit("archive installation acceptance requires Linux AMD64 or ARM64")
with tarfile.open(dist / manifest["platform_source"], "r:gz") as archive:
    archive.extractall(work, filter="data")
with zipfile.ZipFile(dist / f"launchpad-report-{version}-linux-{arch}.zip") as archive:
    reporter = work / "launchpad-report"
    reporter.write_bytes(archive.read("launchpad-report"))
    reporter.chmod(0o700)
PY
source="$work/launchpad-$version"
echo "== verified archive installation at revision $revision"
# Use the current runner's packaging harness only if the archive actually
# includes the new interface; otherwise fail, never silently rebuild a reporter.
test ! -e "$source/.git"
bash "$source/packaging/platform/scripts/smoke-test.sh" "$work/launchpad-report" "$version" "$revision"
echo 'PASS: verified source archive and distributed reporter installed and exercised'
