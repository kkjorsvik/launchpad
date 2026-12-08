#!/usr/bin/env bash
# A disposable Launchpad DEMONSTRATION installation, for frontend development, screenshots and demos.
#
#   web/console/scripts/demo/demo.sh up        # build and start PostgreSQL, a throwaway Keycloak and the platform
#   web/console/scripts/demo/demo.sh seed      # fill it with synthetic data through the public API
#   web/console/scripts/demo/demo.sh credentials
#   web/console/scripts/demo/demo.sh shots --out docs/images
#   web/console/scripts/demo/demo.sh down      # remove everything it created
#
# See README.md in this directory. Everything is disposable and local: loopback ports only, generated secrets in a
# private state directory, its own compose project, a throwaway identity provider. It never reads production.env,
# local.env or any real configuration, and it never touches another compose project.
# Needs: docker (or Podman's docker CLI) with compose, curl, openssl, node 22+. Screenshots also need Chromium or Chrome.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../../../.." && pwd)"
packaging="$repo/packaging/platform"

# A caller's real Launchpad or WorkOS settings must never leak into the disposable stack. This tool's own settings
# (LAUNCHPAD_DEMO_*) are kept.
while IFS= read -r key; do
  case "$key" in
    LAUNCHPAD_DEMO_*) ;;
    LAUNCHPAD_*|WORKOS_*|KC_INTEROP_*) unset "$key" ;;
  esac
done < <(compgen -e)

state="${LAUNCHPAD_DEMO_DIR:-${XDG_STATE_HOME:-$HOME/.local/state}/launchpad-demo}"
project="${LAUNCHPAD_DEMO_PROJECT:-lp-demo}"
export LAUNCHPAD_IMAGE="$project-platform:demo"
env_file="$state/demo.env"

die() { echo "demo: $*" >&2; exit 1; }
need() { command -v "$1" >/dev/null 2>&1 || die "$1 is required"; }

compose() {
  docker compose -p "$project" --project-directory "$packaging" --env-file "$env_file" \
    -f "$packaging/compose.yaml" -f "$packaging/compose.keycloak-interop.yaml" "$@"
}

pick_port() {
  local candidate
  for _ in $(seq 1 50); do
    candidate=$((20000 + RANDOM % 30000))
    if ! (exec 3<>"/dev/tcp/127.0.0.1/$candidate") 2>/dev/null; then echo "$candidate"; return 0; fi
  done
  return 1
}

get() { grep -E "^$1=" "$env_file" | head -1 | cut -d= -f2-; }
base_url() { echo "http://127.0.0.1:$(get LAUNCHPAD_PUBLISH_PORT)"; }
issuer_url() { echo "http://127.0.0.1:$(get KC_INTEROP_PORT)/realms/launchpad"; }

