# Operator handoff: Launchpad v0.1 on an existing K3s cluster

This guide is for a trusted operator, not for automatic provisioning. Launchpad
runs one control-plane instance and observes external delivery. It does not
install Kubernetes, provision cloud resources, execute deployments or publish
artifacts. The disposable rehearsal is separate from your real cluster.

## 0 — Read-only preflight

Choose an explicit existing context, a dedicated namespace, DNS name and
reviewed source revision. Use a kubectl client within one minor of the server.
The examples assume Bash and a local checkout of the reviewed source. Replace
all placeholders; review commands and do not copy a disposable test secret.

```sh
CTX=replace-with-reviewed-k3s-context
NS=launchpad
HOST=replace-with-launchpad-https-hostname
git rev-parse HEAD
kubectl --context "$CTX" version
kubectl --context "$CTX" get nodes -o wide
kubectl --context "$CTX" get namespace "$NS"
kubectl --context "$CTX" get ingressclass
kubectl --context "$CTX" get storageclass
kubectl --context "$CTX" -n kube-system get pods --show-labels
kubectl --context "$CTX" auth can-i create deployments -n "$NS"
kubectl kustomize packaging/kubernetes/base
kubectl kustomize packaging/kubernetes/bootstrap
```

A missing dedicated namespace before installation is expected. Require
Kubernetes/K3s **1.33+**, native sidecars, working DNS, an enforcing
NetworkPolicy implementation, an installed TLS ingress controller and a
reviewed operator-controlled image import or registry process. Tested versions
are K3s 1.35.3 and kind 1.37.0; see the
[packaging guide](../packaging/kubernetes/README.md). Do not disable K3s network
policy without providing equivalent enforcement.

The base requests 100m CPU/64Mi for the API and 25m/16Mi for the relay;
check the actual rendered resources and limits rather than treating requests
as sizing guarantees. Allow node capacity for one platform Pod and a transient
bootstrap Job (100m/64Mi). Budget database, ingress, DNS and IdP resources
separately. PostgreSQL 17 needs eight application pool connections plus
operator/backup capacity, reliable storage, disk monitoring, backup retention
and a tested restore. Pin images and review node architecture; do not use the
evaluation emptyDir database for operator data.

## 1 — Mutating: prepare database and image

On your operator-managed PostgreSQL 17 instance, establish an application
role and dedicated database as the database administrator, with TLS and
appropriate authentication/pg_hba rules. For a new installation only:

```sql
CREATE ROLE launchpad LOGIN;
\password launchpad
CREATE DATABASE launchpad OWNER launchpad;
```

Use a protected password prompt and set grants appropriate to the database.
The app needs DDL permission in its own database for migrations, not
superuser, replication, other database or cluster administrator rights.
Supply a stable service DNS name and a certificate whose SAN matches it.
Use a URL with percent-encoded credentials and sslmode=verify-full, e.g.
`postgresql://launchpad:<encoded-password>@<database-dns>:5432/launchpad?sslmode=verify-full&sslrootcert=/db-ca/ca.crt`.
No actual URL goes in Git, logs, shell arguments or generated deployment
manifests. If using a private CA, mount the trust certificate (not the private
key) in **both** serve and bootstrap. Public CA certificates are already
included in the platform image. Use the database server's TLS policy to
require TLS, not merely advertise it.

Build the platform image from the reviewed revision and import via an approved
process. The following is a local build, not a release/tag publication:

```sh
REV=$(git rev-parse HEAD)
docker build -f packaging/platform/Dockerfile --target platform \
  --build-arg LAUNCHPAD_VERSION=v0.1.0 --build-arg LAUNCHPAD_REVISION="$REV" \
  -t "launchpad-platform:$REV" .
docker save -o launchpad-platform.tar "launchpad-platform:$REV"
sha256sum launchpad-platform.tar > launchpad-platform.tar.sha256
```

**Mutating node command** (run only on reviewed eligible K3s nodes after
transferring and verifying the archive, if using the local-image approach):

```sh
sha256sum -c launchpad-platform.tar.sha256
sudo k3s ctr images import launchpad-platform.tar
sudo k3s ctr images list
```

Alternatively use an already authorized private registry and immutable digest
with your own pull authorization. This guide does not push an image.
Create operator Kustomize overlays for both base and bootstrap, replacing the
image tag with the same reviewed revision; the existing base uses
imagePullPolicy: Never for local imports. If using a registry, deliberately
change the policy and configure pull authorization. For scheduling on
multiple nodes, ensure the selected image exists on every eligible node.

