#!/usr/bin/env bash
# Disposable kind or k3d evaluation. Never reads or changes an existing cluster
# or kubeconfig. Images are built/loaded locally, never pushed.
set -euo pipefail
umask 077
cd "$(dirname "$0")/../../.."
repo="$PWD"
mode="${1:-kind}"
rc_rehearsal=false
if [[ "$mode" == k3s-rc ]]; then mode=k3s; rc_rehearsal=true; fi
case "$mode" in kind|k3s) ;; *) echo "usage: $0 [kind|k3s|k3s-rc]" >&2; exit 64 ;; esac
[[ $# -le 1 ]]

work="$(mktemp -d)"
cluster="lp-kube-$(openssl rand -hex 6)"
context="kind-$cluster"
if [[ "$mode" == k3s ]]; then context="k3d-$cluster"; fi
k3s_image="docker.io/rancher/k3s:v1.35.3-k3s1"
namespace=launchpad-evaluation
platform_image="docker.io/library/lp-kube-platform:$cluster"
stub_image="docker.io/library/lp-kube-stub:$cluster"
upgrade_image="docker.io/library/lp-kube-upgrade:$cluster"
node_image="kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5"
postgres_image="docker.io/library/postgres:17-alpine"
export KUBECONFIG="$work/kubeconfig"
# Use the explicitly selected local engine. In a rootless Podman environment
# invoke this script in a delegated systemd user scope (see README).
engine=docker
if [[ "${KIND_EXPERIMENTAL_PROVIDER:-}" == podman ]]; then
  engine=podman
elif docker version 2>/dev/null | grep -qi podman; then
  engine=podman
fi
export KIND_EXPERIMENTAL_PROVIDER="$engine"
# Prevent inherited app/identity configuration from reaching the test.
while IFS= read -r key; do
  case "$key" in LAUNCHPAD_*|WORKOS_*) unset "$key" ;; esac
done < <(compgen -e)
kc=(kubectl --kubeconfig "$KUBECONFIG" --context "$context")
kn=("${kc[@]}" --namespace "$namespace")
pf_pid=""
created=false

finish() {
  local rc=$?
  trap - EXIT
  if [[ -n "$pf_pid" ]]; then kill "$pf_pid" 2>/dev/null || true; wait "$pf_pid" 2>/dev/null || true; fi
  if ((rc != 0)); then
    # Only status and events, never Secrets or raw application output.
    "${kn[@]}" get pods,deployments,jobs,services 2>/dev/null || true
    echo "disposable Kubernetes evaluation failed" >&2
  fi
  if [[ "$created" == true ]]; then
    if [[ "$mode" == kind ]]; then
      kind delete cluster --name "$cluster" --kubeconfig "$KUBECONFIG" || rc=1
    else
      k3d cluster delete "$cluster" || rc=1
    fi
  fi
  for image in "$platform_image" "$stub_image" "$upgrade_image"; do
    if "$engine" image inspect "$image" >/dev/null 2>&1; then
      "$engine" rmi "$image" >/dev/null 2>&1 || rc=1
    fi
  done
  # The path is a private directory created by this run, never user supplied.
  rm -rf -- "$work"
  exit "$rc"
}
trap finish EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

cluster_tool=kind
if [[ "$mode" == k3s ]]; then cluster_tool=k3d; fi
for binary in "$cluster_tool" kubectl go openssl python3 curl timeout "$engine"; do command -v "$binary" >/dev/null; done
if [[ "$mode" == kind ]] && kind get clusters | grep -Fxq "$cluster"; then
  echo "refusing an existing kind cluster" >&2
  exit 1
fi
if [[ "$mode" == k3s ]]; then
  case "${DOCKER_HOST:-unix:///var/run/docker.sock}" in
    unix:///*) ;;
    *) echo "K3s evaluation requires a local Unix Docker socket" >&2; exit 1 ;;
  esac
  if k3d cluster list "$cluster" --no-headers >/dev/null 2>&1; then
    echo "refusing an existing k3d cluster" >&2
    exit 1
  fi
