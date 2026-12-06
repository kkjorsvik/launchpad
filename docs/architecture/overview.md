# Launchpad architecture overview

**Current v0.1 implementation:** see [capability status](v0.1-status.md) and the [roadmap](implementation-roadmap.md). The vision, modes and principles below are retained as architectural context, not a promise of managed execution. Launchpad records external observations without authorizing or performing their deployment.

Historical design conventions: Statements are tagged so that fact, design and open question are never
confused:

- **[Verified]** — observed in repository files at commit `b817e79`. A path or
  symbol is cited.
- **[Proposed]** — a design recommendation. Not implemented, not decided.
- **[Open]** — an unresolved question that needs an owner decision.

Companion documents: [providers](providers.md),
[deployment coordination](deployment-coordination.md),
[source control](source-control.md),
[workloads and artifacts](workloads-and-artifacts.md),
[integration scenarios](integration-scenarios.md),
[infrastructure visibility](infrastructure-visibility.md) and the
[implementation roadmap](implementation-roadmap.md).

## 1. Product vision

Launchpad is intended to be an open-source, self-hostable, provider-agnostic
Internal Developer Platform. It supplies the parts of a platform that are the
same no matter which tools sit underneath:

- one catalog of services, owners and environments;
- one identity and authorization model;
- governance (who may ship what, where, with whose approval);
- coordination and recording of delivery operations;
- an audit trail and an operational overview.

It deliberately delegates specialised work — building, provisioning,
orchestrating, secret storage, observability — to tools that already do it well.
The target audience runs from one person with a homelab, through a small team,
to eventually a larger organization. The same binary and data model should serve
all three; only the number of configured providers and the strictness of policy
should differ.

## 2. Architectural principles

1. **Delegate, do not duplicate.** Launchpad records intent, decides whether an
   operation is allowed and records the outcome. A downstream system performs it.
2. **Intent is separate from implementation.** A developer says "release X of
   service S to environment E". Which CI system, cluster or cloud account does it
   is an administrator concern (see §7).
3. **Small capability interfaces over one big provider interface.** A provider
   implements only what it can do (see [providers](providers.md)).
4. **Administrator-controlled trust.** Anything that selects a real destination or
   credential comes from reviewed administrator configuration, never from an
   application repository or request body. This extends the rule already stated
   in `docs/environment-bindings.md` ("Trust and integration boundary").
5. **Deny by default.** Already the model in `platform/domain/authorize.go`; new
   capabilities must follow it.
6. **Immutable identity.** Operations reference immutable releases (digest,
   revision), never mutable names such as branches or tags.
7. **Honest about uncertainty.** A dispatch that may or may not have happened is
   recorded as ambiguous, not as success or failure.
8. **Incremental adoption.** Each stage must be useful alone and must not require
   rewriting a working pipeline (see §10).
9. **No hidden coupling to one vendor.** GitHub and AWS are the first providers,
   not the shape of the domain model. Where today's code assumes them, this set of
   documents says so rather than silently generalizing.
10. **Propose before rewriting.** Prefer additive migrations and compatible API
    fields over replacing working components.

## 3. Core responsibilities

| Responsibility | Launchpad owns | Delegated to |
| --- | --- | --- |
| Identity of people | Mapping an external OIDC subject to a user; membership | An external IdP (OIDC; WorkOS in use today) |
| Authorization | Capabilities, environment grants, approval policy | Downstream systems enforce their own (IAM, RBAC) |
| Service catalog | Services, teams, environments, repository links | — |
| Release identity | Immutable release records | The builder produces the artifact |
| Operation coordination | Requests, approvals, jobs, attempts, status | The execution provider performs the work |
| Audit | Append-only record of decisions and operations | — |
| Visibility | A read-only aggregated view | Monitoring/management tools hold the detail |
| Secrets | **References only** | A secrets manager |

## 4. Explicit non-goals

- A CI/CD engine, runner fleet or pipeline DSL.
- An infrastructure provisioner (Terraform/OpenTofu, Pulumi, CloudFormation do this).
- A container orchestrator.
- An identity provider or password store.
- A secrets manager. Launchpad stores references; it does not store secret values.
- An observability platform. It links to dashboards; it does not ingest metrics or logs.
- A universal application specification that models every workload upfront.
- A promise that Launchpad can *prevent* an operation it is not on the path of
  (see "Trust boundaries" and the policy-gated mode).

