# Go platform backend

This is the authenticated platform API and local PostgreSQL store. It currently
provides role-aware catalog reads and management, revision-checked service
lifecycle, configured GitHub source verification, trusted destination bindings,
immutable typed releases, scoped machine credentials and append-only external
deployment observation history. Requests, approvals, jobs and the local
validation-only worker remain a separate foundation. Cloud execution is
disabled. See the [current feature status](../docs/architecture/v0.1-status.md)
and [API index](../docs/go-api.md).

## Runtime health and observability

The executable keeps /health liveness separate from /ready (bounded PostgreSQL
readiness). An optional numeric-loopback metrics listener exposes process-local
metrics without external services. See [runtime observability](../docs/runtime-observability.md)
for request correlation, operational logging, timeouts and alerting.

## External CI/CD reporting

Build the standalone, provider-neutral [launchpad-report CLI](reporting/README.md)
to register typed releases and submit external observations using scoped machine
credentials. The CLI does not issue deployment requests or run deployments.

## PostgreSQL integration tests

The PostgreSQL integration tests are separate from `go test ./...` and run
against PostgreSQL 17. From the repository root, run:

```sh
./platform/scripts/test-postgres-integration.sh
```

The script starts a temporary container with a unique database, role, password,
and loopback-only random port, waits for readiness, runs the tagged storage
tests, then removes the container. It has no persistent volume and does not
read `.env`, Compose state, or `LAUNCHPAD_DATABASE_URL`. Each test also uses a
fresh schema and rejects non-loopback or non-harness connection settings. The
script needs Docker or a Docker-compatible Podman CLI and access to the
`postgres:17-alpine` image. CI runs the same script in its own integration job.
Ordinary tests remain available without a container:

```sh
cd platform
go test ./...
go test -race ./...
```

Do not set `LAUNCHPAD_TEST_DATABASE_URL` to the development or production
database. The tagged test command requires that variable and is intended to be
invoked through the disposable-container script.

Add database integration tests to `storage/postgres/integration_test.go` with
the `integration` build tag. Use `integrationStore(t)` for a new schema per
test, create explicit fixtures, and do not depend on test ordering. The runner
executes these tests with Go's race detector, including the concurrent
migration case. The race detector covers Go memory access, not PostgreSQL
server internals; the database concurrency assertions check the actual server
behavior. The test image tag pins the PostgreSQL major version, not its patch
release.

## Local setup

1. Copy `.env.example` to `.env`. Replace the local database password and the
   selected identity provider's public configuration. Keep `.env` private and
   out of Git. The WorkOS API key and Google OAuth credentials stay in WorkOS;
   this integration uses the public client ID and a local cookie secret.
2. Start the local-only PostgreSQL container:

   ```sh
   docker compose --env-file .env up -d postgres
   ```

3. For WorkOS, discover the first Launchpad administrator's subject by starting
   the API before bootstrap:

   ```sh
   set -a
   . ./.env
   set +a
   go run ./cmd/launchpad-platform serve
   ```

   Open `http://127.0.0.1:8766/auth/login?return_to=%2Fauth%2Fsession`, sign in
   with the first Google account, and copy `provider_subject` from the
   `/auth/session` response. Stop
   the API and put that value in `LAUNCHPAD_BOOTSTRAP_SUBJECT` in `.env`. This
   subject identifies the WorkOS user; email is not used as the account key.

4. Create the first Launchpad administrator once:

   ```sh
   set -a
   . ./.env
   set +a
   go run ./cmd/launchpad-platform bootstrap
   ```

   Bootstrap refuses to run if any organization already exists. It links the
   first admin to the configured identity-provider issuer and subject; it does
   not create the identity provider or external account.

