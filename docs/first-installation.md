# Launchpad v0.1 first installation and pipeline onboarding

Launchpad observes deployments already performed by your pipelines. It is
not required for the pipeline to deploy successfully. No cloud execution,
worker, cloud credentials, infrastructure discovery or automatic rollback
is enabled by this guide.

For a persistent installation, complete the [operator checklist](operator-installation-checklist.md)
first; for a disposable candidate, follow [release acceptance](v0.1-acceptance.md).

## 1. Installation and database

Use a dedicated single-instance environment. Choose
[Docker Compose](../packaging/platform/README.md) or
[Kubernetes/K3s](../packaging/kubernetes/README.md), not both against the same
database. Build the operator-reviewed source image or Compose bundle and
verify the reporter archive checksums per the
[distribution guide](../packaging/release/README.md). Do not confuse the
evaluation databases with durable storage. Prepare a separate
operator-managed PostgreSQL 17 database, least-privilege application database
role, TLS with operator-trusted CA, backups and a tested restore. The app
applies migrations on startup; do not hand-edit the migration ledger. Set
LAUNCHPAD_DATABASE_URL through protected configuration, never a manifest or
command-line secret. Keep database access and metrics private.

Configure the public HTTPS origin, TLS ingress/proxy and cookie security.
Use the exact callback and logout URLs listed in the selected packaging
guide. Configure either WorkOS or a generic OIDC issuer/client you operate,
not a mix. Validate issuer, audience, callback, IdP signing keys and DNS.
Create the initial organization ID, slug and display name, and confirm the
identity provider's actual immutable subject for the administrator.

Compose: follow its bootstrap command after PostgreSQL is ready.
Kubernetes: create launchpad-config and launchpad-secrets in the dedicated
namespace, apply the base and scoped network rules, wait for rollout; create
the separate bootstrap Secret and one-shot Job. Remove both bootstrap
resources on success. Initial database connection can retry within the
existing bounded startup period; migration/bootstrap writes are never
retried automatically. If initialization outcome is uncertain, check
existing organization/admin access before retrying. Do not create another
organization as a recovery shortcut.

Check /health and /ready through the intended API path. /health is process
liveness; /ready requires PostgreSQL and returns 503 if unavailable. Verify
human sign-in and authorized API reads. Do not expose metrics externally.

## 2. Register the catalog and reporting identities

Use an authorized organization administrator (human bearer access token or
browser session with the existing CSRF/origin rules). The following are JSON
bodies and API routes, not commands that deploy infrastructure. Use an
approved HTTPS client that reads its human authentication secret from
protected local storage. Never log response bodies for credential issuance.
Use the IDs actually returned by each create (201):

| Request | Example body |
| --- | --- |
| POST /v1/teams | {"slug":"personal","name":"Personal projects"} |
| POST /v1/environments | {"slug":"home","name":"Home","approval_policy":"not_required"} |
| POST /v1/services | {"slug":"website","name":"Personal website","owning_team_id":"TEAM","environment_ids":["ENV"]} |
| POST /v1/destination-bindings | see worked examples below |
| POST /v1/machine-identities | {"name":"Website reporter"} |
| PUT /v1/machine-identities/MACHINE/source | {"system":"github-actions","instance":"github.com"} |
| POST /v1/machine-identities/MACHINE/grants | {"capability":"release.register","service_id":"SERVICE"} |
| POST /v1/machine-identities/MACHINE/grants | {"capability":"deployment.observation.report","service_id":"SERVICE","environment_id":"ENV"} |
| POST /v1/machine-identities/MACHINE/credentials | {"grant_ids":["RELEASE_GRANT","REPORT_GRANT"],"expires_at":"RFC3339_EXPIRY"} |

To rename a service or associate an additional existing environment, read the
service revision and use the [service lifecycle API](../platform/api/service-lifecycle.md).
Association is administrator-only; historical associations cannot be removed yet.

The expiry above is a placeholder: use a short operator-selected future
expiry within the API's 90-day maximum. Record the credential ID and
expiry, and transfer the one-time secret directly to the CI secret manager.
The secret cannot be retrieved afterward. Create a separate machine for
each independent pipeline or separate scope; no organization admin capability
belongs to a machine. See the [machine lifecycle API](../platform/api/machine-identities.md).
Set the binding enabled, record its ID and revision, and do not supply an
execution connection. If it changes, pin new runs to the new revision and
retain the old reference for prior events.

## 3. Worked example: personal website on Kubernetes

Service website, environment home, existing deployment on cluster homelab in
namespace sites. Example binding body (replace placeholders with real IDs):