## 5. Current architecture

All **[Verified]** unless stated.

```mermaid
flowchart LR
  subgraph Clients
    Console["Web console<br/>platform/api/console"]
    CLI["launchpad-release (Python)<br/>tools/release"]
  end
  subgraph Control["Go control plane — platform/"]
    API["HTTP API<br/>platform/api"]
    Domain["Domain + authorization<br/>platform/domain"]
    Store[("PostgreSQL<br/>platform/storage/postgres")]
    SCM["GitHub App verifier<br/>platform/sourcecontrol/githubapp"]
    Worker["launchpad-worker<br/>validation-only"]
  end
  subgraph Delivery["Existing delivery path (independent of the API)"]
    GHA["GitHub Actions<br/>.github/workflows/publish-image.yml"]
    ECR[("ECR")]
    ECS["ECS Fargate"]
    TOML["platform/environments/dev.toml<br/>environment bindings"]
  end
  Console --> API
  API --> Domain --> Store
  API --> SCM
  Worker -- "loopback claim/heartbeat/complete" --> API
  CLI -. "read-only local catalog" .-> TOML
  GHA --> CLI
  CLI --> ECR
  CLI --> ECS
  GHA -. "reads" .-> TOML
```

Key facts:

- **Control plane exists.** The Go API (`platform/api/handler.go`,
  `management.go`, `deployment_requests.go`, `approvals.go`) manages users,
  teams, projects, services, environments, environment grants, invitations,
  repository links, releases, deployment requests and approvals. Domain types are
  in `platform/domain/model.go`.
- **Deny-by-default authorization** is in `platform/domain/authorize.go` with
  capabilities defined in `platform/domain/authorization.go`
  (`deployment.request`, `deployment.approve`, `logs.read`, `secrets.use` as
  environment grants).
- **Durable job leasing** exists: `platform/storage/postgres/job_leases.go`
  (`ClaimDeploymentJob`) uses `FOR UPDATE SKIP LOCKED`, a hashed lease token,
  heartbeats and an attempt cap. Claim re-checks organization status,
  requester/approver membership, environment grants and approval policy *at claim
  time*, so authorization is already re-evaluated at execution time.
- **The worker is validation-only.** `platform/worker/worker.go` `RunOnce` validates
  the claim and always completes it as failed with `cloud_execution_disabled`. Its
  client (`platform/worker/client.go`) refuses non-loopback API URLs.
- **The real delivery path does not involve the API.** `publish-image.yml` builds,
  pushes to ECR, then deploys via `launchpad-release ecs-deploy`
  (`tools/release/src/launchpad_release/ecs_deploy.py`). It reads
  `platform/environments/dev.toml` locally. It never calls the Launchpad API, and
  Launchpad never learns about its results. Release records are local JSON files
  (`tools/release/src/launchpad_release/record.py`) and a job summary.
- **Two catalogs exist.** The PostgreSQL catalog (services, teams) and the
  file-based catalog (`launchpad.toml`, `platform/catalog.toml`, read by the
  Python tool). Nothing reconciles them. **[Open]** which is authoritative for what
  (see [workloads and artifacts](workloads-and-artifacts.md) §6).
- **Destinations are not in PostgreSQL.** The `environments` table has only slug,
  name and approval policy. The ECS cluster/service/ALB mapping lives in the TOML
  bindings consumed by Python only.
- **Audit is partially implemented.** `audit_events` is append-only through a
  database trigger (`000001_initial.sql`, `reject_audit_event_mutation`), and rows
  are written for job queue/claim (`storage/postgres/jobs.go`,
  `job_leases.go` `insertWorkerAudit`). The comment on `domain.AuditEvent` still
  says immutable storage "is not implemented", which is stale. **[Verified]
  inconsistency** — to be corrected by the owner of that file, not here.

## 6. Control plane versus execution plane

**Control plane** — decides and remembers: identity, catalog, policy, approvals,
the durable operation record, audit. It holds no cloud-admin credentials and
should be safe to run on a small host.

