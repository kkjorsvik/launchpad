# Go platform backend

This is the authenticated platform API and local PostgreSQL store. It currently
provides the existing read API plus user, team, membership, environment-grant,
and invitation administration. Deployment requests remain read-only; this backend
does not start workers or perform cloud actions.

## Local setup

1. Copy `.env.example` to `.env`. Replace the local database password and OIDC
   values. Keep `.env` private and out of Git.
2. Start the local-only PostgreSQL container:

   ```sh
   docker compose --env-file .env up -d postgres
   ```

3. Load the local environment into the current shell, then create the first
   organization administrator once:

   ```sh
   set -a
   . ./.env
   set +a
   go run ./cmd/launchpad-platform bootstrap
   ```

   Bootstrap refuses to run if any organization already exists. It links the
   first admin to the configured OIDC issuer and subject. It does not create an
   identity provider or external account.

4. Start the API:

   ```sh
   go run ./cmd/launchpad-platform serve
   ```

   The server applies pending embedded migrations and binds only to loopback
   (default `127.0.0.1:8766`). API calls use an `Authorization: Bearer <access
   token>` header. The configured token must have a valid asymmetric signature,
   exact issuer, configured audience, expiry, and issued-at time. Cognito access
   tokens must also have the matching `client_id` and `token_use=access`; other
   providers must issue RFC 9068 access tokens. ID tokens are not accepted as
   API credentials. Every accepted issuer/subject must already map to an active
   Launchpad user.

## User and authorization operations

- Organization admins can list/provision users, change organization roles and
  membership status, suspend/deactivate users, create teams, and grant/revoke
  environment capabilities.
- Team owners and organization admins can list and change team memberships.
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
| `GET/POST /v1/environments/{environmentID}/grants` | Organization admin |
| `DELETE /v1/environments/{environmentID}/grants/{grantID}` | Organization admin |
| `GET/POST /v1/invitations`, `DELETE /v1/invitations/{invitationID}` | Organization admin |
| `POST /v1/invitations/accept` | Signed-in person with verified invited email |

`POST /v1/users` accepts `{"subject":"<OIDC subject>","organization_role":"member"}`.
`PUT` membership routes accept the role and status fields documented by their
names. The team membership route accepts `{"role":"developer","status":"active"}`.
Environment grant creation accepts exactly one of `user_id` or `team_id` plus a
capability such as `deployment.request` or `logs.read`.

Organization admins can provision a known OIDC subject directly or create a
seven-day invitation from POST `/v1/invitations`; the raw acceptance token is
returned once for secure delivery to the invited person. The person signs in with
the configured identity provider and accepts through POST
`/v1/invitations/accept` using a valid access token with verified email available
from the configured UserInfo endpoint. For Cognito, the app client must request
`openid email` scopes. The UserInfo response's subject must match the verified
access token and its email must be marked verified. Email is used only to match
an invitation, never as the user identity. Automatic email delivery and browser/
CLI login screens remain future work. Keep this API on localhost until those
product and operational pieces are reviewed.
