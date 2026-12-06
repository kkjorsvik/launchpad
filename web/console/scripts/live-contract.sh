#!/usr/bin/env bash
# Runs the console's API contract test against a REAL, disposable control plane.
#
#   web/console/scripts/live-contract.sh
#
# It reuses the packaging smoke stack (disposable PostgreSQL + the real Go API +
# a throwaway identity-provider stub; see packaging/platform), seeds data through
# the real HTTP APIs (service, environment, trusted destination binding, release,
# machine identity, credential, and reported deployments in every state), then
# runs web/console/test/live-contract.test.ts against it. Everything is deleted
# on exit. No real credentials, identity provider, or infrastructure is used.
# Needs: docker (or Podman's docker CLI) with compose, curl, openssl, python3, node.
set -euo pipefail
here="$(cd "$(dirname "$0")/.." && pwd)"
repo="$(cd "$here/../.." && pwd)"
packaging="$repo/packaging/platform"
cd "$packaging"

project="lp-web-$(date +%s)-$$"
work="$(mktemp -d)"
umask 077
port=$((20000 + RANDOM % 30000))
cat >"$work/live.env" <<EOF
LAUNCHPAD_POSTGRES_PASSWORD=$(openssl rand -hex 32)
LAUNCHPAD_ORGANIZATION_ID=webtest
LAUNCHPAD_ORGANIZATION_SLUG=webtest
LAUNCHPAD_ORGANIZATION_NAME=Web Console Contract Test
LAUNCHPAD_AUTH_PROVIDER=workos
WORKOS_CLIENT_ID=client_web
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
LAUNCHPAD_BOOTSTRAP_SUBJECT=web-admin
EOF
# Absolute paths: the cleanup trap runs after this script changes directory.
compose=(docker compose -p "$project" --project-directory "$packaging" --env-file "$work/live.env" -f "$packaging/compose.yaml" -f "$packaging/compose.smoke.yaml")
cleanup() {
  "${compose[@]}" --profile bootstrap down -v --remove-orphans >/dev/null 2>&1 || true
  local left
  left="$(docker ps -aq --filter "label=com.docker.compose.project=$project" | wc -l)"
  rm -rf "$work"
  if [ "$left" -ne 0 ]; then echo "live-contract: cleanup left $left container(s) for project $project" >&2; fi
}
trap cleanup EXIT

"${compose[@]}" build >/dev/null 2>&1
"${compose[@]}" up -d --wait postgres >/dev/null 2>&1
"${compose[@]}" --profile bootstrap run --rm bootstrap >/dev/null 2>&1
"${compose[@]}" up -d --wait >/dev/null 2>&1

base="http://127.0.0.1:$port"
admin="$("${compose[@]}" exec -T idp-stub /launchpad-helper get "http://127.0.0.1:9000/mint?sub=web-admin")"
json() { python3 -c 'import json,sys; print(json.loads(sys.argv[1])[sys.argv[2]])' "$1" "$2"; }
call() { # call <token> <method> <path> [body]
  curl -sS -f -X "$2" -H "Authorization: Bearer $1" -H 'Content-Type: application/json' ${4:+-d "$4"} "$base$3" || { echo "live-contract: $2 $3 failed" >&2; return 1; }
}

team="$(json "$(call "$admin" POST /v1/teams '{"slug":"platform","name":"Platform"}')" id)"
dev="$(json "$(call "$admin" POST /v1/environments '{"slug":"dev","name":"Development","approval_policy":"not_required"}')" id)"
prod="$(json "$(call "$admin" POST /v1/environments '{"slug":"prod","name":"Production","approval_policy":"required"}')" id)"
svc="$(json "$(call "$admin" POST /v1/services "{\"slug\":\"catalog\",\"name\":\"Catalog API\",\"owning_team_id\":\"$team\",\"environment_ids\":[\"$dev\",\"$prod\"]}")" id)"