fi
created=true
echo "== create disposable $mode cluster $cluster ($engine)"
if [[ "$mode" == kind ]]; then
  kind create cluster --name "$cluster" --image "$node_image" --wait 180s --kubeconfig "$KUBECONFIG"
else
  # No default kubeconfig updates and no published workload ports.
  # k3d needs a local Docker-compatible engine; on Podman explicitly select
  # the local socket through DOCKER_HOST.
  api_port="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')"
  k3d cluster create "$cluster" --image "$k3s_image" --api-port "127.0.0.1:$api_port" \
    --no-lb --k3s-arg '--disable=traefik@server:0' --k3s-arg '--disable=servicelb@server:0' \
    --kubeconfig-update-default=false --kubeconfig-switch-context=false --timeout 180s
  k3d kubeconfig get "$cluster" >"$KUBECONFIG"
fi
[[ "$("${kc[@]}" config current-context)" == "$context" ]]
"${kc[@]}" create namespace "$namespace"
"${kc[@]}" label namespace "$namespace" pod-security.kubernetes.io/enforce=restricted
echo "== build and load local images"
"$engine" build -f "$repo/packaging/platform/Dockerfile" --target platform -t "$platform_image" "$repo" >/dev/null
"$engine" build -f "$repo/packaging/platform/Dockerfile" --target smoke-idp-stub -t "$stub_image" "$repo" >/dev/null
# Podman normalizes bare tags to localhost and its multi-image save can
# alias image names during kind import. Use explicit Docker-compatible names
# and separate imports; protect the actual PostgreSQL image identity.
for image in "$platform_image" "$stub_image"; do
  if [[ "$mode" == kind ]]; then
    kind load docker-image --name "$cluster" "$image"
  else
    "$engine" save -o "$work/image.tar" "$image"
    k3d image import --mode direct --cluster "$cluster" "$work/image.tar"
    rm "$work/image.tar"
  fi
done
# Docker's containerd image store can export an incomplete multi-platform
# archive for a registry image. Let kind's kubelet pull PostgreSQL directly
# in Docker CI. On rootless Podman, retain the locally tested import path.
if [[ "$engine" == podman && "$mode" == kind ]]; then
  "$engine" image inspect "$postgres_image" >/dev/null 2>&1 || "$engine" pull "$postgres_image"
  kind load docker-image --name "$cluster" "$postgres_image"
fi

# Build in a private temporary tree: never edit or generate secrets in the
# tracked Kustomize directories.
cp -a packaging/kubernetes "$work/manifests"
mkdir "$work/manifests/smoke" "$work/manifests/bootstrap-smoke"
cat >"$work/manifests/smoke/kustomization.yaml" <<YAML
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - ../tests
images:
  - name: launchpad-platform
    newName: docker.io/library/lp-kube-platform
    newTag: $cluster
  - name: launchpad-idp-stub
    newName: docker.io/library/lp-kube-stub
    newTag: $cluster
YAML
if [[ "$mode" == k3s ]]; then
  # Deliberate test-only persistent volume. The shipped evaluation remains
  # disposable emptyDir; simulate a separately managed database with PVC.
  cat >>"$work/manifests/smoke/kustomization.yaml" <<'YAML'
patches:
  - target:
      kind: Deployment
      name: launchpad-evaluation-postgres
    patch: |-
      - op: replace
        path: /spec/template/spec/volumes/0
        value:
          name: data
          persistentVolumeClaim:
            claimName: evaluation-data
YAML
  cat >"$work/pvc.yaml" <<'YAML'
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: evaluation-data
spec:
  accessModes: [ReadWriteOnce]
  resources:
    requests:
      storage: 1Gi
YAML
  "${kn[@]}" apply -f "$work/pvc.yaml"
fi
cat >"$work/manifests/bootstrap-smoke/kustomization.yaml" <<YAML
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - ../bootstrap
images:
  - name: launchpad-platform
    newName: docker.io/library/lp-kube-platform
    newTag: $cluster
YAML

