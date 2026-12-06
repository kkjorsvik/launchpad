# Launchpad v0.1 operational readiness

Launchpad is a self-hosted catalog and external deployment observation platform.
At this stage it records release metadata and external reports; it neither runs
deployments nor verifies artifact existence or the actual state of infrastructure.
Cloud execution is disabled. This guide is for evaluation and operator review,
not an authorization to deploy to an existing server.

For a persistent site, use the [operator checklist](operator-installation-checklist.md).
For release acceptance, the [archive rehearsal](v0.1-acceptance.md) verifies
actual distributed binaries and source rather than just local builds.

## 1. Choose a verified build

Use the [distribution guide](../packaging/release/README.md) to verify the
source archive, reporter ZIP and manifest. For local development, use a reviewed
Git commit and build the reporting executable with the same source revision.
Read [self-hosted packaging](../packaging/platform/README.md) for Compose
topology, engine requirements, hardening, limitations and troubleshooting.

The platform distribution includes source-based Compose and [Kubernetes installation](../packaging/kubernetes/README.md) options; no
published container registry or multi-node availability is assumed. Verify
version/revision from the manifest and retain the release assets, checksums,
previous image ID and configuration securely. Protect your Docker/Podman
access: engine administrators can inspect process environment.

## 2. Disposable end-to-end evaluation (no real workloads)

This is the recommended first evaluation, on an isolated development machine
with Docker Engine or compatible rootless Podman + Compose, Go 1.27.4,
Python 3.12+, curl and OpenSSL. No real identity provider, cloud credentials,
GitHub App, Kubernetes cluster or external deployment is required. Container
base images and Go modules must be available locally or retrievable.

From the source checkout or extracted platform source bundle:

```sh
./packaging/platform/scripts/smoke-test.sh
```

The smoke script creates a random, uniquely named Compose project, a
throwaway PostgreSQL 17 volume and a loopback-only API. It generates temporary
test credentials and starts the test-only identity stub. It does not read a
real production/local env file. It builds the platform and reporter with
synthetic matching version metadata, bootstraps the synthetic organization
and checks the following sequence via the actual HTTP API and CLI:

1. Anonymous, unknown-user and worker routes are denied; no worker runs.
2. An administrator creates a team, environment and service, renames the
   service and adds an existing environment using optimistic revisions.
3. A Kubernetes-shaped destination binding is recorded with a synthetic
   stable cluster ID, not an API endpoint or credential.
4. A machine identity is registered with a source, exact service release
   grant, exact service/environment reporting grant and expiring credential.
5. The reporter inspects its identity and registers a synthetic static-site
   release with a digest and locator. A duplicate is a conflict.
6. The reporter submits start, progress, successful completion and an exact
   replay, plus separate failed and rolled-back observations. Reporter success
   indicates the API accepted the report, not that an actual deployment ran.
7. The human API reads the derived state and three immutable events, historical
   binding reference and explicit not-evaluated authorization/verification.
   A binding revision is changed without rewriting prior correlation; the
   machine credential is rotated and revoked, with subsequent authentication
   denied.
8. Stop and recover disposable PostgreSQL: readiness becomes 503 while
   liveness remains 200, and authorized reads recover without an API restart.
   The packaging harness takes a checksummed backup, exercises refused restore,
   failed-restore rollback and successful restore, then restarts the API and checks restored delivery/audit history.
9. The disposable project's containers, networks, volumes and credentials
   are removed. The script reports failed assertions or cleanup as non-zero.

Expect a zero exit and all smoke assertions passed. The synthetic reporter
output is not credential-bearing. The script is intentionally test-only;
do not reuse its stub, token minting, localhost HTTP exception or temporary
database as a production deployment. No provider API calls occur.

Additional targeted checks:

```sh
./platform/scripts/test-postgres-integration.sh
cd platform
go test ./... && go test -race ./... && go vet ./... && go build ./...
```

The disposable PostgreSQL integration suite also exercises OCI images,
multi-artifact releases, cross-scope denial, credential rotation, lost-response
replays, duplicate registration, rollback and transactional auditing.

