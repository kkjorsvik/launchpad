# One scheduled baseline in k3d-devlab

Only use this with the dedicated sleeper fixture and persistent devlab installation. The standalone manifest starts suspended and is outside all installation overlays. It does not enroll new reports. First follow the [operator guide](../../../../docs/verification-baseline.md) to export the sleeper target and explicitly select an eligible observation. Use this checkout's CLI for manual checks too. Older binaries do not participate in locking.

## Install suspended

From the repository root, build a native Linux binary for the devlab nodes and load it into the cluster. Use the Podman socket that owns devlab for k3d. Rebuild and import on every node before testing another revision.

```sh
set -eu
lab() { kubectl --context k3d-devlab -n launchpad "$@"; }
lab get deployment launchpad
dir=packaging/kubernetes/devlab/schedule
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
(cd platform && CGO_ENABLED=0 GOOS=linux go build -o "$work/launchpad-check-deployment" ./cmd/launchpad-check-deployment)
podman build -t docker.io/library/launchpad-sleeper:devlab -f "$dir/Dockerfile" "$work"
podman save -o "$work/image.tar" docker.io/library/launchpad-sleeper:devlab
k3d image import -c devlab "$work/image.tar"
lab create -f "$dir/cronjob.yaml"
```

The existing database Secret and CA are mounted as for the trusted operator. Use only the named fixture reader role in the lp-runtime Argo project and the lp-runtime/runtime-reader service account. Supply a short-lived project token through a private file and the trusted Argo CA through a separate file. Do not enable shell tracing. Only trusted operators should be able to modify the target ConfigMap or Job template.

```sh
umask 077
for name in ARGO_ORG ARGO_SERVICE ARGO_ENVIRONMENT ARGO_ORIGIN ARGO_NAMESPACE ARGO_PROJECT ARGO_APP ARGO_PATH ARGO_REPO KUBE_ORG KUBE_SERVICE KUBE_ENVIRONMENT KUBE_ORIGIN KUBE_BINDING KUBE_CLUSTER KUBE_NAMESPACE KUBE_DEPLOYMENT KUBE_CONTAINER; do
  value=$(printenv "LAUNCHPAD_$name") || exit 1
  printf 'LAUNCHPAD_%s=%s\n' "$name" "$value"
done >"$work/target"
lab create configmap sleeper-target --from-env-file="$work/target"
lab create configmap sleeper-argo-ca --from-file=ca.crt="$LAUNCHPAD_ARGO_CA"
kubectl --context k3d-devlab -n lp-runtime create token runtime-reader --duration=1h | tr -d '\n' >"$work/kube"
lab create secret generic sleeper-readers --from-file=argo="$ARGO_TOKEN_FILE" --from-file=kube="$work/kube"
```

Use token files without trailing newlines. Suspend before credentials expire and recreate the reader Secret for the next window. No automatic renewal is provided.

## Enable, inspect and stop

```sh
lab patch cronjob sleeper-baseline --type=merge -p '{"spec":{"suspend":false}}'
lab get jobs
lab logs job/JOB_NAME
lab patch cronjob sleeper-baseline --type=merge -p '{"spec":{"suspend":true}}'
```

The 15-minute schedule allows 30 seconds for a missed start, including after resumption. Each Job gets 60 seconds, no Job retries and no concurrent scheduled Job. Before locking, scheduled mode retries initial database network failures up to four times at one-second intervals within the ten-second resolution deadline. It never retries a provider read or evidence write. Two successful Jobs and one failed Job are retained. Suspension does not cancel active Jobs.

Both manual `--baseline` and `--scheduled-baseline` try the same PostgreSQL transaction advisory lock for the organization, service and environment before resolving the selection. Keep database idle transaction timeouts longer than the combined checks. The lock lasts through both independent checks and releases on rollback or disconnect. Explicit observation-ID checks and selection are separate operations. An in-flight check stays attached to its original selection.

Scheduled skips emit JSON such as `{"skipped":"overlap"}`, `missing_baseline`, `destination_disabled` or `destination_revision_changed` and exit 0 without provider reads or evidence. Review target settings or select a qualifying observation explicitly when required. Manual skips exit 1. Database, execution and output errors exit 1 in both modes. Inspect both provider results even on success. A recorded outage is evidence and does not erase earlier confirmations.

## Remove

After suspension and completion of active Jobs, remove only these resources. Keep the existing installation, fixture and evidence.

```sh
lab delete cronjob sleeper-baseline --cascade=foreground
lab delete secret sleeper-readers
lab delete configmap sleeper-target sleeper-argo-ca
```
