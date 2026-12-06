# Service, workload and artifact model

**Implemented:** immutable releases with 1–100 named OCI-image or static-bundle artifacts, SHA-256 digests and type-specific non-secret locators; legacy image-only records backfilled without inventing locator metadata. The validation-only worker is not a generalized executor. See [artifact contract](../../platform/artifacts/README.md) and [release API](../../platform/api/releases.md).

Original proposal: Tags: **[Verified]**, **[Proposed]**,
**[Open]** as in [overview](overview.md).

Launchpad must eventually coordinate workloads that are not "a containerized HTTP
service on ECS". This document says where today's model assumes that, and proposes
a *minimal, extensible* separation of concerns — explicitly not a universal
application spec.

## 1. Current container-specific assumptions

The following baseline is historical; the implementation note above supersedes outdated claims.

**[Verified]**

| Assumption | Location |
| --- | --- |
| A release *must* have a `sha256:` OCI image digest | `domain.Release.ImageDigest`, `domain/release.go` `ValidateImageDigest`; `releases.image_digest NOT NULL CHECK (... '^sha256:[a-f0-9]{64}$')` in `000001_initial.sql`; request body `image_digest` in `api/management.go` |
| The worker rejects any claim without a valid image digest | `platform/worker/worker.go` `validateClaim` |
| A manifest describes a Docker build and a listening TCP port | `docs/service-configuration.md`: `build.context`, `build.dockerfile`, `runtime.port`; `tools/release/.../manifest.py` |
| A service has three HTTP health endpoints; the version endpoint must report the build's commit | `manifest.py` `[health]`; `verify.py` (`wait_until_verified`) |
| The only runtime binding schema is ECS in one region, one ECR repository, one load balancer | `docs/environment-bindings.md`; `bindings.py` |
| Verification of success means HTTP 200 JSON from the live service | `verify.py`, `ecs_deploy.py` `_verify_current` |
| One release maps to one image; there is no notion of several deployables per service | `Release` has a single `ImageDigest` |
| Image tag = commit SHA; "already published" check is by tag | `publish-image.yml` |

What is already workload-neutral and worth preserving:

- `Service` has no runtime field (`domain.Service`): runtime knowledge is not baked
  into the catalog record.