5. Start the API again and open `http://127.0.0.1:8766/console/`. Sign in from
   the console. The browser uses a sealed, HttpOnly session cookie. The callback validates
   OAuth state, exchanges the PKCE code, and returns to the internal destination
   selected by the login flow (`/console/` for the console or `/auth/session`
   for bootstrap).
   expired access tokens are refreshed and the rotated cookie is saved. API
   clients can continue using an `Authorization: Bearer <access token>` header.
   Tokens must
   have a valid asymmetric signature, exact configured issuer, expiry, and
   issued-at time. Cognito access tokens must
   also have matching `client_id` and `token_use=access`; generic OIDC providers
   must issue RFC 9068 access tokens. WorkOS AuthKit tokens are bound by their
   `client_id` claim because AuthKit omits `aud` by default; WorkOS UserInfo is
   called with POST to verify invitation email. ID tokens are not accepted as
   API credentials. Every accepted issuer/subject must already map to an active
   Launchpad user.

   For WorkOS, set `LAUNCHPAD_AUTH_PROVIDER=workos`, then fill in `WORKOS_CLIENT_ID`,
   `WORKOS_ISSUER`, `WORKOS_JWKS_URL`, and `WORKOS_USERINFO_URL`. Get the exact
   issuer and JWKS URL from the application-specific metadata at
   `https://api.workos.com/user_management/<client-id>/.well-known/openid-configuration`;
   set UserInfo to `POST https://<authkit-domain>/oauth2/userinfo`. These are
   public verification settings. Register `WORKOS_REDIRECT_URI` and `WORKOS_LOGOUT_REDIRECT_URI` in
   the WorkOS staging environment, and enable Google as a social provider there.
   The cookie password is a local secret; make one with `openssl rand -hex 32`
   and keep it only in `.env`. The backend does not need a WorkOS API key for
   the PKCE sign-in flow or token verification.
   Browser mutations require a matching `Origin` and `X-CSRF-Token` header; the
   CSRF token is available in the non-HttpOnly `launchpad_csrf` cookie. Set
   `LAUNCHPAD_COOKIE_SECURE=true` when the browser accesses the API over HTTPS.
   To switch to another provider later, set `LAUNCHPAD_AUTH_PROVIDER=oidc` and
   configure the `LAUNCHPAD_OIDC_*` values; internal users stay keyed by issuer
   and subject rather than provider-specific account IDs or email addresses.

The local console lists organization users, invitations, teams, projects,
registered services, and environments. Service registration can optionally bind
one or more existing organization environments. The binding says which targets
the service may use; it does not grant a user permission to deploy there. Admins
manage environment grants separately. A service and its initial bindings are
stored in one transaction.

Organization admins can create and revoke invitations, create teams, and add
active organization members to teams with owner, developer, or viewer roles.
They can suspend team membership as well. Every team must retain at least one
active owner. Admins can also create projects to group related services and
register services with an owning team and optional project. Service registration
creates catalog metadata only; it does not deploy workloads. Admins can create
named environments, set their future deployment approval policy, and manage
user/team capability grants from the console. Grant changes are audited and
take effect on the user's next API request. This does not connect an AWS account
or create infrastructure. Project-level access is not separate from team roles.
A new invitation token is shown once for private delivery; automatic email
delivery is not configured. Invitees sign in, paste their token into the
console, and accept the invitation.

## User and authorization operations

- Organization admins can list/provision users, change organization roles and
  membership status, suspend/deactivate users, create teams, and grant/revoke
  environment capabilities. They can also list and create projects, register
  services, and create environments with an approval policy.
- Team owners and organization admins can list and change team memberships.
- Team owners, developers, and organization admins can register services for an
  authorized owning team.
- Every protected operation runs the domain authorization evaluator. The
  persistence layer rechecks privileged writes in a transaction, prevents
  removal of the last usable organization administrator or team owner, and
  records successful administration actions in the append-only audit table.
- Provider groups and email claims do not grant Launchpad permissions. Team roles
  and environment grants are stored and evaluated by Launchpad.
- Launchpad user suspension/deactivation and membership changes take effect on
  the next request because identity and membership are resolved from PostgreSQL
  each time. The API does not query the identity provider for out-of-band token
  revocation; otherwise an access token is accepted until its expiry.