if [[ "$rc_rehearsal" == true ]]; then
  # Test-only private CA and verified PostgreSQL TLS; both serve and bootstrap
  # receive the same read-only CA mount. Keys never enter tracked files.
  openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj /CN=rc-db-ca \
    -keyout "$work/ca.key" -out "$work/ca.crt" >/dev/null 2>&1
  openssl req -newkey rsa:2048 -nodes -subj /CN=launchpad-evaluation-postgres \
    -keyout "$work/db.key" -out "$work/db.csr" >/dev/null 2>&1
  printf 'subjectAltName=DNS:launchpad-evaluation-postgres\nextendedKeyUsage=serverAuth\n' >"$work/db.ext"
  openssl x509 -req -in "$work/db.csr" -CA "$work/ca.crt" -CAkey "$work/ca.key" \
    -CAcreateserial -days 2 -extfile "$work/db.ext" -out "$work/db.crt" >/dev/null 2>&1
  "${kn[@]}" create secret generic rc-postgres-tls --from-file=tls.crt="$work/db.crt" --from-file=tls.key="$work/db.key"
  "${kn[@]}" create configmap rc-db-ca --from-file=ca.crt="$work/ca.crt"
  cat >>"$work/manifests/smoke/kustomization.yaml" <<'YAML'
  - target:
      kind: Deployment
      name: launchpad-evaluation-postgres
    patch: |-
      - op: add
        path: /spec/template/spec/volumes/-
        value:
          name: db-tls
          secret:
            secretName: rc-postgres-tls
            defaultMode: 0440
      - op: add
        path: /spec/template/spec/containers/0/volumeMounts/-
        value:
          name: db-tls
          mountPath: /tls
          readOnly: true
      - op: add
        path: /spec/template/spec/containers/0/args
        value: ["postgres", "-c", "ssl=on", "-c", "ssl_cert_file=/tls/tls.crt", "-c", "ssl_key_file=/tls/tls.key"]
  - target:
      kind: Deployment
      name: launchpad
    patch: |-
      - op: add
        path: /spec/template/spec/volumes/-
        value:
          name: db-ca
          configMap:
            name: rc-db-ca
      - op: add
        path: /spec/template/spec/containers/0/volumeMounts/-
        value:
          name: db-ca
          mountPath: /db-ca
          readOnly: true
YAML
  cat >>"$work/manifests/bootstrap-smoke/kustomization.yaml" <<'YAML'
patches:
  - target:
      kind: Job
      name: launchpad-bootstrap
    patch: |-
      - op: add
        path: /spec/template/spec/volumes
        value:
          - name: db-ca
            configMap:
              name: rc-db-ca
      - op: add
        path: /spec/template/spec/containers/0/volumeMounts
        value:
          - name: db-ca
            mountPath: /db-ca
            readOnly: true
YAML
fi

# Random loopback port for the test-only browser configuration and forwarding.
port="$(python3 - <<'PY'
import socket
with socket.socket() as s:
    s.bind(("127.0.0.1", 0))
    print(s.getsockname()[1])
PY
)"
base="http://127.0.0.1:$port"
pw="$(openssl rand -hex 32)"
db_tls="sslmode=disable"
if [[ "$rc_rehearsal" == true ]]; then db_tls="sslmode=verify-full&sslrootcert=/db-ca/ca.crt"; fi
cat >"$work/config.env" <<ENV
LAUNCHPAD_ORGANIZATION_ID=smoke
LAUNCHPAD_ORGANIZATION_SLUG=smoke
LAUNCHPAD_ORGANIZATION_NAME=Kubernetes disposable smoke
LAUNCHPAD_AUTH_PROVIDER=workos
WORKOS_CLIENT_ID=client_smoke
WORKOS_ISSUER=http://127.0.0.1:9000
WORKOS_JWKS_URL=http://127.0.0.1:9000/jwks
WORKOS_USERINFO_URL=http://127.0.0.1:9000/userinfo
WORKOS_REDIRECT_URI=$base/auth/callback
WORKOS_LOGOUT_REDIRECT_URI=$base/
LAUNCHPAD_BROWSER_ORIGIN=$base
ENV
cat >"$work/secret.env" <<ENV
LAUNCHPAD_DATABASE_URL=postgres://launchpad:$pw@launchpad-evaluation-postgres:5432/launchpad?$db_tls
WORKOS_COOKIE_PASSWORD=$(openssl rand -hex 32)
ENV
printf 'POSTGRES_PASSWORD=%s\n' "$pw" >"$work/postgres.env"
printf 'LAUNCHPAD_BOOTSTRAP_SUBJECT=smoke-admin\n' >"$work/bootstrap.env"
unset pw
"${kn[@]}" create configmap launchpad-config --from-env-file="$work/config.env"
"${kn[@]}" create secret generic launchpad-secrets --from-env-file="$work/secret.env"
"${kn[@]}" create secret generic launchpad-evaluation-postgres --from-env-file="$work/postgres.env"
"${kn[@]}" create secret generic launchpad-bootstrap --from-env-file="$work/bootstrap.env"

