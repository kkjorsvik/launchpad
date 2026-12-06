# Infrastructure discovery and operational visibility

**Still deferred:** no external resource inventory, discovery, health checks or runtime verification. Catalog, trusted locator metadata, deployment observation history and process-local readiness/metrics exist but are not infrastructure visibility.

Status: **proposal awaiting owner review, and explicitly deferred.** This capability
should not be started until core deployment coordination
([deployment coordination](deployment-coordination.md)) is functional. Tags:
**[Verified]**, **[Proposed]**, **[Open]** as in [overview](overview.md).

**[Verified]** Nothing in the repository implements discovery or inventory today.
The service catalog is a local, file-based, read-only view
(`docs/service-catalog.md`: "Live status is explicitly not checked"); the PostgreSQL
model has no resource entity. `infra/` contains Terraform for Launchpad's own AWS
footprint, not a discovery mechanism.

## 1. Purpose and boundaries

A read-only view that answers: *what infrastructure exists, which services use it, who
owns it, and is it reachable/healthy at last look* — across heterogeneous systems.

It is **not** a monitoring system. It does not collect metrics, retain logs, evaluate
alerts or replace Grafana, CloudWatch, Prometheus, Proxmox's UI or the Kubernetes
dashboard. It stores *identity, relationships and last-observed summary*, and links
out for depth.

Systems in scope for design (none for near-term implementation): AWS, Kubernetes/k3s,
Proxmox, DigitalOcean, Docker hosts, Terraform/OpenTofu state, and other systems
through the same capability.

## 2. Resource model

**[Proposed]** minimal, provider-neutral:

```text
ExternalResource {
  id                    // Launchpad ID
  provider_connection   // which connection discovered it
  provider_type         // "aws", "kubernetes", "proxmox", ...
  external_id           // provider's stable identifier (ARN, UID, VMID+node, droplet ID)
  kind                  // provider-scoped kind: "aws.ecs.service", "k8s.deployment", "proxmox.qemu"
  name, labels          // display + provider tags
  location              // account/region, cluster/namespace, node...
  first_seen, last_seen, last_seen_status (present | missing)
  summary               // small, typed, redacted JSON (state, version/digest)
  management            // discovered | associated | managed
  console_url?          // deep link to downstream tool
}
```

### External resource identity

Identity is `(provider_connection or tenant, external_id)`, not a name. Names change;
ARNs, Kubernetes UIDs and Proxmox VMIDs behave differently:

- AWS ARN is globally unique and includes account/region.
- Kubernetes object names are unique only per namespace per cluster; UIDs change when
  an object is recreated. Use `(cluster identity, namespace, kind, name)` as the stable
  key and treat UID as an incarnation marker.
- Proxmox VMID is unique only within a cluster; migration between nodes keeps VMID.
- Docker containers are recreated frequently; identity is the *named* container or
  compose project, with the container ID as an incarnation.

**Cluster/account identity is itself an asserted fact**, learned through the
connection (e.g. `sts:GetCallerIdentity`, kube-system namespace UID), never taken from
a user-supplied label — the same principle already used by the ECS deploy guards
(`expected-image-repository` includes the authenticated account).

### Discovered, associated, managed

| State | Meaning | Who sets it | Launchpad's rights |
| --- | --- | --- | --- |
| **Discovered** | Found by a read-only scan; nothing else known | Discovery | Display only |
| **Associated** | A human or rule linked it to a service/team/environment | Authorized user or reviewed rule | Display + ownership + relationships |
| **Managed** | Launchpad (via a binding) coordinates operations on it, e.g. a deployment destination | Administrator creating a binding | Operations per the deployment architecture |

Moving up the ladder never silently grants operational rights: a discovered ECS
service does not become a destination until an administrator creates a trusted
binding ([providers](providers.md) §6). A binding that points at an *unknown*
resource is a warning, not an automatic discovery.

## 3. Relationships and dependency graph

**[Proposed]** relationships are edges with a *type* and a *provenance*:

- `service —runs_on→ resource` (from binding or association; high trust)
- `resource —depends_on→ resource` (from provider data: ECS service → target group →
  ALB; k8s Deployment → Service → Ingress; VM → storage; **medium trust**, derived)
- `service —requires→ resource` (declared in manifest or by a human; **claim**,
  verified only by presence)
- `resource —provisioned_by→ terraform state/module` (from state or tags; may be
  stale)

Provenance values: `binding`, `provider_api`, `terraform_state`, `manifest_claim`,
`manual`. The UI distinguishes claims from observations. Cycles are tolerated in data;
traversal is depth-limited.

```mermaid
flowchart LR
  Svc["Service: example-api"] -- "runs_on (binding)" --> ECS["aws.ecs.service launchpad-dev"]
  ECS -- "depends_on (provider_api)" --> TG["target group"]
  TG --> ALB["load balancer launchpad-dev"]
  ECS -- "uses image" --> ECR["aws.ecr.repository"]
  Svc -- "requires (manifest claim)" --> DB[("database")]
  TF["Terraform state: infra/environments/dev"] -. "provisioned_by" .-> ECS
```

**Cross-provider correlation** (the same thing seen by two systems): correlate by
*shared durable identifiers only* — image digest, hostname/IP verified against both
systems, Terraform resource address recorded in the cloud resource's tags, a
Launchpad-injected label/tag applied by the deploy pipeline (e.g.
`launchpad.service=example-api`). Name similarity is not evidence; it may be offered
as a *suggestion* a human confirms. Avoid auto-merging resources on heuristics.

