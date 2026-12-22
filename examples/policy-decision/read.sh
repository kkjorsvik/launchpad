#!/bin/sh
# Supply the trusted HTTPS origin and scoped credential through CI settings.
set +x
set -eu
: "${LAUNCHPAD_ORIGIN:?}" "${LAUNCHPAD_MACHINE_TOKEN:?}" "${1:?service}" "${2:?environment}" "${3:?decision}"
body=$(mktemp)
trap 'rm -f "$body"' EXIT
code=$(printf 'Authorization: Bearer %s\n' "$LAUNCHPAD_MACHINE_TOKEN" |
  curl -q --silent --show-error --proto '=https' --max-time 15 \
    --header @- --get --data-urlencode "service_id=$1" \
    --data-urlencode "environment_id=$2" --data-urlencode "decision_id=$3" \
    --output "$body" --write-out '%{http_code}' \
    "${LAUNCHPAD_ORIGIN%/}/v1/machine/policy-decisions") || {
  echo 'Transport error' >&2
  exit 2
}
case "$code" in
  200) cat "$body" ;;
  401) echo 'Authentication failed' >&2; exit 3 ;;
  404) echo 'Decision unavailable in this scope' >&2; exit 4 ;;
  *) echo "Lookup failed (HTTP $code)" >&2; exit 5 ;;
esac