For generic OIDC browser interoperability with a disposable real Keycloak
instance, the optional [OIDC interoperability test](../packaging/platform/README.md#generic-oidc-browser-login-keycloak-authentik-)
is `./packaging/platform/scripts/oidc-interop-test.sh` (separate image pull
and resource requirements). It does not depend on the smoke IdP or a live OIDC
tenant.

## 3. Configure a first self-hosted evaluation

Use a fresh dedicated Compose project/volume. For non-disposable installations,
keep configuration in a private operator-owned env file outside Git, with
mode 0600. Use only the production template for a real HTTPS hostname; use
local.env.example only for throwaway loopback HTTP evaluation.

Fill the documented fields in [production.env.example](../packaging/platform/production.env.example):

- Stable organization ID, name and slug.
- Random hex PostgreSQL password (Compose interpolates into a URL).
- A trusted HTTPS origin and TLS proxy in front of the loopback-published port.
- Identity provider settings (WorkOS or generic OIDC below).
- Version, revision, local image tag and reviewed base-image pins from the
  verified distribution.

Set the first administrator's provider subject after verifying the exact
issuer/subject; the placeholder must be present in the env file because
Compose interpolates the bootstrap service even before it is run. The
database and API have to be reachable for bootstrap, never expose PostgreSQL
publicly. Prefer a separate env file per evaluation and a unique project name.

### Generic OIDC

Choose LAUNCHPAD_AUTH_PROVIDER=oidc. Configure the issuer URL (exact string
including realm/path), LAUNCHPAD_OIDC_AUDIENCE, JWKS and UserInfo URLs.
The issuer and endpoints must be reachable over HTTPS **from within the API
container**; the browser must also reach the authorization endpoint. Do not
set issuer to a host-loopback URL expecting it to refer to the same host inside
the container.

For browser login, register a client at the IdP using Authorization Code
+ PKCE S256. Use LAUNCHPAD_OIDC_CLIENT_ID, LAUNCHPAD_OIDC_CLIENT_SECRET (if
confidential), LAUNCHPAD_OIDC_REDIRECT_URI matching
`<origin>/auth/callback`, optional logout URI/endpoint, email scope where
needed, LAUNCHPAD_BROWSER_ORIGIN, and private LAUNCHPAD_SESSION_SECRET.
The browser origin must match the exact external hostname and scheme.
Use LAUNCHPAD_COOKIE_SECURE=true for HTTPS.

Bearer-token-only mode is also supported without a browser client.
Generic bearer access tokens must conform to the API's issuer and audience
rules (RFC 9068 at+jwt). Do not use ID tokens for API access. WorkOS and
Cognito have separate documented token rules. Browser login can work with an
OIDC provider whose access tokens are not accepted by generic bearer mode.
See [OIDC configuration and security](../platform/auth/README.md).

### Initial organization bootstrap

From the extracted source's packaging/platform directory, with your env
file configured and reviewed:

```sh
docker compose --env-file /secure/launchpad/eval.env up -d --build postgres
docker compose --env-file /secure/launchpad/eval.env build
docker compose --env-file /secure/launchpad/eval.env --profile bootstrap run --rm bootstrap
docker compose --env-file /secure/launchpad/eval.env up -d --no-build
docker compose --env-file /secure/launchpad/eval.env exec -T platform /launchpad-platform version
```

If the first administrator subject is not yet known, start the API before
bootstrap with a temporary placeholder, sign in via
`<origin>/auth/login?return_to=%2Fauth%2Fsession`, copy the verified
provider_subject, update the private env file and run the bootstrap job.
Bootstrap is one-time: it migrates the database and creates the organization
and its first administrator; it refuses if an organization already exists.
A successful IdP sign-in alone grants no Launchpad permissions. Provision or
invite other authorized human accounts through the normal management API.

## 4. Catalog and destinations

Use an authenticated administrator (or existing human service-management
permissions where applicable). The API contracts are in [Go API](go-api.md),
[destination bindings](../platform/api/destination-bindings.md) and
[machine identities](../platform/api/machine-identities.md).
Use the existing administrative browser session or an authorized human bearer;
browser mutations must include the matching Origin and X-CSRF-Token.
Do not use a machine credential for these endpoints.

The following is the order and synthetic JSON payloads for the human API.
Replace angle-bracketed values with server-returned IDs and actual, non-secret
locators. Each create returns the record identity; retain it for the next step.

| Method and endpoint | Body |
| --- | --- |
| POST /v1/teams | {"slug":"site-team","name":"Site team"} |
| POST /v1/environments | {"slug":"dev","name":"Development","approval_policy":"not_required"} |
| POST /v1/services | {"slug":"site","name":"Example site","owning_team_id":"<team_id>","environment_ids":["<env_id>"]} |

Environment policies are existing platform request policies, not external
deployment authorization. For observation-only evaluation, no deployment
request or approval/environment-wide grant is necessary. Members need
appropriate owning-team visibility for human observation reads.

Link real source repositories through
`POST /v1/services/{service_id}/repositories` with the reviewed repository
URL and source path if required. Configure the existing GitHub verification
adapter before registering linked releases (see optional GitHub App overlay).
Release registration for linked services requires one verified commit per
linked repository. The synthetic smoke uses an unlinked service with the
legacy source_commit claim to avoid any real provider API calls.

Create a trusted destination binding:

```json
{
  "service_id":"<service_id>",
  "environment_id":"<env_id>",
  "destination_type":"kubernetes",
  "locator":{"cluster_id":"example-cluster","namespace":"sites","workload_kind":"deployment","workload_name":"site"},
  "enabled":true
}
```

Send to `POST /v1/destination-bindings`. For ECS or S3, use the corresponding
closed locator schema. Record the returned binding id and revision. A binding
is a trusted identity record, not a cluster login, execution connection,
or infrastructure discovery. Do not include kubeconfigs, signed URLs or
credentials. Execution connection is omitted. On change, revise with
expected_revision; historic observations continue referencing their recorded
revision. Disable rather than delete when no longer valid.

## 5. Machine configuration and reporting

As an administrator, create a dedicated machine per integration/source, then
register the source and grants:

| Method and endpoint | Body |
| --- | --- |
| POST /v1/machine-identities | {"name":"Site reporter"} |
| PUT /v1/machine-identities/{id}/source | {"system":"ci","instance":"example"} |
| POST /v1/machine-identities/{id}/grants | {"capability":"release.register","service_id":"<service_id>"} |
| POST /v1/machine-identities/{id}/grants | {"capability":"deployment.observation.report","service_id":"<service_id>","environment_id":"<env_id>"} |
| POST /v1/machine-identities/{id}/credentials | {"grant_ids":["<release_grant_id>","<report_grant_id>"],"expires_at":"<RFC3339 UTC expiry within 90 days>"} |

Issue only the necessary grants and choose a short expiry. The issuance
response contains a secret once. Transfer it directly into the runner's
secret store or protected file without echoing it, logging the response,
passing it as an argument or storing it in a build artifact. Credential scopes
are immutable; adding a grant does not expand an existing credential.
Rotation revokes the predecessor, and disabled identities fail closed.

Configure LAUNCHPAD_API_URL to the trusted HTTPS origin and either
LAUNCHPAD_MACHINE_CREDENTIAL or LAUNCHPAD_MACHINE_CREDENTIAL_FILE in
the existing pipeline's secret mechanism. Verify the reporter binary and run
`launchpad-report version` and `launchpad-report identity`. Check the
organization and registered source before reporting. For detailed typed
release payloads, observation headers, GitHub Actions/Woodpecker/Jenkins
examples and error handling see [launchpad-report](../platform/reporting/README.md).
No pipeline needs to hand over deployment execution to Launchpad.

For evaluation, prepare a synthetic static release JSON with an unlinked
source_commit and an immutable artifact digest/locator, register it with
`launchpad-report release register --service <service_id> --input release.json`,
and keep the returned id. In an observation header, pin the service/environment,
the registered machine source, stable run id/attempt/job, release id or known
artifact digest, separately reported destination locator and binding id/revision.
Use `observation start`, `progress`, and `complete` or `fail`/ `rollback`
with stable event ids, sequence and actual source timestamp, or the structured
`observation submit` command. Synthetic reports are catalog claims only, never
directions to perform an action. Human readers can inspect
`GET /v1/deployment-observations?service_id=<service_id>` and per-run/event
history according to service visibility.

## 6. Upgrade, migration, and rollback

Migrations are embedded in the platform binary, ordered, checksummed,
forward-only, and automatically applied at startup under an advisory lock.
Do not edit historical migration files or the migration ledger. Version
metadata is available from the binary/OCI labels; /health is liveness only
and /ready checks PostgreSQL. Use a verified previous release and database backup for
rollback; do not assume an older binary is compatible with a newer schema.

Before upgrade:

1. Check the release manifest/checksums and read migration/release notes.
   Verify the new version in a disposable stack first.
2. Arrange a maintenance window. Pause external reporter traffic and human
   mutations; stop platform writes. The database remains running for backup.
3. Retain the previous source/Compose configuration, pinned image/tag/digest,
   and confidential operator configuration. Back up the database and verify
   the checksum, then copy it off-host to protected storage. Record version,
   schema migration ledger and timestamp with the backup.
4. Build the new image from the new verified source with the matching
   LAUNCHPAD_VERSION and LAUNCHPAD_REVISION. Use a distinct local image tag.
   Keep the same Compose project name and volume deliberately; never point an
   evaluation at an existing workload's volume.

From the selected new release source's packaging/platform directory, use the
same project name and private env file, then recreate edge and platform together
(they share a network namespace). Do not rerun bootstrap.

```sh
docker compose --env-file /secure/launchpad/prod.env build
docker compose --env-file /secure/launchpad/prod.env up -d --no-build --force-recreate edge platform
docker compose --env-file /secure/launchpad/prod.env exec -T platform /launchpad-platform version
```

Verify expected version/revision, /health, /ready, PostgreSQL health and migration ledger,
API logs, human sign-in and authorized list/read of previously registered
service/release/report records, as well as an authorized reporter identity
probe. Resume writes only after these succeed. For a failure, preserve logs
and backups securely; resolve or roll back as appropriate.

Rollback requires restoring the **pre-upgrade** dump along with the matching
previous platform source/image and configuration. Do not attempt reverse SQL
migrations or simply restart the old binary against a newer schema. Retain a
post-upgrade backup if applicable for incident analysis. Use the documented
restore staging and database swap; ensure the previous edge/platform image
is selected and the shared namespace is recreated together. Restore may discard
writes after the pre-upgrade backup; this is why quiescing traffic matters.

## 7. Backup and recovery

Use the existing operator backup/restore scripts from the corresponding source
release's packaging/platform directory. Example (paths illustrative; do not
execute against an existing installation as part of a disposable evaluation):