## 2 — Mutating: namespace, identity and configuration

```sh
kubectl --context "$CTX" create namespace "$NS"
kubectl --context "$CTX" label namespace "$NS" pod-security.kubernetes.io/enforce=restricted
```

Use [generic OIDC](../packaging/kubernetes/examples/config-oidc.env.example)
or [WorkOS](../packaging/kubernetes/examples/config-workos.env.example).
Configure a confidential browser client where appropriate, authorization
code with PKCE S256, exact issuer/client/audience and redirect
`https://<host>/auth/callback`; use the same HTTPS browser origin and an
approved logout URL. Obtain the actual initial admin's immutable IdP subject.
If using private IdP CAs, supply trusted system roots through a reviewed
operator image/mount (do not disable certificate verification). Read the
[auth guide](../platform/auth/README.md).

Prepare config.env, secrets.env and bootstrap.env outside Git in a private
directory (mode 0700), with secrets files mode 0600. Use the
[secrets template](../packaging/kubernetes/examples/secrets.env.example);
generate session secrets with a cryptographic random source, store the
database URL and IdP client secret/WorkOS cookie secret as appropriate. Set
LAUNCHPAD_BOOTSTRAP_SUBJECT only in bootstrap.env. Keep secure cookies enabled.

```sh
# Mutating; reads protected input files without displaying them.
kubectl --context "$CTX" -n "$NS" create configmap launchpad-config --from-env-file=/secure/launchpad/config.env
kubectl --context "$CTX" -n "$NS" create secret generic launchpad-secrets --from-env-file=/secure/launchpad/secrets.env
# Only if using a private database CA:
kubectl --context "$CTX" -n "$NS" create configmap launchpad-db-ca --from-file=ca.crt=/secure/launchpad/db-ca.crt
```

For a private DB CA add the following to both reviewed operator overlays:
a pod volume named db-ca using ConfigMap launchpad-db-ca, and
a read-only volumeMount named db-ca at /db-ca on the platform container
and on the bootstrap container, respectively. The URL sslrootcert must
name the mounted file. Do not mount the CA key or TLS server key into
Launchpad. The optional disposable RC harness demonstrates this exact shape.
For example, in the reviewed checkout make directories operator/base and
operator/bootstrap (operator files can be kept separately and copied to a
private reviewed checkout). The base overlay has the following structure;
replace the image revision before use:

```yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - ../../packaging/kubernetes/base
images:
  - name: launchpad-platform
    newTag: REPLACE_WITH_REVIEWED_REVISION
patches:
  - target:
      kind: Deployment
      name: launchpad
    patch: |-
      - op: add
        path: /spec/template/spec/volumes/-
        value:
          name: db-ca
          configMap:
            name: launchpad-db-ca
      - op: add
        path: /spec/template/spec/containers/0/volumeMounts/-
        value:
          name: db-ca
          mountPath: /db-ca
          readOnly: true
```

The bootstrap overlay references ../../packaging/kubernetes/bootstrap and
uses the same image transformation; for private CA use a Job patch with
the following operations (the base Job does not define those arrays):

```yaml
patches:
  - target:
      kind: Job
      name: launchpad-bootstrap
    patch: |-
      - op: add
        path: /spec/template/spec/volumes
        value:
          - name: db-ca
            configMap:
              name: launchpad-db-ca
      - op: add
        path: /spec/template/spec/containers/0/volumeMounts
        value:
          - name: db-ca
            mountPath: /db-ca
            readOnly: true
```

Omit these CA patches when public CA roots suffice. Review rendered overlays
to confirm the API, relay and bootstrap use the same reviewed image identity.

Kubernetes Secrets are base64 representation, not encryption. Enable your
cluster's encryption at rest, restrict RBAC, protect backup media and
operator access, and avoid printing Secrets or exposing them to workloads.
The platform ServiceAccount has no API token or RBAC grants.

## 3 — Mutating: policy and installation

Edit copies of [operator-egress](../packaging/kubernetes/examples/operator-egress.yaml),
[ingress](../packaging/kubernetes/examples/ingress.yaml) and
[ingress-policy](../packaging/kubernetes/examples/ingress-policy.yaml); replace
documentation IPs, actual DNS/DB/IdP policy peers, hostname, class, controller
labels and existing certificate Secret. DNS, DB TLS and IdP TLS must be
reachable, but do not broadly permit egress. Prefer namespace+pod selectors
for in-cluster database endpoints. For an ingress certificate managed by the
operator, use their certificate process; if importing an existing certificate
and key, a mutating command is:

```sh
kubectl --context "$CTX" -n "$NS" create secret tls launchpad-ingress-tls \
  --cert=/secure/launchpad/fullchain.pem --key=/secure/launchpad/tls.key
```

The ingress must route port 8080 only, not metrics, and must not log secrets,
authorization headers, cookies or callback parameters. No ingress/controller
is created by the base. Review rendered operator overlays (no credential
content) and validate server-side prior to applying:

```sh
kubectl --context "$CTX" -n "$NS" apply --dry-run=server -k /reviewed/launchpad/base-overlay
kubectl --context "$CTX" -n "$NS" apply --dry-run=server -k /reviewed/launchpad/bootstrap-overlay
```

Server dry-run performs admission, not a persisted mutation. Then:

```sh
# Mutating: explicit reviewed paths, not repository examples unchanged.
kubectl --context "$CTX" -n "$NS" apply -f /reviewed/launchpad/operator-egress.yaml
kubectl --context "$CTX" -n "$NS" apply -f /reviewed/launchpad/ingress-policy.yaml
kubectl --context "$CTX" -n "$NS" apply -k /reviewed/launchpad/base-overlay
kubectl --context "$CTX" -n "$NS" rollout status deployment/launchpad --timeout=240s
kubectl --context "$CTX" -n "$NS" apply -f /reviewed/launchpad/ingress.yaml
```

The platform applies its embedded migrations before opening the API. If
migration or connectivity fails, diagnose before retrying or downgrading.

Bootstrap explicitly once against the new database:

```sh
kubectl --context "$CTX" -n "$NS" create secret generic launchpad-bootstrap --from-env-file=/secure/launchpad/bootstrap.env
kubectl --context "$CTX" -n "$NS" apply -k /reviewed/launchpad/bootstrap-overlay
kubectl --context "$CTX" -n "$NS" wait --for=condition=complete job/launchpad-bootstrap --timeout=100s
# After confirmed success only:
kubectl --context "$CTX" -n "$NS" delete job launchpad-bootstrap
kubectl --context "$CTX" -n "$NS" delete secret launchpad-bootstrap
```

Do not re-bootstrap a restored or already initialized database. If outcome
is uncertain, check authorized human access and database evidence first.

## 4 — Read-only verification

```sh
kubectl --context "$CTX" -n "$NS" get deployment,pods,service,ingress,networkpolicy
curl --fail --show-error --silent "https://$HOST/health"
curl --fail --show-error --silent "https://$HOST/ready"
kubectl --context "$CTX" -n "$NS" exec deployment/launchpad -c platform -- /launchpad-platform version
kubectl --context "$CTX" -n "$NS" exec deployment/launchpad -c platform -- /launchpad-helper get http://127.0.0.1:8767/metrics
```

Check certificate trust/hostname on the operator machine and actual CI
runner (no insecure TLS flags). Both health endpoints should return 200;
metrics should not be exposed by ingress. Readiness failing with liveness
still healthy indicates a DB dependency problem, not evidence of a failed
deployment. Visit `https://<host>/console/` and authenticate with the
bootstrapped administrator. Inspect sanitized logs and avoid logging
credentials/secret bodies. Review rollout resources and monitor CPU/memory,
DB pool, request failures and latency. Test the operator-managed ingress,
tunnel/proxy and public origin in a staging environment first.

## 5 — Mutating: first service and existing pipeline