echo "== render and server-validate base, evaluation and bootstrap"
for variant in base evaluation bootstrap; do
  kubectl kustomize "$work/manifests/$variant" >/dev/null
  "${kn[@]}" apply --dry-run=server -k "$work/manifests/$variant" >/dev/null
done
"${kn[@]}" apply --dry-run=server -k "$work/manifests/smoke" >/dev/null
"${kn[@]}" apply -k "$work/manifests/smoke"
"${kn[@]}" rollout status deployment/launchpad-evaluation-postgres --timeout=180s
"${kn[@]}" rollout status deployment/launchpad --timeout=240s
"${kn[@]}" apply -k "$work/manifests/bootstrap-smoke"
"${kn[@]}" wait --for=condition=complete job/launchpad-bootstrap --timeout=100s
"${kn[@]}" delete job launchpad-bootstrap --wait=true
"${kn[@]}" delete secret launchpad-bootstrap

echo "== probe and report through ClusterIP service port-forward"
"${kn[@]}" port-forward --address 127.0.0.1 service/launchpad "$port:8080" >"$work/forward.log" 2>&1 &
pf_pid=$!
for ((attempt=0; attempt<30; attempt++)); do
  if [[ "$(curl -fsS --max-time 2 "$base/ready" 2>/dev/null || true)" == '{"ready":true}' ]]; then break; fi
  sleep 1
done
[[ "$(curl -fsS --max-time 3 "$base/health")" == '{"ok":true}' ]]
[[ "$(curl -fsS --max-time 3 "$base/ready")" == '{"ready":true}' ]]
[[ "$(curl -sS -o /dev/null -w '%{http_code}' --max-time 3 "$base/metrics")" == 404 ]]
metrics="$("${kn[@]}" exec deployment/launchpad -c platform -- /launchpad-helper get http://127.0.0.1:8767/metrics)"
grep -q '^launchpad_ready 1$' <<<"$metrics"
[[ "$("${kn[@]}" get service launchpad -o jsonpath='{.spec.type}')" == ClusterIP ]]
[[ "$("${kn[@]}" get service launchpad -o jsonpath='{.spec.ports[*].port}')" == 8080 ]]
[[ "$("${kn[@]}" get deployment launchpad -o jsonpath='{.spec.template.spec.automountServiceAccountToken}')" == false ]]
pod_ip="$("${kn[@]}" get pod -l app.kubernetes.io/name=launchpad,app.kubernetes.io/component=platform -o jsonpath='{.items[0].status.podIP}')"
pod_volumes="$("${kn[@]}" get pod -l app.kubernetes.io/name=launchpad,app.kubernetes.io/component=platform -o jsonpath='{.items[0].spec.volumes[*].name}')"
[[ -n "$pod_ip" && "$pod_volumes" != *kube-api-access* ]]
echo "== verify ClusterIP from an approved peer and Pod-IP metrics isolation"
# A restricted peer with no API token. The helper is used as an idle process
# and can only dial loopback as a relay; exec runs its normal GET client.
"${kn[@]}" apply -f - <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: launchpad-api-peer
  labels:
    launchpad.io/api-client: "true"