The authenticated management routes are:

| Route | Access |
| --- | --- |
| `GET /v1/users`, `POST /v1/users` | Organization admin |
| `PUT /v1/users/{userID}/membership`, `PUT /v1/users/{userID}/status` | Organization admin |
| `GET /v1/teams` | Active organization member; returns only their teams unless admin |
| `POST /v1/teams` | Organization admin |
| `GET /v1/teams/{teamID}/members`, `PUT /v1/teams/{teamID}/members/{userID}` | Team owner or organization admin |
| `GET /v1/projects`, `POST /v1/projects` | Organization admin |
| `GET /v1/services` | Active members with service view access; organization admins see all |
| `POST /v1/services` | Owning team owner/developer or organization admin |
| `GET /v1/services/{serviceID}/repositories` | Active service viewers |
| `POST /v1/services/{serviceID}/repositories`, `DELETE /v1/services/{serviceID}/repositories/{linkID}` | Owning team owner/developer or organization admin |
| `GET /v1/services/{serviceID}/releases` | Active service viewers |
| `POST /v1/services/{serviceID}/releases` | Owning team owner/developer or organization admin |
| `GET /v1/services/{serviceID}/deployment-requests` | Active service viewers |
| `POST /v1/services/{serviceID}/deployment-requests` | Active user with an explicit `deployment.request` grant and service/environment binding |
| `POST /v1/deployment-requests/{requestID}/approval` | Active user with an explicit `deployment.approve` grant and applicable approval policy |
| `GET /v1/environments`, `POST /v1/environments` | Organization admin |
| `GET/POST /v1/environments/{environmentID}/grants` | Organization admin |
| `DELETE /v1/environments/{environmentID}/grants/{grantID}` | Organization admin |
| `GET/POST /v1/invitations`, `DELETE /v1/invitations/{invitationID}` | Organization admin |
| `POST /v1/invitations/accept` | Signed-in person with verified invited email |

`POST /v1/users` accepts `{"subject":"<OIDC subject>","organization_role":"member"}`.
`POST /v1/services` accepts a service `slug`, `name`, and `owning_team_id`, plus
an optional `project_id` and `environment_ids` array. Every selected environment
must exist in the same organization; repeated or empty IDs are rejected. The
environment list may be empty. It registers catalog metadata and does not deploy
a workload.
`POST /v1/services/{serviceID}/repositories` accepts `repository_url` and an
optional `source_path` (default `.`). URLs must use HTTPS and cannot include
credentials, a query, or a fragment. Source paths are normalized relative to
the repository and cannot escape its root. Links are organization-scoped,
audited, and may reuse one repository across services. `POST
/v1/services/{serviceID}/repositories/{linkID}/verify` checks the repository and
optional source directory with the configured read-only GitHub App, then stores
the GitHub repository ID and default branch on the shared repository record,
and the verification time on that service's repository link. This keeps links
to different source directories independent. When recording
a release with linked repositories, Launchpad checks each commit hash against
GitHub before storing the immutable source snapshot. It never downloads source
code. Verification requires a GitHub App with Metadata: read and Contents: read
permissions installed on selected repositories. Configure
`LAUNCHPAD_GITHUB_APP_ID` and `LAUNCHPAD_GITHUB_APP_PRIVATE_KEY_FILE` in the
local environment; keep the PEM private key outside the repository and point
the setting at that file. No webhook is required. Without these settings,
repository links can still be recorded, but verification and releases with
linked repositories are unavailable.
`POST /v1/services/{serviceID}/releases` accepts a full 40- or 64-character
`source_commit` and an immutable `sha256:<64 lowercase hex>` image digest when
the service has no linked repositories. When repositories are linked, it
accepts `sources`, an array with one `service_repository_id` and full
40- or 64-character `commit` per currently linked repository; `source_commit`
must be omitted in that form. The API checks that the submitted entries exactly
match the service's linked repositories. Each release snapshots the repository
URL, source directory, and commit. The existing `source_commit` response field
remains the first commit for compatibility with older worker clients. Existing
releases are not backfilled and remain unattributed. The API records metadata
only; it does not verify images, build or publish an image, or start a
deployment. An identical source set and image digest cannot
be recorded twice for one service.
`POST /v1/services/{serviceID}/deployment-requests` accepts `release_id` and
`environment_id`, and requires an `Idempotency-Key` header containing 1 to 128
characters. Repeating the same key and payload returns the original request; a
different payload with that key conflicts. The service must be bound to the
environment, the release must belong to the service, and the actor must have an
active explicit deployment request grant. The request is persisted and audited.
If approval is not required, Launchpad also records one `queued` job in the same
transaction. Requests needing approval receive a queued job only after approval.
The local validation-only worker can claim a job, validate its immutable release
metadata (including every linked repository commit), and record that cloud
execution is disabled; it does not perform cloud actions.
`POST /v1/deployment-requests/{requestID}/approval` accepts `{"decision":"approved"}`
or `{"decision":"rejected"}`. It records one immutable decision after checking
the approver grant and environment policy. A rejected request cannot be changed;
create a new request to try again. Approval records a queued job but does not run
it or deploy.
`POST /v1/environments` accepts a `slug`, `name`, and `approval_policy`. Valid
policies are `required_by_different_user`, `required`, and `not_required`; the
first requires a future approver to differ from the requester.

