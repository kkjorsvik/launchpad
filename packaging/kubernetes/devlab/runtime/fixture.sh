#!/usr/bin/env bash
# Disposable namespaces and inert workload, only on the existing devlab Argo installation.
set -euo pipefail
k() { kubectl --context k3d-devlab -n lp-runtime "$@"; }
argo() { kubectl --context k3d-devlab -n lp-argo "$@"; }
first=sha256:9db2934886712d877c932e07249c75a59e6ca27adfbccc05261987a17bef2d63
second=sha256:644c1ad8fc45cc581ab1b5ea7ec1bebc9b037fd4801ad697ca124deb3f9c9332
repo=http://runtime-git.lp-runtime.svc.cluster.local/runtime.git
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"
git init -q -b main
mkdir manifests
for digest in "$first" "$second"; do
cat > manifests/app.yaml <<EOF
apiVersion: apps/v1
kind: Deployment
metadata:
  name: sleeper
spec:
  replicas: 2
  selector:
    matchLabels: {app: sleeper}
  template:
    metadata:
      labels: {app: sleeper}
    spec:
      automountServiceAccountToken: false
      securityContext:
        runAsNonRoot: true
        runAsUser: 10001
        seccompProfile: {type: RuntimeDefault}
      containers:
        - name: app
          image: docker.io/library/alpine@$digest
          command: ["sleep", "infinity"]
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities: {drop: ["ALL"]}
EOF
git add manifests
git -c user.name=devlab -c user.email=test@example.invalid commit -qm "Pin fixture $digest"
done
initial=$(git rev-parse HEAD~1)
next=$(git rev-parse HEAD)
git clone -q --bare . runtime.git
git --git-dir=runtime.git update-server-info
tar czf repo.tgz runtime.git
k create namespace lp-runtime
k create serviceaccount runtime-reader
k create role runtime-deployment --verb=get --resource=deployments.apps --resource-name=sleeper
k create role runtime-children --verb=list --resource=replicasets.apps,pods
for role in runtime-deployment runtime-children; do
  k create rolebinding "$role" --role="$role" --serviceaccount=lp-runtime:runtime-reader
done
k create configmap runtime-git --from-file=repo.tgz
k create -f - <<EOF
apiVersion: v1
kind: Pod
metadata:
  name: runtime-git
  labels: {app: runtime-git}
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
      configMap: {name: runtime-git}
EOF
k expose pod runtime-git --port=80
k wait --for=condition=Ready pod/runtime-git --timeout=120s
argo create -f - <<EOF
apiVersion: argoproj.io/v1alpha1
kind: AppProject
metadata: {name: lp-runtime}
spec:
  sourceRepos: ["$repo"]
  destinations:
    - {namespace: lp-runtime, server: "https://kubernetes.default.svc"}
  namespaceResourceWhitelist:
    - {group: apps, kind: Deployment}
  roles:
    - name: reader
      policies: ["p, proj:lp-runtime:reader, applications, get, lp-runtime/sleeper, allow"]
---
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata: {name: sleeper}
spec:
  project: lp-runtime
  source: {repoURL: "$repo", path: manifests, targetRevision: "$initial"}
  destination: {server: "https://kubernetes.default.svc", namespace: lp-runtime}
  syncPolicy: {automated: {}}
EOF
echo "initial=$initial next=$next"
argo wait --for=jsonpath='{.status.sync.status}'=Synced application/sleeper --timeout=120s
k rollout status deployment/sleeper --timeout=180s