spec:
  serviceAccountName: launchpad
  automountServiceAccountToken: false
  restartPolicy: Never
  securityContext:
    runAsNonRoot: true
    runAsUser: 65532
    runAsGroup: 65532
    seccompProfile:
      type: RuntimeDefault
  containers:
    - name: peer
      image: $platform_image
      imagePullPolicy: Never
      command: ["/launchpad-helper"]
      args: ["forward", "127.0.0.1:9999", "127.0.0.1:1"]
      resources:
        requests: {cpu: 25m, memory: 16Mi}
        limits: {cpu: 250m, memory: 64Mi}
      securityContext:
        allowPrivilegeEscalation: false
        readOnlyRootFilesystem: true
        capabilities:
          drop: [ALL]
YAML
"${kn[@]}" wait --for=condition=Ready pod/launchpad-api-peer --timeout=60s
[[ "$("${kn[@]}" exec pod/launchpad-api-peer -- /launchpad-helper get http://launchpad:8080/health)" == '{"ok":true}' ]]
if "${kn[@]}" exec pod/launchpad-api-peer -- /launchpad-helper get "http://$pod_ip:8767/metrics" >/dev/null 2>&1; then
  echo "metrics reachable from peer pod" >&2
  exit 1
fi
[[ "$("${kn[@]}" exec pod/launchpad-api-peer -- /launchpad-helper get http://launchpad:8080/health)" == '{"ok":true}' ]]
if [[ "$mode" == k3s ]]; then
  [[ "$("${kn[@]}" exec pod/launchpad-api-peer -- /launchpad-helper get "http://$pod_ip:8080/health")" == '{"ok":true}' ]]
  "${kn[@]}" label pod launchpad-api-peer launchpad.io/api-client-
  # Allow the network-policy controller to converge; require a denied
  # direct Pod-IP connection, not merely a service routing failure.
  denied=false
  for ((attempt=0; attempt<10; attempt++)); do
    if ! "${kn[@]}" exec pod/launchpad-api-peer -- /launchpad-helper get "http://$pod_ip:8080/health" >/dev/null 2>&1; then
      denied=true
      break
    fi
    sleep 1
  done
  [[ "$denied" == true ]]
  "${kn[@]}" label pod launchpad-api-peer launchpad.io/api-client=true
  for ((attempt=0; attempt<10; attempt++)); do
    if [[ "$("${kn[@]}" exec pod/launchpad-api-peer -- /launchpad-helper get "http://$pod_ip:8080/health" 2>/dev/null || true)" == '{"ok":true}' ]]; then break; fi
    sleep 1
  done
  [[ "$("${kn[@]}" exec pod/launchpad-api-peer -- /launchpad-helper get "http://$pod_ip:8080/health")" == '{"ok":true}' ]]
fi
"${kn[@]}" delete pod launchpad-api-peer --wait=true

# The stub has no Service or external port. Only exec in the same Pod can mint
# this synthetic test token. Never print it or put it on the CLI.
admin="$("${kn[@]}" exec deployment/launchpad -c idp-stub -- /launchpad-helper get 'http://127.0.0.1:9000/mint?sub=smoke-admin')"
(cd platform && CGO_ENABLED=0 go build -trimpath -o "$work/launchpad-report" ./cmd/launchpad-report)
LAUNCHPAD_SMOKE_ADMIN_TOKEN="$admin" python3 packaging/platform/scripts/reporting-evaluation.py --url "$base" --reporter "$work/launchpad-report"
if [[ "$rc_rehearsal" == true ]]; then
  echo "== exercise an externally executed HTTP workload and machine audit history"
  LAUNCHPAD_SMOKE_ADMIN_TOKEN="$admin" python3 packaging/kubernetes/scripts/rc-delivery.py \
    --url "$base" --reporter "$work/launchpad-report" --context "$context" --work "$work" --revision "$(git rev-parse HEAD)"
  dbexec=("${kn[@]}" exec deployment/launchpad-evaluation-postgres --)
  [[ "$("${dbexec[@]}" psql -U launchpad -d launchpad -At -c "SELECT count(*) FROM pg_stat_ssl WHERE ssl")" -gt 0 ]]
  echo "== rehearse PostgreSQL backup, verified fresh database restore and audit preservation"
  "${dbexec[@]}" pg_dump -U launchpad -d launchpad -Fc >"$work/rc.dump"
  sha256sum "$work/rc.dump" >"$work/rc.dump.sha256"
  sha256sum -c "$work/rc.dump.sha256" >/dev/null
  "${kn[@]}" exec -i deployment/launchpad-evaluation-postgres -- pg_restore --list <"$work/rc.dump" >"$work/rc.dump.list"
  grep -q 'TABLE DATA.*audit_events' "$work/rc.dump.list"
  "${dbexec[@]}" createdb -U launchpad rc_restored
  "${kn[@]}" exec -i deployment/launchpad-evaluation-postgres -- pg_restore -U launchpad -d rc_restored --exit-on-error <"$work/rc.dump"
  query='SELECT (SELECT count(*) FROM organizations), (SELECT count(*) FROM releases), (SELECT count(*) FROM deployment_observations), (SELECT count(*) FROM deployment_observation_events), (SELECT count(*) FROM audit_events), (SELECT count(*) FROM schema_migrations)'
  original="$("${dbexec[@]}" psql -U launchpad -d launchpad -At -c "$query")"
  restored="$("${dbexec[@]}" psql -U launchpad -d rc_restored -At -c "$query")"
  [[ "$original" == "$restored" ]]
  ledger_count="$("${dbexec[@]}" psql -U launchpad -d launchpad -At -c "SELECT count(*) FROM schema_migrations")"
  [[ "$ledger_count" == "$(find platform/storage/postgres/migrations -name '*.sql' | wc -l | tr -d '[:space:]')" ]]
  echo "PASS: PostgreSQL verified TLS, backup checksum, fresh restore, ledger and history counts"
fi
if [[ "$mode" == k3s ]]; then
  echo "== verify database outage, persisted data and API shutdown/restart"
  db_pod="$("${kn[@]}" get pod -l app.kubernetes.io/name=launchpad-evaluation-postgres -o jsonpath='{.items[0].metadata.name}')"
  "${kn[@]}" scale deployment/launchpad-evaluation-postgres --replicas=0
  "${kn[@]}" wait --for=delete "pod/$db_pod" --timeout=90s
  for ((attempt=0; attempt<20; attempt++)); do
    if [[ "$(curl -sS -o /dev/null -w '%{http_code}' --max-time 3 "$base/ready" || true)" == 503 ]]; then break; fi
    sleep 1
  done
  [[ "$(curl -sS -o /dev/null -w '%{http_code}' --max-time 3 "$base/ready")" == 503 ]]
  [[ "$(curl -fsS --max-time 3 "$base/health")" == '{"ok":true}' ]]
  "${kn[@]}" scale deployment/launchpad-evaluation-postgres --replicas=1
  "${kn[@]}" rollout status deployment/launchpad-evaluation-postgres --timeout=180s
  "${kn[@]}" rollout status deployment/launchpad --timeout=180s
  # Let the existing connection pool recover.
  for ((attempt=0; attempt<30; attempt++)); do
    if [[ "$(curl -fsS --max-time 3 "$base/ready" 2>/dev/null || true)" == '{"ready":true}' ]]; then break; fi
    sleep 1
  done
  [[ "$(curl -fsS --max-time 3 "$base/ready")" == '{"ready":true}' ]]
  # Verify prior bootstrap and observation rows after the DB Pod replacement.
  LAUNCHPAD_SMOKE_ADMIN_TOKEN="$admin" python3 - "$base" <<'PYREAD'
import json, os, sys, urllib.request
request = urllib.request.Request(sys.argv[1] + "/v1/deployment-observations",
    headers={"Authorization": "Bearer " + os.environ["LAUNCHPAD_SMOKE_ADMIN_TOKEN"]})
with urllib.request.urlopen(request, timeout=10) as response:
    assert len(json.load(response)["items"]) >= 3
PYREAD
fi
unset admin
metrics="$("${kn[@]}" exec deployment/launchpad -c platform -- /launchpad-helper get http://127.0.0.1:8767/metrics)"
grep -Eq '^launchpad_http_requests_total\{route="observation_reporting",status="201"\} [1-9][0-9]*$' <<<"$metrics"
[[ "$(curl -sS -o /dev/null -w '%{http_code}' --max-time 3 -X POST "$base/internal/v1/jobs/claim")" == 404 ]]
if [[ "$mode" == k3s ]]; then
  # Check the platform's sanitized graceful stop marker with no raw log dump,
  # and require the Pod to be removed within its termination budget.
  pod="$("${kn[@]}" get pod -l app.kubernetes.io/name=launchpad,app.kubernetes.io/component=platform -o jsonpath='{.items[0].metadata.name}')"
  timeout 50s "${kn[@]}" logs --follow "pod/$pod" -c platform 2>/dev/null |
    grep -F '"msg":"server_stopped"' >"$work/shutdown-marker" &
  shutdown_pid=$!
  "${kn[@]}" scale deployment/launchpad --replicas=0
  "${kn[@]}" wait --for=delete "pod/$pod" --timeout=45s
  wait "$shutdown_pid"
  [[ -s "$work/shutdown-marker" ]]
  echo "PASS: K3s NetworkPolicy, persistent PostgreSQL recovery and bounded platform shutdown"
  if [[ "$rc_rehearsal" == true ]]; then
    # Restart the same reviewed image against the persisted schema (not a
    # cross-version upgrade); recheck history and the unchanged ledger.
    kill "$pf_pid" 2>/dev/null || true
    wait "$pf_pid" 2>/dev/null || true
    pf_pid=""
    "${kn[@]}" scale deployment/launchpad --replicas=1
    "${kn[@]}" rollout status deployment/launchpad --timeout=180s
    "${kn[@]}" port-forward --address 127.0.0.1 service/launchpad "$port:8080" >"$work/forward.log" 2>&1 &
    pf_pid=$!
    for ((attempt=0; attempt<30; attempt++)); do
      if [[ "$(curl -fsS --max-time 2 "$base/ready" 2>/dev/null || true)" == '{"ready":true}' ]]; then break; fi
      sleep 1
    done
    [[ "$(curl -fsS --max-time 3 "$base/ready")" == '{"ready":true}' ]]
    [[ "$ledger_count" == "$("${dbexec[@]}" psql -U launchpad -d launchpad -At -c "SELECT count(*) FROM schema_migrations")" ]]
    [[ "$original" == "$("${dbexec[@]}" psql -U launchpad -d launchpad -At -c "$query")" ]]
    echo "PASS: same-image platform restart preserves migrations and delivery history"
    echo "== rehearse reviewed image replacement with explicit v0.1.0 version metadata"
    revision="$(git rev-parse HEAD)"
    "$engine" build -f "$repo/packaging/platform/Dockerfile" --target platform \
      --build-arg LAUNCHPAD_VERSION=v0.1.0 --build-arg LAUNCHPAD_REVISION="$revision" \
      -t "$upgrade_image" "$repo" >/dev/null
    "$engine" save -o "$work/upgrade.tar" "$upgrade_image"
    k3d image import --mode direct --cluster "$cluster" "$work/upgrade.tar"
    # No overlapping platform instances; change both native sidecar and API.
    pod="$("${kn[@]}" get pod -l app.kubernetes.io/name=launchpad,app.kubernetes.io/component=platform -o jsonpath='{.items[0].metadata.name}')"
    "${kn[@]}" scale deployment/launchpad --replicas=0
    "${kn[@]}" wait --for=delete "pod/$pod" --timeout=45s
    "${kn[@]}" set image deployment/launchpad "edge=$upgrade_image" "platform=$upgrade_image"
    "${kn[@]}" scale deployment/launchpad --replicas=1
    "${kn[@]}" rollout status deployment/launchpad --timeout=180s
    version_json="$("${kn[@]}" exec deployment/launchpad -c platform -- /launchpad-platform version)"
    python3 -c 'import json,sys; v=json.load(sys.stdin); assert v["version"]=="v0.1.0" and v["revision"]==sys.argv[1]' "$revision" <<<"$version_json"
    [[ "$original" == "$("${dbexec[@]}" psql -U launchpad -d launchpad -At -c "$query")" ]]
    echo "PASS: reviewed image replacement and version metadata preserve all history"
  fi
fi
echo "PASS: Kubernetes restricted Pod admission, probes, bootstrap, typed release, synthetic reports, metrics isolation and worker disabled"
