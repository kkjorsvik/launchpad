# Launchpad on Kubernetes — single-instance installation

This packaging uses the **same container image and application behavior** as
[Docker Compose](../platform/README.md). It is a source-based installation:
no container image or infrastructure is published/provisioned by Launchpad.
The API, catalog, human authentication, release registration and external
reporting remain available. **Cloud execution stays disabled.** No worker runs,
no worker token is injected, and the platform has no Kubernetes API privileges.

## Requirements and choice of Kustomize

- A standard Kubernetes distribution **1.33 or newer** (including K3s), with
  the stable native sidecar feature. Kubernetes 1.29–1.32 may support the
  beta SidecarContainers feature but are not the tested baseline. The
  disposable matrix covers upstream Kubernetes 1.37.0 (kind) and K3s
  1.35.3+k3s1 (k3d 5.8.3); other versions/distributions are not certified.
  On K3s keep its network-policy controller enabled (or install an equivalent
  policy-enforcing CNI), the DNS label/egress rules, and a storage provisioner
  appropriate to your operator-managed PostgreSQL. The test disables bundled
  Traefik and ServiceLB because it uses loopback port-forwarding. A production
  installation may use an existing TLS ingress with explicit allowed peer
  policy; it does not require these bundled addons.
- A kubectl version compatible with the target server, including built-in
  Kustomize; no Helm release/controller or additional packaging dependency.
- A CNI that enforces standard NetworkPolicy for the stated isolation.
- An operator-managed PostgreSQL 17 database for non-disposable use, an
  existing external WorkOS or generic OIDC provider, and operator-managed TLS.
- The reviewed Launchpad image built from the verified source distribution
  (or an equivalent reviewed local checkout). Pin your base images and
  database separately per the [distribution guide](../release/README.md).

Kustomize is sufficient: base resources have explicit config/secret names,
a separate bootstrap Job and optional PostgreSQL evaluation overlay.
Operators can patch image tags/digests, pull policy, requests/limits, pod
scheduling, ingress and narrowly scoped networking in their own overlay.
Helm would add dependency and release bookkeeping without improving this
single-instance use case. No custom resource or cluster-wide RBAC is required.

| Directory | Purpose |
| --- | --- |
| [base](base/) | ServiceAccount, single-replica Deployment, ClusterIP Service, NetworkPolicy |
| [bootstrap](bootstrap/) | Explicit one-shot organization/admin Job |
| [evaluation](evaluation/) | Base plus **disposable emptyDir PostgreSQL**, not for real data |
| [examples](examples/) | Non-secret configuration templates and operator-edited network/ingress/GitHub App patch examples |
| [tests](tests/) | **Test-only** local IdP overlay, never use on an existing cluster |

## Architecture and security boundaries

```
operator TLS ingress / authorized port-forward
                        |
              ClusterIP launchpad:8080
                        |
  Pod (one instance, Recreate updates, shared network namespace)
    native relay sidecar: 0.0.0.0:8080 --> 127.0.0.1:8766 platform API
                                              127.0.0.1:8767 metrics
                                              |
                          operator-managed PostgreSQL + existing IdP
```

- The relay remains the existing bounded loopback-only forwarding helper.
  The native sidecar starts before the platform and is terminated after it,
  preserving the API's 20-second request drain (relay has a further
  10-second grace; Pod total grace is 40 seconds).
- The platform uses exec probes through the included helper since Kubelet
  httpGet probes normally use the Pod IP. Startup/liveness use /health;
  readiness uses /ready (one-second bounded PostgreSQL pool check).
  The relay's startup/liveness probe checks only its TCP listener, and its
  readiness probe exercises the API /health via the relay. A database outage
  therefore removes the Pod from ready Service endpoints without turning
  the database outage into a liveness restart loop.
- API and relay run non-root UID/GID 65532, read-only root filesystems,
  no added capabilities, no privilege escalation, RuntimeDefault seccomp,
  private bounded temporary volume, and explicit CPU/memory requests/limits.
  The bootstrap Job uses the same security profile. The evaluation
  PostgreSQL uses its official Alpine image's UID/GID 70, bounded emptyDirs
  and the same restricted container capabilities.
- ServiceAccount token automount is disabled on both the account and each
  Pod. There are no Roles, RoleBindings, host mounts, host network, host
  ports, NodePort/LoadBalancer Services or cluster-wide grants.