```sh
export LAUNCHPAD_COMPOSE="docker compose --env-file /secure/launchpad/prod.env"
./scripts/backup.sh /secure/backups/launchpad-before-upgrade.dump
(cd /secure/backups && sha256sum --strict -c launchpad-before-upgrade.dump.sha256)
# Only after explicit operator confirmation on the intended stack:
./scripts/restore.sh /secure/backups/launchpad-before-upgrade.dump
```

Backups include organization, machine credential verification material,
release/artifact metadata, observations, migration and audit history. Treat
them as sensitive even though plaintext machine secrets are not persisted.
Encrypt and store them off-host with restricted access and retention.
Back up operational configuration, identity-provider settings and externally
stored credentials separately, using your secret-management process.
Restoring an old database can resurrect previously revoked credentials or
grants; reconcile and revoke/rotate affected machine credentials, and review
human memberships/session configuration before reopening traffic.

The restore script verifies checksums and the dump listing, stages a separate
database, makes a pre-restore backup, asks for confirmation, then swaps names
and checks service readiness. It retains the previous database and rolls back
on startup failure. Allow sufficient disk capacity. Verify authorized reads
and data after restore, not only /health and /ready. For backup verification, disaster
recovery, namespace caveats and recovery commands see
[packaging backup and restore](../packaging/platform/README.md#backup-and-restore).
Never use down -v on a stack containing data you intend to keep. A PostgreSQL
major upgrade needs a fresh data directory and tested dump/restore, not an
in-place major-version image change.

## Runtime monitoring

For single-instance probes, request correlation, local metrics, timeouts, alerting
and troubleshooting see [runtime observability](runtime-observability.md).

## 8. Remaining production requirements

Single-instance operation; operator-provided TLS, IdP, secret storage,
ingress limits and monitoring; tested off-host backups; pinned reviewed
container base images and supply-chain vulnerability scanning; native
validation of the reporter on each target; signing, SBOM/attestation and
distribution ownership; independent artifact/runtime verification. The
platform is not yet a hardened HA or managed production distribution.

For first-run onboarding and pipeline integration, see the [first installation runbook](first-installation.md).
