# Trusted destination bindings and types

This implements the storage foundation described in the architecture proposals
for providers, deployment coordination, workloads/artifacts, and roadmap S2.

## Model

A binding owns a stable identity for exactly one organization/service/logical
environment pair. It requires an existing service-environment association.
A revision is identified by (binding ID, positive revision number). Its full
snapshot contains a destination type, typed-by-schema locator, optional execution
connection ID, enabled state and creation actor/time. The binding's original
creator/time are independent of the revision's modifier/time.

The core model is destination-neutral. Supported locator types are listed below.
Each has a closed schema; fields are required even when an empty value is
meaningful. These are syntactic checks, not evidence of existence or access.
No credentials, application port/health requirements, workflow instructions or
arbitrary configuration fields belong in this locator.

## Destination types (increment 3)

| Type | Required locator keys | Identity |
| --- | --- | --- |
| aws-ecs | account_id, region, cluster, service | Existing ECS service |
| kubernetes | cluster_id, namespace, workload_kind, workload_name | Namespaced workload in a registered cluster identity |
| aws-s3 | account_id, region, bucket, prefix | Static website object namespace in an ordinary bucket |

Existing ECS validation is unchanged (12-digit account ID, region-shaped
identifier, resource names of 1–255 ASCII letters/digits/underscore/hyphen).

Kubernetes example:

```json
{
  "cluster_id": "homelab-k3s",
  "namespace": "sites",
  "workload_kind": "deployment",
  "workload_name": "website"
}
```

Cluster ID is an opaque, stable, operator-assigned identifier scoped to the
organization. It uses lowercase DNS-subdomain syntax (1–253 characters,
labels up to 63, no IP-shaped identifiers), but is never resolved as a
hostname. It is independent of Kubernetes distribution or hosting provider.
Use the same ID across endpoint or credential rotations; allocate a new
identity for a replacement cluster. Future operator configuration must bind
that identity to the intended cluster and verify its identity before access;
the catalog does not establish that association yet. No API server URL,
kubeconfig, token, or cloud account is part of this locator.

Namespace must be a lowercase DNS label (1–63 characters); workload name
uses lowercase DNS-subdomain syntax (1–253 characters). Initial workload
kinds are deployment, statefulset, daemonset, and cronjob (lowercase canonical
keys). These target named controllers, not transient pods. Individual Jobs,
custom resources, cluster-scoped objects and multi-object bundles are deferred.
Name checks are intentionally syntactic; future adapters must enforce actual
kind-specific admission constraints. Workload identity is not a routing
instruction or proof of a resource UID.

S3 example:

```json
{
  "account_id": "123456789012",
  "region": "us-east-1",
  "bucket": "example-site",
  "prefix": "sites/production"
}
```

The account is an explicit expected owner; future providers must verify it
before use. Region uses the same syntactic validation as ECS. Bucket accepts
a conservative ordinary DNS-compatible name (3–63 characters) and rejects
IP-shaped names, empty labels, reserved naming families and special bucket
or access-point aliases. This is not an exhaustive AWS admission check.

Prefix is required even for bucket root (empty string). Nonempty prefixes
are canonical directory paths with slash-separated nonempty segments of ASCII
letters/digits, underscore, hyphen and dot. No leading/trailing slash, dot or
dot-dot segment, whitespace, escapes, query parameters or URI schemes.
Maximum 1022 bytes leaves space for a directory separator and object name.
Future providers must treat a nonempty prefix as the exact directory boundary
(prefix + slash), never as an unrestricted string-prefix match. The root is an
explicit broader target requiring operator review. Bucket/prefix overlap
detection is deferred alongside destination ownership policy. Website hosting,
public access, CDN distribution, origin URL, index/error documents, TLS and
cache invalidation are separate downstream configuration; the locator does
not request or provision them. A private bucket served through a CDN fits the
same destination type.

### Execution and observation

These types describe *where*, independent of *how*. Existing GitHub Actions
workflows, GitOps controllers, or other downstream systems can operate against
any suitable target using their own constrained credentials. A future observed
report should carry the binding ID/revision, destination identity, release
artifact identity and downstream evidence, authenticated by a trusted workload
identity. Kubernetes reports can carry controller identity and rollout/runtime
digest; S3 reports can carry the deployed archive digest and object-prefix
evidence; ECS reports use its service identity and running image digest.
No provider is needed just to store these bindings. Future read-only observers
may inspect a target using separately authorized connections; future execution
providers must establish explicit compatible capabilities and enforce target
identity and least privilege. No kubeconfig, credentials or endpoint can be
supplied through the locator. No client construction, discovery, provider calls
or deployment execution is added here.

The existing management API already validates the generic locator map through
this package and returns it unchanged; no HTTP contract or startup changes
are needed. Existing PostgreSQL destination_type and JSONB locator fields
accept the new types without migration. Replacing one type with another creates
a new revision and retains historical type/locator; disabling preserves them.
An older binary without these validators cannot read newly written types,
so upgrade all readers before accepting new bindings.

