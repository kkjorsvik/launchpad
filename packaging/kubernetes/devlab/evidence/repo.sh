#!/usr/bin/env bash
# Run against a fresh disposable lp-argo installation only.
set -euo pipefail
k() { kubectl --context k3d-devlab -n lp-argo "$@"; }
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"
git init -q -b main
mkdir manifests
cat > manifests/proof.yaml <<'YAML'
apiVersion: v1
kind: ConfigMap
metadata:
  name: lp-proof
data:
  digest: sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
YAML
git add manifests
git -c user.name=devlab -c user.email=test@example.invalid commit -qm proof
revision=$(git rev-parse HEAD)
git clone --bare -q . proof.git
git --git-dir=proof.git update-server-info
tar czf repo.tgz proof.git
k create configmap proof-repo --from-file=repo.tgz
k create -f - <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: proof-git
  labels: {app: proof-git}
spec:
  automountServiceAccountToken: false
  containers:
    - name: git
      image: docker.io/library/nginx:alpine
      command: [sh, -ec, "cd /usr/share/nginx/html && tar xzf /repo/repo.tgz && exec nginx -g 'daemon off;'"]
      volumeMounts:
        - {name: repo, mountPath: /repo}
  volumes:
    - name: repo
      configMap: {name: proof-repo}
YAML
k expose pod proof-git --port=80
k wait --for=condition=Ready pod/proof-git --timeout=120s
kubectl --context k3d-devlab create namespace lp-proof
k create -f - <<YAML
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata:
  name: lp-proof
spec:
  project: default
  source:
    repoURL: http://proof-git.lp-argo.svc.cluster.local/proof.git
    path: manifests
    targetRevision: $revision
  destination:
    server: https://kubernetes.default.svc
    namespace: lp-proof
  syncPolicy:
    automated: {}
YAML
echo "$revision"
k wait --for=jsonpath='{.status.sync.status}'=Synced application/lp-proof --timeout=120s
