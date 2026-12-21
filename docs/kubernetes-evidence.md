# Checking the running image

Migration 000023 adds independent, append-only runtime checks. An operator
with database access runs one check per invocation. Reporting never calls
Kubernetes. Deployment execution can stay disabled. The detail API returns
the latest check and the last confirmation if different in `runtime_checks`,
newest first. PostgreSQL timestamps each insert. A later check says nothing
about what ran between samples. The pipeline outcome, [Argo CD comparison
and health](argo-evidence.md) keep their own meaning and timestamps.

## What counts as a match

The observation must match the current enabled Kubernetes binding revision,
including its exact locator and organization, service and environment. A
scope failure stops before any read or insert. A missing or ambiguous matched
OCI artifact records an inconclusive check without contacting Kubernetes.
The expected digest comes from the registered release artifact.

The Deployment template image records intent. Follow the sole controller
reference by apps/v1 kind, name and UID from ReplicaSet to Deployment and
Pod to ReplicaSet in the configured namespace. Ignore label coincidences,
exclude terminal Pods and count deleting Pods separately. Read the named
running container's `status.containerStatuses[].imageID` on each active Pod.
Accept repository-qualified references ending in `@sha256:` plus 64 lowercase
hex digits, optionally prefixed with `docker-pullable://`. Compare the digest
exactly, independent of registry aliases. Bare hashes and container IDs
cannot establish a manifest identity.

* **Confirmed** requires positive desired count, observed generation caught
  up, all active replicas running the expected digest, and total, updated,
  ready and available counts matching desired.
* **Mixed runtime digests** means the sampled replicas reported different
  digests. The API retains `rollout` with reason `mixed_digests` for compatibility.
  This alone cannot establish a rollout. The console shows a transition
  separately for `replicas_transitioning` when generation or replica counts
  have yet to converge.
* **Mismatch** requires a stable, uniform different digest and single-image
  manifest metadata for both digests (OCI or Docker schema 2). The observed
  digest must have an unambiguous media type registered for this service.
* **Inconclusive** includes zero replicas, missing or ambiguous identities,
  incomplete inventory, changed Deployment during the read, and unresolved
  unequal digests. An index can contain a platform manifest. No registry
  lookup or inference from the template resolves that relationship.
* **Unavailable** includes denied or failed API reads. Provider errors and
  credentials are omitted.

The two Deployment reads bracket namespace lists of ReplicaSets and Pods.
This detects Deployment changes but cannot make the reads atomic. The
client allows eight seconds total, 4 MiB per response and at most 100 items
per list. A continued list is incomplete. Use a dedicated namespace since
list access exposes all Pod and ReplicaSet specs there.

## Rehearse on k3d-devlab

Check the context, devlab database and ingress before starting. Require the
devlab Argo installation in lp-argo and unused fixture names. Run
`bash packaging/kubernetes/devlab/runtime/fixture.sh` once. Save the printed
initial and next Git revisions. The script creates an internal Git server,
two pinned Alpine manifests, a scoped reader and an auto-sync Application.

Register both digests from the script on separate releases of the same
test service with media type `application/vnd.oci.image.manifest.v1+json`,
registry `docker.io`, repository `library/alpine`. Register an enabled
Kubernetes destination with locator
`{"cluster_id":"k3d-devlab","namespace":"lp-runtime","workload_kind":"deployment","workload_name":"sleeper"}`.
Report the first release and its OCI artifact, binding ID and revision,
and initial GitOps commit using a devlab reporter. Save the observation ID.

Build from platform with `go build ./cmd/launchpad-check-kubernetes`.
Run inside devlab with LAUNCHPAD_DATABASE_URL injected privately and a
short-lived LAUNCHPAD_KUBE_TOKEN issued by
`kubectl --context k3d-devlab -n lp-runtime create token runtime-reader --duration=10m`.
Pass it through a private pipe or secret mount. Supply the cluster CA and
the operator-selected IDs. Never use reporter input to select the endpoint.

```sh
export LAUNCHPAD_KUBE_ORIGIN=https://kubernetes.default.svc
export LAUNCHPAD_KUBE_CA=/tmp/kca
export LAUNCHPAD_KUBE_ORG="$org" LAUNCHPAD_KUBE_SERVICE="$service"
export LAUNCHPAD_KUBE_ENVIRONMENT="$environment" LAUNCHPAD_KUBE_BINDING="$binding"
export LAUNCHPAD_KUBE_CLUSTER=k3d-devlab LAUNCHPAD_KUBE_NAMESPACE=lp-runtime
export LAUNCHPAD_KUBE_DEPLOYMENT=sleeper LAUNCHPAD_KUBE_CONTAINER=app
./launchpad-check-kubernetes "$observation"
```

After confirmation advance only the Application's Git pin from the operator workstation.

```sh
kubectl --context k3d-devlab -n lp-argo patch application sleeper --type merge \
  -p "{\"spec\":{\"source\":{\"targetRevision\":\"$next\"}}}"
kubectl --context k3d-devlab -n lp-argo wait application/sleeper \
  --for=jsonpath='{.status.sync.revision}'="$next" --timeout=180s
kubectl --context k3d-devlab -n lp-argo wait application/sleeper \
  --for=jsonpath='{.status.sync.status}'=Synced --timeout=180s
kubectl --context k3d-devlab -n lp-runtime rollout status deployment/sleeper
```

Repeat the check on the original observation. Verify the new mismatch and
earlier confirmation in deployment detail. After verifying exclusive fixture
ownership, remove only these resources. Stored Launchpad history survives.

```sh
kubectl --context k3d-devlab -n lp-argo delete application sleeper
kubectl --context k3d-devlab -n lp-argo delete appproject lp-runtime
kubectl --context k3d-devlab delete namespace lp-runtime
```
