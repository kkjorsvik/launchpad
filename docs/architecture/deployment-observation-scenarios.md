# Deployment observation: integration scenarios

**Implemented and locally exercised:** provider-neutral reporting CLI and synthetic examples for Kubernetes, S3, Woodpecker and Jenkins. See [tested templates](../../examples/reporting/README.md); the original design snippets below remain illustrative. No live workload integration or federated OIDC reporting has been certified.

Original proposal: Contract:
[API](deployment-observation-api.md). Model and rationale:
[deployment observation](deployment-observation.md). Tags **[Verified]** (checked
in this repository), **[Proposed]**, **[Open]** as in the [overview](overview.md).

All workflow and pipeline snippets are **illustrative reference steps**, not files
to apply; changing real workflows belongs to their owners and to implementation
increment O3/O4. Names of GitHub OIDC claims and Woodpecker/Forgejo variables are
cited from general knowledge, **not verified against this repository or any
deployed version**; confirm them before writing the real guides (decision D14).

## 0. What every scenario shares

### 0.1 What the pipeline adds

One **non-blocking** reporting step after the deploy step, running whether the
deploy succeeded or failed:

1. Build one JSON report from facts the pipeline already has (run IDs, release
   identity, destination, result).
2. `POST` it with a credential for Launchpad.
3. On any error, **do not fail the deployment**: retry a few times with the same
   `event_id`s (idempotent), then keep `report.json` as a job artifact so it can be
   re-sent later.

Properties: outbound HTTPS from the runner only; no webhook, no inbound
connection, no cloud or cluster credential given to Launchpad; the deploy logic is
unchanged.

### 0.2 Prerequisites on the Launchpad side

