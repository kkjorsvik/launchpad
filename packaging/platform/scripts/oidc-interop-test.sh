#!/usr/bin/env bash
# REAL-PROVIDER interoperability test: Launchpad generic OIDC browser login
# against a disposable Keycloak (dev mode, in-memory database, generated
# credentials, imported throwaway realm).
#
#   ./packaging/platform/scripts/oidc-interop-test.sh
#
# This is different from the mock-provider unit tests under platform/: here a
# real OpenID Provider performs discovery, PKCE enforcement, the login form,
# the authorization response (including the RFC 9207 iss parameter), the token
# exchange, and ID-token signing. The test drives the browser with curl.
#
# Everything is disposable: unique Compose project, random loopback ports,
# random secrets in a private temporary directory, no existing identity provider
# or database touched, no internet needed once the Keycloak image is present
# (it is pulled on first use). The stack, volumes and temp files are removed on
# exit and leftovers are reported as a failure.
#
# Needs: docker (Docker Engine or Podman's docker CLI) + compose plugin, curl, openssl.
set -euo pipefail
cd "$(dirname "$0")/.."

project="lp-oidc-$(date +%s)-$$"
# Do not let a caller's local or production environment override disposable
# Compose settings, or overwrite a shared local platform image tag.
while IFS= read -r key; do
  case "$key" in LAUNCHPAD_*|WORKOS_*|KC_INTEROP_*) unset "$key" ;; esac
done < <(compgen -e)
export LAUNCHPAD_IMAGE="lp-oidc-platform:$project"
work="$(mktemp -d)"
chmod 700 "$work"
umask 077
log="$work/engine.log"
: >"$log"
results=()
pass=0
fail=0

pick_port() {
  local candidate
  for _ in $(seq 1 50); do
    candidate=$((20000 + RANDOM % 30000))
    if ! (exec 3<>"/dev/tcp/127.0.0.1/$candidate") 2>/dev/null; then echo "$candidate"; return 0; fi
  done
  return 1
}
port="$(pick_port)"
kcport="$(pick_port)"
[[ "$port" != "$kcport" ]] || kcport=$((kcport + 1))
base="http://127.0.0.1:$port"
issuer="http://127.0.0.1:$kcport/realms/launchpad"
client_secret="$(openssl rand -hex 24)"
user_password="$(openssl rand -hex 12)"
subject_id="5b1f9c52-6d0e-4a52-9a1a-0a6f4c1e7d10"
member_subject="15b33e34-1bba-4823-911c-d7169744a2a7"
member_password="$(openssl rand -hex 12)"

compose=(docker compose -p "$project" --env-file "$work/interop.env" -f compose.yaml -f compose.keycloak-interop.yaml)