commit=0123456789abcdef0123456789abcdef01234567
d1="sha256:$(printf 'a%.0s' $(seq 64))"
d2="sha256:$(printf 'b%.0s' $(seq 64))"
d3="sha256:$(printf 'c%.0s' $(seq 64))"
loc='{"account_id":"123456789012","region":"us-east-1","cluster":"catalog-dev","service":"catalog"}'

# A trusted destination binding for (catalog, dev) and one registered release.
call "$admin" POST /v1/destination-bindings "{\"service_id\":\"$svc\",\"environment_id\":\"$dev\",\"destination_type\":\"aws-ecs\",\"locator\":$loc,\"enabled\":true}" >/dev/null
call "$admin" POST "/v1/services/$svc/releases" "{\"source_commit\":\"$commit\",\"artifacts\":[{\"name\":\"image\",\"type\":\"oci-image\",\"digest\":\"$d1\",\"media_type\":\"application/vnd.oci.image.manifest.v1+json\",\"locator\":{\"registry\":\"registry.example.com\",\"repository\":\"acme/catalog\"}}]}" >/dev/null
# Two more release shapes, so the catalog contract is exercised beyond a single OCI image:
# the legacy image-only form, and one release with an OCI image plus a static bundle.
commit2=1111111111111111111111111111111111111111
commit3=2222222222222222222222222222222222222222
call "$admin" POST "/v1/services/$svc/releases" "{\"source_commit\":\"$commit2\",\"image_digest\":\"$d3\"}" >/dev/null
call "$admin" POST "/v1/services/$svc/releases" "{\"source_commit\":\"$commit3\",\"artifacts\":[{\"name\":\"app\",\"type\":\"oci-image\",\"digest\":\"$d2\",\"media_type\":\"application/vnd.oci.image.manifest.v1+json\",\"locator\":{\"registry\":\"registry.example.com\",\"repository\":\"acme/catalog\"}},{\"name\":\"site\",\"type\":\"static-bundle\",\"digest\":\"$d3\",\"media_type\":\"application/zip\",\"locator\":{\"bucket\":\"acme-artifacts\",\"key\":\"site/1.2.3/site.zip\",\"version_id\":\"3sL4kqtJlcpXroDTDmJ\"}}]}" >/dev/null

# A machine identity that may report for (catalog, dev) and (catalog, prod).
machine="$(json "$(call "$admin" POST /v1/machine-identities '{"name":"CI reporter"}')" id)"
call "$admin" PUT "/v1/machine-identities/$machine/source" '{"system":"github-actions","instance":"github.com"}' >/dev/null
g1="$(json "$(call "$admin" POST "/v1/machine-identities/$machine/grants" "{\"capability\":\"deployment.observation.report\",\"service_id\":\"$svc\",\"environment_id\":\"$dev\"}")" id)"
g2="$(json "$(call "$admin" POST "/v1/machine-identities/$machine/grants" "{\"capability\":\"deployment.observation.report\",\"service_id\":\"$svc\",\"environment_id\":\"$prod\"}")" id)"
expiry="$(date -u -d '+30 days' +%Y-%m-%dT%H:%M:%SZ)"
secret="$(json "$(call "$admin" POST "/v1/machine-identities/$machine/credentials" "{\"grant_ids\":[\"$g1\",\"$g2\"],\"expires_at\":\"$expiry\"}")" secret)"

report() { # report <run-id> <environment-slug> <digest> <destination-locator-json> <events-json>
  local body
  body="$(python3 - "$@" <<'PY'
import json, sys
run, env, digest, locator, events = sys.argv[1:6]
print(json.dumps({
  "schema": 1, "source": {"system": "github-actions", "instance": "github.com"},
  "run": {"id": run, "attempt": 1, "job": "deploy"}, "kind": "rollback" if run.startswith("rb") else "deploy",
  "target": {"service": {"slug": "catalog"}, "environment": {"slug": env}},
  "release": {"artifacts": [{"name": "image", "type": "oci-image", "digest": digest}], "sources": [{"commit": "0123456789abcdef0123456789abcdef01234567"}]},
  "destination": {"type": "aws-ecs", "locator": json.loads(locator)}, "events": json.loads(events)}))
PY
)"
  curl -sS -f -X POST -H "Authorization: Bearer $secret" -H 'Content-Type: application/json' -d "$body" "$base/v1/deployment-observations" >/dev/null
}
now="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
ev() { echo "{\"event_id\":\"$1\",\"sequence\":$2,\"kind\":\"$3\",\"occurred_at\":\"$now\",\"data\":$4}"; }
started="$(ev s 1 started '{}')"