- Do not add a Service port for 8766 or 8767. Metrics are bound only to
  loopback and are not accessible through the relay; locally authorized
  operators can inspect them via exec.
- There is one platform replica with Recreate, not rolling concurrent
  instances. Do not scale it, run two installations against one database,
  or combine Compose and Kubernetes on the same DB. Browser/session and
  rate-limit state is process-local; there is no HA or zero-downtime upgrade.

## 1. Build and transfer the reviewed image

From the source checkout/verified source bundle's root on a build machine
of the target node architecture (set version/revision from the verified
release manifest; omit both for an unstamped development build):

```sh
docker build -f packaging/platform/Dockerfile --target platform \
  --build-arg LAUNCHPAD_VERSION=dev --build-arg LAUNCHPAD_REVISION=unknown \
  -t docker.io/library/launchpad-platform:local .
docker save -o launchpad-platform-local.tar docker.io/library/launchpad-platform:local
```

The Docker-compatible engine can also be Podman. Use the full image name
to avoid Podman's implicit localhost tag. The base and bootstrap use local
image name launchpad-platform:local with **imagePullPolicy: Never**; they
will not silently pull a public image if you forget to load it.

The operator may import the reviewed archive into **each eligible node's**
runtime. For K3s this is normally `k3s ctr images import <archive>` on the
node (operator privilege required); check `k3s crictl images` afterward.
For other standard distributions use the documented node runtime import.
Prefer unique immutable image tags for each build, and patch both deployment
and bootstrap with the same name/tag. If using an operator-controlled
registry instead, patch imagePullPolicy to IfNotPresent (or Always as
appropriate), use a reviewed digest and optional imagePullSecrets. This
increment never publishes images.

An example operator overlay beside base (apply it rather than modifying
the base; do the same for bootstrap if changing its image):

```yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - ../base
images:
  - name: launchpad-platform
    newName: docker.io/library/launchpad-platform
    newTag: reviewed-local-version
patches:
  - path: limits.yaml
```

The optional limits.yaml patch can target Deployment launchpad by name,
e.g. change resource limits. Delete the patches section if no patch is
needed. Do not use the tests overlay outside the disposable harness.
Render with `kubectl kustomize <overlay>` and inspect before applying.

## 2. Configure an operator-managed database and authentication

These are **operator instructions only**, not commands executed by CI or this
implementation. Use a dedicated namespace and explicit kubeconfig/context
for the intended installation. Example context and namespace names below
are placeholders.

```sh
kubectl --context <reviewed-context> create namespace launchpad
kubectl --context <reviewed-context> label namespace launchpad \
  pod-security.kubernetes.io/enforce=restricted
```

Review [examples/config-oidc.env.example](examples/config-oidc.env.example) or
[examples/config-workos.env.example](examples/config-workos.env.example).
Place edited config.env, secrets.env and later bootstrap.env in a private
operator-owned directory outside Git (mode 0600 on secret files).
The [secret template](examples/secrets.env.example) has placeholders only.
Never put actual credentials in manifests, shell arguments, version control,
or command output.

- Required config keys: LAUNCHPAD_ORGANIZATION_ID, LAUNCHPAD_AUTH_PROVIDER.
  Bootstrap additionally requires LAUNCHPAD_ORGANIZATION_SLUG and
  LAUNCHPAD_ORGANIZATION_NAME. Choose exactly one auth provider.
- Secret launchpad-secrets must contain LAUNCHPAD_DATABASE_URL (the existing
  complete connection string). For an operator database, configure a scoped
  role and database owned by Launchpad with migration DDL privileges,
  capacity for eight pooled connections plus operator/backup sessions, a
  stable endpoint and TLS. Use sslmode=verify-full and a trusted CA.
  The bundled system CA roots support public certificates; if a private
  CA is required, mount the reviewed CA read-only via an operator patch
  and configure sslrootcert in the URL. Avoid sslmode=disable except for
  the isolated disposable database. Percent-encode URL credential characters.
- For WorkOS configure exact issuer, client ID, JWKS/UserInfo, callback/logout
  redirect URLs and browser origin; WORKOS_COOKIE_PASSWORD is a generated
  session secret (at least 32 characters).