**Execution plane** — does the work: CI runners, cloud APIs, Kubernetes, SSH hosts.
It holds the credentials needed to change infrastructure, scoped to what each
destination needs.

```mermaid
flowchart TB
  subgraph CP["Control plane (Launchpad)"]
    Intent["Intent + release identity"]
    Policy["Authorization + approval"]
    Record["Operation record + audit"]
  end
  subgraph EP["Execution plane (downstream)"]
    CI["CI / pipeline engine"]
    Cloud["Cloud API / cluster / host"]
  end
  Intent --> Policy --> Record
  Record -- "dispatch (managed)" --> CI
  CI --> Cloud
  CI -- "report / callback" --> Record
  CI -. "authorize? (policy-gated)" .-> Policy
  Cloud -. "observed state" .-> Record
```

**[Proposed]** The existing worker becomes the control plane's *dispatcher*, not a
deployer: it calls an execution provider's capability interface and tracks the
external run. It still never needs the deployment credentials; those stay with the
downstream system (for example the GitHub OIDC-to-IAM trust that exists today in
`infra/modules/github-ecs-deployer`).

## 7. Developer intent versus provider implementation

| Layer | Example | Who owns it | Where it lives |
| --- | --- | --- | --- |
| Intent | "Deploy release R of `example-api` to `dev`" | Developer | Launchpad API |
| Requirements | "HTTP service on port 8000 with these health paths" | Service team | Repository manifest (`launchpad.toml`) |
| Binding | "`dev` for this service = ECS cluster X via GitHub Actions connection Y" | Administrator | Launchpad config (proposed); `dev.toml` today |
| Implementation | Task definition registration, rollout wait | Downstream tool | Provider |

Today the layers are partially fused: the manifest already says port/health
(requirements — good), the TOML binding holds the destination (good, but outside
the database), and the workflow file hard-codes which tool executes it. The
proposal separates the *execution provider* choice from both the manifest and the
destination (details in [providers](providers.md)).

## 8. Platform-owned versus downstream-owned state

| State | Authoritative owner | Launchpad keeps |
| --- | --- | --- |
| Users, teams, grants, approvals, policy | Launchpad | Full record |
| Service catalog metadata | Launchpad (PostgreSQL) | Full record |
| Release identity (revision + artifact digest) | Launchpad records; the builder produced the artifact | Immutable record |
| Operation intent and decision | Launchpad | Full record |
| Pipeline run logs and step detail | Downstream CI | External reference + summary status |
| What is actually running | Downstream runtime (ECS, k3s...) | Last-observed snapshot with timestamp (see freshness in [infrastructure visibility](infrastructure-visibility.md)) |
| Cloud resource configuration | Terraform state / cloud | None (optionally associations) |
| Secret values | Secrets manager / CI secret store | Credential *references* only |
| Metrics and logs | Observability stack | Deep links |

Rule of thumb: **Launchpad is authoritative for decisions and intent; downstream
is authoritative for execution and runtime facts.** When they disagree,
Launchpad records the disagreement (reconciliation) rather than overwriting
either side.

## 9. Trust boundaries

```mermaid
flowchart LR
  Dev["Developer / browser"] -- "OIDC session" --> API
  subgraph Launchpad
    API["API"] --> DB[("PostgreSQL")]
    Disp["Dispatcher / worker"]
  end
  Disp -- "scoped provider credential" --> Prov["Execution provider"]
  Prov -- "workload identity (OIDC)" --> Cloud["Cloud / cluster"]
  Prov -- "authenticated report" --> API
  Repo["Application repository<br/>(untrusted for destinations)"] --> Prov
```

1. **Browser/user → API.** OIDC bearer or session (`platform/api/oidc_auth.go`,
   `workos_auth.go`). Authorization is server-side.
2. **Worker → API.** A single static shared bearer token compared in constant time
   (`platform/api/worker_auth.go`), restricted to loopback by the client. **[Verified]
   limitation:** one token for all workers, no per-worker identity, no rotation
   story, not suitable beyond a single host. **[Proposed]** per-worker credentials
   before any remote worker exists.
3. **Launchpad → provider.** Needs a credential for each provider connection.
   Stored as a *reference* (see [providers](providers.md) §5); resolved by the
   process that needs it.
