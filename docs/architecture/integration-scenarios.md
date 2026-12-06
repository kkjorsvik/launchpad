# Integration scenarios

**v0.1 advancement:** synthetic Kubernetes and S3 reporting templates, trusted ECS/Kubernetes/S3 destination locators, typed artifacts and machine-scoped reporting are implemented. The actual external installations described below are still unverified; managed and policy-gated phases remain proposed.

Original proposal: Tags: **[Verified]**, **[Proposed]**,
**[Open]** as in [overview](overview.md). Vocabulary: [providers](providers.md),
modes: [deployment coordination](deployment-coordination.md).

These six scenarios are the intended real uses. They are used to test the
architecture, not to specify implementations. **Only Scenario A is verified against
repository files**; B–F describe infrastructure that is *not* in this repository, so
their current state is stated as the owner's description and flagged as an
assumption.

Guiding rule: **prioritize minimal changes to existing working pipelines.** In every
scenario the first step is *observed* mode — adding one reporting step — before any
change to how the deployment itself runs.

## Summary matrix

| | A: GHA → ECS | B: private sites → k3s | C: static site → S3 | D: Forgejo + Woodpecker → k3s | E: standalone → EC2/Droplet/Docker | F: Argo CD GitOps |
| --- | --- | --- | --- | --- | --- | --- |
| Source control | GitHub (**exists**) | GitHub private (**exists**, private-repo App access) | GitHub | Forgejo/Gitea (new adapter) | Any | Any Git |
| Execution provider | github-actions | github-actions or in-cluster | github-actions | woodpecker | External pipeline | Argo CD (itself) |
| Destination | `aws-ecs` | `kubernetes` (k3s) | `aws-s3` (+CDN) | `kubernetes` (k3s) | `ssh-host`/`docker-host` | `kubernetes` via GitOps |
| Artifact | `oci-image` | `oci-image` or static bundle | `static-bundle` | `oci-image` | image or binary | rendered manifests + images |
| Modes | observed, managed, gated | observed first | observed first | observed, managed | observed | observed (only) |
| New provider adapter strictly needed? | github-actions executor (managed only) | No for observed | No for observed | Forgejo SCM adapter; Woodpecker for managed | No for observed | Optional read-only inspector |

## Scenario A — GitHub Actions deploys a containerized example API to AWS ECS Fargate

**Current state [Verified].** `examples/python-api` is built, smoke-tested and pushed
to ECR by `publish-image.yml` on merge to `main`; the `deploy` job (GitHub
Environment `dev`, repository variable `DEPLOY_TO_DEV`) runs
`launchpad-release ecs-deploy`, which registers a new task definition revision that
differs only by image digest, waits, verifies HTTP health and version, and rolls back
on failure. The destination comes from `platform/environments/dev.toml`; the AWS roles
are assumed through GitHub OIDC (`infra/modules/github-ecr-publisher`,
`github-ecs-deployer`).

| Question | Answer |
| --- | --- |
| Required platform metadata | Service `example-api` (owner `platform`); environment `dev` with approval policy; repository link (GitHub, verified); release `{commit, image digest}`; binding (`dev.toml` content) |
| Source-control integration | **Exists** — GitHub App verification of repository and commit |
| Execution provider | `github-actions`, running the unchanged `publish-image.yml` logic |
| Deployment destination | `aws-ecs`: us-east-1, cluster/service `launchpad-dev`, ALB `launchpad-dev` |
| Applicable modes | Observed (first), managed, policy-gated |
| Authorization boundaries | GitHub Environment approval + AWS IAM trust (pinned to `main` and the `dev` environment) stay authoritative downstream; Launchpad approval is additional in managed/gated modes |
| Release / artifact identity | Commit SHA + `sha256:` ECR image digest (already immutable and verified before deploy) |
| Status reporting | Reuse `ReleaseRecord` (`status`: `deployed`, `rolled_back`, `failed`, `refused`, `no_change`; durations; verification; rollback). Post it to Launchpad. |
| Required downstream capabilities | GitHub: run dispatch + run status/find (managed); AWS: none new — read-only `ecs:Describe*` already used by the deployer |
| New provider adapter needed? | **Observed: no** — only a workflow step. **Managed: yes**, a `github-actions` `DeploymentExecutor` |

Path:

