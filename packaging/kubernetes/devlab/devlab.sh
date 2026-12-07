#!/usr/bin/env bash
# Inner development loop for a LOCAL k3d/k3s test cluster: build this checkout, load the image into the cluster's nodes,
# roll the existing Launchpad deployment and run read-only checks. Not for production or shared clusters.
#
#   devlab.sh deploy [--restart]   build + load + roll out the checkout you are standing in (or $LAUNCHPAD_REPO)
#   devlab.sh verify               read-only checks through the cluster's ingress
#   devlab.sh status               pods, image in use, recent platform log
#
# It targets exactly one kube context and namespace (default k3d-devlab / launchpad), refuses anything else you did not
# name, never reads or prints Secrets, never runs bootstrap, and never pushes an image. The first installation
# (namespace, PostgreSQL, identity provider, Secrets, bootstrap) is NOT done here; follow the operator guide for that.
# See README.md in this directory for the settings below.
set -euo pipefail

CTX="${DEVLAB_CONTEXT:-k3d-devlab}"
NS="${DEVLAB_NAMESPACE:-launchpad}"
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

WORK_DIR=""
cleanup() { if [[ -n "$WORK_DIR" ]]; then rm -rf -- "$WORK_DIR"; fi; }
trap cleanup EXIT

kn() { kubectl --context "$CTX" -n "$NS" "$@"; }
die() { echo "devlab: $*" >&2; exit 1; }

guard() {
  case "$CTX" in
    k3d-*|kind-*) ;;
    *) die "refusing context '$CTX': devlab.sh only works on a local k3d or kind cluster (set DEVLAB_CONTEXT=k3d-<name> or kind-<name>)" ;;
  esac
  local contexts
  contexts="$(kubectl config get-contexts -o name)"
  grep -Fxq "$CTX" <<<"$contexts" || die "kube context $CTX not found"
  kn get deployment launchpad >/dev/null 2>&1 || die "deployment launchpad not found in $CTX/$NS (the first installation is not handled here)"
}

repo_root() {
  local root="${LAUNCHPAD_REPO:-$PWD}"
  root="$(git -C "$root" rev-parse --show-toplevel 2>/dev/null)" || die "run from inside the launchpad checkout, or set LAUNCHPAD_REPO"
  [[ -f "$root/packaging/platform/Dockerfile" && -d "$root/packaging/kubernetes/base" ]] || die "$root does not look like the launchpad repository"
  printf '%s' "$root"
}

# Short revision, plus a short hash of uncommitted tracked changes so a dirty tree gets its own tag.
image_tag() {
  local root=$1 rev dirty=""
  rev="$(git -C "$root" rev-parse --short=12 HEAD)"
  if ! git -C "$root" diff --quiet HEAD; then
    dirty="-dirty-$(git -C "$root" diff HEAD | sha256sum | cut -c1-8)"
  fi
  printf '%s%s' "$rev" "$dirty"
}

cmd_deploy() {
  local restart=false
  [[ "${1:-}" == "--restart" ]] && restart=true
  guard
  local engine=""
  for candidate in podman docker; do
    if command -v "$candidate" >/dev/null 2>&1; then engine="$candidate"; break; fi
  done
  [[ -n "$engine" ]] || die "missing a container engine (podman or docker)"
  for tool in git k3d kubectl curl sha256sum; do command -v "$tool" >/dev/null 2>&1 || die "missing tool: $tool"; done
  local root tag full work
  root="$(repo_root)"; tag="$(image_tag "$root")"
  full="$(git -C "$root" rev-parse HEAD)"
  work="$(mktemp -d)"; WORK_DIR="$work"
  # The Dockerfile only accepts version "dev" or vX.Y.Z and a 40-hex or "unknown" revision. A dirty tree is not any one
  # commit, so it is recorded as unknown rather than claiming a hash it does not match.
  [[ "$tag" == *-dirty-* ]] && full=unknown
  echo "== repo   $root"
  echo "== image  launchpad-platform:$tag"

  echo "== build ($engine)"
  "$engine" build -q -f "$root/packaging/platform/Dockerfile" --target platform \
    --build-arg LAUNCHPAD_VERSION=dev --build-arg LAUNCHPAD_REVISION="$full" \
    -t "docker.io/library/launchpad-platform:$tag" "$root" >/dev/null
  "$engine" save -o "$work/image.tar" "docker.io/library/launchpad-platform:$tag" >/dev/null 2>&1

  echo "== load into the $CTX nodes"
  # DEVLAB_ENGINE_SOCKET: the socket of the engine that RUNS the cluster nodes, when it differs from the build engine
  # (for example rootless podman builds, rootful podman runs k3d: unix:///run/podman/podman.sock).
  DOCKER_HOST="${DEVLAB_ENGINE_SOCKET:-${DOCKER_HOST:-}}" k3d image import -c "${CTX#k3d-}" "$work/image.tar" 2>&1 | grep -E "Successfully|ERRO" || true

  echo "== render and apply"
  mkdir -p "$work/pk" "$work/overlay"
  cp -R "$root/packaging/kubernetes/base" "$work/pk/base"
  sed "s#__TAG__#$tag#" "${DEVLAB_OVERLAY:-$HERE/overlay}/kustomization.yaml" > "$work/overlay/kustomization.yaml"
  kn apply --dry-run=server -k "$work/overlay" >/dev/null
  kn apply -k "$work/overlay" >/dev/null
  if $restart; then kn rollout restart deployment/launchpad >/dev/null; fi
  kn rollout status deployment/launchpad --timeout=240s
  cmd_verify
}