## 4. Provider credentials and permissions

- **Separate, read-only credentials** per connection, distinct from any execution
  credential (see [providers](providers.md) §5). Reference-only storage.
- Typical scopes: AWS role with `Describe*/List*/Get*` for chosen services and an
  external-ID trust; Kubernetes ServiceAccount with `get/list/watch` on selected
  resources, excluding `secrets`; Proxmox API token with `PVEAuditor`; DigitalOcean
  read-only token; Docker via a socket proxy exposing read-only endpoints.
  The Docker socket must never be mounted into Launchpad directly — it is root-
  equivalent.
- Discovery output may contain sensitive configuration (environment variables,
  user data, tags). The adapter must **allowlist fields**, not copy raw API
  responses; secret-bearing fields are dropped before storage.
- Terraform/OpenTofu *state* can contain secrets in plaintext. Read **plan/show JSON
  with sensitive values elided or only the resource address/ID list**; never persist
  raw state. Prefer `terraform show -json` outputs filtered to addresses and IDs.
  **[Open]** whether to support Terraform at all initially.

## 5. Data freshness and partial failure

- Every record has `last_seen` and each connection has a `last_scan` with status.
  The UI always shows age. Data older than a connection-specific threshold is shown as
  *stale*, not as current truth.
- Two refresh modes: scheduled poll (baseline, works behind NAT) and event hints
  (webhooks, watches) that *trigger* a targeted re-read rather than being trusted as
  state.
- **Partial discovery failure** is normal (one region throttled, one API forbidden).
  Rules: a failed scope **never marks its resources absent**. Resources not seen in a
  *successful complete* scan of their scope become `missing` after a grace period;
  after a failed or incomplete scan they are `unknown`. Store per-scope scan results
  (`ok`, `partial`, `failed`, reason code).
- Rate limits and cost: scan scopes are administrator-selected, not "everything";
  cloud list calls are metered and throttled.
- Deleted-vs-hidden ambiguity: a resource might disappear because it was deleted or
  because the credential lost access; `missing` is displayed as "not visible", not
  "deleted".

## 6. Ownership and access control

- **Resource ownership** is an association to a team (and optionally a service),
  derived in this order of trust: explicit assignment > binding (the service's owner)
  > tag convention (`owner=team`, treated as a hint requiring confirmation). Unowned
  resources are first-class and listed for triage.
- **Permission-filtered visibility** **[Proposed]**: a user sees a resource if they
  can `service.view` an associated service, or hold an environment/infrastructure
  visibility grant, or are an organization admin. Unassociated, discovered-only
  resources are admin-visible by default. This is a *new capability* in
  `domain/authorization.go` and a new grant kind — outside this document's scope and a
  cross-cutting change **[Open]**.
- **Leak-resistance:** filtering must happen in the query, not the UI; counts and
  graph edges must not reveal the existence of resources a user cannot see (a service
  visible to a user must not expose the name of an invisible dependency).
- Logs and secrets remain separately granted (`logs.read`, `secrets.use` exist as
  environment capabilities — **[Verified]** `authorization.go`). Visibility does not
  imply log access.

## 7. Links, not replacement

Each resource and service can hold typed **links** to downstream tools — console,
dashboard, logs, runbook — constructed by the provider from its own knowledge
(`console_url` template per provider type). Launchpad stores the link and shows
last-observed status; it does not embed or proxy those tools. Link targets are
administrator-defined templates to avoid user-injected URLs (open redirect/phishing
risk).

## 8. Potential future operations (not proposed now)

Listed only so the read-only design does not preclude them; each would require its own
design, capability and approval model:

- Trigger a provider-native action (restart service, scale replicas, run a Terraform
  plan) through a *separate* capability and credential — never by upgrading discovery
  credentials.
- Terraform/OpenTofu plan visibility and approval gating (still executed by a runner,
  not Launchpad).
- Drift reporting between Terraform intent, Launchpad bindings and observed state.
- Cost and expiry/lifecycle hints from provider tags.

## 9. Relationship to deployment coordination

- A deployment destination ([providers](providers.md)) may *use* a resource record, but
  destinations exist without this capability — the ECS binding in
  `platform/environments/dev.toml` works with no inventory.
- `RuntimeInspector` (used for status reconciliation) is the narrow slice of this
  capability needed earlier: read one destination, not enumerate everything. Build that
  first; it can later become a source for this inventory.
- Observed deployments ([deployment coordination](deployment-coordination.md) §3.1) can
  seed associations (a reported destination → resource).

## 10. Risks

- **Scope creep into monitoring.** Hold the line at identity, relation, last summary,
  link.
- **Credential sprawl** across many read-only connections. Each is a secret to manage;
  start with one provider.
- **Stale data trusted as live.** Mitigate with mandatory age display and conservative
  `missing`/`unknown` semantics.
- **Heuristic correlation errors** produce wrong dependency graphs; prefer explicit,
  provenance-tagged edges.
- **Storage growth** from polling: store current state plus compact history, not full
  snapshots.
- **Authorization complexity** — permission-filtered graphs are hard to get right; do
  not ship a shared view before the filter is tested.