4. **Provider → cloud.** Owned downstream. Launchpad must not widen it. Today:
   GitHub OIDC assumed into an IAM role whose trust is pinned to the repository's
   `main` branch and the `dev` environment (see
   `infra/modules/github-ecs-deployer`, `.github/workflows/publish-image.yml`).
5. **Application repository → platform.** An application repo may declare
   *requirements* but must never select destinations, accounts, roles or provider
   connections. The existing manifest schema already rejects account IDs and role
   ARNs (`docs/service-configuration.md`).
6. **Launchpad is not on the path of observed deployments.** It cannot prevent
   them. It can only record and flag them.

## 10. Self-hosted and cloud considerations

- **Minimum footprint:** one Go binary + PostgreSQL + (optional) one worker. No
  mandatory cloud dependency. `platform/compose.yaml` already points this way.
- **Fully self-hosted provider set** should be possible: Forgejo/Gitea
  (source), Woodpecker (execution), k3s (destination), self-hosted OIDC (identity),
  a file/Vault/SOPS secret reference. No part of the core may import a cloud SDK.
  (See [integration scenarios](integration-scenarios.md) D.)
- **Inbound connectivity.** Homelab installs often have no public ingress.
  Therefore *outbound* mechanisms (polling, worker pull) must be first-class and
  inbound callbacks optional. **[Proposed]**
- **Identity.** The OIDC verifier is generic; WorkOS is one implementation. A
  self-hosted IdP (Keycloak, Authentik, Zitadel) should require only
  configuration. **[Open]** untested.
- **Persistence.** PostgreSQL is the single source of platform state; no other
  store is proposed.
- **Multi-tenancy.** The Go code is single-organization per process
  (`organizationID` is passed into the handler). Keep it that way until a
  concrete need arises. **[Open]**

## 11. Incremental adoption

Adopting Launchpad must not require converting pipelines. A proposed ladder; each
step stands on its own:

1. **Catalog only** — register services, owners, repositories. (Exists.)
2. **Observed** — existing pipelines report outcomes. Value: one place to see what
   shipped. No pipeline authority changes.
3. **Policy-gated** — a pipeline asks Launchpad "may I?" before a privileged step.
   Value: central approval and audit.
4. **Managed** — Launchpad dispatches the pipeline. Value: self-service deploy
   button.
5. **Visibility** — read-only infrastructure views (deferred).

See [deployment coordination](deployment-coordination.md).

## 12. Target architecture (proposed)

```mermaid
flowchart TB
  subgraph Core["Launchpad core"]
    API["API + console"]
    Dom["Domain: services, releases, operations, policy"]
    Reg["Provider registry (compile-time)"]
    Disp["Dispatcher / reconciler"]
    DB[("PostgreSQL")]
  end
  subgraph Caps["Capability interfaces (small)"]
    SC["SourceVerifier"]
    DX["DeploymentExecutor"]
    AV["ArtifactVerifier"]
    RI["RuntimeInspector"]
    SR["SecretResolver"]
  end
  subgraph Impl["Provider implementations"]
    GH["github"]
    FG["forgejo / gitea"]
    GA["github-actions"]
    WP["woodpecker"]
    K3["kubernetes"]
    ECS["aws-ecs"]
    S3["aws-s3"]
  end
  API --> Dom --> DB
  Dom --> Reg
  Disp --> Reg
  Reg --> SC & DX & AV & RI & SR
  SC --- GH & FG
  DX --- GA & WP & K3
  AV --- ECS & S3
  RI --- ECS & K3
```

The registry is a plain compile-time map of provider type name to constructor.
There is no dynamic plugin loading proposed (see [providers](providers.md) §7).

## 13. What this set of documents does *not* decide

- The database schema for any proposed entity (illustrations only).
- Whether bindings live in PostgreSQL, in a reviewed config repository, or both
  (see [providers](providers.md) §6 and the [roadmap](implementation-roadmap.md)).
- Whether Launchpad may ever hold deployment credentials. The recommendation is
  *no*; downstream workload identity is preferred.
- Multi-organization support.

Every recommendation here is a **proposal awaiting owner review**.