- For generic OIDC configure exact issuer, API audience, JWKS/UserInfo. If
  using browser login, configure client ID, confidential client secret if
  required, authorization code + PKCE S256, exact callback URL, optional
  logout URI and LAUNCHPAD_SESSION_SECRET. The browser origin must be the
  real external HTTPS origin. Bearer-token-only mode omits OIDC_CLIENT_ID;
  ID tokens are not accepted as bearer access tokens. See
  [authentication settings](../../platform/auth/README.md).
- The Deployment explicitly references allowed keys rather than using
  envFrom: adding unrelated secret keys cannot enable a worker. Both
  human providers use the existing authentication implementation,
  independent of machine credential authentication. Endpoint URLs and
  client IDs are non-secret ConfigMap keys; secrets and the database URL
  are Secret references. Kubernetes Secrets are not encryption by
  themselves: restrict namespace RBAC, configure etcd encryption at rest,
  avoid kubectl get secret -o yaml and protect backup/config material.

Create the resources from private files (do not echo the file contents):

```sh
kubectl --context <reviewed-context> -n launchpad create configmap launchpad-config \
  --from-env-file=/secure/launchpad/config.env
kubectl --context <reviewed-context> -n launchpad create secret generic launchpad-secrets \
  --from-env-file=/secure/launchpad/secrets.env
```

For a reviewed configuration change, server-side apply the new resource
using the operator's secret-management process (do not print the rendered
Secret); then recreate/roll out the platform Pod. Environment references
do not live-update running containers. Rotate session and machine credentials
as appropriate. Treat Pod exec and config/Secret edit access as trusted
operator access.

## 3. Network rules, ingress and TLS

The base policy selects only Launchpad workloads, isolates ingress and egress,
allows port 8080 from explicitly labeled same-namespace client pods
(launchpad.io/api-client=true), and allows DNS to kube-system kube-dns pods.
It deliberately **does not** grant broad database or Internet egress.
Apply an edited operator policy before starting the app with the actual
database and IdP addresses. [operator-egress.yaml](examples/operator-egress.yaml)
illustrates narrow database and HTTPS egress using documentation-only CIDRs.
For a database in another namespace, prefer explicit namespace/podSelectors
with verified labels. DNS/service NAT evaluation varies by CNI; verify
the selectors, actual DNS implementation (especially NodeLocal DNSCache),
ports and endpoint reachability. Standard NetworkPolicy cannot express FQDN
allowlists; where IdP addresses change, maintain narrow approved ranges or
use operator-managed egress controls rather than blanket Internet access.
If enabling the existing read-only GitHub App adapter, add its reviewed
endpoint egress and the [optional GitHub App patch](examples/github-app-patch.yaml)
in an operator overlay. Mount a key from an operator-created Secret using
`--from-file=private-key.pem=<protected-file>`; never inline it.

For real browser and reporter use, terminate TLS at the operator's ingress
controller (e.g. K3s Traefik) and route only the Launchpad Service's port 8080.
[ingress.yaml](examples/ingress.yaml) and
[ingress-policy.yaml](examples/ingress-policy.yaml) illustrate a reviewed
hostname, existing TLS Secret and ingress-controller namespace/pod labels.
Replace the class/hostname/selectors with the actual controller's settings;
do not apply example endpoints unchanged. This packaging does not install
an ingress controller, certificate manager, external load balancer or cloud
infrastructure. Keep secure cookies enabled and configure external origin,
redirect URI and reporter URL to the real HTTPS origin. Do not log bearer
headers, cookies, callback parameters or request bodies in the ingress.

NetworkPolicy isolation is conditional on a compatible CNI and operator
control of namespace/pod labels. Node traffic, privileged port-forward/exec,
and host/network policy exceptions are not tenant authorization. Metric and
API loopback binding remain an additional independent boundary even on a
cluster without policy enforcement. Never expose the metrics listener.

## 4. Apply and bootstrap

Once the image, reviewed config/Secrets and required egress policy are ready:

```sh
kubectl kustomize packaging/kubernetes/base
kubectl --context <reviewed-context> -n launchpad apply --dry-run=server -k packaging/kubernetes/base
kubectl --context <reviewed-context> -n launchpad apply -k packaging/kubernetes/base
kubectl --context <reviewed-context> -n launchpad rollout status deployment/launchpad --timeout=240s
```

