#!/bin/sh
# Emit one allowlisted report. Never include credentials or raw HTTP responses.
set +x
umask 077
attempted=$(date -u +%Y-%m-%dT%H:%M:%SZ)
digest=
report() {
  jq -cn --arg service "$SERVICE_ID" --arg env "$STAGING_ID" \
    --arg digest "$digest" --arg id "$DECISION_ID" --arg rev "$CONFIGURATION_REVISION" \
    --arg attempted "$attempted" --argjson outcome "$1" '
    {service_id:$service, source_environment_id:$env,
     candidate_digest:(if $digest == "" then null else $digest end),
     decision_id:$id, expected_configuration_revision:$rev,
     attempted_at:$attempted, stand_in_ran:null} + $outcome'
}
lookup_error() {
  report "$(jq -cn --arg error "$1" '{lookup_error:$error}')"
  exit 0
}

# Use the exact release object passed from staging, never a tag or source SHA.
digest=$(jq -ers --arg svc "$SERVICE_ID" '
  select(length == 1) | .[0] | select(.service_id == $svc)
  | [.artifacts[] | select(.type == "oci-image")]
  | select(length == 1) | .[0].digest
  | select(type == "string" and test("^sha256:[a-f0-9]{64}\\z"))
' staging-release.json 2>/dev/null) || lookup_error invalid_release
[ -n "$LAUNCHPAD_MACHINE_TOKEN" ] || lookup_error missing_credential
body=$(mktemp) || lookup_error local_error
trap 'rm -f "$body"' EXIT
code=$(printf 'Authorization: Bearer %s\n' "$LAUNCHPAD_MACHINE_TOKEN" |
  curl -q --silent --proto '=https' --max-time 15 --header @- --get \
    --data-urlencode "service_id=$SERVICE_ID" \
    --data-urlencode "source_environment_id=$STAGING_ID" \
    --data-urlencode "decision_id=$DECISION_ID" \
    --data-urlencode "configuration_revision=$CONFIGURATION_REVISION" \
    --data-urlencode "digest=$digest" \
    --output "$body" --write-out '%{http_code}' \
    "${LAUNCHPAD_ORIGIN%/}/v1/machine/promotion-advisory") || lookup_error transport
[ "$code" = 200 ] || lookup_error "http_$code"

# A historical pass can have an insufficient current advisory.
outcome=$(jq -ces --arg id "$DECISION_ID" --arg digest "$digest" '
  select(length == 1) | .[0]
  | select(.candidate_digest == $digest and (.decision.id | tostring) == $id)
  | select(.result == "pass" or .result == "fail" or .result == "insufficient_evidence")
  | select(.reason | test("^[a-z_]{1,80}\\z"))
  | select(.checked_at | test("^[0-9T:.+Z-]{20,40}\\z"))
  | select(.decision.baseline_id | type == "number")
  | select(.decision.configuration_revision == null or (.decision.configuration_revision | type == "number"))
  | {result, reason, checked_at, baseline_id:.decision.baseline_id,
     configuration_revision:.decision.configuration_revision}
' "$body" 2>/dev/null) || lookup_error invalid_response
report "$outcome"