cmd_verify() {
  guard
  local host idp idp_host ca=() ok=true code want p loc
  host="${DEVLAB_HOST:-$(kn get ingress launchpad -o jsonpath='{.spec.rules[0].host}' 2>/dev/null || true)}"
  [[ -n "$host" ]] || die "no ingress host found; create the Ingress or set DEVLAB_HOST"
  idp="$(kn get configmap launchpad-config -o jsonpath='{.data.LAUNCHPAD_OIDC_ISSUER}' 2>/dev/null || true)"
  if [[ -n "${DEVLAB_CA:-}" ]]; then ca=(--cacert "$DEVLAB_CA"); fi
  echo "== through the ingress at https://$host (certificate verified${DEVLAB_CA:+ against $DEVLAB_CA}; there is no -k)"
  for p in /health /ready /console/ /metrics; do
    code="$(curl -s -o /dev/null -w '%{http_code}' ${ca[@]+"${ca[@]}"} "https://$host$p" || true)"
    want=200; [[ $p == /metrics ]] && want=404
    if [[ "$code" == "$want" ]]; then printf '  %-10s %s ok\n' "$p" "$code"; else printf '  %-10s %s EXPECTED %s\n' "$p" "$code" "$want"; ok=false; fi
  done
  if [[ -n "$idp" ]]; then
    idp_host="${idp#https://}"; idp_host="${idp_host%%/*}"
    loc="$(curl -s -o /dev/null -w '%{redirect_url}' ${ca[@]+"${ca[@]}"} "https://$host/auth/login?return_to=%2Fconsole%2F" || true)"
    if [[ "$loc" == "https://$idp_host/"* && "$loc" == *code_challenge_method=S256* ]]; then
      echo "  /auth/login redirects to the identity provider with PKCE S256   ok"
    else
      echo "  /auth/login did not redirect to the identity provider with PKCE S256   FAILED"; ok=false
    fi
  fi
  echo "  running: $(kn get deployment launchpad -o jsonpath='{.spec.template.spec.containers[?(@.name=="platform")].image}')   $(kn exec deployment/launchpad -c platform -- /launchpad-platform version 2>/dev/null | cut -c1-120)"
  if $ok; then echo "== devlab OK (sign in at https://$host/console/)"; else echo "== devlab verify FAILED (try: devlab.sh status)"; return 1; fi
}

cmd_status() {
  guard
  kn get pods -o wide
  echo; echo "image: $(kn get deployment launchpad -o jsonpath='{.spec.template.spec.containers[?(@.name=="platform")].image}')"
  echo; echo "recent platform log (error text is deliberately hidden by the platform):"
  kn logs deployment/launchpad -c platform --tail=8 2>&1 | cut -c1-200
}

case "${1:-}" in
  deploy) shift; cmd_deploy "$@" ;;
  verify) cmd_verify ;;
  status) cmd_status ;;
  *) sed -n '2,12p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; exit 64 ;;
esac
