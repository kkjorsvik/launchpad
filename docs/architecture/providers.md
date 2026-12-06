# Provider architecture

**Implemented:** compiled GitHub source-verification registry, organization-owned connections, operator-allowlisted credential aliases and explicit per-repository routing with legacy compatibility. Trusted destination definitions are independent of provider execution. No execution or runtime-inspection adapter exists. See [runtime routing](../../platform/providers/RUNTIME_ROUTING.md) and [binding API](../../platform/api/destination-bindings.md).

Original proposal: All Go and TOML below is
*illustrative*; use the implemented contracts linked above. Tags: **[Verified]**, **[Proposed]**, **[Open]**
as defined in [overview](overview.md).

## 1. Current state

The following baseline is historical; the implementation note above supersedes outdated claims.

**[Verified]** The only provider abstraction in the repository is
`platform/sourcecontrol/provider.go`:

```go
type Verifier interface {
    VerifyRepository(context.Context, string, string) (RepositoryVerification, error)
    VerifyCommit(context.Context, string, string) error
}
```

Observations:

- It is already a *small capability interface* — a good start and the right shape.
- It is injected as a single instance (`Handler.sourceControl` in
  `platform/api/handler.go`); there is no selection by repository host or provider.
- The sole implementation, `platform/sourcecontrol/githubapp/client.go`, hard-codes
  `apiBase = "https://api.github.com"`, returns `Provider: "github"`, and refuses
  redirects off `api.github.com` (so GitHub Enterprise Server is not reachable).
- Credentials are a GitHub App ID and a private-key *file path*
  (`LAUNCHPAD_GITHUB_APP_ID`, `LAUNCHPAD_GITHUB_APP_PRIVATE_KEY_FILE` in
  `platform/.env.example`). That is a primitive form of a credential reference.
- The worker (`platform/worker/worker.go`) has no execution interface at all; it
  validates and fails.
- Execution lives outside Go entirely: Python (`ecs_deploy.py`, `deploy.py`) invoked
  from GitHub Actions.
- Destinations are TOML (`platform/environments/dev.toml`), validated by
  `tools/release/src/launchpad_release/bindings.py`; schema v1 supports exactly one
  runtime (`ecs`) and one region.

## 2. Vocabulary

Terms are chosen so each names exactly one thing. **[Proposed]**

| Term | Meaning | Example |
| --- | --- | --- |
| **Provider type** | A kind of integration implemented in Launchpad code. Static. | `github`, `github-actions`, `aws-ecs`, `kubernetes`, `woodpecker` |
| **Provider connection** | An administrator-configured instance of a provider type: endpoint, tenant, and a credential reference. | "GitHub App on github.com", "k3s homelab API server" |
| **Capability** | A small, named contract a provider type may implement. | `SourceVerifier`, `DeploymentExecutor`, `RuntimeInspector` |
| **Execution provider** | A connection used through `DeploymentExecutor`/`BuildExecutor` to make something happen. | A GitHub Actions connection |
| **Deployment destination** | *Where* a workload runs, as the runtime understands it. Identity only. | ECS cluster+service in an account/region; k3s namespace+deployment; S3 bucket+prefix |
| **Trusted destination binding** | An administrator-reviewed record joining *(service, environment)* to a destination, an execution connection and constraints. The only place these are joined. | "`example-api` in `dev` → ECS `launchpad-dev` via GitHub Actions workflow W" |
| **Credential reference** | A pointer to a secret held elsewhere, never the secret. | `env:LAUNCHPAD_X`, `file:/run/secrets/x`, `vault:path#key`, `aws-sm:arn` |
| **External execution reference** | An opaque, provider-defined handle for one downstream run. | GitHub run ID, Woodpecker pipeline number, k8s rollout generation |
| **Provider-specific configuration** | Free-form-but-validated settings only one provider type understands. | `workflow: deploy.yml`, `ref: main` |

The bindings file today conflates *destination* (cluster, service, ALB) with
*requirements* (port, health paths) and implicitly with *execution provider*
(because the workflow that reads it is GitHub Actions). Splitting them is the main
structural recommendation of this document.

## 3. Capability families