The Pod may retry startup until the database is ready. Both serve and bootstrap
run embedded, checksummed migrations under PostgreSQL advisory lock, and
readiness requires a database ping; schema migration must succeed before
the API listener opens. Readiness is not proof organization bootstrap has
occurred or that external IdP is healthy.

The first administrator's verified issuer/subject must already exist at the
IdP. With configured HTTPS browser login, sign in once at
`/auth/login?return_to=%2Fauth%2Fsession`, inspect provider_subject,
and set it in the private bootstrap.env file (see
[bootstrap template](examples/bootstrap.env.example)). The platform does
not confer authorization merely because a person signed in.

Run the one-shot bootstrap explicitly, never as an automatic Deployment
initContainer or repeated post-upgrade hook:

```sh
kubectl --context <reviewed-context> -n launchpad create secret generic launchpad-bootstrap \
  --from-env-file=/secure/launchpad/bootstrap.env
kubectl --context <reviewed-context> -n launchpad apply -k packaging/kubernetes/bootstrap
kubectl --context <reviewed-context> -n launchpad wait --for=condition=complete job/launchpad-bootstrap --timeout=100s
```

If you patched the platform image, use the matching bootstrap overlay.
The Job has no retries and a finite deadline; check its sanitized logs if it
fails. Bootstrap refuses to duplicate an existing organization. After
successful completion delete the Job and its separate bootstrap Secret
(the application Deployment never receives that subject). Do not rerun
bootstrap after upgrade or restore; use existing identity and administration
contracts for account recovery.

Confirm version and probes via existing helpers:

```sh
kubectl --context <reviewed-context> -n launchpad exec deployment/launchpad -c platform -- /launchpad-platform version
kubectl --context <reviewed-context> -n launchpad exec deployment/launchpad -c platform -- /launchpad-helper get http://127.0.0.1:8766/ready
kubectl --context <reviewed-context> -n launchpad exec deployment/launchpad -c platform -- /launchpad-helper get http://127.0.0.1:8767/metrics
```

Inspect platform JSON logs, PostgreSQL health, readiness and authorized human
reads. See [runtime observability](../../docs/runtime-observability.md)
and [operational readiness](../../docs/operational-readiness.md) for
service registration, trusted bindings, machine grants and reporting client
configuration. Configure the same reporting CLI against the HTTPS origin;
Kubernetes packaging does not grant cluster permissions to machine identities.

## 5. Disposable evaluation only

The evaluation overlay adds PostgreSQL 17 Alpine with emptyDir storage and
a namespace-local ClusterIP, no host ports. Create a separate dedicated
namespace with restricted Pod Security, config/Secrets as above, plus
Secret launchpad-evaluation-postgres containing a generated
POSTGRES_PASSWORD. Configure LAUNCHPAD_DATABASE_URL in the separate
launchpad-secrets with the same generated password and endpoint
launchpad-evaluation-postgres:5432, database/role launchpad. Use sslmode=disable
only in this isolated disposable evaluation. Apply `-k packaging/kubernetes/evaluation`
instead of base (not both). Deleting or recreating the PostgreSQL Pod loses
the entire database: this is **not** a production database, PVC or upgrade path.
Never connect real data/credentials to this overlay.

For the reproducible automated smoke evaluation, use the test script below.
It is the only consumer of tests/ (the throwaway IdP stub has no real issuer
or user credentials, listens on Pod loopback and must never be deployed to
an existing cluster).

## 6. Persistence, backup, restore and upgrades

The application is stateless apart from the database; no application PVC is
required. For operator-managed PostgreSQL, choose persistent storage, capacity,
backup retention and a tested database recovery procedure suitable for your
installation. Do not use evaluation emptyDir. The DB contains audit records,
machine credential verification material and immutable releases/observations;
protect it and its backups. Independently back up configuration, OIDC settings,
ingress/TLS and external secret material in your established secret store.

For backup, an authorized operator can use PostgreSQL's native consistent
logical dump (`pg_dump --format=custom`), e.g. with a protected PGSERVICEFILE
and PGPASSFILE supplied to their backup tool (not a plaintext URL argument);
verify pg_restore --list and SHA-256, encrypt and retain off-cluster.
The Compose backup scripts are specific to Compose; do not run them against
Kubernetes. Use operator-approved database tools/jobs instead. Restore into
a separate disposable database first, validate migration ledger, human reads
and observation history; never overwrite a live DB just to test recovery.
Restoring an older backup can revive revoked machine credentials or grants:
review memberships and rotate/revoke affected credentials before resuming
reporting traffic.