An enabled binding means it is accepted catalog configuration, not executable.
The optional connection FK is organization-scoped. New non-null associations
require an enabled connection with a registered deployment-execution capability.
Today only GitHub source verification is registered, so no current connection
qualifies; use NULL. No capability has been invented to fill this slot.
Destination type and execution connection provider type are independent.

## Persistence and revisions

Migration 000013 adds a composite unique constraint on service_environments,
destination_bindings, and destination_binding_revisions. Composite foreign keys
enforce ownership of the service/environment pair, creator memberships,
connection reference and current revision. A deferred FK allows initial
identity and revision to be inserted atomically. A trigger rejects updates
and deletes of revision rows. No destructive deletion method exists.
The service/environment association must remain while any binding references it;
future retirement semantics must preserve historical operation references.

All six storage operations require an active organization administrator and
organization scope: CreateDestinationBinding, ListDestinationBindings,
GetDestinationBinding, ReviseDestinationBinding, DisableDestinationBinding and
GetDestinationBindingRevision. Listing includes disabled bindings. No HTTP
management API exists yet. Reads use repeatable-read snapshots, writes use
serializable transactions and the existing organization authorization lock.
Updates lock the binding and require an expected current revision. Exactly
one of two competing updates to the same revision can succeed; the other must
reload and deliberately retry. Each update (including repeated disablement)
appends a new revision; disable preserves the last locator and connection
even if the connection is no longer usable. Re-enable via explicit replacement.
Historical reads do not check the *current* enabled state of a referenced
connection. Validation and fixed errors prevent malformed settings or database
diagnostics from being echoed. Audit records carry binding identity, action,
actor, organization and time, not configuration. All writes, including the
audit insert and current pointer change, commit together or roll back.

A future operation must pin the exact binding ID/revision and the applicable
execution connection revision (the connection itself remains mutable), plus
artifact/release, destination identity, intent and authorization window.
Do not dereference the current binding or current connection as a substitute
for a pinned configuration. Old revision rows are evidence, not permission
to execute. A binding or connection change before execution should invalidate
the old authorization and require replanning/reapproval. Existing deployment
request, release, approval and worker code is unchanged.

## Configuration authority and migration

PostgreSQL is the authoritative catalog for accepted runtime binding revisions.
Existing dev.toml and Python release tooling retain their independent delivery
behavior. TOML currently includes region, ECS cluster/service, ECR repository,
load balancer, enabled, owner, port and health paths. A future reviewed
operator-only import should resolve the service/environment by trusted catalog
identity, verify ownership and association, explicitly establish the expected
account (not present in current TOML), map the region/cluster/service into the
locator, and retain the enabled flag. Artifact repository, load balancer
constraints and application requirements need separate typed records or
validation contracts; do not silently discard those cross-checks when replacing
the Python path. Import should produce a reviewable diff, use an expected
revision, record source revision/provenance, and atomically accept a snapshot.
No manifest can authorize its own destination, credentials or connection.
No importer, reconciliation, provisioning or rollout is implemented here.

## Future authorization

Environment-wide grants retain their existing meaning. Future service and
service/environment grants may add narrower alternatives for eligible requests;
they do not implicitly revoke existing broad grants. Define precedence before
adding deny rules. Require valid service/environment association and enabled
trusted binding, appropriate active grants, and current approval policy before
authorizing a future operation. Grants alone cannot select a destination.
Pin approval to operation digest, binding and connection revisions and release.
Define expiry per environment/policy and recheck active identity, grant scope,
binding revision/enabled state, provider capability/credentials, approval
and expiry at claim/dispatch time. If any materially changes, fail closed
and reauthorize rather than silently resuming with newer configuration.
The current request and approval lifecycle and grant CHECK remain untouched.
Cloud execution remains disabled.

## Future API and decisions

Add administrator-authenticated create/list/get/revise/disable/history endpoints
with server-selected organization/actor, strict destination DTO validation and
expected revision (e.g. If-Match or explicit integer). Map stale revisions to 409,
invalid locator/capability to 400 and missing/foreign resources to 404. Never
accept destination input from application release or deployment request payloads.
No startup or API wiring is required for this increment.

Open decisions: destination ownership uniqueness across bindings (currently
shared destination locators are allowed; future dispatch must address competing
ownership), composite/multi-component destinations, execution-specific workflow
configuration, accepted delivery modes, import provenance and separation of
operator review from administrative acceptance. A revision pins a connection
identity, not a secret or a provider configuration snapshot; connection revision
pinning and runtime resolution belong to future operation code.

Owned changes: domain/destination_binding.go, destinations package/docs/tests,
storage/postgres/destination_bindings* and migration 000013. No changes to API,
startup, authentication, packaging, workflows, Python tooling, existing architecture
documents, dependency manifests, or worker.