A provider type implements any subset. Signatures below are illustrative sketches.

| Family | Purpose | Candidate implementers |
| --- | --- | --- |
| Source control | Verify repository identity, resolve and verify revisions, read manifests | github, forgejo, gitea, gitlab, generic-git |
| Build execution | Start a build that yields an immutable artifact | github-actions, woodpecker, gitlab-ci |
| Deployment execution | Start, observe and cancel a rollout | github-actions, woodpecker, kubernetes (apply), ssh/docker-host |
| Artifact storage & verification | Confirm an artifact exists and matches its digest | OCI registry (ECR, Forgejo, GHCR), S3 |
| Infrastructure provisioning | Plan/apply infrastructure | terraform/opentofu runner (deferred) |
| Runtime inspection | Read what is running at a destination | aws-ecs, kubernetes, docker |
| Infrastructure discovery | Enumerate resources read-only | aws, kubernetes, proxmox, digitalocean (deferred) |
| Secrets management | Resolve a credential reference at use time | env, file, vault, aws-sm |
| Observability | Link to / summarize health in external tools | prometheus, grafana, cloudwatch (links first) |
| Identity | Authenticate people and workloads | OIDC issuers (WorkOS, Keycloak, GitHub Actions OIDC) |

A provider such as `github` could implement *source control* and *identity of
workloads* but not *deployment execution*. `github-actions` implements
*build/deployment execution* and *run observation* but not source verification
(even though the same App credential may serve both — see §4). `aws-ecs`
implements *runtime inspection* and *artifact verification* (ECR) but not
execution; the GitHub Actions workflow executes against it.

## 4. Small interfaces

**[Proposed]** Go sketches. Each interface is independent; a type asserts the
ones it supports. No `Provider` super-interface with every method.

```go
// Package providers — illustrative only; not implemented.

// SourceVerifier evolves today's sourcecontrol.Verifier. Inputs become
// provider-neutral (see source-control.md); the existing Git shape is a special case.
type SourceVerifier interface {
    VerifyRepository(ctx context.Context, locator RepositoryLocator) (RepositoryIdentity, error)
    VerifyRevision(ctx context.Context, repo RepositoryIdentity, rev SourceRevision) (VerifiedSnapshot, error)
}

// DeploymentExecutor starts and tracks one downstream execution.
// The returned Dispatch is deliberately three-valued; see deployment-coordination.md §6.
type DeploymentExecutor interface {
    Dispatch(ctx context.Context, op OperationSpec, binding BoundDestination) (Dispatch, error)
    Status(ctx context.Context, ref ExternalExecutionRef) (ExecutionStatus, error)
    // Find supports reconciliation after an ambiguous dispatch, by the correlation
    // ID Launchpad embedded in the request.
    Find(ctx context.Context, correlation OperationCorrelation) ([]ExternalExecutionRef, error)
}

// Optional extensions are separate interfaces, discovered by type assertion.
type Canceller interface {
    Cancel(ctx context.Context, ref ExternalExecutionRef) error
}

type ArtifactVerifier interface {
    VerifyArtifact(ctx context.Context, a ArtifactRef) (ArtifactFacts, error)
}

type RuntimeInspector interface {
    Inspect(ctx context.Context, d DestinationRef) (RuntimeSnapshot, error)
}

type SecretResolver interface {
    Resolve(ctx context.Context, ref CredentialRef) (SecretValue, error) // value never logged or persisted
}

// Dispatch is the result of attempting to start work.
type Dispatch struct {
    Outcome DispatchOutcome // Accepted | Rejected | Ambiguous
    Ref     *ExternalExecutionRef
    Detail  string // redacted
}
```

Design notes:

- **Optional behavior by interface, not by flags.** `Canceller` is separate because
  GitHub Actions can cancel a run, while a fire-and-forget SSH script may not.
- **No `any`-typed provider config in interfaces.** The registry (§7) validates
  provider-specific configuration when a *connection* is created, producing a typed
  value the provider owns.
- **Context-first, error-classified.** Providers return classified errors (not
  configured, unavailable, rejected, ambiguous). The existing `sourcecontrol` sentinel
  errors (`ErrRepositoryUnavailable`, `ErrProviderUnavailable`, ...) are the pattern.
