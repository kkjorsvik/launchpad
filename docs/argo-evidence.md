# Argo CD evidence for one deployment

Baseline `c04b16bd9d8d29ea9f4f666652f545f3b97af013`. Migration 000022
adds an append-only check history. Deployment execution stays disabled.

## Three independent facts

1. The reporter supplies the source commit in the release, the image digest
   in its artifact and the GitOps SHA in `run.expected_gitops_commit`.
   The `gitops-landed` job convention means the pipeline checked the digest
   pinned by the landed GitOps commit. Only use that job name when your
   pipeline actually performs that check. The finish event supplies the
   outcome and reporter timestamp. This remains a claim.
2. An operator runs a single authenticated Application GET. Launchpad records
   when the response or failure was recorded using the PostgreSQL clock.
   This is a snapshot of Argo's last comparison at read time. It neither
   forces reconciliation nor establishes a rollout time.
3. `status.health.status` describes Application health separately. A degraded
   Application can have synchronized the expected revision. A healthy
   Application at another revision cannot establish that it did.

The console shows these facts on deployment detail. This check does
not inspect images, poll CI, schedule refreshes or infer who caused a sync.
See [Kubernetes evidence](kubernetes-evidence.md) for a separate runtime check.

## Reporting contract

Schema 1 accepts an optional nonzero lowercase 40-hex Git SHA. Use the same
header on retries. The SHA participates in immutable header comparison,
never the run identity. Changing it on an existing run conflicts. Omission
keeps the original canonical encoding and replay behavior. A v0.2 report
remains readable. No check is issued for it and detail explains why.

For a GitOps pipeline, use the reviewed artifact's source SHA separately
from the commit Woodpecker is building. The new source override requires
the explicit GitOps SHA. Without the override, preparation still reads
the CI source variable. Neither job ID nor reference URL controls Argo.

```sh
launchpad-report prepare woodpecker --target ci/woodpecker-target.json \
  --output lp-report --job gitops-landed --digest "$IMAGE_DIGEST" \
  --source-commit "$SOURCE_COMMIT" --expected-gitops-commit "$CI_COMMIT_SHA"
```

Use the existing [reporting flow](../examples/reporting/README.md) for
registration and events. A GitOps-only job checks the landed file against
the expected digest before reporting success.

## Operator check

Build from `platform/` with `go build ./cmd/launchpad-check-argo`. Use a
trusted operator environment with access to the migrated Launchpad database
through `LAUNCHPAD_DATABASE_URL`. Supply `LAUNCHPAD_ARGO_TOKEN` via secret
injection. Grant only `applications, get, default/lp-proof` with no inherited
read-all role. Use one fixed binding per invocation environment. Never
populate these settings from a report, user request or CI job.

```sh
export LAUNCHPAD_ARGO_ORG="$ORG_ID" LAUNCHPAD_ARGO_SERVICE="$SERVICE_ID"
export LAUNCHPAD_ARGO_ENVIRONMENT="$ENVIRONMENT_ID"
export LAUNCHPAD_ARGO_ORIGIN=https://localhost:38445
export LAUNCHPAD_ARGO_NAMESPACE=lp-argo LAUNCHPAD_ARGO_PROJECT=default
export LAUNCHPAD_ARGO_APP=lp-proof
export LAUNCHPAD_ARGO_REPO=http://proof-git.lp-argo.svc.cluster.local/proof.git
export LAUNCHPAD_ARGO_PATH=manifests
export LAUNCHPAD_ARGO_CA=/path/to/devlab-public-ca.pem
./launchpad-check-argo "$OBSERVATION_ID"
```

Omit the CA path for system roots. The operator already has database
authority. The CLI checks the organization/service/environment tuple
before I/O and never holds a transaction across the read. Application
configuration is independent of the existing versioned destination binding.
Changing it cannot rewrite a previous check. Provider origin and Application
namespace/project/name are visible to authorized service viewers. Avoid
sensitive names. The command returns a JSON result for any stored check,
including a failed read. Invalid configuration, missing metadata, wrong
scope or database failure returns nonzero. The API has no trigger endpoint.

The HTTPS client makes a GET to `/api/v1/applications/{name}` with project
and namespace selectors, a 5-second timeout, no redirects, no proxy and a
2 MiB response limit. Only bounded statuses and validated SHAs are stored
from the response. Neither the token nor raw provider errors are returned.

| Result | Evidence |
| --- | --- |
| confirmed | Single Git source, matching Application identity, repository and path, current source and destination equal to `status.sync.comparedTo`, `status.sync.status=Synced` and `status.sync.revision` exactly equal to the reported GitOps SHA |
| pending | OutOfSync while comparing the exact expected SHA. This does not promise a queued sync |
| mismatch | Different full comparison SHA. Synced means that other revision is synchronized. OutOfSync only means Argo is comparing a different revision. Neither establishes whether the expected revision ever ran |
| ambiguous | Multiple-source or revision arrays |
| incomplete | Missing or invalid comparison, unknown sync, comparison errors, unexpected identity, malformed or oversized body |
| denied | HTTP 401 or 403 |
| unavailable | Other HTTP or transport failure |