leftovers() {
  docker ps -aq --filter "label=com.docker.compose.project=$project"
  docker volume ls -q --filter "label=com.docker.compose.project=$project"
  docker network ls -q --filter "label=com.docker.compose.project=$project"
}
finish() {
  local rc=$?
  trap - EXIT
  "${compose[@]}" --profile bootstrap down -v --remove-orphans >>"$log" 2>&1 || true
  if docker image inspect "$LAUNCHPAD_IMAGE" >>"$log" 2>&1; then
    docker rmi "$LAUNCHPAD_IMAGE" >>"$log" 2>&1 || rc=1
  fi
  local left
  left="$(leftovers 2>>"$log" || echo UNKNOWN)"
  if [[ -n "$left" ]]; then echo "FAIL  cleanup left engine objects behind: $left" >&2; rc=1; fi
  if ((${#results[@]})); then echo "== results"; printf '%s\n' "${results[@]}"; fi
  if ((rc != 0 || fail != 0)); then echo "== last engine output" >&2; tail -n 60 "$log" >&2 || true; rc=1; fi
  rm -rf "$work"
  echo "== $pass passed, $fail failed"
  exit "$rc"
}
trap finish EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

check() {
  local description="$1" output rc=0
  shift
  output="$("$@" 2>&1)" || rc=$?
  printf '%s\n' "$output" >>"$log"
  if ((rc == 0)); then results+=("PASS  $description"); pass=$((pass + 1))
  else results+=("FAIL  $description (exit $rc)"); [[ -z "$output" ]] || results+=("$(tail -n 6 <<<"$output" | sed 's/^/        | /')"); fail=$((fail + 1)); fi
}
die() { echo "oidc-interop-test: $*" >&2; exit 1; }

# ---- disposable configuration ----------------------------------------------------
cat >"$work/launchpad-realm.json" <<EOF
{
  "realm": "launchpad", "enabled": true, "sslRequired": "none", "registrationAllowed": false,
  "clients": [{
    "clientId": "launchpad-console", "enabled": true, "protocol": "openid-connect",
    "publicClient": false, "secret": "$client_secret",
    "standardFlowEnabled": true, "implicitFlowEnabled": false, "directAccessGrantsEnabled": false, "serviceAccountsEnabled": false,
    "redirectUris": ["$base/auth/callback"], "webOrigins": [],
    "attributes": {"pkce.code.challenge.method": "S256", "post.logout.redirect.uris": "$base/"}
  }],
  "users": [{
    "id": "$subject_id", "username": "alice", "enabled": true, "email": "alice@example.test", "emailVerified": true,
    "firstName": "Alice", "lastName": "Example",
    "credentials": [{"type": "password", "value": "$user_password", "temporary": false}]
  }, {
    "id": "$member_subject", "username": "bob", "enabled": true, "email": "bob@example.test", "emailVerified": true,
    "firstName": "Bob", "lastName": "Example",
    "credentials": [{"type": "password", "value": "$member_password", "temporary": false}]
  }]
}
EOF
chmod 644 "$work/launchpad-realm.json" # must be readable by the container's keycloak user; holds only throwaway values
cat >"$work/interop.env" <<EOF
LAUNCHPAD_POSTGRES_PASSWORD=$(openssl rand -hex 32)
LAUNCHPAD_ORGANIZATION_ID=interop
LAUNCHPAD_ORGANIZATION_SLUG=interop
LAUNCHPAD_ORGANIZATION_NAME=Interop Test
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
LAUNCHPAD_BOOTSTRAP_SUBJECT=$subject_id
KC_INTEROP_PORT=$kcport
KC_INTEROP_ADMIN_PASSWORD=$(openssl rand -hex 16)
KC_INTEROP_REALM_FILE=$work/launchpad-realm.json
EOF

# ---- browser driver (curl) ----------------------------------------------------------
header() { tr -d '\r' | awk -v key="$1:" 'tolower($1)==tolower(key){sub(/^[^ ]+ /,""); print; exit}'; }
status_of() { head -1 "$1" | awk '{print $2}'; }

# begin_login <launchpad-jar>  -> sets AUTH_URL and FLOW_COOKIE
begin_login() {
  curl -s -o /dev/null -D "$work/login.headers" -c "$1" --max-time 15 "$base/auth/login?return_to=%2Fauth%2Fsession"
  AUTH_URL="$(header location <"$work/login.headers")"
  FLOW_COOKIE="$(grep -i '^set-cookie: launchpad_auth_flow=' "$work/login.headers" | sed 's/^[^=]*=//; s/;.*//' | tr -d '\r')"
  [[ -n "$AUTH_URL" && -n "$FLOW_COOKIE" ]]
}
# keycloak_login <password> [username] -> sets CALLBACK (empty when Keycloak did not redirect back)
keycloak_login() {
  local page action
  : >"$work/kc.jar"
  page="$(curl -s -c "$work/kc.jar" -b "$work/kc.jar" --max-time 30 "$AUTH_URL")"
  action="$(grep -o 'action="[^"]*"' <<<"$page" | head -1 | sed 's/^action="//; s/"$//; s/&amp;/\&/g')"
  [[ -n "$action" ]] || die "no Keycloak login form found"
  curl -s -o /dev/null -D "$work/kc.headers" -c "$work/kc.jar" -b "$work/kc.jar" --max-time 30 \
    --data-urlencode "username=${2:-alice}" --data-urlencode "password=$1" "$action"
  CALLBACK="$(header location <"$work/kc.headers")"
}

# ---- stand up the stack ------------------------------------------------------------------
echo "== build and start (project $project; launchpad :$port, keycloak :$kcport)"
"${compose[@]}" build >>"$log" 2>&1
"${compose[@]}" up -d --wait postgres >>"$log" 2>&1
# edge's health check goes through the relay to the API, which is not up yet.
"${compose[@]}" up -d edge keycloak >>"$log" 2>&1
ready=false
for _ in $(seq 1 90); do
  if curl -sf --max-time 3 "$issuer/.well-known/openid-configuration" >"$work/discovery.json" 2>/dev/null; then ready=true; break; fi
  sleep 2
done
[[ "$ready" == true ]] || { "${compose[@]}" logs keycloak >>"$log" 2>&1; die "Keycloak did not become ready"; }
# Keycloak shares edge's namespace. Its discovery may take longer than
# the relay's health start period, so Compose --wait can reject an already
# unhealthy edge before the platform has a chance to recover it.
"${compose[@]}" up -d platform >>"$log" 2>&1
ready=false
for _ in $(seq 1 90); do
  if [[ "$(curl -fsS --max-time 3 "$base/ready" 2>/dev/null || true)" == '{"ready":true}' ]] &&
      [[ "$(curl -fsS --max-time 3 "$base/health" 2>/dev/null || true)" == '{"ok":true}' ]]; then
    ready=true
    break
  fi
  sleep 2
done
[[ "$ready" == true ]] || die "platform did not become ready"

echo "== provider facts"
check "Keycloak discovery issuer equals the configured issuer" bash -c '[[ "$(grep -o "\"issuer\":\"[^\"]*\"" "$1" | head -1)" == "\"issuer\":\"$2\"" ]]' _ "$work/discovery.json" "$issuer"
check "Keycloak advertises PKCE S256" grep -q '"S256"' "$work/discovery.json"
check "Launchpad started using discovery against Keycloak" bash -c '"$@" logs platform 2>&1 | grep -Fq "\"msg\":\"server_started\""' _ "${compose[@]}"

echo "== browser login"
jar="$work/launchpad.jar"
begin_login "$jar" || die "login did not redirect"
check "login redirects to Keycloak with PKCE S256, state and nonce" bash -c '[[ "$1" == "http://127.0.0.1:$2/realms/launchpad/protocol/openid-connect/auth?"* && "$1" == *code_challenge_method=S256* && "$1" == *state=* && "$1" == *nonce=* && "$1" == *response_type=code* ]]' _ "$AUTH_URL" "$kcport"
saved_flow="$FLOW_COOKIE"

keycloak_login "wrong-$user_password"
check "Keycloak refuses a wrong password (no redirect back to Launchpad)" test -z "$CALLBACK"

keycloak_login "$user_password"
check "Keycloak redirects back with code, state and RFC 9207 iss" bash -c '[[ "$1" == "http://127.0.0.1:$2/auth/callback?"* && "$1" == *code=* && "$1" == *state=* && "$1" == *iss=* ]]' _ "$CALLBACK" "$port"
callback_url="$CALLBACK"

# A tampered state is rejected and issues no session. It is tried on a SECOND,
# separate flow: any callback attempt consumes its flow (single use), by design.
begin_login "$work/second.jar" || die "second login did not redirect"
tampered="${callback_url/state=/state=x}"
curl -s -o /dev/null -D "$work/tampered.headers" -b "launchpad_auth_flow=$FLOW_COOKIE" --max-time 15 "$tampered"
check "callback with a tampered state is rejected (401)" test "$(status_of "$work/tampered.headers")" = 401
check "no session cookie issued for the tampered callback" bash -c '! grep -qi "^set-cookie: launchpad_session=[^;]" "$1"' _ "$work/tampered.headers"

curl -s -o /dev/null -D "$work/callback.headers" -c "$jar" -b "$jar" --max-time 15 "$callback_url"
check "valid callback completes the login (303 to /auth/session)" bash -c '[[ "$(head -1 "$1" | awk "{print \$2}")" == 303 ]] && grep -qi "^location: http://127.0.0.1:$2/auth/session" "$1"' _ "$work/callback.headers" "$port"
check "session cookie is HttpOnly, SameSite=Lax, Path=/" bash -c 'grep -i "^set-cookie: launchpad_session=" "$1" | grep -qi "HttpOnly" && grep -i "^set-cookie: launchpad_session=" "$1" | grep -qi "SameSite=Lax" && grep -i "^set-cookie: launchpad_session=" "$1" | grep -qi "Path=/"' _ "$work/callback.headers"
check "CSRF cookie is SameSite=Strict and readable by the console" bash -c 'line="$(grep -i "^set-cookie: launchpad_csrf=" "$1")"; grep -qi "SameSite=Strict" <<<"$line" && ! grep -qi "HttpOnly" <<<"$line"' _ "$work/callback.headers"
check "session cookie holds no Keycloak token (no JWT shape)" bash -c '! grep -i "^set-cookie: launchpad_session=" "$1" | grep -Eq "eyJ[A-Za-z0-9_-]{10,}"' _ "$work/callback.headers"
check "replaying the callback with the captured flow cookie is refused (401)" bash -c '[[ "$(curl -s -o /dev/null -w "%{http_code}" -b "launchpad_auth_flow=$1" --max-time 15 "$2")" == 401 ]]' _ "$saved_flow" "$callback_url"

echo "== identity, bootstrap and authorization"
session_json="$(curl -s -b "$jar" --max-time 15 "$base/auth/session")"
check "/auth/session reports Keycloak's subject (ID-token sub) for bootstrap" bash -c '[[ "$1" == *"\"provider_subject\":\"$2\""* ]]' _ "$session_json" "$subject_id"
check "before bootstrap the signed-in user has no Launchpad access" bash -c '[[ "$(curl -s -o /dev/null -w "%{http_code}" -b "$1" --max-time 15 "$2/v1/users")" != 200 ]]' _ "$jar" "$base"
"${compose[@]}" --profile bootstrap run --rm bootstrap >>"$log" 2>&1 || die "bootstrap failed"
check "after bootstrap the SAME session is authorized as administrator" bash -c '[[ "$(curl -s -o /dev/null -w "%{http_code}" -b "$1" --max-time 15 "$2/v1/users")" == 200 ]]' _ "$jar" "$base"
check "the console is served" bash -c '[[ "$(curl -s -o /dev/null -w "%{http_code}" --max-time 15 "$1/console/")" == 200 ]]' _ "$base"
# A syntactically valid but unsigned, entirely synthetic JWT, assembled at run
# time from non-secret parts so no token-shaped literal exists in the repository.
b64url() { openssl base64 -A | tr '+/' '-_' | tr -d '='; }
synthetic_jwt="$(printf '{"alg":"RS256"}' | b64url).$(printf '{"sub":"synthetic-fixture"}' | b64url).$(printf 'synthetic-signature' | b64url)"
check "a JWT-shaped bearer value is not an API credential" bash -c '[[ "$(curl -s -o /dev/null -w "%{http_code}" -H "Authorization: Bearer $1" --max-time 15 "$2/v1/users")" == 401 ]]' _ "$synthetic_jwt" "$base"

echo "== administrator and member authorization through real OIDC"
csrf="$(grep -i 'launchpad_csrf' "$jar" | awk '{print $NF}')"
# Use the actual cookie/CSRF-protected management routes, not SQL seeding.
# Never print response bodies or cookie contents on assertion failure.
admin_write() {
  local method="$1" path="$2" payload="$3" expected="$4" file="$5" status
  status="$(curl -sS --max-time 15 -o "$file" -w '%{http_code}' -X "$method" -b "$jar" \
    -H "Origin: $base" -H "X-CSRF-Token: $csrf" -H 'Content-Type: application/json' \
    -d "$payload" "$base$path")" || return 1
  [[ "$status" == "$expected" ]] || { echo "unexpected HTTP status $status (expected $expected)" >&2; return 1; }
}
read_id() {
  python3 -c 'import json,sys; value=json.load(sys.stdin)["id"]; assert isinstance(value,str) and value; print(value)' <"$1"
}
# The production browser authenticator does not expose the optional
# direct subject provisioning capability. Use the supported invitation path.
admin_write POST /v1/invitations '{"email":"bob@example.test","organization_role":"member"}' 201 "$work/invitation.json" || die "invitation creation failed"
admin_write POST /v1/teams '{"slug":"oidc-team","name":"OIDC Team"}' 201 "$work/team.json" || die "team creation failed"
team_id="$(read_id "$work/team.json")"
admin_write POST /v1/environments '{"slug":"oidc-env","name":"OIDC Environment","approval_policy":"not_required"}' 201 "$work/env.json" || die "environment creation failed"
env_id="$(read_id "$work/env.json")"
admin_write POST /v1/services "{\"slug\":\"oidc-service\",\"name\":\"OIDC Service\",\"owning_team_id\":\"$team_id\",\"environment_ids\":[\"$env_id\"]}" 201 "$work/service.json" || die "service creation failed"
service_id="$(read_id "$work/service.json")"
member_jar="$work/member.jar"
begin_login "$member_jar" || die "member login did not redirect"
keycloak_login "$member_password" bob
[[ -n "$CALLBACK" ]] || die "member did not return to Launchpad"
curl -sS -o /dev/null -D "$work/member-callback.headers" -c "$member_jar" -b "$member_jar" --max-time 15 "$CALLBACK"
check "real OIDC member callback creates session" test "$(status_of "$work/member-callback.headers")" = 303
member_csrf="$(grep -i 'launchpad_csrf' "$member_jar" | awk '{print $NF}')"
python3 -c 'import json,sys; print(json.dumps({"token":json.load(sys.stdin)["acceptance_token"]}))' <"$work/invitation.json" >"$work/accept.json"
accepted="$(curl -sS -o "$work/member.json" -w '%{http_code}' -X POST -b "$member_jar" \
  -H "Origin: $base" -H "X-CSRF-Token: $member_csrf" -H 'Content-Type: application/json' \
  --data-binary @"$work/accept.json" --max-time 15 "$base/v1/invitations/accept")"
[[ "$accepted" == 200 ]] || die "member invitation acceptance returned HTTP $accepted"
member_id="$(python3 -c 'import json,sys; print(json.load(sys.stdin)["user_id"])' <"$work/member.json")"
role_is() {
  curl -fsS --max-time 15 -b "$1" "$base/v1/me" |
    python3 -c 'import json,sys; v=json.load(sys.stdin); assert v["organization_role"]==sys.argv[1] and v["organization"]["id"]=="interop"' "$2"
}
get_status() {
  local actual
  actual="$(curl -sS -o /dev/null -w '%{http_code}' -b "$1" --max-time 15 "$base$2")" || return 1
  [[ "$actual" == "$3" ]]
}
check "administrator context has admin role" role_is "$jar" admin
check "member context has member role" role_is "$member_jar" member
check "member cannot access administrator users list" get_status "$member_jar" /v1/users 403
check "member cannot view an unrelated service" get_status "$member_jar" "/v1/services/$service_id" 404
admin_write PUT "/v1/teams/$team_id/members/$member_id" '{"role":"viewer","status":"active"}' 204 "$work/membership.json" || die "team membership failed"
check "same member session can view service after team membership" get_status "$member_jar" "/v1/services/$service_id" 200

echo "== CSRF and logout"
csrf="$(grep -i 'launchpad_csrf' "$jar" | awk '{print $NF}')"
check "logout without a CSRF token is refused (403)" bash -c '[[ "$(curl -s -o /dev/null -w "%{http_code}" -X POST -b "$1" -H "Origin: $2" --max-time 15 "$2/auth/logout")" == 403 ]]' _ "$jar" "$base"
logout_json="$(curl -s -X POST -b "$jar" -c "$jar" -H "Origin: $base" -H "X-CSRF-Token: $csrf" -H 'Accept: application/json' --max-time 15 "$base/auth/logout")"
check "logout returns Keycloak's RP-initiated logout URL with client_id and post_logout_redirect_uri" bash -c '[[ "$1" == *"/realms/launchpad/protocol/openid-connect/logout?"* && "$1" == *client_id=launchpad-console* && "$1" == *post_logout_redirect_uri* ]]' _ "$logout_json"
logout_url="$(sed -n 's/.*"redirect_url":"\([^"]*\)".*/\1/p' <<<"$logout_json" | sed 's/\\u0026/\&/g')"
check "Keycloak accepts the logout request (no client or redirect error)" bash -c '[[ "$(curl -s -o /dev/null -w "%{http_code}" --max-time 20 "$1")" =~ ^(200|302|303)$ ]]' _ "$logout_url"
check "after logout the API session is gone (401)" bash -c '[[ "$(curl -s -o /dev/null -w "%{http_code}" -b "$1" --max-time 15 "$2/v1/users")" == 401 ]]' _ "$jar" "$base"

[[ "$fail" -eq 0 ]]
