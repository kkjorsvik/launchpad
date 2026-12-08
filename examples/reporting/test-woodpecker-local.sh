#!/usr/bin/env bash
# Optional native Woodpecker CLI fixture. Only public image pulls and a
# network-disabled local container; no server, agent, CI token or live API.
set -euo pipefail
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
if [[ -n ${CONTAINER_HOST:-} || -n ${CONTAINER_CONNECTION:-} ]]; then
  printf 'Local Podman only; unset remote container configuration first.\n' >&2
  exit 1
fi
fixture=$(mktemp -d)
trap 'rm -rf -- "$fixture"' EXIT
# Image runs as a non-root UID. This directory contains only synthetic metadata.
chmod 755 "$fixture"
mkdir "$fixture/ci"
cp "$root/examples/reporting/woodpecker-target.json" "$fixture/ci/"
cp "$root/examples/reporting/woodpecker.yml" "$fixture/template.yml"
(cd "$root/platform" && CGO_ENABLED=0 GOOS=linux go build -o "$fixture/launchpad-report" ./cmd/launchpad-report)
cat > "$fixture/workflow.yml" <<'YAML'
steps:
  - name: prepare-test
    image: sh
    commands:
      # CLI v3.20.0 local execution did not populate CI_REPO with --repo;
      # the actual server's documented runtime metadata includes it.
      - export CI_REPO=owner/site
      - /fixture/launchpad-report prepare woodpecker --target /fixture/ci/woodpecker-target.json --output /tmp/prepared --digest sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
      - grep -q '"repository":"owner/site"' /tmp/prepared/header.json
      - grep -q '"number":"123"' /tmp/prepared/header.json
      - grep -q '"url":"https://ci.example.test/repos/7/pipeline/123"' /tmp/prepared/header.json
      - grep -q '"source_commit":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"' /tmp/prepared/release.json
    when:
      - event: push
        branch: main
YAML
image=docker.io/woodpeckerci/woodpecker-cli:v3.20.0-alpine
podman pull "$image"
podman run --rm --network none -v "$fixture:/fixture:ro" "$image" lint --strict /fixture/template.yml
podman run --rm --network none -v "$fixture:/fixture:ro" "$image" exec \
  --local --repo-path /fixture --backend-engine local --timeout 30s \
  --repo owner/site --repo-id 7 --pipeline-number 123 \
  --commit-sha bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb \
  --system-host ci.example.test --system-url https://ci.example.test \
  --pipeline-event push --commit-branch main /fixture/workflow.yml