Older stored `pending` checks may have a different comparison SHA. Interpret those as an OutOfSync mismatch using the recorded pair of SHAs, as the console does. Retain the original rows and timestamps.

The authorized deployment detail GET adds `argo_checks` when present.
Rows include provider, application, expected_revision, observed_revision,
sync, health, checked_at and result. Empty observed fields mean unavailable.
The first row is the latest check, followed by the most recent confirmation
if distinct. All earlier rows remain stored. The original outcome, events,
identity, correlation and legacy `verified` field remain unchanged.

## Reproduce in k3d-devlab

Use a disposable cluster without another Argo installation. The Helm chart
installs cluster-scoped CRDs and controller permissions. The verifier itself
only uses the scoped account. Run from the repository root with Bash, Helm,
kubectl, Git, Python 3, Go and a local Docker-compatible engine. Never point
this rehearsal at a shared Argo installation.

```bash
helm --kube-context k3d-devlab install evidence argo-cd --version 10.15.0 \
  --repo https://argoproj.github.io/argo-helm -n lp-argo --create-namespace \
  --set fullnameOverride=argocd --set dex.enabled=false,notifications.enabled=false,applicationSet.enabled=false \
  --set 'configs.cm.accounts\.launchpad=apiKey' \
  --set 'configs.rbac.policy\.default=role:empty' \
  --set-string 'configs.rbac.policy\.csv=p\, launchpad\, applications\, get\, default/lp-proof\, allow' \
  --wait
bash packaging/kubernetes/devlab/evidence/repo.sh
bash packaging/kubernetes/devlab/evidence/check.sh
```

The first script creates an in-cluster, synthetic Git repository and one
Application. Its only managed resource is a ConfigMap. The second script
can be rerun. It uses the disposable installation's initial admin account
over certificate-checked loopback TLS solely to issue a ten-minute token.
It builds the verifier and runs the HTTP/storage proof in a temporary
PostgreSQL database. The fixture uses a scoped machine credential and
synthetic Woodpecker events. No real Woodpecker job runs. The test checks
the authorized detail DTO before and after a rejected read. The test
database is removed on exit. To inspect a retained deployment, use the
operator procedure above with your own devlab report.

On 2026-12-21 Argo CD v3.6.1 returned Synced and Healthy for
`63531d5840f286148e195900978889d1bd3f985e`. The fixture finished at
09:44:44.382 UTC and the CLI recorded confirmation at 09:44:44.442 UTC.
A different expected SHA produced mismatch against the same healthy app.
An invalid token produced denied while preserving the confirmation.
The pending, superseded, degraded, ambiguous and malformed responses use
TLS fixtures. Legacy ingestion, replay and authorization use disposable
PostgreSQL. The console tests use API-shaped fixtures.

For teardown only after confirming these namespaces belong exclusively
to this rehearsal, delete the Application, uninstall the Helm release and
remove both disposable namespaces. The chart can retain cluster CRDs.

```bash
kubectl --context k3d-devlab -n lp-argo delete application lp-proof
helm --kube-context k3d-devlab uninstall evidence -n lp-argo
kubectl --context k3d-devlab delete namespace lp-proof lp-argo
```

## Run both checks for one observation

Build from `platform` with `go build ./cmd/launchpad-check-deployment`.
Set the Argo variables above and the [Kubernetes operator variables](kubernetes-evidence.md)
for the same organization, service and environment. Choose the Application
and bound Deployment from trusted configuration. Inject the two scoped tokens
and database URL privately into the operator process. For the runtime fixture
use project `lp-runtime`, Application `sleeper`, path `manifests` and repository
`http://runtime-git.lp-runtime.svc.cluster.local/runtime.git`.

```sh
./launchpad-check-deployment "$observation"
```

Argo runs first (12 seconds overall), then Kubernetes (15 seconds overall).
Each uses its own database connection pool, deadline, scope validation and
insert. An error on either side cannot roll back the other. The JSON object
has independent `argo` and `kubernetes` entries with the same evidence fields
as the individual commands. The samples need not represent the same instant.
Each detail section shows its latest check and most recent confirmation if
different. The original report and Argo health remain separate.

* Exit 0 means both checks were recorded and written to stdout. Inspect each
  result, including mismatches, denied access and unavailable providers.
* Exit 1 means an invocation, scope, database or output failure. A failed
  entry contains `{"error":"check_failed"}` or, for a legacy report without
  an expected revision, `{"error":"missing_expected_gitops_commit"}`.
  Check stored history before retrying because writes may already have succeeded.
* Exit 2 means incorrect argument count or a blank ID. Neither check runs.

The individual commands still accept one ID and output one check.

For repeated checks against an explicitly selected deployment, see the
[verification baseline guide](verification-baseline.md).
