#!/usr/bin/env bash
# End-to-end packaging check against a DISPOSABLE stack.
#
#   ./packaging/platform/scripts/smoke-test.sh
#
# Builds the image, starts PostgreSQL 17 on a fresh volume, runs the bootstrap
# job, starts the API with a throwaway identity-provider stub (no internet, no
# real credentials), and asserts the security properties documented in the
# README. Everything uses a unique Compose project name and random secrets in a
# temporary directory; the stack and its volume are deleted on exit. It never
# reads production.env/local.env and never touches another Compose project.
# Needs docker (or podman with a docker CLI) with the compose plugin, curl, openssl.
set -euo pipefail
cd "$(dirname "$0")/.."

project="lp-smoke-$$"
work="$(mktemp -d)"
port=$((20000 + RANDOM % 30000))
compose=(docker compose -p "$project" --env-file "$work/smoke.env" -f compose.yaml -f compose.smoke.yaml)
pass=0
fail=0
results=()

cleanup() {
  "${compose[@]}" --profile bootstrap down -v --remove-orphans >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

check() { # check <description> <command...>
  local description="$1"
  shift
  if "$@" >/dev/null 2>&1; then
    results+=("PASS  $description")
    pass=$((pass + 1))
  else
    results+=("FAIL  $description")
    fail=$((fail + 1))
  fi
}
status() { curl -s -o /dev/null -w '%{http_code}' "$@"; }
expect_status() { [[ "$(status "${@:2}")" == "$1" ]]; }
mint() { "${compose[@]}" exec -T idp-stub /launchpad-helper get "http://127.0.0.1:9000/mint?sub=$1"; }

umask 077
cat >"$work/smoke.env" <<EOF
LAUNCHPAD_POSTGRES_PASSWORD=$(openssl rand -hex 32)
LAUNCHPAD_ORGANIZATION_ID=smoke
LAUNCHPAD_ORGANIZATION_SLUG=smoke
LAUNCHPAD_ORGANIZATION_NAME=Smoke Test
LAUNCHPAD_AUTH_PROVIDER=workos
WORKOS_CLIENT_ID=client_smoke
WORKOS_ISSUER=http://127.0.0.1:9000
WORKOS_JWKS_URL=http://127.0.0.1:9000/jwks
WORKOS_USERINFO_URL=http://127.0.0.1:9000/userinfo
WORKOS_REDIRECT_URI=http://127.0.0.1:$port/auth/callback
WORKOS_LOGOUT_REDIRECT_URI=http://127.0.0.1:$port/
WORKOS_COOKIE_PASSWORD=$(openssl rand -hex 32)
LAUNCHPAD_BROWSER_ORIGIN=http://127.0.0.1:$port
LAUNCHPAD_COOKIE_SECURE=false
LAUNCHPAD_PUBLISH_ADDR=127.0.0.1
LAUNCHPAD_PUBLISH_PORT=$port
LAUNCHPAD_BOOTSTRAP_SUBJECT=smoke-admin
# Present only to prove the packaging ignores it (worker must stay disabled).
LAUNCHPAD_WORKER_TOKEN=$(openssl rand -hex 32)
EOF

echo "== build and start (project $project, port $port)"
"${compose[@]}" build
"${compose[@]}" up -d --wait postgres
"${compose[@]}" --profile bootstrap run --rm bootstrap
"${compose[@]}" up -d --wait
base="http://127.0.0.1:$port"

echo "== runtime behavior"
check "GET /health returns 200 through the published port" expect_status 200 "$base/health"
check "console assets are served" expect_status 200 "$base/console/"
check "unauthenticated /v1/users is rejected (401)" expect_status 401 "$base/v1/users"
admin_token="$(mint smoke-admin)"
check "bootstrapped administrator token is accepted" expect_status 200 -H "Authorization: Bearer $admin_token" "$base/v1/users"
stranger_token="$(mint someone-else)"
check "validly signed token for an unknown subject is rejected (401)" expect_status 401 -H "Authorization: Bearer $stranger_token" "$base/v1/users"
check "a garbage bearer token is rejected (401)" expect_status 401 -H "Authorization: Bearer not.a.jwt" "$base/v1/users"
check "worker endpoints are disabled even though the env file set a token" \
  bash -c '[[ "$(curl -s -o /dev/null -w "%{http_code}" -X POST -H "Authorization: Bearer $1" "$2/internal/v1/jobs/claim")" == 404 ]]' _ "$(grep ^LAUNCHPAD_WORKER_TOKEN "$work/smoke.env" | cut -d= -f2)" "$base"

echo "== isolation and hardening"
check "PostgreSQL publishes no host port" bash -c '[[ "$(docker inspect -f "{{json .HostConfig.PortBindings}}" "$("${@}" ps -q postgres)")" =~ ^(null|\{\})$ ]]' _ "${compose[@]}"
check "platform runs as UID 65532" bash -c '[[ "$(docker inspect -f "{{.Config.User}}" "$("${@}" ps -q platform)")" == 65532:65532 ]]' _ "${compose[@]}"
check "platform root filesystem is read-only" bash -c '[[ "$(docker inspect -f "{{.HostConfig.ReadonlyRootfs}}" "$("${@}" ps -q platform)")" == true ]]' _ "${compose[@]}"
# Docker reports CapDrop=[ALL]; Podman expands it to the individual capabilities.
check "platform adds no capabilities and drops the default set" bash -c 'out="$(docker inspect -f "{{.HostConfig.CapDrop}}|{{.HostConfig.CapAdd}}" "$("${@}" ps -q platform)")"; [[ "$out" == "[ALL]|[]" || ( "$out" == *CAP_SETUID* && "$out" == *"|[]" ) ]]' _ "${compose[@]}"
check "no container mounts the container-engine socket" bash -c '! docker inspect "$("${@}" ps -q)" 2>/dev/null | grep -Eq "docker.sock|podman.sock"' _ "${compose[@]}"
check "no container is privileged" bash -c '! docker inspect -f "{{.HostConfig.Privileged}}" $("${@}" ps -q) | grep -q true' _ "${compose[@]}"
check "platform logs show a loopback-only listener" bash -c '"${@}" logs platform 2>&1 | grep -q "listening at http://127.0.0.1:8766"' _ "${compose[@]}"

echo "== backup and restore"
dump="$work/smoke.dump"
LAUNCHPAD_COMPOSE="${compose[*]}" ./scripts/backup.sh "$dump"
"${compose[@]}" exec -T postgres psql -U launchpad -d launchpad -q -c "CREATE TABLE restore_marker(x int)"
LAUNCHPAD_COMPOSE="${compose[*]}" ./scripts/restore.sh "$dump" --yes
# idp-stub (test only) shares edge's network namespace, which was recreated.
"${compose[@]}" restart idp-stub >/dev/null
check "restore removed data created after the backup" bash -c '! "${@}" exec -T postgres psql -U launchpad -d launchpad -Atc "SELECT to_regclass('"'"'restore_marker'"'"')" | grep -q restore_marker' _ "${compose[@]}"
check "administrator still authenticates after restore" expect_status 200 -H "Authorization: Bearer $(mint smoke-admin)" "$base/v1/users"

echo "== restart persistence"
"${compose[@]}" restart platform >/dev/null
"${compose[@]}" up -d --wait >/dev/null
check "API healthy after restart with existing database (migrations idempotent)" expect_status 200 "$base/health"

echo "== results"
printf '%s\n' "${results[@]}"
echo "== $pass passed, $fail failed"
[[ "$fail" -eq 0 ]]
