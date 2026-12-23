#!/bin/sh
# Offline projection and redaction checks. No real token or network.
set -eu
here=$(CDPATH='' cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cd "$tmp"
export PATH="$tmp:$PATH" SERVICE_ID=svc_test STAGING_ID=env_test
export DECISION_ID=42 CONFIGURATION_REVISION=3 LAUNCHPAD_ORIGIN=https://fixture.invalid
export LAUNCHPAD_MACHINE_TOKEN=fixture-secret
digest="sha256:$(printf '%064d' 1)"
jq -n --arg digest "$digest" '{service_id:"svc_test",artifacts:[{type:"oci-image",digest:$digest}]}' > staging-release.json
cat >curl <<'STUB'
#!/bin/sh
set -eu
case "$*" in *fixture-secret*) exit 1;; esac
grep -qx 'Authorization: Bearer fixture-secret'
while [ "$1" != --output ]; do shift; done
cp reply "$2"
printf '%s' "$status"
STUB
chmod +x curl
check() {
  status="$1" sh "$here/advisory.sh" >report
  jq -e "$2" report >/dev/null
  if grep -qE 'fixture-secret|private-body' report; then exit 1; fi
}
cat >reply <<JSON
{"candidate_digest":"$digest","checked_at":"2026-12-23T04:00:00Z",
 "result":"insufficient_evidence","reason":"argo_stale","private":"private-body",
 "decision":{"id":42,"baseline_id":7,"configuration_revision":3,"verdict":"pass"}}
JSON
check 200 '.result=="insufficient_evidence" and .reason=="argo_stale" and .baseline_id==7 and .configuration_revision==3 and .stand_in_ran==null and .lookup_error==null'
echo 'private-body' >reply
check 503 '.lookup_error=="http_503" and (has("result")|not) and .checked_at==null'
check 200 '.lookup_error=="invalid_response"'
jq '.artifacts += .artifacts' staging-release.json >ambiguous
mv ambiguous staging-release.json
check 200 '.lookup_error=="invalid_release" and .candidate_digest==null'