- `ServiceEnvironment` only says a service *may target* an environment.
- Environment bindings are separate from manifests ("A service manifest describes an
  application. An environment binding describes where operators intend it to run.").
- Releases can carry several sources (`ReleaseSource`) — an existing "one release,
  many inputs" precedent.

## 2. Workload shapes to accommodate

Not a taxonomy to implement. A checklist for evaluating whether the model bends
without breaking.

| Shape | Build output | Runtime form | "Healthy" means | Notes |
| --- | --- | --- | --- | --- |
| Containerized web service | OCI image | ECS service, k8s Deployment | HTTP probes + version endpoint | Today's case |
| Background worker | OCI image | ECS service w/o LB, k8s Deployment | Process up, queue lag, heartbeat | No HTTP port or health path |
| Static website | Directory bundle (archive) | Object storage + CDN, k8s nginx | Fetch of known path; content hash/version file | Scenario C |
| Scheduled job | Image or script | k8s CronJob, ECS scheduled task | Last-run success; schedule present | Deployment ≠ continuous running |
| Standalone executable | Binary package | systemd on a host, container | Process + version flag | Scenario E |
| Kubernetes workload | Manifests (+ images) | Cluster objects | Rollout status | Scenario B, F |
| Multi-component application | Several artifacts | Several workloads | Per-component + overall | One release, many deployables |
| Application with DB migrations | App artifact + migration step | Ordered steps | Migration success *then* rollout | Ordering and rollback asymmetry |
| External infrastructure dependency | — | Provisioned separately | Exists, reachable | A dependency relationship, not a workload |

## 3. Layered ownership

Four kinds of information, four owners. The recommendation is to **keep them in
separate records and let references connect them**, not to merge them into one
spec.

```mermaid
flowchart TB
  M["Repository manifest<br/>launchpad.toml<br/><i>owner: service team</i>"]
  C["Service catalog (PostgreSQL)<br/><i>owner: Launchpad</i>"]
  B["Environment / destination bindings<br/><i>owner: administrators</i>"]
  R["Runtime state<br/><i>owner: downstream</i>"]
  M -- "requirements" --> C
  C -- "service + environment" --> B
  B -- "destination + execution" --> R
  R -. "observed state" .-> C
```

| Layer | Contains | Does *not* contain | Authority | Trust |
| --- | --- | --- | --- | --- |
| **Repository manifest** | Name (requested), requested owner, requested environments, build inputs, runtime *requirements* (port, health, component list) | Accounts, roles, destinations, approvals, secrets (`docs/service-configuration.md` already rejects these) | Service team via normal code review | Untrusted for authority: a request, not a grant |
| **PostgreSQL service catalog** | Registered service identity, owning team, linked repositories, releases, which environments it may target, grants, approvals | Runtime topology | Launchpad | Trusted after server-side authorization |
| **Administrator-controlled bindings** | Destination identity, execution connection, enabled/disabled, permitted modes, expected cloud account, binding revision | Application behavior | Administrators | Trusted; reviewed and audited |
| **Downstream runtime state** | What is actually deployed, health, resource configuration | Intent | The runtime | Observed, timestamped, never authoritative for intent |

**[Verified]** today: the manifest layer and the binding layer exist (as files);
the catalog layer exists in PostgreSQL but is not connected to the manifest layer
(no code reads `launchpad.toml` into the database — the Python tool reads files, the
Go API reads PostgreSQL); the runtime layer is not read at all.

**[Open]** How a manifest gets into the catalog:

1. **Pull at release creation** — when a release is created for a verified
   repository revision, the SCM adapter reads the manifest *at that revision* from the
   verified snapshot, and Launchpad records the validated requirements on the release
   (not on the service). This keeps requirements immutable per release and avoids a
   mutable "current manifest" that can drift from what was built. Preferred.
2. **Push by CI** — the pipeline submits manifest content. Simpler, but the submitter
   is untrusted for authority; Launchpad must treat it as data.
3. **Manual only** — admins enter requirements. Keeps trust simple, loses the manifest
   as source.

## 4. Separating requirements from execution and destination

Today, in the ECS path, all of the following are intermixed in `dev.toml` and the
workflow:

- what the app needs (port, health paths) — *requirements*,
- where it runs (cluster/service/ALB) — *destination*,
- how it is deployed (ECR → `ecs-deploy` via GitHub Actions) — *execution*.

**[Proposed]** separation:

```text
Requirements   (per release, from manifest)   e.g. kind=http-service, port=8000, health paths
Destination    (admin; identity of a place)   e.g. aws-ecs: us-east-1 / launchpad-dev / launchpad-dev
Execution      (admin; connection + config)   e.g. github-actions connection + workflow
Binding        (admin; service+env -> the above) + constraints, modes, revision
Compatibility  (checked at binding time and at operation authorization)
```

Compatibility check, e.g.: an `http-service` requirement may only bind to a
destination type that declares it can serve HTTP; a `static-site` artifact may bind
to `aws-s3` or `kubernetes` but not to ECS; a destination's declared port must match
the requirement. The existing checker already does this for ECS
(`bindings.py` `_validated_settings` matches port, owner and health paths); the
proposal generalizes *where the check lives*, not the check logic.

Providers declare which *workload kinds* and *artifact kinds* each destination type
accepts (extending the capability declaration in [providers](providers.md) §7).

## 5. Artifacts

**[Proposed]** a release carries a *list* of typed immutable artifacts, replacing the
single mandatory image digest, with the existing column retained for compatibility
during migration.

| Artifact kind | Immutable identity | Verified by |
| --- | --- | --- |
| `oci-image` | `sha256:` digest (+ registry locator) | Registry adapter (ECR today, any OCI registry) |
| `static-bundle` | Content hash of an archive/manifest of files | Object store or build provider reports digest |
| `binary-package` | Digest of the package file(s), plus platform | Package storage or CI attestation |
| `source-revision` | Source revision (see [source control](source-control.md)) | SCM adapter |
| `deployment-manifest` | Digest of rendered manifest set | Source revision + renderer identity |
| `provider-defined` | `{scheme, value}` the provider validates | The named provider |

Illustrative record:

```text
ReleaseArtifact {
  release_id, component?        // component name when a release has several deployables
  kind                          // from the table above, or a registered provider kind
  locator                       // where the bytes are; adapter-interpreted
  digest                        // scheme-qualified, e.g. sha256:...
  verified_at, verified_by      // provider connection that verified it
}
```

Rules:

- A release is immutable once created, including its artifact list.
- *Digest-first.* Locators may move; digests may not. Deploys resolve by digest, as
  `ecs_deploy.py` already does (`_PINNED_IMAGE` requires `repo@sha256:...`).
- A release for a service with no container image (static site, binary) is valid;
  the DB `NOT NULL` image digest is the main obstacle (migration: allow null or move
  to the artifact table, keep dual-write for existing clients).
- The worker's `validateClaim` must validate by artifact kind, not by
  "has image digest".

**Compatibility with the existing API:** `image_digest` stays accepted on
`POST /v1/services/{id}/releases` and is translated into one `oci-image` artifact.

## 6. Multi-component applications, migrations, dependencies

Avoid inventing a graph language. Smallest model that bends **[Proposed]**:

- **Component** — a named deployable unit within a service (`web`, `worker`,
  `migrate`). A release has artifacts per component. A service with one component
  (today's case) needs no declaration.
- **Ordering** — optional, simple: a component may declare `after = ["migrate"]`.
  Launchpad does not interpret what a component does; it only sequences operations
  and records each result. Anything richer belongs in the downstream pipeline.
- **Database migrations** — a *component of kind step*, run before dependents, with
  an explicit statement that rollback of a migration is not implied by rollback of
  the application. Launchpad records "migrate succeeded", "app rollout failed" and
  never claims the system returned to a prior state unless the provider reports it.
- **External infrastructure dependencies** — modeled as *relationships* to resources
  (see [infrastructure visibility](infrastructure-visibility.md)), not as workloads
  Launchpad deploys. A service may *require* "a PostgreSQL database named X exists";
  Launchpad can show the relation and later check it, but provisioning remains
  Terraform's job (the existing `infra/` directory).

**Operation granularity [Open]:** is a deployment one operation across components, or
one per component? Proposal: one operation (one approval, one `operation_digest`)
whose provider execution may contain many steps; per-component *status* is reported
as sub-results. This matches the current approval model (one approval per request).

## 7. Health and verification generalization

The version-endpoint contract is a strong, reusable idea: "the running thing proves
which release it is". Generalize as **verification evidence**, provider-specific in
how it is gathered:

- HTTP service: probe + version endpoint (as today).
- Static site: published `version.json` (or a header) with the bundle digest/commit.
- Kubernetes: rollout status + the running image digest from the API (read-only).
- Worker/cron: provider-reported last success + running digest.

Launchpad stores *evidence summaries* (what was checked, result, time), not logs.

## 8. What not to model

- CPU/memory, replicas, autoscaling, network policy, IAM: infrastructure concerns that
  belong in Terraform or manifests applied by the executor. The current manifest
  schema explicitly excludes CPU/memory (`docs/service-configuration.md`); keep that.
- Pipeline steps or build recipes.
- A cross-provider "app spec" that abstracts ECS vs Kubernetes vs Nomad. Different
  runtimes expose different concepts; a lowest-common-denominator spec hides the
  differences operators care about.

Extension rule: a new field enters the core model only when at least two real
integrations need it (Scenarios A and B/C are the first two).

## 9. Risks and open questions

- **Manifest/binding duplication** of port and health paths is currently deliberate
  (cross-check). A generalized model must keep a *mismatch detector*.
- **Where `kind` lives** (manifest vs binding): the manifest should assert what the
  service *is*; the binding asserts what the destination *accepts*; compatibility is
  computed. Decide naming before schema work. **[Open]**
- **Artifact verification cost** and who verifies: the execution provider that built it,
  or an independent `ArtifactVerifier`. Independent is stronger; start with the builder
  reporting and verify digest equality at deploy time.
- **Backfill** of existing releases to artifact records: all current releases map to a
  single `oci-image` artifact; trivial but must be done in the same migration as the
  schema change.
- **Two catalogs** (file vs PostgreSQL) — see §3. Until decided, the manifest cannot
  become authoritative for anything the database already owns.
