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

## Evaluate the selected baseline

After migration 27, use the same trusted operator database access and target
settings as selection. No provider credentials are needed. The CLI cannot
authenticate an individual human, so it records no caller identity.

```sh
# From platform/, with LAUNCHPAD_DATABASE_URL and the target above set
go build -o /tmp/launchpad-evaluate-policy ./cmd/launchpad-evaluate-policy
/tmp/launchpad-evaluate-policy
```

Unless explicitly disabled, each invocation appends and prints one JSON decision for the latest explicit
selection in that organization, service and environment. It makes no provider
requests. It never selects a baseline, refreshes checks or controls reporting.
Exit 0 prints either a recorded decision (including a failing policy) or the
disabled response described below.
Exit 2 indicates unexpected arguments. Exit 1 indicates an operator target,
selection, database or output error. If output fails after commit, check history
before retrying. A retry creates a separate evaluation.

Built-in policy `baseline-convergence` revision 1 reads a repeatable-read
snapshot. Each rule uses the newest sample by check time, breaking ties by
descending evidence ID, for this selection only. A sample must be at least
zero and strictly younger than its provider's threshold at the database
evaluation time. The default is 30 minutes for each provider.
A future, missing or stale timestamp cannot prove a match or a mismatch.

- `pass` requires both `argo_revision` and `kubernetes_digest` to confirm the
  expected GitOps SHA and registered digest for the bound workload and container.
- `fail` requires a recent definite mismatch on either rule. Both rules appear
  in the result even when only one has evidence.
- `insufficient_evidence` covers all other cases, including unchecked, stale,
  pending, unavailable and inconclusive samples. A disabled, revised or missing
  destination overrides both rules with `baseline_needs_review_disabled`,
  `baseline_needs_review_revision_changed` or `baseline_needs_review_unavailable`.

Application health, CI outcomes and earlier confirmations cannot substitute
for the latest evidence. Reselecting even the same observation starts unchecked.
Use the decision ID and authorized scope to inspect history. Evidence IDs in
the two rule objects refer to `argo_checks` and `runtime_checks`, respectively.

```sql
SELECT p.* FROM policy_evaluations p
JOIN verification_baselines b ON b.id = p.baseline_id
WHERE b.organization_id = $1 AND b.service_id = $2 AND b.environment_id = $3
ORDER BY p.id DESC LIMIT 20;
```

## Configure baseline-convergence

Use the same operator database access and exact selected target for history,
edits and evaluation. The CLI checks the organization, service, environment
and selected target fingerprint. A service with no selected baseline cannot
be configured through this command. Only trusted operators should have these
database credentials. The target settings select scope, and possession of
database owner access is privileged across scopes.

```sh
# From platform/, with the settings above
go build ./cmd/launchpad-configure-policy
./launchpad-configure-policy history
# For empty history, start at expected revision 0.
./launchpad-configure-policy enable --expected-revision 0 --argo 1h --kubernetes 15m
/tmp/launchpad-evaluate-policy
./launchpad-configure-policy enable --expected-revision 1 --argo 5m --kubernetes 15m
./launchpad-configure-policy disable --expected-revision 2
/tmp/launchpad-evaluate-policy
# Explicitly re-enable with both default thresholds.
./launchpad-configure-policy enable --expected-revision 3
```

- History returns a newest-first JSON array for this pair. Empty history
  means manual evaluation with the original 30-minute defaults. Old and
  manual decisions have no configuration revision.
- Each successful edit appends a revision. Supply the latest revision you
  reviewed. A competing or stale edit exits 1. Reread history and review
  the winning settings before retrying. Invalid arguments exit 2.
- Each enable supplies a complete configuration. Omitted durations default
  independently to 30 minutes, including on re-enable. Use Go durations
  such as `90s`, `15m` or `1h30m`, with a whole-second total from `1s` through
  `24h`. History stores seconds. At exactly the threshold a sample is stale.
- Disable retains the thresholds in history. While disabled the evaluator
  prints e.g. `{"status":"disabled","configuration_revision":3}` and exits 0
  without reading provider samples or writing a decision.
- Evaluation reads one configuration revision in the same snapshot as the
  selected baseline and samples. Its `configuration_revision` identifies the
  settings for this pair. The separate `revision` field identifies the built-in
  policy logic. Edits do not reevaluate earlier decisions or start a schedule.

## Reading policy decisions

Open a service environment for current configuration and decision history, or
open a deployment for decisions about that observation across all selections.
The console shows five decisions per page. Expand an earlier decision to see
its rule outcomes, reasons, check times, evidence IDs and freshness limits.
The baseline panel describes the current selection and its review status.
The policy panel labels a decision historical when the selection or configuration
revision differs from the current one. A recorded pass does not establish current health.

`GET /v1/policy-decisions?service_id=SERVICE&environment_id=ENVIRONMENT&limit=5`
requires a human reader with service view access. Add `observation_id=OBSERVATION`
to restrict the history to one deployment in that pair. Supply `next_after`
as `after` with the same filters for the next page. Each request checks visibility
and validates the pair, observation and cursor in a read-only snapshot. Hidden
services, unrelated observations and out-of-scope cursors return 404. Invalid
parameters return 400. The default limit is 25 and the maximum is 100.

- `baseline_id` is null without a selection. Independently, `configuration`
  is null before opt-in. A disabled configuration retains its revision and limits.
- `items` lists stored evaluations by descending evaluation time, then descending
  decision ID. An empty list means no decisions in this scope. A null
  `next_after` ends the history.
- Each item includes the operator evaluation fields plus `argo_seconds` and
  `kubernetes_seconds` from its own immutable revision. Manual revision-1
  decisions omit `configuration_revision` and use the original 1800 seconds
  for each rule. Evidence IDs refer to the named provider's check table.
  Deployment evidence panels lack exact row anchors, so the console shows
  those IDs as text and links the observation separately.

Reading history never evaluates a policy or requests new provider evidence.
