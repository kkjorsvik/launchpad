# Selecting a verification baseline

An operator selects one observation for a service and environment. A report
can suggest a review. Only another explicit selection changes the baseline.
Only the [opt-in devlab CronJob](../packaging/kubernetes/devlab/schedule/README.md) schedules checks. There is no web trigger or deployment action.

## Configure and run

Build `go build ./cmd/launchpad-check-deployment` in `platform/`. Use the
[existing Argo settings](argo-evidence.md#operator-check) and
[Kubernetes settings](kubernetes-evidence.md#rehearse-on-k3d-devlab) in a
trusted operator process with the migrated Launchpad database. For the
dedicated sleeper fixture with both providers inside k3d-devlab, set the
following after supplying the registered IDs from the operator inventory.

```sh
export LAUNCHPAD_ARGO_ORG="$org" LAUNCHPAD_KUBE_ORG="$org"
export LAUNCHPAD_ARGO_SERVICE="$service" LAUNCHPAD_KUBE_SERVICE="$service"
export LAUNCHPAD_ARGO_ENVIRONMENT="$environment" LAUNCHPAD_KUBE_ENVIRONMENT="$environment"
export LAUNCHPAD_ARGO_ORIGIN=https://argocd-server.lp-argo.svc
export LAUNCHPAD_ARGO_NAMESPACE=lp-argo LAUNCHPAD_ARGO_PROJECT=lp-runtime
export LAUNCHPAD_ARGO_APP=sleeper LAUNCHPAD_ARGO_PATH=manifests
export LAUNCHPAD_ARGO_REPO=http://runtime-git.lp-runtime.svc.cluster.local/runtime.git
export LAUNCHPAD_KUBE_ORIGIN=https://kubernetes.default.svc
export LAUNCHPAD_KUBE_BINDING="$binding" LAUNCHPAD_KUBE_CLUSTER=k3d-devlab
export LAUNCHPAD_KUBE_NAMESPACE=lp-runtime LAUNCHPAD_KUBE_DEPLOYMENT=sleeper LAUNCHPAD_KUBE_CONTAINER=app
./launchpad-check-deployment --select "$observation"
```

Inject LAUNCHPAD_DATABASE_URL privately. Selection requires no provider
tokens or reads. Supply LAUNCHPAD_ARGO_CA and LAUNCHPAD_KUBE_CA as trusted
CA file paths. Inject short-lived LAUNCHPAD_ARGO_TOKEN (get only the named
Application) and LAUNCHPAD_KUBE_TOKEN (get the named Deployment and list
namespace ReplicaSets and Pods) before checking.

```sh
./launchpad-check-deployment --baseline
```

Check `baseline_observation_id`, `argo` and `kubernetes` in the output.
[Combined exit codes](argo-evidence.md#run-both-checks-for-one-observation)
apply. A failed selection or invalid current target exits 1. A provider
outage can produce a recorded result with exit 0. The two reads have
separate deadlines and timestamps. If one invocation cannot write, the
other can still record evidence.

## Rules and history

* The scope IDs must agree. The observation must match the current enabled
  Kubernetes destination revision and locator, carry a full expected GitOps
  commit and resolve to one correlated OCI artifact without source mismatch.
  The operator is responsible for choosing the corresponding Argo Application.
* Migration 000024 stores an append-only selection and a fingerprint of
  non-secret target settings. Provider endpoints, repository and path
  participate in the fingerprint. Neither credentials nor CA files do.
  Changed settings require explicit reselection. The command resolves its
  selection once, validates it again before checks and never takes a URL or
  credential from a report. In-flight writes stay with their original selection.
* Every selection, even a return to the same observation, starts unchecked.
  The latest selection ID for the organization, service and environment wins.
  Reports received later for the same matched binding set a review hint
  based on first receipt time, independent of the reporter clock.
* Open any deployment detail for the service and environment to see the
  selected ID, selection time, targets and each provider's latest result,
  check time and last confirmation during this selection. Follow the link
  to inspect the selected observation. Unchecked means no recorded check
  for this selection. Unavailable means a read failed. Mismatch means the
  provider returned positive evidence of a difference.
* Original v0.3 commands continue writing observation evidence. The ordinary
  detail sections include that evidence and all baseline checks on this
  observation, showing the latest and last confirmation per provider. Only
  `--baseline` updates the separate selection summary. Historical confirmation
  does not imply current state or uninterrupted operation.

## When the destination changes

Authorized deployment detail includes `baseline.destination_status`. It compares the selected observation with the current registered destination on each read, without calling a provider.

- `eligible` means the enabled binding still matches the selected revision. The CLI also checks local operator settings before contacting providers.
- `disabled` takes precedence over a revision change because disabling advances the revision.
- `revision_changed` means the enabled binding has a different revision, even if the previous settings were restored.
- `unavailable` means the current binding or a usable match could not be established.

For any invalid selection, treat the displayed checks and confirmations as historical. Restore an enabled destination if needed, then explicitly select a qualifying observation for its current revision. The new selection starts unchecked. Neither a newer report nor a provider outage changes destination eligibility or moves the selection. Older responses without this field leave status unreported.

## Reading freshness

Service detail uses the existing service-filtered `GET /v1/service-summaries?service_id=…&range=7d` response. Each authorized environment can include an optional `baseline` with the same fields as deployment detail. The selection is independent of the report window and recent deployment list. General catalog pages omit this evidence.

Each provider's latest sample is **Recent** for less than 30 minutes from its own `checked_at` and **Stale** at 30 minutes or later. This allows two nominal 15-minute devlab intervals. It is a display threshold, independent of any configured schedule. The browser clock ages the displayed sample without polling. A future check time indicates a clock discrepancy. Unchecked selections have no sample.

A stale mismatch remains a mismatch at its check time. A recent unavailable result may have an older last confirmation. Disabled or changed destinations mark the selected evidence as historical. Reports, skipped Jobs and page reloads cannot advance either provider timestamp. Reload to fetch new evidence. Neither age nor outcome establishes current workload health or whether scheduling is active.