# ---- first-time configuration: ports, secrets and the throwaway realm ---------------------------------------------------------
init_state() {
  [[ -f "$env_file" ]] && return 0
  need openssl
  mkdir -p "$state"
  chmod 700 "$state"
  umask 077
  local port kcport client_secret admin_password subject base issuer
  port="$(pick_port)"
  kcport="$(pick_port)"
  [[ "$port" != "$kcport" ]] || kcport=$((kcport + 1))
  client_secret="$(openssl rand -hex 24)"
  admin_password="$(openssl rand -hex 12)"
  subject="5b1f9c52-6d0e-4a52-9a1a-0a6f4c1e7d10"
  base="http://127.0.0.1:$port"
  issuer="http://127.0.0.1:$kcport/realms/launchpad"
  cat >"$state/launchpad-realm.json" <<EOF
{"realm":"launchpad","enabled":true,"sslRequired":"none","registrationAllowed":false,
 "clients":[{"clientId":"launchpad-console","enabled":true,"protocol":"openid-connect","publicClient":false,"secret":"$client_secret",
  "standardFlowEnabled":true,"implicitFlowEnabled":false,"directAccessGrantsEnabled":false,"serviceAccountsEnabled":false,
  "redirectUris":["$base/auth/callback"],"webOrigins":[],"attributes":{"pkce.code.challenge.method":"S256","post.logout.redirect.uris":"$base/"}}],
 "users":[{"id":"$subject","username":"avery","enabled":true,"email":"avery@example.test","emailVerified":true,"firstName":"Avery","lastName":"Demo",
  "credentials":[{"type":"password","value":"$admin_password","temporary":false}]}]}
EOF
  chmod 644 "$state/launchpad-realm.json" # the Keycloak container user must read it; it holds only throwaway values
  cat >"$env_file" <<EOF
LAUNCHPAD_POSTGRES_PASSWORD=$(openssl rand -hex 32)
LAUNCHPAD_ORGANIZATION_ID=demo
LAUNCHPAD_ORGANIZATION_SLUG=demo
LAUNCHPAD_ORGANIZATION_NAME=Acme Platform (demo)
LAUNCHPAD_AUTH_PROVIDER=oidc
LAUNCHPAD_OIDC_ISSUER=$issuer
LAUNCHPAD_OIDC_AUDIENCE=launchpad-api
LAUNCHPAD_OIDC_JWKS_URL=$issuer/protocol/openid-connect/certs
LAUNCHPAD_OIDC_USERINFO_URL=$issuer/protocol/openid-connect/userinfo
LAUNCHPAD_OIDC_CLIENT_ID=launchpad-console
LAUNCHPAD_OIDC_CLIENT_SECRET=$client_secret
LAUNCHPAD_OIDC_REDIRECT_URI=$base/auth/callback
LAUNCHPAD_SESSION_SECRET=$(openssl rand -hex 32)
LAUNCHPAD_BROWSER_ORIGIN=$base
LAUNCHPAD_COOKIE_SECURE=false
LAUNCHPAD_PUBLISH_ADDR=127.0.0.1
LAUNCHPAD_PUBLISH_PORT=$port
LAUNCHPAD_BOOTSTRAP_SUBJECT=$subject
KC_INTEROP_PORT=$kcport
KC_INTEROP_ADMIN_PASSWORD=$(openssl rand -hex 16)
KC_INTEROP_REALM_FILE=$state/launchpad-realm.json
EOF
  printf '{\n  "avery": "%s"\n}\n' "$admin_password" >"$state/passwords.json"
}

wait_for() { # wait_for <description> <attempts> <command...>
  local description="$1" attempts="$2"
  shift 2
  for _ in $(seq 1 "$attempts"); do
    if "$@" >/dev/null 2>&1; then return 0; fi
    sleep 2
  done
  die "$description did not become ready"
}
keycloak_ready() { curl -sf --max-time 3 "$(issuer_url)/.well-known/openid-configuration"; }
platform_ready() { [[ "$(curl -fsS --max-time 3 "$(base_url)/ready" 2>/dev/null || true)" == '{"ready":true}' ]]; }

start_stack() {
  compose up -d --wait postgres >/dev/null
  compose up -d edge keycloak >/dev/null
  wait_for "the identity provider" 90 keycloak_ready
  compose up -d platform >/dev/null
  wait_for "the platform" 90 platform_ready
  if [[ ! -f "$state/bootstrapped" ]]; then
    compose --profile bootstrap run --rm bootstrap >/dev/null
    : >"$state/bootstrapped"
  fi
}

# ---- commands -------------------------------------------------------------------------------------------------------------------------
cmd_up() {
  need docker; need curl; need openssl
  init_state
  echo "building the platform from this checkout (the console is embedded: run 'npm run build' in web/console after editing it)"
  compose build >/dev/null
  start_stack
  echo "up: $(base_url)"
  echo "next: demo.sh seed, then demo.sh credentials"
}

cmd_seed() {
  need node
  [[ -f "$env_file" ]] || die "no demonstration installation: run 'demo.sh up' first"
  node "$here/seed.mjs" --state "$state"
}

