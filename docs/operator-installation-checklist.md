# Persistent single-instance operator checklist (v0.1)

This document is for the operator of an existing or planned persistent
single-instance installation. **All site-specific checks below are
operator-only.** The release engineering review did not connect to the
persistent homelab, query its database, read its Secrets or trigger any
workload. Do not execute mutations until the operator approves them
separately. The detailed references are the [Compose guide](../packaging/platform/README.md),
[Kubernetes guide](../packaging/kubernetes/README.md),
[K3s runbook](operator-k3s-installation.md) and
[first-service onboarding](first-installation.md).

## Existing installation — final v0.1 operator sign-off

The operator reported working persistent integration. The following checklist
is still required to establish operational readiness of that installation;
none of these boxes is marked passed by the disposable acceptance tests.
Record the reviewer, date, deployed version/revision, evidence location
(private), RPO/RTO and decision. Do not copy internal addresses, object
locators, account IDs, tokens, database connection strings or raw logs into
the public release record.

### Read-only site verification (operator)

- [ ] Confirm the exact trusted Kubernetes context and namespace, single
  platform replica, persistent operator-managed PostgreSQL, no evaluation
  IdP/database or worker, correct probes, restrictive network policy,
  private metrics and current image/manifest revision.
- [ ] Verify public HTTPS /health and /ready, certificate chain/expiry,
  DNS, OIDC login/logout and admin/member authorization from intended
  clients. Confirm metrics and internal worker routes are not publicly routed.
  Readiness does not test GitHub, runtime targets or IdP availability.
- [ ] Confirm the installed version and revision against the reviewed image
  and distribution manifest. Record current base-image/DB-image digests and
  migration ledger. No use of devlab for the persistent installation.
- [ ] Inventory private runtime ConfigMap/Secret *references*, storage,
  RBAC, PostgreSQL CA and credentials, OIDC client/cookie secrets, optional
  GitHub App aliases, network egress and backup destination. Do not dump
  Secret values or inspect environment variables into terminal logs.
  Confirm restricted access, encryption at rest/backups and rotation owners.
- [ ] In the authorized console verify sample registered release/source and
  artifact digests, observation IDs and historical destination revisions,
  event ordering and reported vs derived vs verified/authorized status.
  Confirm the observation-only runner is not granted release registration
  implicitly. Keep private evidence of a matched and unmatched run.
- [ ] From an approved Woodpecker runner and a GitHub Actions runner, confirm
  DNS/TLS, HTTPS reachability and machine identity using their own scoped
  credentials and matching reporter binary. No new deployment is necessary
  for an identity check. Check reporter exit codes and pipeline configuration
  preserve deployment return status on reporting errors. Never enable shell
  tracing or print the credential/identity response in public build logs.

Illustrative read-only checks for the operator, after substituting reviewed
site-specific variables in a private shell (do not run on an arbitrary context):

```sh
kubectl --context "$CTX" -n "$NS" get deployment/launchpad,pods
kubectl --context "$CTX" -n "$NS" exec deployment/launchpad -c platform -- /launchpad-platform version
curl -fsS --max-time 5 "$API/health"
curl -fsS --max-time 5 "$API/ready"
kubectl --context "$CTX" -n "$NS" exec deployment/launchpad -c platform -- \
  /launchpad-helper get http://127.0.0.1:8767/metrics
```

Run the reporter `version` and `identity` commands within each approved
runner's private secret environment; compare returned IDs with authorized
configuration without publishing values. Do not use the test-only
`--allow-local-http` exception or skip TLS verification on real networks.

### Backup, recovery and upgrade rehearsal (operator-approved isolated copy)

- [ ] Verify a recent scheduled logical backup, SHA-256 verification,
  encrypted off-host retention, protected permissions, recovery-owner access
  and alerting on backup failure/age. Store matching candidate image,
  configuration reference inventory, IdP/session configuration and release
  metadata separately; protect secrets and encryption/CA keys. Agree RPO
  and RTO based on a measured restore, not merely successful backup exit.
- [ ] Quarantine a fresh separate PostgreSQL restore target with no runner
  or public ingress connectivity. Restore a verified backup using the
  [K3s recovery runbook](operator-k3s-installation.md#6--backup-recovery-and-upgrade)
  or the operator's supported DB tooling. Never point test restore at the
  persistent database. Verify migration ledger, schema, organization,
  membership, service associations, releases/artifacts, destination revisions,
  observation runs/events, audit and credential metadata.
- [ ] Record baseline counts and selected stable record references privately
  before a maintenance window. Verify the restored snapshot against its
  corresponding baseline, not against a database which continues accepting
  new reports. Checksums/row counts alone are not proof of complete integrity.
  Sample correlated and unmatched observations and historical binding
  revisions with authorized reads. Use a read-only DB role for counts.
- [ ] Run the intended v0.1.0 image on the isolated restored DB with isolated
  credentials/egress; allow migrations to complete and verify readiness,
  authentication, authorized history, reporter identity/replay and audit.
  Measure recovery and migration downtime. Rehearse rollback by restoring
  the old compatible DB + prior image to the isolated target, since there
  is no supported migration downgrade.
- [ ] Confirm the recovery procedure reconciles credential revocations,
  expiry and grants at the snapshot point. A restored verifier may
  otherwise re-enable previously revoked credentials. Rotate or revoke as
  needed before reopening external ingress or allowing resumed reporting.
  Never export verification material to the evidence report.
- [ ] Only after separate upgrade approval: pause reporting/cutover, retain
  the final verified backup, record prior image/config/ledger, apply the
  reviewed image on one replica (no overlapping writers), wait for readiness
  and validate sample history before resuming. If rollback is required,
  stop ingestion, preserve failed evidence, restore a matching prior DB
  and image and account for reports received after the snapshot. Replay
  only authorized saved events with original IDs/bodies; no blind release
  registration retry or persistent offline queue. See the detailed steps below.

### Monitoring, credential lifecycle and ongoing verification (operator)

- [ ] Monitor sustained readiness failure and liveness loss, request
  duration, 5xx/503, report 401/403/429, unexpected 409 patterns, DB pool
  pressure/current storage and backup age; tune alert thresholds to the
  observed baseline and agreed recovery objectives. Metrics are process
  counters (reset on restart), not persisted deployment success counts.
  Check that metrics remain private and no logs expose request bodies/secrets.
- [ ] Verify credential expiry inventory and reminders before each expiry
  (maximum 90 days from issuance). Maintain separate exact service and
  service/environment scopes, record credential IDs privately and keep
  runner secrets protected. Coordinate rotation because it revokes the old
  credential atomically; verify identity with the new secret, verify prior
  credential denial, and ensure no unrelated runner shares the credential.
  Test revocation only on a disposable identity or an approved retiring
  credential, not a working production pipeline by accident.
- [ ] Review observation freshness, unresolved/disputed/uncorrelated runs
  and reporter failure evidence. A missing/stale report is not a failed
  deployment and a successful report is not an independent runtime check.
  Inspect external pipeline results separately.
- [ ] Record successful backup restore, migration rehearsal, runner network
  access, expiration/rotation review, history checks and open risks.
  Operator sign-off: **pending** until checked at the persistent site.

See [runtime metrics and troubleshooting](runtime-observability.md),
[scoped credentials](../platform/api/machine-identities.md),
[reporter](../platform/reporting/README.md) and the
[final acceptance report](v0.1-final-acceptance.md).
The initial-install checklist below remains applicable if rebuilding a site.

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