# 1. succeeded, matching the registered release and the binding
report run-1 dev "$d1" "$loc" "[$started,$(ev f 2 finished '{"result":"succeeded","destination_effect":"changed","verification":{"performed":true,"method":"http-health","passed":true}}')]"
# 2. unregistered release, destination differs from the binding
report run-2 dev "$d2" '{"account_id":"123456789012","region":"us-east-1","cluster":"somewhere-else","service":"catalog"}' "[$started,$(ev f 2 finished '{"result":"succeeded","destination_effect":"changed"}')]"
# 3. failed, automatically rolled back and verified
report run-3 prod "$d3" "$loc" "[$started,$(ev f 2 finished '{"result":"rolled_back","destination_effect":"restored","failure":{"code":"health"},"rollback":{"attempted":true,"verified":true},"verification":{"performed":true,"method":"http-health","passed":false}}')]"
# 4. failed with an unverified rollback
report run-4 prod "$d2" "$loc" "[$started,$(ev f 2 finished '{"result":"failed","destination_effect":"unknown","failure":{"code":"rollout"},"rollback":{"attempted":true,"verified":false}}')]"
# 5. still in progress
report run-5 dev "$d1" "$loc" "[$started,$(ev p 2 progress '{"stage":"rollout"}')]"
# 6. disputed: two different finishing results
report run-6 dev "$d1" "$loc" "[$started,$(ev f1 2 finished '{"result":"succeeded","destination_effect":"changed"}'),$(ev f2 3 finished '{"result":"failed","destination_effect":"unknown","failure":{"code":"health"}}')]"
# 7. a manual rollback run, reported late (no start event)
report rb-7 prod "$d1" "$loc" "[$(ev f 2 finished '{"result":"succeeded","destination_effect":"changed"}')]"

# Platform engineering data, created after the reports above so the seeded runs keep their
# original binding comparison: a provider connection (registered, never contacted), and a
# second destination binding with a three-revision history (create, revise, disable).
call "$admin" POST /v1/provider-connections '{"name":"Corporate GitHub","provider_type":"github","enabled":true,"configuration":{"app_id":"12345","endpoint":"https://api.github.com"},"credential_references":{"private_key":"file:/run/secrets/github-app.pem"}}' >/dev/null
prodloc='{"account_id":"123456789012","region":"us-east-1","cluster":"catalog-prod","service":"catalog"}'
binding="$(json "$(call "$admin" POST /v1/destination-bindings "{\"service_id\":\"$svc\",\"environment_id\":\"$prod\",\"destination_type\":\"aws-ecs\",\"locator\":$prodloc,\"enabled\":true}")" id)"
prodloc2='{"account_id":"123456789012","region":"us-east-1","cluster":"catalog-prod","service":"catalog-v2"}'
call "$admin" PUT "/v1/destination-bindings/$binding" "{\"expected_revision\":1,\"destination_type\":\"aws-ecs\",\"locator\":$prodloc2,\"execution_connection_id\":null,\"enabled\":true}" >/dev/null
call "$admin" POST "/v1/destination-bindings/$binding/disable" '{"expected_revision":2}' >/dev/null

cd "$here"
LAUNCHPAD_CONTRACT_URL="$base" LAUNCHPAD_CONTRACT_TOKEN="$admin" npx vitest run test/live-contract.test.ts