cmd_reset() {
  [[ -f "$env_file" ]] || die "no demonstration installation: run 'demo.sh up' first"
  compose --profile bootstrap down -v --remove-orphans >/dev/null 2>&1 || true
  rm -f "$state/bootstrapped" "$state/seed-ids.json" "$state/machine-secrets.json"
  local admin_password
  admin_password="$(node -e 'console.log(JSON.parse(require("fs").readFileSync(process.argv[1],"utf8")).avery)' "$state/passwords.json")"
  printf '{\n  "avery": "%s"\n}\n' "$admin_password" >"$state/passwords.json"
  start_stack
  echo "reset: empty database, organization bootstrapped"
}

cmd_reseed() { cmd_reset; cmd_seed; }

cmd_rebuild() {
  need docker
  [[ -f "$env_file" ]] || die "no demonstration installation: run 'demo.sh up' first"
  compose build platform >/dev/null
  compose up -d --force-recreate --no-deps platform >/dev/null
  wait_for "the platform" 90 platform_ready
  echo "rebuilt and restarted the platform; data kept"
}

cmd_shots() {
  need node
  [[ -f "$env_file" ]] || die "no demonstration installation: run 'demo.sh up' first"
  local out="$state/shots" set="readme"
  while (($#)); do
    case "$1" in
      --out) out="$(mkdir -p "$2" && cd "$2" && pwd)"; shift 2 ;;
      --set) set="$2"; shift 2 ;;
      *) die "unknown option $1" ;;
    esac
  done
  node "$here/shots.mjs" --state "$state" --out "$out" --set "$set"
}

# Accessibility and overflow audit of every captured page, with an axe-core file you supply (nothing is added to the repository).
cmd_audit() {
  need node
  [[ -f "$env_file" ]] || die "no demonstration installation: run 'demo.sh up' first"
  local out="$state/audit" axe=""
  while (($#)); do
    case "$1" in
      --axe) axe="$2"; shift 2 ;;
      --out) out="$(mkdir -p "$2" && cd "$2" && pwd)"; shift 2 ;;
      *) die "unknown option $1" ;;
    esac
  done
  [[ -f "$axe" ]] || die "give the path to axe.min.js with --axe (npm pack axe-core, or any copy of it)"
  mkdir -p "$out"
  node "$here/shots.mjs" --state "$state" --out "$out" --set all --audit "$axe"
}

cmd_credentials() {
  [[ -f "$env_file" ]] || die "no demonstration installation: run 'demo.sh up' first"
  node -e '
    const fs = require("fs");
    const p = JSON.parse(fs.readFileSync(process.argv[1] + "/passwords.json", "utf8"));
    console.log("Console:        " + process.argv[2] + "/console/");
    console.log("Administrator:  avery  /  " + p.avery);
    if (p.morgan) console.log("Team developer: morgan  /  " + p.morgan);
    if (p.riley) console.log("Team viewer:    riley   /  " + p.riley);
    console.log("These are throwaway logins for this disposable installation only.");
  ' "$state" "$(base_url)"
}

cmd_status() {
  [[ -f "$env_file" ]] || { echo "no demonstration installation (state directory $state)"; return 0; }
  compose ps
  if platform_ready; then echo "ready: $(base_url)"; else echo "not ready"; fi
}

cmd_logs() { compose logs --tail 80 "$@"; }

leftovers() {
  docker ps -aq --filter "label=com.docker.compose.project=$project"
  docker volume ls -q --filter "label=com.docker.compose.project=$project"
  docker network ls -q --filter "label=com.docker.compose.project=$project"
}

cmd_down() {
  need docker
  if [[ -f "$env_file" ]]; then
    compose --profile bootstrap down -v --remove-orphans >/dev/null 2>&1 || true
  fi
  docker image inspect "$LAUNCHPAD_IMAGE" >/dev/null 2>&1 && docker rmi "$LAUNCHPAD_IMAGE" >/dev/null 2>&1 || true
  rm -rf "$state"
  local left
  left="$(leftovers)"
  [[ -z "$left" ]] || die "cleanup left engine objects behind: $left"
  echo "down: containers, volumes, network, image and state directory removed"
}