The internal worker API is enabled only when `LAUNCHPAD_WORKER_TOKEN` is set to
a unique value at least 32 bytes long. It has a separate bearer credential from
WorkOS user authentication. `POST /internal/v1/jobs/claim` returns one leased job
or 204 when none is available; heartbeat and completion routes require the
one-time lease token. Claims last 60 seconds, expired claims can be recovered,
and retryable failures use bounded backoff for up to five attempts. The service
binds to loopback by default and rejects non-loopback listeners.

The first local worker is deliberately validation-only and handles one job per
run. It accepts only a loopback API URL, validates the claimed commit and image
digest, and always completes a valid job as `failed` with
`cloud_execution_disabled`. Invalid release metadata is also completed as a
failure. This keeps the request, lease, and attempt history observable without
claiming that a deployment happened. It has no AWS client, cloud executor, or
success path. Configure the same private `LAUNCHPAD_WORKER_TOKEN` for the local
API and worker. Add a generated value to `LAUNCHPAD_WORKER_TOKEN` in the private
`.env` file before starting the API, then load that file and run from `platform/`:

```sh
set -a
. ./.env
set +a
go run ./cmd/launchpad-worker --validate-only
```

The command claims at most one queued job and exits; an empty queue is a no-op.
See [the Go API notes](../docs/go-api.md) for request and response fields.
`PUT` membership routes accept the role and status fields documented by their
names. The team membership route accepts `{"role":"developer","status":"active"}`.
Environment grant creation accepts exactly one of `user_id` or `team_id` plus a
capability such as `deployment.request` or `logs.read`.

For the packaged browser-authenticated platform, use a seven-day invitation
from POST `/v1/invitations` to add a member. Direct subject provisioning
(POST /v1/users) is an optional capability of the configured authenticator,
not available through the current packaged browser authentication wrappers.
The raw acceptance token is
returned once for secure delivery to the invited person. The person signs in with
the configured identity provider and accepts through the console or POST
`/v1/invitations/accept` using a valid authenticated session (or a supported
access token) with verified email from the configured provider. For Cognito, the app client must request
`openid email` scopes. The UserInfo response's subject must match the verified
access token and its email must be marked verified. Email is used only to match
an invitation, never as the user identity. A newly authenticated WorkOS user
must still be provisioned or invited into Launchpad; WorkOS sign-in alone does
not grant platform access. Automatic invitation email delivery remains future
work. Keep the API and console on localhost until production session settings,
network exposure, and operational deployment pieces are reviewed.