1. **Observed.** Add a report step (outside this task's ownership). Launchpad records
   the real deployment, with `origin=observed`.
2. **Managed.** See the detailed approach and open issues in
   [deployment coordination §11](deployment-coordination.md): split a dispatchable
   deploy entry point, avoid double approval, stop auto-deploy on merge for managed
   bindings, review App `actions:write`.
3. **Policy-gated** is optional for this repo since GitHub Environment protection
   already gates it; its main value would be centralizing approvals.

**Weakness identified:** the workflow and `dev.toml` can be changed together in one
pull request and change intent (stated in `docs/environment-bindings.md`). Launchpad
managed mode does not fix this unless bindings move to a source the app repository
cannot edit alone.

## Scenario B — Private GitHub repositories with personal websites deploy to k3s on merge to `main`

**Current state (owner's description; not in this repository).** Each site's repository
automatically deploys to a k3s cluster on merge. Mechanism unknown here **[Open]**:
it may be GitHub Actions with kubectl/Helm, a self-hosted runner in the cluster, or
image pull by an updater.

| Question | Answer |
| --- | --- |
| Required platform metadata | One service per site; owner team; environment (e.g. `home`); repository link; binding to the k3s destination |
| Source-control integration | GitHub App must be installed on the *private* repositories. **[Verified]** the verifier returns `ErrRepositoryUnavailable` when the installation lacks access (`githubapp/client.go`), so private repos work only after installation. |
| Execution provider | Existing pipeline (observed). If managed: `github-actions` with a runner that can reach the cluster, or an in-cluster/pull-based executor |
| Deployment destination | `kubernetes`: cluster identity + namespace + workload name |
| Applicable modes | Observed first. Managed later if the owner wants a deploy button/approval. Policy-gated is reasonable for anything beyond personal use |
| Authorization boundaries | Cluster RBAC (a ServiceAccount scoped to a namespace) is the downstream boundary. Launchpad never needs kubeconfig for observed mode |
| Release / artifact identity | If the site ships as an image: digest. If it ships as static files served from a pod: bundle digest or image digest of the bundling image. Commit SHA either way |
| Status reporting | Pipeline reports outcome + running digest; optional read-only runtime inspection of the k3s rollout |
| Required downstream capabilities | Observed: none. Managed: dispatch capability; optional `RuntimeInspector` for kubernetes |
| New provider adapter needed? | **No** for observed. A `kubernetes` `RuntimeInspector` is useful but optional. A k8s `DeploymentExecutor` is *not* proposed (use the existing pipeline) |

**Constraint [Verified]:** releases require an OCI image digest today. A site that is
purely static files without an image cannot be registered as a release until the
artifact model changes ([workloads and artifacts](workloads-and-artifacts.md) §5).
Interim: register the site's image if it has one; otherwise the observed path is
blocked on that schema change. **[Open]** which applies.

## Scenario C — Stenvik Works static website to AWS S3 via GitHub Actions

**Current state (owner's description; not in this repository).** A GitHub Actions
workflow uploads the built site to an S3 bucket.

| Question | Answer |
| --- | --- |
| Required platform metadata | Service `stenvik-works-site`; environment `production` (and any preview); binding to bucket + prefix (+ CDN distribution if any); owner |
| Source-control integration | GitHub (**exists**) |
| Execution provider | `github-actions` (the existing workflow) |
| Deployment destination | `aws-s3`: bucket, prefix, optional CloudFront distribution ID. Identity only — no credentials |
| Applicable modes | Observed first. Policy-gated is a good fit (a one-step authorize before `s3 sync`), as is managed |
| Authorization boundaries | IAM role assumed through GitHub OIDC, restricted to the bucket/prefix, remains the enforcement point. Launchpad's decision is advisory unless the pipeline verifies a ticket (deployment-coordination §5) |
| Release / artifact identity | `static-bundle`: content hash of the built directory (or a manifest of file hashes) + source commit. Not a container digest |
| Status reporting | Pipeline reports result, bundle digest, object count; verification via fetch of a published `version.json` (optional) |
| Required downstream capabilities | Observed: none. Optional `ArtifactVerifier` for S3 (read-only `s3:GetObject`/`ListBucket`) |
| New provider adapter needed? | **No** for observed or gated. Managed would reuse the same `github-actions` executor as Scenario A |

**Blocking gap [Verified]:** `releases.image_digest` is `NOT NULL` with a `sha256:`
CHECK, and `worker.validateClaim` requires an image digest. A static site cannot be
a Launchpad release until artifacts become typed. This is the clearest driver for the
artifact migration, and it should land before any S3 integration beyond a manual note.

## Scenario D — Self-hosted Forgejo/Gitea with Woodpecker CI deploys to homelab k3s

**Current state (owner's description; not in this repository).** Intended end-state
in which no hosted SaaS is required.

| Question | Answer |
| --- | --- |
| Required platform metadata | Services, environment (e.g. `homelab`), repository link to Forgejo, binding to k3s namespace/workload |
| Source-control integration | **New** Forgejo/Gitea adapter |
| Execution provider | `woodpecker` (build and deploy pipelines) |
| Deployment destination | `kubernetes` (k3s) |
| Applicable modes | Observed first (Woodpecker step posts a report); managed (Woodpecker API trigger); policy-gated (authorize step) |
| Authorization boundaries | Woodpecker secrets scoped per repo/environment; k3s RBAC for the deploy ServiceAccount; Launchpad approval on top |
| Release / artifact identity | Commit SHA + image digest in a self-hosted OCI registry (Forgejo's, or other) |
| Status reporting | Woodpecker step posts to Launchpad (outbound from the pipeline), or Launchpad polls Woodpecker's API |
| Required downstream capabilities | Woodpecker: create pipeline (with variables), get pipeline status, cancel; Forgejo: repo/commit/contents read |
| New provider adapter needed? | **Yes**: SCM adapter first; Woodpecker executor second. Observed mode needs neither beyond the SCM adapter for verification (or generic fallback) |

**Blockers found [Verified] in current code**, all from `canonicalRepositoryURL`
(`platform/api/management.go`) and `githubapp`:

- ports other than 443 are rejected — homelab Forgejo often listens elsewhere or is
  reverse-proxied on an internal domain;
- only `https` locators are accepted;
- a single GitHub-pinned verifier handles everything;
- identity provider: the control plane's OIDC support is generic in design, but only
  WorkOS is implemented/verified in repository tests **[Open]**; self-hosted IdP
  configuration is not exercised.

The self-hosted goal also implies: no AWS in the core path (true — core has no AWS
dependency; the AWS parts live in `tools/release` and `infra/`), outbound-only
operation (polling), and a self-hosted OIDC issuer for users. See
[source control](source-control.md) steps 1–2 and [overview](overview.md) §10.

## Scenario E — External pipeline deploys standalone containers to EC2, a DigitalOcean Droplet, or a Docker host

**Current state.** Not in repository.

| Question | Answer |
| --- | --- |
| Required platform metadata | Service, environment, binding to a host + container name (or compose project); owner |
| Source-control integration | Whatever hosts the code |
| Execution provider | The existing pipeline (SSH or agent-based). Launchpad has no executor here |
| Deployment destination | `docker-host`/`ssh-host`: host identity + container name; EC2/Droplet differ only in how the host is addressed |
| Applicable modes | **Observed** primarily. Managed only if the pipeline exposes a trigger. Policy-gated if the pipeline can call Launchpad before running its SSH step |
| Authorization boundaries | SSH keys / deploy user on the host; cloud IAM for EC2. Launchpad has none of these and should not acquire them |
| Release / artifact identity | Image digest (preferred); binary package digest otherwise |
| Status reporting | Pipeline report; optional read-only Docker host inspection (digest of running container) |
| Required downstream capabilities | Observed: none |
| New provider adapter needed? | **No** for observed. Resist writing an SSH deployer: that recreates a deployment engine, which is a stated non-goal |

Deployment verification is the weak point: without a version endpoint, "success" is
only the pipeline's word. Record that as *self-reported* in the evidence summary.

## Scenario F — Existing GitOps (Argo CD) manages deployments independently

**Current state.** Not in repository.

| Question | Answer |
| --- | --- |
| Required platform metadata | Service ↔ Argo CD application association; environment ↔ cluster/namespace; owner |
| Source-control integration | Git repository holding manifests (may differ from the app repo) |
| Execution provider | Argo CD itself; Launchpad does not execute |
| Deployment destination | Cluster/namespace, as Argo CD defines it |
| Applicable modes | **Observed only.** Managed would mean writing to the GitOps repository, effectively a second deployer: deliberately not proposed |
| Authorization boundaries | Git permissions on the manifests repo; Argo CD RBAC/sync policy. Launchpad can at most link and report |
| Release / artifact identity | Image digests in rendered manifests, plus the manifests repo revision. Reconciling "the app release" with "the config revision" is nontrivial **[Open]** |
| Status reporting | Argo CD notifications/webhook, or read-only polling of the Application's sync/health status |
| Required downstream capabilities | Read-only: Application list/status |
| New provider adapter needed? | Only a read-only `RuntimeInspector`-style adapter if automatic status is wanted. Otherwise a manual association and links |

**Design pressure this exposes:** two sources of truth for "what should be running"
(Launchpad intent vs GitOps desired state). Launchpad must be able to represent
`origin=observed` deployments whose intent it never held, and must not try to
reconcile *toward* its own record in this scenario.

## Cross-scenario findings

1. **Observed mode unlocks everything with no pipeline rewrite.** Build it first.
2. **The release model is the biggest blocker**, not the provider model: A needs
   nothing new; B/C/E need non-image artifacts or at least tolerant releases.
3. **SCM generalization is gated by scenario D**, specifically URL validation and
   verifier routing — small, concrete changes.
4. **Managed mode needs a different executor per CI system**, but all three (GitHub
   Actions, Woodpecker, others) share one interface and the same reconciliation rules.
5. **Never hold deployment credentials** in any scenario; downstream workload identity
   (OIDC to IAM, k8s ServiceAccounts) remains the boundary.
6. **Entirely self-hosted operation is feasible** with Forgejo/Gitea, Woodpecker, k3s,
   a self-hosted OIDC IdP and `file:`/`env:` credential references — no cloud adapter
   is required in the core.