Upgrade procedure for the single instance:

1. Verify the new release source/checksums and run a disposable evaluation.
2. Quiesce human writes and external reporter traffic; scale **only the
   reviewed Launchpad Deployment** to zero and wait for graceful termination.
   Back up the DB, verify the dump and record image version/revision and
   configuration. Retain the previous reviewed image and backup.
3. Import the new reviewed image into all eligible nodes; patch the Deployment
   image to the new immutable tag and apply the reviewed overlay (replicas: 1).
   Never reuse a tag that is already cached with different content. The new
   binary automatically applies forward-only migrations at startup.
4. Wait for rollout and /ready; check version, authorized reads, logs and
   reporter identity. Resume traffic only after verification.
5. If rollback is needed, keep the Deployment stopped, restore the verified
   pre-upgrade DB into the matching operator-managed environment, select
   the previous image/config and start one replica. Do not assume old binaries
   can read a migrated schema or edit the migration ledger. Preserve
   post-upgrade data for review; rollback may discard writes since backup.
   PostgreSQL major upgrades require a planned dump/restore/fresh instance.

Because the strategy is Recreate, outages during upgrades/node restarts are
expected. No HPA/PDB, HA, external database operator or Kubernetes execution
client is included.

## 7. Disposable smoke testing

Run from the repository root on a local Docker Engine or rootless Podman
machine with Go 1.27.4, kind 0.33.0, kubectl compatible with Kubernetes
1.37, Python 3, curl and OpenSSL. The harness creates a uniquely named kind
cluster, private kubeconfig, restricted namespace, unique local image tags,
synthetic human identity/credentials and disposable PostgreSQL; never reads
or changes the active kubeconfig or pre-existing clusters. It removes those
resources on exit. It builds/loads images locally and never pushes them.

```sh
./packaging/kubernetes/scripts/smoke-test.sh
```

On rootless Podman/Cgroup v2, kind may require a delegated user systemd scope:

```sh
KIND_EXPERIMENTAL_PROVIDER=podman systemd-run --user --scope -p Delegate=yes \
  bash packaging/kubernetes/scripts/smoke-test.sh
```

For disposable K3s, use k3d 5.8.3 with a local Docker Engine:

```sh
./packaging/kubernetes/scripts/smoke-test.sh k3s
```

The K3s test uses an isolated k3d cluster with server image
rancher/k3s:v1.35.3-k3s1, private kubeconfig, API listener on loopback only,
restricted namespace and no existing cluster or kubeconfig access.
It tests policy denial/re-allow from a peer, a test-only local-path PVC
carrying the database across Pod replacement, readiness failure and recovery,
history persistence and the graceful stop marker. K3s local-path storage is
not a backup or HA database architecture. If using Podman, k3d requires an
explicit local Docker-compatible socket and image archive import; the
standard supported CI path is Docker Engine.

The script pins the published kind node image by digest. PostgreSQL
evaluation uses the same 17-alpine tag as Compose (pin a reviewed digest in
an operator overlay if exact DB bytes are needed). It renders/manifests,
server-side dry-runs base/evaluation/bootstrap, verifies restricted Pod
admission, starts the platform, bootstraps the organization, exercises
health/readiness via both port-forward and an approved peer Pod, verifies
metrics are inaccessible by Pod IP, and performs human admin setup, generated machine
credentials, typed release/observation success, failure, rollback, replay
and revocation through the real platform HTTP API, then cleans up.
This is not certification of every CNI, Kubernetes distribution, node
architecture or production ingress/OIDC deployment. The test uses a
WorkOS-shaped local IdP stub; generic OIDC behavior is covered by existing
Go and Compose interoperability tests, with both configurations wired
explicitly here.

See the [first installation runbook](../../docs/first-installation.md) and [pipeline examples](../../examples/reporting/README.md) for end-to-end onboarding.

To test a change on an existing local k3d/kind installation, see the
[local development loop](devlab/README.md).

The existing [Compose smoke test](../platform/README.md) remains available
and is run independently by packaging CI. No live cluster, release
publication, cloud credentials or deployment execution is involved.