# End to end check of this tooling, on its own project and state directory (it never touches a demonstration you are using).
cmd_selftest() {
  need docker; need node; need curl; need openssl
  local tmp
  tmp="$(mktemp -d)"
  export LAUNCHPAD_DEMO_DIR="$tmp/state"
  export LAUNCHPAD_DEMO_PROJECT="lp-demo-selftest-$$"
  local self="$here/demo.sh" rc=0
  # shellcheck disable=SC2064
  trap "'$self' down >/dev/null 2>&1 || true; rm -rf '$tmp'" EXIT
  echo "== selftest: up";     "$self" up >/dev/null
  # More than one default page of services, so the paged catalog is exercised end to end.
  export LAUNCHPAD_DEMO_FILLER_SERVICES=30
  echo "== selftest: seed";   "$self" seed
  echo "== selftest: verify"; node "$here/verify.mjs" --state "$LAUNCHPAD_DEMO_DIR" || rc=1
  if command -v chromium >/dev/null 2>&1 || command -v chromium-browser >/dev/null 2>&1 || command -v google-chrome-stable >/dev/null 2>&1 || command -v google-chrome >/dev/null 2>&1 || [[ -n "${CHROMIUM:-}" ]]; then
    echo "== selftest: screenshots"
    "$self" shots --out "$tmp/shots" >/dev/null || rc=1
    node "$here/verify.mjs" --state "$LAUNCHPAD_DEMO_DIR" --shots "$tmp/shots" --shots-only || rc=1
  else
    echo "== selftest: screenshots SKIPPED (no Chromium or Chrome found)"
  fi
  echo "== selftest: reseed (repeatable)"
  "$self" reseed >/dev/null || rc=1
  node "$here/verify.mjs" --state "$LAUNCHPAD_DEMO_DIR" || rc=1
  echo "== selftest: down"
  "$self" down || rc=1
  trap - EXIT
  rm -rf "$tmp"
  if [[ -z "$(leftovers)" ]]; then echo "PASS  nothing left behind"; else echo "FAIL  engine objects left behind"; rc=1; fi
  ((rc == 0)) && echo "== selftest: all checks passed" || echo "== selftest: FAILED"
  return "$rc"
}

usage() {
  cat <<'EOF'
usage: demo.sh <command>
  up            build the platform from this checkout and start PostgreSQL, a throwaway Keycloak and the platform
  seed          fill an empty installation with synthetic data (refuses if it already has services)
  reseed        wipe the database, bootstrap the organization again and seed
  reset         wipe the database and bootstrap again, without seeding
  rebuild       rebuild the platform image from this checkout and restart it, keeping the data
  credentials   print the console URL and the throwaway logins
  shots [--out DIR] [--set readme|extended|all]   capture screenshots (default set: readme)
  status | logs | down
  audit         check every captured page with axe-core and for horizontal overflow (--axe path/to/axe.min.js)
  selftest      run the whole process on a separate project and verify it, then clean up
Settings: LAUNCHPAD_DEMO_DIR (state directory), LAUNCHPAD_DEMO_PROJECT (compose project name).
EOF
}

command="${1:-help}"
shift || true
case "$command" in
  up) cmd_up ;;
  seed) cmd_seed ;;
  reseed) cmd_reseed ;;
  reset) cmd_reset ;;
  rebuild) cmd_rebuild ;;
  credentials) cmd_credentials ;;
  shots) cmd_shots "$@" ;;
  audit) cmd_audit "$@" ;;
  status) cmd_status ;;
  logs) cmd_logs "$@" ;;
  down) cmd_down ;;
  selftest) cmd_selftest ;;
  help|-h|--help) usage ;;
  *) usage >&2; exit 64 ;;
esac
