# Persistent single-instance operator checklist (v0.1)

For a future, explicitly authorized installation. Do not run mutations on
existing infrastructure during release acceptance. This is a concise handoff
to the detailed [Compose guide](../packaging/platform/README.md),
[Kubernetes guide](../packaging/kubernetes/README.md),
[K3s runbook](operator-k3s-installation.md) and
[first-service onboarding](first-installation.md).

## Before changes — read-only checks and decisions

- [ ] Select exact reviewed distribution version/commit. Verify SHA256SUMS
  and manifest from the trusted origin; retain archive, prior image and
  protected configuration. Checksums are not publisher signatures.
- [ ] Select one replica and one configured organization; size CPU, RAM,
  disk and DB pool according to packaging defaults and local workload.
  Reserve backup storage and document RPO/RTO; no HA promises.
- [ ] Choose stable DNS name and HTTPS origin. Verify ingress/reverse proxy,
  certificate chain/renewal and that the operator and external CI runners
  resolve DNS and trust the certificate. No publicly exposed DB or metrics.
- [ ] Choose WorkOS or generic OIDC. Register exact public callback
  `https://<hostname>/auth/callback`, appropriate logout URLs and client
  settings per the provider; verify issuer/discovery, audience/client ID,
  verified email requirements and stable subject. Clock synchronization matters.
- [ ] Prepare separate operator-managed PostgreSQL 17 database/role with
  persistent storage, authenticated TLS (verify-full and trusted CA where
  supported), backups and reachability only from platform/admin.
  Reserve capacity for migration locks and restore copies.
- [ ] Choose a protected secret store. Prepare DB credential, cookie/session
  secret, OIDC client secret if applicable, optional operator-authorized
  GitHub App key alias. Never place secrets in Git, command args, manifests,
  release assets, logs or paste them into shared documentation.
- [ ] Select ingress and network policy enforcement; identify IdP,
  PostgreSQL, DNS and optional GitHub source-verification egress. No cloud
  deployment credentials or worker needed. Confirm external runners can
  reach HTTPS without making metrics or internal worker routes public.

## Approved mutations only — installation sequence

- [ ] **Compose:** extract verified source under a new directory; keep a
  mode-0600 environment file outside source. Set official manifest version
  and revision; reviewed base-image pins; persistent named volume if using
  packaged PostgreSQL, or external database per the Compose guide. Build
  locally, set localhost/private relay and TLS reverse proxy. Do not
  enable evaluation credentials or the synthetic IdP.
- [ ] **Kubernetes:** inspect rendered Kustomize resources first, target the
  explicit reviewed namespace/context only, configure Secret references and
  non-secret ConfigMap, reviewed image and DB CA, resource requests/limits,
  restricted pod security and NetworkPolicies. Keep one replica; evaluation
  PostgreSQL manifests are not production DB provisioning. Import verified
  locally built image or use operator-managed registry; no public push.
- [ ] Bootstrap exact administrator issuer/subject once and run migrations
  with approved database credentials. Verify bootstrap and startup logs
  without echoing env or secret payloads; repeated migration must not
  change applied checksums.
- [ ] Validate external `/health` and `/ready` (200), secure login/session,
  logout and unauthorized denial. Invite a member using the admin invitation
  workflow, then verify admin and member separately,
  including non-owned service denial. Confirm operational metrics reachable
  only through private in-namespace access and request redaction.
- [ ] Register team, environment, service, trusted destination binding and
  optional repository verification. Verify name updates/association
  revision checks. Do not remove historical associations.
- [ ] Issue a short-lived scoped machine credential for exact service
  registration and exact service/environment reporting; store one-time
  secret in runner's secret store. Install matching reporter archive and
  verify version. Use an existing pipeline; preserve its deployment result
  and do not let reporter failure block an independent deployment.
- [ ] Run one controlled external deployment after approval, inspect release
  and observation history, duplicate replay and binding revision, check
  actor attribution and release/digest. Test credential rotation/revocation
  and negative scope on a disposable identity; do not assume claimed status
  is independently verified.

## Backup, rollback and recovery

- [ ] Before first use and every upgrade: take consistent logical DB dump,
  verify checksum/permissions, retain off-host encrypted copy and record
  version, migration ledger, configuration and credential reconciliation plan.
- [ ] Restore to a fresh protected DB, verify schema, organization,
  membership, release/artifact, binding revision, observation/event/audit
  history and readiness. Confirm old restored credentials will not regain
  access before opening reporting: reconcile revocations/expirations,
  rotate as needed and coordinate runner secrets.
- [ ] Rehearse new binary against that copy, including migrations. Do not
  reverse migrations blindly or start an old binary on a newer schema.
  Keep the prior compatible DB copy/image/config and downtime window.
- [ ] For rollback: stop ingestion and platform, preserve failed state and
  logs safely, restore the known-compatible DB and matching prior image,
  restart and verify health, OIDC, role boundaries, integrity, revocations
  and report/replay behavior before reopening ingress. Document lost events
  since snapshot; use original saved event identities for authorized replay.
- [ ] Uninstall only after independent approval and verified backups:
  stop platform, remove ingress and application resources without deleting
  the retained database, volumes, namespace secrets or unrelated workloads
  by default. Rotate credentials and document cleanup separately.

The disposable acceptance matrix is [here](v0.1-acceptance.md).
Real TLS, IdP, network policy, runner reachability and recovery remain
operator acceptance gates, not claims established by a local fixture.