- **Idempotency declared, not assumed.** A provider reports whether `Dispatch` is
  safe to repeat with the same correlation (`Find` before retry) in its capability
  declaration.

## 5. Provider connections and credentials

**[Proposed]** Illustrative connection records (TOML for readability; storage is
undecided — see §6):

```toml
[[connection]]
id       = "github-main"
type     = "github"
purpose  = ["source-control"]
endpoint = "https://api.github.com"
credential = { kind = "github-app", app_id = "<id>", private_key = "file:/run/secrets/github-app.pem" }

[[connection]]
id       = "gha-main"
type     = "github-actions"
purpose  = ["deployment-execution"]
endpoint = "https://api.github.com"
credential = { ref = "env:LAUNCHPAD_GHA_TOKEN" }   # reference only

[[connection]]
id       = "k3s-home"
type     = "kubernetes"
purpose  = ["runtime-inspection"]
endpoint = "https://k3s.home.arpa:6443"
credential = { ref = "file:/etc/launchpad/k3s-readonly.kubeconfig" }
```

Rules:

1. **A credential reference is the only credential form that may be stored.** Never
   inline secrets. A resolver turns it into a value at the last moment, in memory.
2. **Least privilege per purpose.** Read-only inspection credentials are different
   references from execution credentials, even for the same system.
3. **Prefer credentials Launchpad does not hold.** For deployment, the best
   credential is none: dispatch triggers a downstream pipeline that has its own
   workload identity (GitHub OIDC → IAM today). Launchpad then needs only the
   narrow right to *trigger* the pipeline.
4. **Redaction.** The existing `tools/release/src/launchpad_release/redact.py` shows
   the intent; the Go side needs an equivalent and a rule that errors returned from
   providers are already redacted.
5. **Rotation and revocation** are the secret manager's job; Launchpad re-resolves
   per use rather than caching long-lived values.
6. **[Verified] gap:** a GitHub App installation token is cached in memory
   (`githubapp.Client.tokens`) until expiry. This is acceptable (short-lived) but is
   the pattern to follow: cache only expiring, derived tokens.

## 6. Destinations and trusted bindings

A **destination** names *where*, using the runtime's own identity scheme, and contains
no behavior:

```toml
# illustrative
[destination.aws-ecs-dev]
type    = "aws-ecs"
region  = "us-east-1"
cluster = "launchpad-dev"
service = "launchpad-dev"
# account is asserted, not trusted from the caller; see bindings
```

A **trusted destination binding** joins the pieces. It is the *only* place a
service/environment pair is tied to a destination and to the connection that may act
on it:

```toml
[[binding]]
service     = "example-api"
environment = "dev"
destination = "aws-ecs-dev"
execution   = { connection = "gha-main", config = { workflow = "deploy-dev.yml", ref = "main" } }
modes       = ["observed", "managed"]       # which deployment modes are permitted
expect      = { account_id_ref = "ssm:/launchpad/dev/account" }   # asserted before acting
enabled     = true
revision    = 7   # bumped on change; recorded on every operation
```

Properties:

- **Administrator-controlled and reviewed.** Changing a binding is a privileged,
  audited action. An application repository cannot create or edit one (extending
  `docs/environment-bindings.md`: "must load bindings from an operator-controlled,
  reviewed source, ... pin the reviewed version").
- **Versioned and recorded.** Each operation stores the binding `revision` it was
  authorized against. If the binding changes before execution, the operation is
  re-evaluated (see [deployment coordination](deployment-coordination.md) §5).
- **Requirements stay in the manifest.** Port, health paths and similar remain
  application-owned (today they are *repeated* in `dev.toml` on purpose; see
  `docs/environment-bindings.md`). The proposal keeps the repetition as a
  cross-check rather than choosing a single source. **[Open]**

**Where do bindings live? [Open]** Options:

| Option | For | Against |
| --- | --- | --- |
| PostgreSQL tables managed through the admin API | Single store; audit via `audit_events`; grants apply | Needs new migrations/API; harder to review as a diff |
| Reviewed config repository (GitOps), loaded and pinned by Launchpad | Reviewable diffs, matches today's `dev.toml` | Requires a trusted source mechanism and pinning |
| Hybrid: file is the source of truth, imported into PostgreSQL with revision pinning | Best review story; DB for joins/queries | Two representations; sync semantics |

Recommendation: start by *reading the existing `dev.toml` shape* through a Go loader
(read-only import into a revision-pinned table) so the ECS path does not need a new
authoring workflow. Decision point D2 in the [roadmap](implementation-roadmap.md).

## 7. Declaring and discovering capabilities without a plugin framework

**[Proposed]** Providers are compiled into the binary (or a build-tagged variant).

```go
// illustrative
type ProviderType struct {
    Name         string
    Capabilities Capabilities          // declared set, e.g. SourceVerifier|RuntimeInspector
    Configure    func(raw ConnectionConfig, creds CredentialResolver) (Instance, error)
}

var registry = map[string]ProviderType{}   // populated by explicit Register calls in main
```

- **Declaration** is a static `Capabilities` bitset plus Go interface satisfaction
  checked once at `Configure` time. Capability *mismatch* (a connection claims
  `purpose = deployment-execution` but the type lacks it) fails at startup, not at
  dispatch.
- **Discovery** is `registry` lookup by connection ID → `Instance`, then a type
  assertion to the needed interface. The API can list connections and their
  capabilities for the console.
- **Why not a plugin system now:** out-of-process plugins (gRPC/exec) multiply the
  trust boundary and the credential-handling problem before one real second provider
  exists. The capability interfaces are the seam: if a dynamic mechanism is ever
  needed, an exec/gRPC adapter can *implement the same interfaces*. Revisit after
  at least two independent execution providers are in production use. **[Open]**
- **Adding a provider** therefore means a code change and release, which is
  acceptable for the open-source, self-hosted target and gives code review as the
  trust mechanism.

## 8. Mapping existing components

| Today | Becomes | Incremental path |
| --- | --- | --- |
| `sourcecontrol.Verifier` | `SourceVerifier` (see [source control](source-control.md)) | Keep the interface; add a registry that picks a verifier by repository host/connection; no behavior change for GitHub |
| `githubapp.Client` | `github` provider type implementing `SourceVerifier` | Constructor reads a connection record instead of two env vars; env vars remain a default connection |
| `worker.RunOnce` | Dispatcher: claim → resolve binding → `DeploymentExecutor.Dispatch` | Add a **fake executor** first (roadmap step 4) so the claim → dispatch → complete path is tested without any cloud |
| `domain.JobLease` / `job_leases.go` | Unchanged lease semantics; lease must now also carry the resolved binding revision | Additive column/fields |
| `platform/environments/dev.toml` + `bindings.py` | Trusted destination binding (import) | Go loader reads same schema; Python stays authoritative for the existing workflow until managed mode replaces it |
| `ecs_deploy.py` | Remains the *executor logic*, invoked by GitHub Actions; not reimplemented | `github-actions` provider only triggers and tracks it |
| `publish-image.yml` | First managed integration target | See [deployment coordination](deployment-coordination.md) §11 |

## 9. Risks and open questions

- **Interface churn.** Too-early interfaces ossify. Mitigation: implement the fake
  executor and the first real one (GitHub Actions → ECS) before freezing signatures.
- **Capability proliferation.** Resist adding families until a scenario requires
  them. Infrastructure discovery and provisioning are explicitly deferred.
- **Credential reference formats** (`env:`, `file:`, `vault:`) need a minimal, honest
  v1: probably `env:` and `file:` only. **[Open]**
- **Connection storage** and who may administer connections. Proposed new
  environment-independent capability, e.g. `provider.manage`; that touches
  `platform/domain/authorization.go` and the `environment_grants` DB `CHECK`, so it is
  a cross-cutting change outside this document's scope. **[Open]**
- **One connection serving several capabilities** (a GitHub App doing source
  verification and Actions dispatch). Allowed, but each capability use should be
  authorized and audited independently, and the App's permissions must be reviewed
  when `actions:write` is added.
