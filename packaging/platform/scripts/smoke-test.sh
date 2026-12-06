#!/usr/bin/env bash
# End-to-end packaging check against a DISPOSABLE stack.
#
#   ./packaging/platform/scripts/smoke-test.sh
#
# Builds the image, starts PostgreSQL 17 on a fresh volume, runs the bootstrap
# job, starts the API with a throwaway identity-provider stub (no internet, no
# real credentials), and asserts the properties documented in the README,
# including backup/restore and restore rollback. Everything uses a unique
# Compose project name, a random free loopback port, and random secrets in a
# private temporary directory. The stack, its volume and network, the image
# built for the build-context check, and the temporary files are removed on
# exit, and leftovers are reported as a failure. It never reads production.env
# or local.env and never touches another Compose project.
#
# Needs: docker (Docker Engine or Podman's docker-compatible CLI) with the
# compose plugin, curl, openssl.
#
# Assertion style: every check is a function that returns non-zero on ANY
# failure, including a failed engine inspection. Inspection output is captured
# with "|| return 1" before it is compared, so an inspection that errors cannot
# turn a negative assertion ("no X") into a pass.
set -euo pipefail
cd "$(dirname "$0")/.."
repo="$(cd ../.. && pwd)"
# Optional verified native reporter and manifest metadata from the archive
# acceptance runner. Default remains the self-contained checkout smoke.
archive_reporter=""
smoke_version=v0.1.0
smoke_revision=0123456789abcdef0123456789abcdef01234567
if (( $# != 0 )); then
  [[ $# == 3 && -x "$1" && "$1" == /* && "$2" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ && "$3" =~ ^[a-f0-9]{40}$ ]] || {
    echo "usage: $0 [absolute-reporter-path version revision]" >&2; exit 64;
  }
  archive_reporter="$1"
  smoke_version="$2"
  smoke_revision="$3"
fi

project="lp-smoke-$(date +%s)-$$"
# Compose gives an exported shell variable precedence over --env-file.
# Never inherit real Launchpad/WorkOS configuration from a caller.
while IFS= read -r key; do
  case "$key" in LAUNCHPAD_*|WORKOS_*) unset "$key" ;; esac
done < <(compgen -e)
export LAUNCHPAD_IMAGE="lp-smoke-platform:$project"
export LAUNCHPAD_SMOKE_IDP_IMAGE="lp-smoke-idp:$project"

work="$(mktemp -d)" # mode 0700 from mktemp; also holds the generated secrets
chmod 700 "$work"
umask 077
log="$work/engine.log"
: >"$log"
results=()
pass=0
fail=0
decoys=("$repo/platform/.env.smoke-decoy" "$repo/platform/smoke-decoy.pem" "$repo/platform/smoke_decoy_test.go")
ctx_image="lp-smoke-ctx:$project"
cleanup_failed=0

compose=(docker compose -p "$project" --env-file "$work/smoke.env" -f compose.yaml -f compose.smoke.yaml)

die() { echo "smoke-test: $*" >&2; exit 1; }

leftovers() { # print any engine object still labelled with this project
  docker ps -aq --filter "label=com.docker.compose.project=$project"
  docker volume ls -q --filter "label=com.docker.compose.project=$project"
  docker network ls -q --filter "label=com.docker.compose.project=$project"
}

finish() {
  local rc=$?
  trap - EXIT
  rm -f "${decoys[@]}"
  "${compose[@]}" --profile bootstrap down -v --remove-orphans >>"$log" 2>&1 || true
  # Remove only the uniquely tagged images owned by this smoke run.
  local image
  for image in "$ctx_image" "$LAUNCHPAD_IMAGE" "$LAUNCHPAD_SMOKE_IDP_IMAGE"; do
    if docker image inspect "$image" >>"$log" 2>&1; then
      docker rmi "$image" >>"$log" 2>&1 || cleanup_failed=1
    fi
  done
  local left
  left="$(leftovers 2>>"$log" || echo UNKNOWN)"
  if [[ -n "$left" ]]; then
    echo "FAIL  cleanup left engine objects behind: $left" >&2
    cleanup_failed=1
  fi
  if ((${#results[@]})); then
    echo "== results"
    printf '%s\n' "${results[@]}"
  fi
  if ((rc != 0 || fail != 0 || cleanup_failed != 0)); then
    echo "== last engine output" >&2
    tail -n 60 "$log" >&2 || true
    rc=1
  fi
  rm -rf "$work"
  echo "== $pass passed, $fail failed$([[ $cleanup_failed == 1 ]] && echo ', cleanup failed')"
  exit "$rc"
}
trap finish EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

check() { # check <description> <function> [args...]
  local description="$1"
  shift
  local output rc=0
  output="$("$@" 2>&1)" || rc=$?
  printf '%s\n' "$output" >>"$log"
  if ((rc == 0)); then
    results+=("PASS  $description")
    pass=$((pass + 1))
  else
    results+=("FAIL  $description (exit $rc)")
    [[ -z "$output" ]] || results+=("$(tail -n 8 <<<"$output" | sed 's/^/        | /')")
    fail=$((fail + 1))
  fi
}

# ---- engine helpers ----------------------------------------------------------
engine_kind() { if docker version 2>/dev/null | grep -qi podman; then echo podman; else echo docker; fi; }
cid() { # container ID of a running service; fails unless exactly one
  local id
  id="$("${compose[@]}" ps -q "$1")" || return 1
  [[ -n "$id" && "$id" != *$'\n'* ]] || return 1
  printf '%s\n' "$id"
}
all_cids() { # every container of the project; fails if none
  local ids
  ids="$("${compose[@]}" ps -aq)" || return 1
  [[ -n "$ids" ]] || return 1
  printf '%s\n' "$ids"
}
field() { # field <service> <go-template>
  local id
  id="$(cid "$1")" || return 1
  docker inspect -f "$2" "$id"
}
norm_caps() { tr -d '[]' | tr ' ' '\n' | sed 's/^CAP_//' | grep -v '^$' | sort | tr '\n' ' ' | sed 's/ $//'; }

# ---- HTTP helpers ------------------------------------------------------------
status() { curl -s -o /dev/null -w '%{http_code}' --max-time 10 "$@" || true; }
expect_status() { [[ "$(status "${@:2}")" == "$1" ]]; }
mint() { # mint a token for a subject; abort the whole run if it is not JWT-shaped
  local token
  token="$("${compose[@]}" exec -T idp-stub /launchpad-helper get "http://127.0.0.1:9000/mint?sub=$1")" || die "could not mint token for $1"
  [[ "$token" =~ ^[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+$ ]] || die "minted token for $1 is malformed"
  printf '%s' "$token"
}
psql_live() { "${compose[@]}" exec -T postgres psql -U launchpad -d launchpad -v ON_ERROR_STOP=1 -qAt -c "$1"; }
psql_admin() { "${compose[@]}" exec -T postgres psql -U launchpad -d postgres -v ON_ERROR_STOP=1 -qAt -c "$1"; }
file_mode() { stat -c %a "$1" 2>/dev/null || stat -f %Lp "$1"; }

# ---- assertions ---------------------------------------------------------------
a_user_config() { local v; v="$(field "$1" '{{.Config.User}}')" || return 1; [[ "$v" == 65532:65532 ]]; }
a_runtime_uid() { local v; v="$("${compose[@]}" exec -T "$1" /launchpad-helper uid)" || return 1; [[ "$v" == 65532 ]]; }
a_readonly_rootfs() { local v; v="$(field "$1" '{{.HostConfig.ReadonlyRootfs}}')" || return 1; [[ "$v" == true ]]; }
a_no_new_privileges() { local v; v="$(field "$1" '{{.HostConfig.SecurityOpt}}')" || return 1; [[ "$v" == *no-new-privileges* ]]; }
granted_caps() { # capabilities the container actually holds, normalized (no CAP_ prefix, sorted)
  local v
  if [[ "$(engine_kind)" == docker ]]; then
    # Docker records the request: require drop=[ALL]; what remains is CapAdd.
    v="$(field "$1" '{{.HostConfig.CapDrop}}')" || return 1
    [[ "$v" == "[ALL]" ]] || { echo "CapDrop is $v, expected [ALL]" >&2; return 1; }
    v="$(field "$1" '{{.HostConfig.CapAdd}}')" || return 1
  else
    # Podman expands drop=ALL and does not record CapAdd; its effective set is authoritative.
    v="$(field "$1" '{{.EffectiveCaps}}')" || return 1
  fi
  v="${v//<no value>/}"
  norm_caps <<<"$v" || true
}
a_caps_dropped() { local c; c="$(granted_caps "$1")" || return 1; [[ -z "$c" ]]; }
a_postgres_caps() {
  local c
  c="$(granted_caps postgres)" || return 1
  [[ "$c" == "CHOWN DAC_OVERRIDE FOWNER SETGID SETUID" ]]
}
a_none_privileged() {
  local ids out n
  ids="$(all_cids)" || return 1
  # shellcheck disable=SC2086
  out="$(docker inspect -f '{{.HostConfig.Privileged}}' $ids)" || return 1
  n="$(wc -l <<<"$ids")"
  [[ "$(wc -l <<<"$out")" -eq "$n" ]] && ! grep -qv '^false$' <<<"$out"
}
a_no_engine_socket_or_bind_mounts() {
  local ids out
  ids="$(all_cids)" || return 1
  # shellcheck disable=SC2086
  out="$(docker inspect -f '{{range .Mounts}}{{.Type}}:{{.Source}}{{"\n"}}{{end}}{{range .HostConfig.Binds}}{{.}}{{"\n"}}{{end}}' $ids)" || return 1
  ! grep -Eq 'bind:|\.sock' <<<"$out"
}
a_worker_token_absent_from_env() {
  local env
  env="$(field platform '{{range .Config.Env}}{{println .}}{{end}}')" || return 1
  grep -q '^LAUNCHPAD_LISTEN_ADDR=127.0.0.1:8766$' <<<"$env" && ! grep -q 'WORKER' <<<"$env"
}
a_worker_routes_absent() {
  local token="$1"
  [[ "$(status -X POST -H "Authorization: Bearer $token" "$base/internal/v1/jobs/claim")" == 404 ]]
}
a_postgres_unpublished() {
  local ports
  ports="$(field postgres '{{json .NetworkSettings.Ports}}')" || return 1
  # Exposed-but-unpublished ports appear as "5432/tcp":null.
  ! grep -Eq '"HostPort":"[0-9]+"' <<<"$ports" && [[ -n "$ports" ]]
}
a_only_published_port_is_loopback() {
  local ports
  ports="$(field edge '{{json .NetworkSettings.Ports}}')" || return 1
  grep -q "\"HostIp\":\"127.0.0.1\",\"HostPort\":\"$port\"" <<<"$ports"
}
a_backend_network_internal() {
  local internal
  internal="$(docker network inspect -f '{{.Internal}}' "${project}_backend")" || return 1
  [[ "$internal" == true ]]
}
a_postgres_only_on_backend() {
  local nets
  nets="$(field postgres '{{range $name, $_ := .NetworkSettings.Networks}}{{$name}} {{end}}')" || return 1
  [[ "$nets" == "${project}_backend " ]]
}
a_postgres_cannot_reach_internet() {
  local rc=0
  "${compose[@]}" exec -T postgres which wget >/dev/null || return 1 # the probe tool must exist
  "${compose[@]}" exec -T postgres wget -q -T 4 --spider http://1.1.1.1/ >/dev/null 2>&1 || rc=$?
  [[ "$rc" -eq 1 ]] # 1 = network failure; 126/127/0 would mean the probe itself is invalid or egress exists
}
a_migrations_current() {
  local files latest count rows
  files=("$repo"/platform/storage/postgres/migrations/*.sql)
  [[ -e "${files[0]}" ]] || return 1
  count="${#files[@]}"
  latest="$(basename "${files[$((count - 1))]}")" # glob order is lexical: the last file is the newest
  latest="$((10#${latest%%_*}))"
  [[ "$latest" -ge 11 ]] || return 1 # the suite must cover migration 000011
  rows="$(psql_live "SELECT count(*) || ' ' || max(version) FROM schema_migrations")" || return 1
  [[ "$rows" == "$count $latest" ]]
}
a_build_context_is_clean() {
  local out
  : >"$repo/platform/.env.smoke-decoy"
  : >"$repo/platform/smoke-decoy.pem"
  printf 'package main\n' >"$repo/platform/smoke_decoy_test.go"
  docker build -q -f "$PWD/Dockerfile" --target build -t "$ctx_image" ../.. >/dev/null || return 1
  docker run --rm --entrypoint sh "$ctx_image" -c 'test -f /src/platform/go.mod' || return 1 # positive control
  out="$(docker run --rm --entrypoint sh "$ctx_image" -c 'find /src \( -name ".env*" -o -name "*.pem" -o -name "*_test.go" \) -print')" || return 1
  rm -f "${decoys[@]}"
  [[ -z "$out" ]]
}
a_file_private() { [[ "$(file_mode "$1")" == 600 ]]; }
a_dir_has_only() { # a_dir_has_only <dir> <file>...  (no stray temp files)
  local dir="$1" listing expected
  shift
  listing="$(ls -A "$dir" | sort)"
  expected="$(printf '%s\n' "$@" | sort)"
  [[ "$listing" == "$expected" ]]
}
a_marker_present() { [[ "$(psql_live "SELECT coalesce(to_regclass('restore_marker')::text,'none')")" == restore_marker ]]; }
a_marker_absent() { [[ "$(psql_live "SELECT coalesce(to_regclass('restore_marker')::text,'none')")" == none ]]; }
a_db_exists_like() { [[ -n "$(psql_admin "SELECT datname FROM pg_database WHERE datname LIKE '$1'")" ]]; }
a_refuses() { # a_refuses <message-pattern> <command...>: must exit non-zero AND say why
  local pattern="$1" out rc=0
  shift
  out="$("$@" 2>&1)" || rc=$?
  printf '%s\n' "$out"
  [[ "$rc" -ne 0 ]] && grep -q -- "$pattern" <<<"$out"
}

# ---- generate disposable configuration ---------------------------------------
free_port() {
  local candidate
  for _ in $(seq 1 50); do
    candidate=$((20000 + RANDOM % 30000))
    if ! (exec 3<>"/dev/tcp/127.0.0.1/$candidate") 2>/dev/null; then
      echo "$candidate"
      return 0
    fi
  done
  return 1
}
port="$(free_port)" || die "no free port found"
base="http://127.0.0.1:$port"
worker_token="$(openssl rand -hex 32)"
# Version labels and linker values are synthetic, not a real release/tag.
export LAUNCHPAD_VERSION="$smoke_version" LAUNCHPAD_REVISION="$smoke_revision"

cat >"$work/smoke.env" <<EOF
LAUNCHPAD_POSTGRES_PASSWORD=$(openssl rand -hex 32)
LAUNCHPAD_VERSION=$smoke_version
LAUNCHPAD_REVISION=$smoke_revision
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
LAUNCHPAD_WORKER_TOKEN=$worker_token
EOF

echo "== engine: $(engine_kind) ($(docker version --format '{{.Server.Version}}' 2>/dev/null || echo unknown)); project $project; port $port"
check "temporary env file is private (0600)" a_file_private "$work/smoke.env"
check "temporary directory is private (0700)" bash -c '[[ "$(stat -c %a "$1" 2>/dev/null || stat -f %Lp "$1")" == 700 ]]' _ "$work"
check "build context excludes env files, keys and tests" a_build_context_is_clean

echo "== build and start"
"${compose[@]}" build >>"$log" 2>&1
"${compose[@]}" up -d --wait postgres >>"$log" 2>&1
"${compose[@]}" --profile bootstrap run --rm bootstrap >>"$log" 2>&1
"${compose[@]}" up -d --wait >>"$log" 2>&1

echo "== runtime behavior"
check "GET /health returns 200 through the published port" expect_status 200 "$base/health"
a_ready_exact() {
  local data
  data="$(curl -fsS --max-time 3 "$base/ready")" || return 1
  [[ "$data" == '{"ready":true}' ]]
}
check "GET /ready reports database readiness" a_ready_exact
check "metrics not exposed on the API port" expect_status 404 "$base/metrics"
a_metrics_local() {
  local data
  data="$("${compose[@]}" exec -T platform /launchpad-helper get http://127.0.0.1:8767/metrics)" || return 1
  grep -q '^launchpad_ready 1$' <<<"$data" && grep -q '^launchpad_db_connections{state="max"} 8$' <<<"$data"
}
check "metrics available inside the platform namespace" a_metrics_local

check "console assets are served" expect_status 200 "$base/console/"
check "unauthenticated /v1/users is rejected (401)" expect_status 401 "$base/v1/users"
admin_token="$(mint smoke-admin)"
stranger_token="$(mint someone-else)" # both minted before use: a failed mint aborts the run
check "bootstrapped administrator token is accepted" expect_status 200 -H "Authorization: Bearer $admin_token" "$base/v1/users"
check "validly signed token for an unknown subject is rejected (401)" expect_status 401 -H "Authorization: Bearer $stranger_token" "$base/v1/users"
check "a garbage bearer token is rejected (401)" expect_status 401 -H "Authorization: Bearer not.a.jwt" "$base/v1/users"
check "worker endpoints are absent although the env file set a token" a_worker_routes_absent "$worker_token"
check "worker token is not passed into the platform container" a_worker_token_absent_from_env
check "all migrations applied, including 000011 (ledger matches files)" a_migrations_current
a_version_metadata() {
  local metadata label
  metadata="$("${compose[@]}" exec -T platform /launchpad-platform version)" || return 1
  label="$(field platform '{{index .Config.Labels "org.opencontainers.image.version"}} {{index .Config.Labels "org.opencontainers.image.revision"}}')" || return 1
  [[ "$label" == "$smoke_version $smoke_revision" ]] || return 1
  python3 -c 'import json,sys; x=json.load(sys.stdin); assert x["version"] == sys.argv[1] and x["revision"] == sys.argv[2]' "$smoke_version" "$smoke_revision" <<<"$metadata"
}
check "platform version command and image labels agree" a_version_metadata

a_reporting_evaluation() {
  if [[ -n "$archive_reporter" ]]; then
    cp -- "$archive_reporter" "$work/launchpad-report" || return 1
  else
    (cd "$repo/platform" && CGO_ENABLED=0 go build -trimpath -buildvcs=false     -ldflags="-X github.com/kkjorsvik/launchpad/platform/version.Version=$smoke_version -X github.com/kkjorsvik/launchpad/platform/version.Revision=$smoke_revision"     -o "$work/launchpad-report" ./cmd/launchpad-report) || return 1
  fi
  "$work/launchpad-report" version | python3 -c 'import json,sys; x=json.load(sys.stdin); assert x["version"] == sys.argv[1] and x["revision"] == sys.argv[2]' "$smoke_version" "$smoke_revision" || return 1
  LAUNCHPAD_SMOKE_ADMIN_TOKEN="$admin_token" python3 scripts/reporting-evaluation.py --url "$base" --reporter "$work/launchpad-report"
}
check "machine release and synthetic reports through packaged API" a_reporting_evaluation
a_reporting_metrics() {
  local data
  data="$("${compose[@]}" exec -T platform /launchpad-helper get http://127.0.0.1:8767/metrics)" || return 1
  grep -Eq '^launchpad_http_requests_total\{route="machine_release_registration",status="201"\} [1-9][0-9]*$' <<<"$data" &&
  grep -Eq '^launchpad_http_requests_total\{route="observation_reporting",status="201"\} [1-9][0-9]*$' <<<"$data" &&
  grep -Eq '^launchpad_http_requests_total\{route="observation_reporting",status="200"\} [1-9][0-9]*$' <<<"$data"
}
check "reporting metrics count creation and replay responses" a_reporting_metrics
a_safe_access_log() {
  local headers id logs marker
  # Generate a fresh non-secret canary rather than embedding a bearer-shaped
  # constant in the test source.
  marker="synthetic-request-$(openssl rand -hex 8)"
  headers="$(curl -sS --max-time 3 -D - -o /dev/null -H "X-Request-ID: $marker" -H "Authorization: Bearer $marker" "$base/v1/users?private=$marker")" || return 1
  id="$(awk 'tolower($1)=="x-request-id:" {gsub("\r","",$2);print $2}' <<<"$headers")"
  [[ "$id" =~ ^[a-f0-9]{32}$ ]] || return 1
  logs="$("${compose[@]}" logs --no-color platform 2>&1)" || return 1
  grep -q "\"request_id\":\"$id\"" <<<"$logs" && ! grep -Fq "$marker" <<<"$logs"
}
check "structured request correlation does not leak request data" a_safe_access_log

echo "== runtime database outage and recovery"
platform_before="$(cid platform)" || die "platform container missing"
"${compose[@]}" stop postgres >>"$log" 2>&1
a_unready_exact() {
  local data
  data="$(curl -sS --max-time 3 -w '%{http_code}' "$base/ready")" || return 1
  [[ "$data" == $'{"ready":false}\n503' ]]
}
check "database unavailable: readiness returns sanitized 503" a_unready_exact
check "database unavailable: liveness remains 200" expect_status 200 "$base/health"
"${compose[@]}" up -d --wait postgres >>"$log" 2>&1
a_readiness_recovered() {
  local attempt
  for ((attempt=0; attempt<20; attempt++)); do
    if a_ready_exact; then [[ "$(cid platform)" == "$platform_before" ]]; return; fi
    sleep 1
  done
  return 1
}
check "database recovery: readiness returns without API restart" a_readiness_recovered
check "database recovery: authorized human reads work" expect_status 200 -H "Authorization: Bearer $admin_token" "$base/v1/users"



echo "== isolation and hardening"
for svc in platform edge; do
  check "$svc image config user is 65532:65532" a_user_config "$svc"
  check "$svc process runs as UID 65532" a_runtime_uid "$svc"
  check "$svc root filesystem is read-only" a_readonly_rootfs "$svc"
  check "$svc has no-new-privileges" a_no_new_privileges "$svc"
  check "$svc drops all capabilities and adds none" a_caps_dropped "$svc"
done
check "postgres has no-new-privileges" a_no_new_privileges postgres
check "postgres capability set is exactly the entrypoint minimum" a_postgres_caps
check "no container is privileged" a_none_privileged
check "no engine socket or host bind mount in any container" a_no_engine_socket_or_bind_mounts
check "PostgreSQL publishes no host port" a_postgres_unpublished
check "the only published port is on host loopback" a_only_published_port_is_loopback
check "backend network is internal" a_backend_network_internal
check "postgres is attached only to the backend network" a_postgres_only_on_backend
check "postgres cannot reach the internet" a_postgres_cannot_reach_internet
a_listener_log() {
  local output
  output="$("${compose[@]}" logs platform 2>&1)" || return 1
  grep -q '"api_address":"127.0.0.1:8766"' <<<"$output"
}
check "platform logs show a loopback-only listener" a_listener_log

echo "== backup and restore"
backups="$work/backups"
mkdir -m 700 "$backups"
export LAUNCHPAD_COMPOSE="${compose[*]}"
users_before="$(curl -s --max-time 10 -H "Authorization: Bearer $admin_token" "$base/v1/users")"
[[ "$users_before" == *'"organization_role":"admin"'* ]] || die "could not read the administrator list before backup"
# Compare independently persisted delivery history, not merely readiness.
history_query='SELECT (SELECT count(*) FROM services), (SELECT count(*) FROM service_environments), (SELECT count(*) FROM destination_binding_revisions), (SELECT count(*) FROM releases), (SELECT count(*) FROM release_artifacts), (SELECT count(*) FROM deployment_observations), (SELECT count(*) FROM deployment_observation_events), (SELECT count(*) FROM audit_events), (SELECT count(*) FROM machine_credentials)'
history_counts="$(psql_live "$history_query")" || die "could not read pre-backup history"
[[ "$history_counts" =~ ^[1-9][0-9]*(\|[1-9][0-9]*){8}$ ]] || die "missing pre-backup delivery history"
history_before="$(curl -fsS --max-time 10 -H "Authorization: Bearer $admin_token" "$base/v1/deployment-observations")" || die "could not read pre-backup observations"
python3 -c 'import json,sys; assert len(json.load(sys.stdin)["items"])>=7' <<<"$history_before" || die "missing pre-backup observations"
a_history_preserved() {
  local counts history
  counts="$(psql_live "$history_query")" || return 1
  history="$(curl -fsS --max-time 10 -H "Authorization: Bearer $admin_token" "$base/v1/deployment-observations")" || return 1
  [[ "$counts" == "$history_counts" && "$history" == "$history_before" ]]
}


./scripts/backup.sh "$backups/good.dump" >>"$log" 2>&1 || die "backup failed"
check "backup and checksum files are private (0600)" bash -c '[[ "$(stat -c %a "$1" 2>/dev/null || stat -f %Lp "$1")" == 600 && "$(stat -c %a "$2" 2>/dev/null || stat -f %Lp "$2")" == 600 ]]' _ "$backups/good.dump" "$backups/good.dump.sha256"
check "backup left no temporary files" a_dir_has_only "$backups" good.dump good.dump.sha256
before_sum="$(cat "$backups/good.dump.sha256")"
check "backup refuses to overwrite an existing file" a_refuses "refusing to overwrite" ./scripts/backup.sh "$backups/good.dump"
check "refused backup did not alter the existing one" bash -c '[[ "$(cat "$1")" == "$2" ]]' _ "$backups/good.dump.sha256" "$before_sum"
check "backup into a missing directory fails" a_refuses "not a writable directory" ./scripts/backup.sh "$work/missing-dir/x.dump"

psql_live "CREATE TABLE restore_marker(x int)" >>"$log"
check "marker table exists before restore tests" a_marker_present

# A tampered dump and a truncated dump must be refused with the live database untouched.
cp "$backups/good.dump" "$backups/tampered.dump"
cp "$backups/good.dump.sha256" "$backups/tampered.dump.sha256"
printf 'X' | dd of="$backups/tampered.dump" bs=1 seek=200 conv=notrunc 2>/dev/null
check "restore refuses a dump that fails its checksum" a_refuses "checksum mismatch" ./scripts/restore.sh "$backups/tampered.dump" --yes
head -c 1000 "$backups/good.dump" >"$backups/truncated.dump"
check "restore refuses an unreadable (truncated) dump" a_refuses "not a readable" ./scripts/restore.sh "$backups/truncated.dump" --yes
check "live data untouched after refused restores" a_marker_present
check "API still ready after refused restores" a_ready_exact

# Declining the confirmation prompt changes nothing.
decline() { echo no | ./scripts/restore.sh "$backups/good.dump"; }
check "restore aborts when confirmation is not given" a_refuses "aborted; nothing was changed" decline
check "live data untouched after declined confirmation" a_marker_present

# Rollback path: a dump that restores cleanly but that the application rejects
# (corrupted migration checksum) must leave the original database live.
psql_admin "CREATE DATABASE tamper OWNER launchpad" >>"$log"
"${compose[@]}" exec -T postgres pg_restore -U launchpad -d tamper --no-owner <"$backups/good.dump" >>"$log" 2>&1
"${compose[@]}" exec -T postgres psql -U launchpad -d tamper -v ON_ERROR_STOP=1 -qAt -c "UPDATE schema_migrations SET checksum='bad' WHERE version=1" >>"$log"
"${compose[@]}" exec -T postgres pg_dump -U launchpad -d tamper --format=custom >"$backups/reject.dump"
psql_admin "DROP DATABASE tamper" >>"$log"
export LAUNCHPAD_BACKUP_DIR="$backups/pre"
mkdir -m 700 "$LAUNCHPAD_BACKUP_DIR"
export LAUNCHPAD_START_TIMEOUT=45
check "restore of an app-rejected dump fails and rolls back" a_refuses "rolling back" ./scripts/restore.sh "$backups/reject.dump" --yes
unset LAUNCHPAD_START_TIMEOUT
"${compose[@]}" up -d --wait --wait-timeout 90 platform >>"$log" 2>&1 || true
check "after failed restore the original database is live again" a_marker_present
check "after failed restore the API is ready" a_ready_exact
check "after failed restore the administrator still authenticates" expect_status 200 -H "Authorization: Bearer $admin_token" "$base/v1/users"
check "rejected copy was preserved for inspection" a_db_exists_like 'launchpad\_failed\_restore\_%'
check "a verified pre-restore backup was taken" bash -c 'ls "$1"/pre-restore-*.dump.sha256 >/dev/null' _ "$LAUNCHPAD_BACKUP_DIR"

# Successful restore through the interactive confirmation.
unset LAUNCHPAD_BACKUP_DIR
check "restore of the good dump succeeds with typed confirmation" bash -c 'echo RESTORE | "$@"' _ ./scripts/restore.sh "$backups/good.dump"
check "restore removed data created after the backup" a_marker_absent
check "previous database was kept, not dropped" a_db_exists_like 'launchpad\_pre\_restore\_%'
check "restore wrote a verified pre-restore backup beside the dump" bash -c 'ls "$1"/pre-restore-*.dump.sha256 >/dev/null' _ "$backups"
check "administrator list is identical after restore" bash -c '[[ "$(curl -s --max-time 10 -H "Authorization: Bearer $1" "$2/v1/users")" == "$3" ]]' _ "$admin_token" "$base" "$users_before"
check "migrations still current after restore" a_migrations_current
check "restored database retains delivery, binding, credential and audit history" a_history_preserved

echo "== restart persistence"
"${compose[@]}" restart platform >>"$log" 2>&1
"${compose[@]}" up -d --wait >>"$log" 2>&1
check "API ready after restart with existing database" a_ready_exact
check "restart preserves restored delivery history" a_history_preserved

[[ "$fail" -eq 0 ]]
