#!/bin/sh
# Report only. No command in this step can authorize or veto a promotion.
set +x
lookup_error() {
  printf '{"lookup_error":"%s"}\n' "$1"
  exit 0
}
[ -n "$LAUNCHPAD_MACHINE_TOKEN" ] || lookup_error missing_credential
body=$(mktemp) || lookup_error local_error
trap 'rm -f "$body"' EXIT
code=$(printf 'Authorization: Bearer %s\n' "$LAUNCHPAD_MACHINE_TOKEN" |
  curl -q --silent --proto '=https' --max-time 15 --header @- --get \
    --data-urlencode "service_id=$SERVICE_ID" \
    --data-urlencode "source_environment_id=$STAGING_ID" \
    --data-urlencode "decision_id=$DECISION_ID" \
    --data-urlencode "configuration_revision=$CONFIGURATION_REVISION" \
    --data-urlencode "digest=$IMAGE_DIGEST" \
    --output "$body" --write-out '%{http_code}' \
    "${LAUNCHPAD_ORIGIN%/}/v1/machine/promotion-advisory") || lookup_error transport
[ "$code" = 200 ] || lookup_error "http_$code"
jq -ce 'select(.result == "pass" or .result == "fail" or .result == "insufficient_evidence")
  | select(.reason | type == "string")
  | {result, reason, decision_id: .decision.id}' "$body" 2>/dev/null || lookup_error invalid_response
exit 0