| Need | Provided by |
| --- | --- |
| Service, environment, `service_environments` association | existing catalog |
| Trusted destination binding for the pair (`aws-ecs`, `kubernetes`, `aws-s3`) | existing destination bindings API |
| A registered release for what is deployed (for `matched` correlation) | existing release API (`service.manage`); registering is an **authorized** act and stays separate from reporting. Until a machine identity can hold `release.register`, a user or script registers releases. Without it, reports are still recorded with flag `release_unmatched` |
| A machine identity bound to the source and scoped to the pair | machine identity track ([contract](deployment-observation.md#103-machine-identity-contract)) |
| The feature flag on | O2 |

### 0.3 Guidance on run identifiers

`run.id` must be unique **within the source instance and the service/environment
pair** (the natural key includes all three). Where the CI's run numbers are scoped
to a repository (Woodpecker pipeline numbers are), compose
`"<repo-id>:<number>"` so two repositories cannot collide on the same pair. GitHub
`run_id` is globally unique.

### 0.4 Assurance comparison

| | GitHub Actions (OIDC) | Woodpecker / Forgejo (credential) |
| --- | --- | --- |
| Reporter authenticated | yes, short-lived token, no stored secret | yes, Launchpad-issued credential in the CI secret store |
| Run identity corroborated by the credential | **yes** (`run_id`, `run_attempt`, `repository_id` claims) | **no**: the identity vouches for *a* pipeline of the repository, not for this run number |
| Replay window if leaked | token lifetime (minutes) | until rotated or revoked |
| Content verified | no (v1) | no (v1) |

Both produce `provenance: externally_observed`, `authorization_assessment:
not_evaluated`, and `verified: []`.

---

## Scenario 1: GitHub Actions deploys an OCI container to Kubernetes

**Situation.** A workflow builds an image, pushes it to a registry and updates a
Deployment. The cluster credential belongs to the workflow (OIDC to the cluster or a
kubeconfig secret). Launchpad has none and needs none.

**Launchpad records**

- Service `web`, environment `production` (association exists).
- Binding: destination `kubernetes`
  `{ "cluster_id": "k3s-homelab", "namespace": "web", "workload_kind": "deployment", "workload_name": "web" }`.
  `cluster_id` is the operator-assigned identity from the binding; the workflow
  carries it as a repository variable and **Launchpad compares it** with the binding.
- Release: `oci-image` artifact `{name: "web", digest: sha256:…, locator: {registry, repository}}` plus the source commit.
- Machine identity (illustrative; owned by that track): source `github-actions` /
  `github.com`; token constraints bind to the immutable repository and owner **IDs**
  (not names), the `production` environment, the protected ref and the workflow
  file; scope `deployment.observation.report` for `(web, production)` only.

**Reference workflow**

```yaml
jobs:
  deploy:
    environment: production
    permissions: { contents: read, id-token: write }
    steps:
      # ... build, push, resolve $DIGEST (existing) ...
      - name: Deploy
        id: deploy
        run: |
          kubectl -n web set image deployment/web web="registry.example.com/acme/web@${DIGEST}"
          kubectl -n web rollout status deployment/web --timeout=300s
      - name: Roll back on failure
        id: rollback
        if: steps.deploy.outcome == 'failure'
        run: |
          kubectl -n web rollout undo deployment/web
          kubectl -n web rollout status deployment/web --timeout=300s
      - name: Report to Launchpad (non-blocking)
        if: always()
        continue-on-error: true
        timeout-minutes: 3
        run: ./ci/report-to-launchpad.sh   # builds the JSON below and POSTs it
```

**Outcome mapping the reporter applies**

| Deploy | Rollback | `result` | `destination_effect` | Notes |
| --- | --- | --- | --- | --- |
| ok | skipped | `succeeded` | `changed` | `verification.method = rollout-status`, `passed = true` |
| failed | ok | `rolled_back` | `restored` | `failure.code = rollout_failed`; `rollback.verified = true` (rollout status of the undo) |
| failed | failed | `failed` | `unknown` | `rollback.attempted = true`, `verified = false` → Launchpad raises `rollback_failed` |
| failed at `set image` (nothing applied) | skipped | `failed` | `unchanged` | |
| cancelled by the CI | — | `cancelled` | `unknown` | |

**Report (abridged)**

```json
{
  "schema": 1,
  "source": { "system": "github-actions", "instance": "github.com" },
  "run": { "id": "9876543210", "attempt": 1, "job": "deploy", "url": "https://github.com/acme/web/actions/runs/9876543210" },
  "kind": "deploy",
  "target": { "service": { "slug": "web" }, "environment": { "slug": "production" } },
  "release": {
    "sources": [ { "repository_url": "https://github.com/acme/web", "commit": "0123456789abcdef0123456789abcdef01234567" } ],
    "artifacts": [ { "name": "web", "type": "oci-image", "digest": "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc" } ]
  },
  "destination": { "type": "kubernetes", "locator": { "cluster_id": "k3s-homelab", "namespace": "web", "workload_kind": "deployment", "workload_name": "web" } },
  "events": [
    { "event_id": "9876543210-1-deploy-fin", "sequence": 2, "kind": "finished", "occurred_at": "2026-12-02T10:04:10Z",
      "data": { "result": "succeeded", "destination_effect": "changed",
                "verification": { "performed": true, "method": "rollout-status", "passed": true, "summary": "deployment/web rolled out" } } }
  ]
}
```

**What Launchpad does with it**

- *Identity* (verified): the token proves this repository/environment/workflow
  reported, and that `run_id`/`run_attempt` match the report. `sha` is stored as
  context; it is **not** required to equal the release commit.
- *Derived*: matches the release by `(oci-image, digest)` + commit →
  `release_match: matched`; resolves the binding revision; compares
  `cluster_id/namespace/workload_*` → `binding.match: matched` or
  `destination_mismatch` (an alert: the workflow deployed somewhere the binding does
  not name).
- *Reported*: result, effect, verification summary.

**Limits.** Launchpad cannot tell whether the Deployment actually runs that digest
(self-reported). A reporter that reads the running image digest from the cluster
(`kubectl get pods -o jsonpath` image IDs) gives better evidence, but it is still
reported, not verified. A later read-only inspector (increment O7) would need its
own cluster credential and is deliberately out of scope here. GitOps-managed
workloads (the pipeline only commits manifests) report *what the pipeline did*, not
the cluster state; see scenario F in [integration scenarios](integration-scenarios.md).

---

## Scenario 2: GitHub Actions deploys a static website to S3

**Situation.** The workflow builds the site, packs a `.zip`, uploads it to a
**versioned artifact bucket**, then syncs the extracted content to the serving
bucket (and optionally invalidates a CDN).

**Launchpad records**

- Release artifact: `static-bundle`
  `{ name: "site", digest: sha256(<zip bytes>), media_type: "application/zip", locator: { bucket: "acme-artifacts", key: "site/1.2.3/site.zip", version_id: "3sL4kq…" } }`.
  This is the *archive in the artifact bucket*; its S3 `version_id` is its immutable
  identity.
- Binding: destination `aws-s3`
  `{ "account_id": "123456789012", "region": "us-east-1", "bucket": "acme-site", "prefix": "" }`.
  This is where the content is *served*; it is a different bucket from the artifact
  bucket. The model keeps those two concepts separate on purpose.

**Reference steps**

```yaml
- name: Publish bundle
  id: bundle           # uploads site.zip to the versioned bucket, outputs digest + version_id
- name: Deploy to site bucket
  id: deploy
  run: |
    unzip -q site.zip -d out
    aws s3 sync out "s3://acme-site/" --delete
    aws cloudfront create-invalidation --distribution-id "$DIST" --paths "/*"
- name: Verify
  id: verify
  run: curl -fsS https://example.com/version.json | grep -q "$BUNDLE_DIGEST"
- name: Report to Launchpad (non-blocking)
  if: always()
  continue-on-error: true
  run: ./ci/report-to-launchpad.sh
```

**Outcome mapping**

| Situation | `result` | `destination_effect` |
| --- | --- | --- |
| sync and verification succeed | `succeeded` | `changed` |
| nothing to upload (bundle already live) | `no_change` | `unchanged` |
| sync fails part-way | `failed` | `unknown` (a sync is **not atomic**, so partially applied content is possible) |
| verification fails | `failed` | `changed`; rollback is normally a separate `kind: rollback` run re-syncing the previous bundle |
| previous bundle re-synced after failure, verified | `rolled_back` | `restored` (only if done inside the same run) |

`resulting_release` for a rollback names the **previous** bundle's digest and
version so the history shows what is live now.

**What Launchpad does**

- Matches the release by `(static-bundle, digest)`; compares the destination with
  the binding (`account_id`, `region`, `bucket`, `prefix`).
- **Cannot verify** that the serving prefix contains the bundle's files: that would
  need read access to the bucket. The reported `verification` (a fetch of
  `version.json`) is the reporter's own check, labeled as such.
- Two runs may be `in_progress` for the same pair (concurrent syncs are possible).
  Both are recorded; v1 does not flag the overlap (candidate flag
  `overlapping_run`, **[Open]**).

---

## Scenario 3: Forgejo/Gitea with Woodpecker CI

**Situation.** A self-hosted forge and CI deploy to a homelab Kubernetes (k3s)
cluster. No SaaS is involved; Launchpad runs on the same network.

**Differences from Scenario 1**

- **Authentication is a Launchpad-issued credential**, because this design assumes
  no OIDC from these systems (D13; verify per deployed version). It is created by an
  administrator for the source `{system: woodpecker, instance: ci.home.lan}`, scoped
  to `deployment.observation.report` for exactly one pair, shown once, stored as a
  Woodpecker **secret**, and rotated on a schedule. The secret must be restricted to
  the deploy pipeline's events and trusted images to the extent the installed
  Woodpecker supports it.
- **Run identity is not corroborated** (§0.4). Launchpad can only say "this
  credential reported", not "Woodpecker confirms this pipeline number". `run.id`
  should be `"<repo-id>:<pipeline-number>"` (§0.3).
- **Source verification is unavailable**: [Verified] Launchpad's only SCM adapter is
  GitHub's, and URL validation rejects non-443 ports and non-HTTPS locators
  (`canonicalRepositoryURL`, `githubapp`). Releases for this service are therefore
  registered as **unattributed** (`source_commit`, allowed only for services with no
  linked repositories) until a Forgejo adapter exists. Observations still match
  `release_match: matched` on digest and commit; no SCM verification is claimed.

**Reference pipeline (`.woodpecker/deploy.yaml`, abridged)**

```yaml
steps:
  - name: build-and-push        # builds and pushes to the Forgejo registry; writes digest to a file
    # ...
  - name: deploy
    image: bitnami/kubectl
    secrets: [kubeconfig]       # the PIPELINE's credential; Launchpad never sees it
    commands:
      - kubectl -n web set image deployment/web web="forge.home.lan/acme/web@$(cat .digest)"
      - kubectl -n web rollout status deployment/web --timeout=300s
  - name: report
    image: curlimages/curl
    secrets: [launchpad_token]
    when:
      status: [success, failure]   # run even if deploy failed
    failure: ignore                # never fail the pipeline because of reporting
    commands:
      - ./ci/report-to-launchpad.sh
```

The reporter derives the result from the pipeline status exposed to the step and
from whether a rollback step ran (variable names such as `CI_PIPELINE_NUMBER`,
`CI_PIPELINE_URL`, `CI_COMMIT_SHA` and the pipeline-status variable must be checked
against the installed version).

**Result**: the same report shape as Scenario 1 with `source.system: woodpecker`
and `destination.type: kubernetes`. The record is clearly weaker evidence than
Scenario 1's and the console shows "authenticated by credential; run identity not
corroborated".

**Network.** The Woodpecker agent must reach Launchpad (LAN, VPN or reverse proxy).
Neither Forgejo nor Woodpecker needs to call Launchpad through webhooks, and
Launchpad does not call them.

---

## Scenario 4: The existing ECS Fargate delivery workflow

**Current state [Verified].** `publish-image.yml`: the `publish` job builds and
pushes `examples/python-api` to ECR, outputs the image digest; the `deploy` job
(GitHub Environment `dev`, variable `DEPLOY_TO_DEV`, approval, `id-token: write`)
runs `launchpad-release ecs-deploy`, which registers a new task definition revision,
waits for the rollout, verifies HTTP endpoints and the served commit, and rolls back
on failure. It writes a `ReleaseRecord` (JSON, `tools/release/release-records/`)
**even when the deployment fails**; the step then exits with the tool's status. The
AWS side already trusts only the immutable subject
`repo:<owner>@<owner_id>/<repo>@<repo_id>:environment:dev`
(`infra/modules/github-ecs-deployer`), which is also the right pattern for
Launchpad's identity binding.

**Required change to the workflow (owned by its owner; not made here):** give the
deploy step an `id` (it has none today) and add one step after it:

```yaml
- name: Report deployment to Launchpad (non-blocking)
  if: always() && steps.deploy.conclusion != 'skipped'
  continue-on-error: true
  timeout-minutes: 3
  working-directory: tools/release
  env:
    LAUNCHPAD_URL: ${{ vars.LAUNCHPAD_URL }}
  run: |
    # 1. request an OIDC token with audience $LAUNCHPAD_URL (mask it)
    # 2. convert the newest release-records/*.json into a report (pure function,
    #    proposed as a `launchpad-release observation-report` subcommand)
    # 3. POST; retry with identical bodies; upload report.json as an artifact on failure
```

The deploy job already has `id-token: write`, so no permission change is needed.
**Output hygiene:** the repository is public, the workflow masks the AWS account ID
and the deploy role ARN, and the report step must keep doing so: mask the OIDC token
immediately, never echo the report body, and never print the account ID that goes
into `destination.locator`.

### Mapping `ReleaseRecord` to a report

| `ReleaseRecord` | Report |
| --- | --- |
| (constant) | `source: github-actions / github.com`; `run.id = GITHUB_RUN_ID`, `run.attempt = GITHUB_RUN_ATTEMPT`, `run.job = "deploy"`, `run.url` from the server URL, repository and run ID |
| `environment` (`dev`) | `target.environment.slug`; `target.service.slug = example-api` |
| `commit` | `release.sources[0].commit` (and `repository_url`) |
| `image_digest` | `release.artifacts[0] = {name: "image", type: "oci-image", digest}` (the legacy artifact name, matching how pre-typed releases are represented) |
| `previous_commit`, `previous_digest` | `previous_release` |
| bindings (`dev.toml`) | `destination = {type: aws-ecs, account_id (from `sts`), region, cluster, service}` |
| `started_at` | `started` event `occurred_at` |
| `finished_at` | `finished` event `occurred_at` |
| `durations_s` | `durations_s` (reporter keeps at most 8 keys, e.g. `total_s`) |
| `plan_summary` | `started.data.message` (already passed through the tool's `redact`) |
| `failure_reason` | `failure.message` (already redacted); `failure.code` chosen by the reporter from `status` and `rollback` (`verification_failed`, `rollout_failed`, `guard_refused`, `deploy_failed`) |
| `verification` | `verification = {performed: true, method: "http-health", passed: verification.ok, summary: verification.reason}`; absent → `performed: false` |
| `rollback` | `rollback = {attempted, target, verified, summary}` |
| `status` | `result` and `destination_effect`, below |

| `ReleaseRecord.status` | `result` | `destination_effect` | Source of the distinction |
| --- | --- | --- | --- |
| `deployed` | `succeeded` | `changed` | |
| `no_change` | `no_change` | `unchanged` | |
| `refused` | `refused` | `unchanged` | `rollback.reason = "nothing was changed"` |
| `rolled_back` | `rolled_back` | `restored` | `rollback.verified = true` (the tool only reports `rolled_back` when the rollback verified) |
| `failed`, `rollback.attempted = false` | `failed` | `unchanged` | `rollback.reason = "the service was not changed"` |
| `failed`, no `rollback` block (the digest was already running but verification failed) | `failed` | `unchanged` | `ecs_deploy.py` sets `failed` on the `no_change` path without a rollback; an absent `rollback` is treated as not attempted |
| `failed`, `rollback.attempted = true` (not verified) | `failed` | `unknown` | `_roll_back` returned `ok = false` → Launchpad raises `rollback_failed` |
| `planned` (dry run) | *not reported* | — | no destination change; v1 has no plan kind |

This table is **[Verified]** against `ecs_deploy.py` (`_Stop` handling, `_roll_back`)
and `record.py`; the distinction between the two `failed` cases is not in the
record's `status` and must be derived from `rollback`.

### Minimal integration (one request at the end)

The first integration needs only the step above: one report with two events
(`started` from `started_at`, `finished` from `finished_at`, sequences 1 and 2),
posted after the deploy step. Launchpad receives it seconds after completion;
`received_at` is the authoritative time and `occurred_at` are the tool's own
timestamps. A pipeline that crashes before writing a record sends nothing; the run
is then simply absent. A richer variant adds a `started` report at the beginning of
the deploy job so a hung run shows as `in_progress` then `stale`.

### Correlation outcome

- Service `example-api`, environment `dev`: resolved from slugs.
- Release: matches a registered release by `(oci-image, digest)` and commit
  (`matched`) if a user registered it; **otherwise recorded with `release_unmatched`**
  (the `publish` job does not register releases with Launchpad today).
- Binding: the `dev` binding of `(example-api, dev)` if one has been created for it
  in the destination bindings API; `aws-ecs` locator compared field by field,
  otherwise `binding_missing`. (The reviewed `dev.toml` is not read by Launchpad
  today; keeping it and the PostgreSQL binding aligned is the existing "two catalogs"
  risk in the roadmap.)

### Failure and trust notes

- The workflow's own controls (GitHub Environment approval, AWS role trust) are
  unchanged and remain the actual enforcement. An observation is a record, not a
  gate.
- Because the existing workflow auto-deploys on push to `main`, **every** deployment
  of this service is currently `externally_observed`; Launchpad shows them as such,
  never as approved by Launchpad.
- Launchpad's deploy-approval flow is separate (`deployment_requests`) and today
  executes nothing (**[Verified]**); the two histories will sit side by side with
  distinct provenance until managed mode exists.

---

## Cross-scenario summary

| | Scenario 1 | Scenario 2 | Scenario 3 | Scenario 4 |
| --- | --- | --- | --- | --- |
| CI | GitHub Actions | GitHub Actions | Woodpecker + Forgejo | GitHub Actions |
| Artifact | `oci-image` | `static-bundle` | `oci-image` | `oci-image` |
| Destination | `kubernetes` | `aws-s3` | `kubernetes` | `aws-ecs` |
| Reporter auth | OIDC | OIDC | Launchpad credential | OIDC |
| Run corroborated | yes | yes | no | yes |
| Automatic rollback in run | optional step | usually separate run | optional step | **built in** (`rolled_back`) |
| Launchpad credentials for the destination | none | none | none | none |
| Pipeline change | one step | one step | one step | one step + `id` |
| Release registered beforehand | recommended | recommended | unattributed commit (no SCM adapter) | recommended; not done today |