Use the exact scoped requests in the
[first-service onboarding](first-installation.md#2-register-the-catalog-and-reporting-identities)
guide. Create the owning team, environment and service; add a trusted
destination (Kubernetes cluster identifier/namespace/workload or an
S3 account/region/bucket/prefix). Record immutable binding ID/revision.
Register machine source, grant exact service release.register and exact
service/environment deployment.observation.report, and issue a short-lived
credential. Never grant human administration or worker privileges to a
pipeline. Store the one-time secret in the CI secret manager. Install the
reviewed [reporter and verify checksums](../packaging/release/README.md).

Use the [observed-mode templates](../examples/reporting/README.md); the
existing deploy command owns its result and credentials. Report real
artifact digest/source revision, start and terminal timestamps, and the
same immutable header and event IDs. An uncertain response or unavailable
Launchpad must not cause otherwise independent deployment failure. Reconcile
using a human-authorized read and replay only exact event evidence.
Review GET /v1/deployment-observations, individual run and event history.
Correlation is not external verification or deployment authorization.

## 6 — Backup, recovery and upgrade

**Read-only database backup (writes local protected files):** on the approved
backup runner, configure PGHOST, PGPORT, PGDATABASE, PGUSER, PGSSLMODE=verify-full,
PGSSLROOTCERT and a protected PGPASSFILE. Keep backups encrypted/off-cluster.

```sh
umask 077
pg_dump --format=custom --file=launchpad-prechange.dump
pg_restore --list launchpad-prechange.dump > launchpad-prechange.list
sha256sum launchpad-prechange.dump > launchpad-prechange.dump.sha256
sha256sum -c launchpad-prechange.dump.sha256
```

Separate config and secret backups must be protected too. Check retention,
restore time and recovery point. PostgreSQL dumps include credential
verification material and audit data; treat them as sensitive.

**Mutating restore:** verify the checksum and restore to a *fresh database*
under the approved owner, never use --clean against a running database.
Example with the approved target connection settings:

```sh
# On reviewed database server; choose a new, unused database name.
createdb launchpad_restored
pg_restore --exit-on-error --dbname=launchpad_restored launchpad-prechange.dump
```

Stop the platform before changing its database or image. Validate migration
ledger, release, observation and audit history in the restored database.
A restored snapshot may revive revoked credentials/grants; keep external
machine access unavailable until the operator reconciles and revokes/rotates
those restored identities. Preserve the current database for investigation;
restore can discard data created after the backup. Update the protected
database URL via the operator secret manager, then start one replica and
test authenticated reads before restoring traffic. Do not run bootstrap.

**Mutating upgrade procedure:** pause/reporting is optional (independent
pipelines continue), take verified backup, scale to zero, wait for Pod
termination, apply the reviewed new image overlay, and wait for readiness.
Do not run multiple replicas against a database. Test the new image and
migrations first against a restored copy. Example:

```sh
kubectl --context "$CTX" -n "$NS" scale deployment/launchpad --replicas=0
kubectl --context "$CTX" -n "$NS" get pods -l app.kubernetes.io/component=platform
# After the former Pod is gone and a reviewed new image is available:
kubectl --context "$CTX" -n "$NS" apply -k /reviewed/launchpad/new-base-overlay
kubectl --context "$CTX" -n "$NS" rollout status deployment/launchpad --timeout=240s
```

Confirm version/revision, /ready, bootstrap history and machine reporter
identity. To downgrade, stop the new image and restore the matching
pre-upgrade DB to a separate target before using the previous image. Do not
edit the migration ledger or assume forward schema compatibility.

## 7 — Mutating uninstall (review separately)

Stop external reporting, revoke/rotate active credentials and take a
verified backup. Scale to zero, then remove only the reviewed resources
you installed. Keep database, backups, external IdP, TLS/Secrets and
unrelated services intact until data-retention and revocation requirements
are satisfied.

```sh
kubectl --context "$CTX" -n "$NS" scale deployment/launchpad --replicas=0
kubectl --context "$CTX" -n "$NS" delete -f /reviewed/launchpad/ingress.yaml
kubectl --context "$CTX" -n "$NS" delete -k /reviewed/launchpad/base-overlay
kubectl --context "$CTX" -n "$NS" delete -f /reviewed/launchpad/operator-egress.yaml
kubectl --context "$CTX" -n "$NS" delete -f /reviewed/launchpad/ingress-policy.yaml
```

Do not delete a namespace/shared IdP or database as a shortcut. Explicitly
review any later Secret deletion; deletion cannot revoke copies in backups.

## Known limits and reproducible rehearsal

Single instance; planned downtime; no HA/PDB/HPA; no live cloud or Kubernetes
execution provider; no persistent offline reporting queue; no independent
artifact or runtime verification. Source-based platform distribution requires
reviewed image build/import; reporter archives are built for five target
platforms. The default console does not expose every management operation.
Keep the public API contracts for operator onboarding.

The isolated K3s rehearsal (from repo root):

```sh
bash packaging/kubernetes/scripts/smoke-test.sh k3s-rc
```

It creates/removes a unique local k3d cluster with restricted admission,
temporary private database CA, TLS database connection, PVC, synthetic
credentials, real digest-pinned test workload and reporting; it verifies
backup/restore, same-image restart and replacement with a versioned image of
the same source. Never run its fixture against a
live cluster. Operator-managed ingress/TLS, production identity provider,
database restore/cutover and a cross-version upgrade remain installation-specific.