```json
{"service_id":"SERVICE","environment_id":"ENV","destination_type":"kubernetes","locator":{"cluster_id":"homelab","namespace":"sites","workload_kind":"deployment","workload_name":"website"},"enabled":true}
```

Configure the reviewed [Kubernetes target](../examples/reporting/kubernetes-target.json)
with returned service/environment/binding IDs, revision and actual locator.
The pipeline builds/pushes its own OCI image, records the exact manifest
digest and source commit, and already deploys that digest and waits for
health. Integrate the [GitHub Actions example](../examples/reporting/github-kubernetes.yml)
or [Woodpecker example](../examples/reporting/woodpecker.yml). The existing
pipeline owns registry and cluster access; Launchpad never receives them.

## 4. Worked example: static website on S3

Register a distinct service and environment (e.g. website-static and public)
and its own machine with the two scopes above. Example binding:

```json
{"service_id":"SERVICE","environment_id":"ENV","destination_type":"aws-s3","locator":{"account_id":"123456789012","region":"us-east-1","bucket":"example-website","prefix":"www"},"enabled":true}
```

Replace expected account, region, bucket and prefix with the actual existing
website destination. This is a syntactic locator, not a grant to an AWS
account. Configure the [S3 target](../examples/reporting/s3-target.json)
from the binding. The existing build stores the exact ZIP/gzip bytes in a
versioned artifact bucket and provides SHA-256, object version and source
commit. The existing process deploys those bytes to the website (possibly
behind a CDN) and performs its own checks. Use the
[GitHub Actions S3 example](../examples/reporting/github-s3.yml); keep AWS
auth entirely in the existing pipeline. Nothing here creates a bucket,
changes public access, invalidates a CDN or sends an AWS API request.

## 5. Connect, verify and troubleshoot

Install the verified launchpad-report executable on the runner; configure
LAUNCHPAD_API_URL and exactly one reporting credential secret or protected
credential file. Run launchpad-report identity against your HTTPS endpoint.
Check registered source/organization and use the exact machine's target
configuration. Use the [integration contract and reusable examples](../examples/reporting/README.md).
Perform one synthetic success and failure in a disposable test environment;
then connect your approved existing pipeline without changing its deployment
permissions or result.

With a human authorized for service.view, read these routes:

- GET /v1/deployment-observations?service_id=SERVICE&environment_id=ENV
- GET /v1/deployment-observations/OBSERVATION_ID
- GET /v1/deployment-observations/OBSERVATION_ID/events

Follow next_after pagination and check reported source/run/digests, derived
state and release/binding correlation. The verified field is empty and
authorization_assessment is not_evaluated; these are external claims.
A stale run or missing terminal report is not evidence of deployment failure.
A missing release reference is not automatically registered. Compare with
the pipeline's independent logs and runtime evidence.

- **403/77:** check exact machine grant and organization, expiry, revocation,
  and registered source. Do not grant administrator permissions to fix.
- **409/73:** distinguish duplicate release vs conflicting event. Reconcile
  with a human-authorized service read; only replay the exact event payload.
- **75:** API outage or uncertain registration; continue independent deploy,
  preserve metadata, reconcile later. No persistent offline reporting queue.
- **Readiness 503:** check database DNS, connectivity, TLS, credentials,
  migration status and pool health. Do not restart the DB merely because
  /ready is unavailable. Use the [operational guide](runtime-observability.md).
- **Kubernetes network:** verify policy-enforcing CNI, DNS label, explicit
  DB/IdP egress and approved ingress. Check kubelet exec probes.

Rotate a credential before expiry using the credential rotation endpoint
with the intended expiry, capture replacement secret once, update the CI
secret, and verify identity and a synthetic report. Rotation invalidates the
old credential immediately; coordinate the cutover and expect possible
temporary missed reports. Revoke compromised credentials; do not reuse them.
Regularly review last_used_at, last_reported_at and grant history. Set alerting
independently of deployment success.

For upgrade/restore, pause reporting if practical, back up and verify
PostgreSQL, stop the single instance, replace the reviewed binary/image,
allow forward migrations, verify /ready and history. If you must downgrade,
restore the matching pre-upgrade database backup first, acknowledging potential
loss of post-backup writes. Never enable execution to recover observations.

## 6. Disposable rehearsal

From the source checkout, run packaging/platform/scripts/smoke-test.sh
or packaging/kubernetes/scripts/smoke-test.sh (kind). For K3s use the k3s
argument, with k3d and a local Docker Engine. These tests use a unique private
cluster/project, a synthetic IdP, generated scoped credentials, actual API
onboarding and synthetic commands reporting OCI and static artifacts.
The K3s test additionally rehearses persistent database replacement,
readiness recovery, network policy and shutdown. No external repository,
registry publish, live cluster or S3 resource is used.
