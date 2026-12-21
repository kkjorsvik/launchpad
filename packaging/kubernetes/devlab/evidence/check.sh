#!/usr/bin/env bash
# Dedicated disposable installation only. Use a short-lived read-only account.
set -euo pipefail
umask 077
cd "$(dirname "$0")/../../../.."
k() { kubectl --context k3d-devlab -n lp-argo "$@"; }
work=$(mktemp -d)
export LP_PROOF_BINARY="$work/launchpad-check-argo"
(cd platform && go build -o "$LP_PROOF_BINARY" ./cmd/launchpad-check-argo)
k port-forward --address 127.0.0.1 svc/argocd-server 38445:443 >"$work/forward" 2>&1 &
pf=$!
trap 'kill "$pf" 2>/dev/null || true; rm -rf "$work"' EXIT
k get secret argocd-secret -o jsonpath='{.data.tls\.crt}' | base64 -d >"$work/ca"
export LP_PROOF_CA="$work/ca"
revision=$(k get application lp-proof -o jsonpath='{.spec.source.targetRevision}')
[[ "$revision" =~ ^[0-9a-f]{40}$ ]]
export LP_PROOF_REVISION="$revision"
digest=$(kubectl --context k3d-devlab -n lp-proof get configmap lp-proof -o jsonpath='{.data.digest}')
[[ "$digest" == sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa ]]
sleep 2
kill -0 "$pf"
token=$(k get secret argocd-initial-admin-secret -o jsonpath='{.data.password}' | python3 -c '
import base64,json,os,ssl,sys,urllib.request
ctx=ssl.create_default_context(cafile=os.environ["LP_PROOF_CA"])
class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self,*args): return None
opener=urllib.request.build_opener(urllib.request.ProxyHandler({}),NoRedirect(),urllib.request.HTTPSHandler(context=ctx))
def post(path,data,auth=""):
    req=urllib.request.Request("https://localhost:38445/api/v1/"+path,json.dumps(data).encode(),{"Content-Type":"application/json"})
    if auth: req.add_header("Authorization","Bearer "+auth)
    return json.load(opener.open(req,timeout=8))["token"]
admin=post("session",{"username":"admin","password":base64.b64decode(sys.stdin.read()).decode()})
print(post("account/launchpad/token",{"expiresIn":600},admin))
')
[[ -n "$token" ]]
LP_PROOF_TOKEN="$token" GOFLAGS='-v -count=1 -run=^TestArgoObservation$' ./platform/scripts/test-postgres-integration.sh
