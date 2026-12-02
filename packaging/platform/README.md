# Launchpad control plane: self-hosted packaging

Container packaging for the Go control plane (`launchpad-platform`: API,
embedded console, PostgreSQL storage) plus PostgreSQL 17, run with Docker
Compose. It adds no platform functionality. **Cloud execution stays disabled**:
no worker runs and the internal worker endpoints are off.

Everything here lives in `packaging/platform/`; no application code, migrations,
CI, or existing Compose/README files were changed.

## Contents

| File | Purpose |
| --- | --- |
| `Dockerfile` | Multi-stage build → `scratch` image, non-root UID 65532, ~19 MB. Targets: `platform` (default), `smoke-idp-stub` (test only) |
| `Dockerfile.dockerignore` | Allow-list build context; `.env`, keys, and tests never enter the build |
| `compose.yaml` | PostgreSQL 17, the API, and the loopback relay (`edge`); one-time `bootstrap` job |
| `compose.github-app.yaml` | Optional overlay for read-only GitHub App verification |
| `compose.smoke.yaml` | **Test-only** overlay with a throwaway identity-provider stub |
| `local.env.example` / `production.env.example` | Configuration templates (see "Local versus production") |
| `helper/main.go` | 100-line stdlib helper: `get` (health probe) and `forward` (loopback relay) |
| `smoke/idp-stub/main.go` | **Test-only** fake IdP used by the smoke test |
| `scripts/backup.sh`, `scripts/restore.sh` | Verified logical backup and destructive restore |
| `scripts/smoke-test.sh` | Disposable end-to-end validation (17 assertions) |

## Design and reasoning

**Image.** The Go binary is built statically (`CGO_ENABLED=0`) and copied into
`scratch` with only CA certificates (for HTTPS calls to the identity provider).
There is no shell, package manager, or curl. Because of that, health probes use
`launchpad-helper get`, a small stdlib program in the same image. No credentials
are read at build time; the build context excludes env files, keys, and tests.

**The loopback constraint.** `launchpad-platform serve` refuses any non-loopback
`LAUNCHPAD_LISTEN_ADDR` (`requireLoopbackAddress`). Inside a container, a
loopback-only listener cannot be reached through a published port. Rather than
weaken that check, the packaging keeps it:

```
host 127.0.0.1:8766 ──publish──▶ [edge netns] 0.0.0.0:8080 ──relay──▶ 127.0.0.1:8766 launchpad-platform
```

`edge` and `platform` share one network namespace (`network_mode: service:edge`).
The application still binds `127.0.0.1:8766` and enforces its own check. The
relay (`launchpad-helper forward`) refuses any target that is not a loopback IP,
so it cannot be turned into a general proxy. Compose publishes the relay port
on the host's `127.0.0.1` by default. The alternatives were `network_mode: host`
(shares the entire host network stack with the API) or patching the application
(out of scope); both are worse. A proper opt-in listen flag in the application
would remove the relay (see "Application changes recommended").

**Networks.** PostgreSQL is only on `backend`, an `internal: true` network: no
published port and no route out. The `edge` namespace is on `backend` (to reach
the database) and `egress` (to reach your identity provider's JWKS/UserInfo and
GitHub). Only the relay port is published.

**Startup order.** `serve` and `bootstrap` both run the embedded migrations on
startup under a PostgreSQL advisory lock, with checksum verification. Compose
waits for the database to be healthy first.

## Prerequisites

- Docker Engine with the Compose plugin, or Podman 4+ with a Compose provider.
  Validated here with **Podman 6.2.1 (rootless) using the Docker Compose 5.8.1
  provider**; Docker Engine itself was not exercised.
- An external identity provider (see below) reachable over HTTPS from the host.
- For production: a TLS-terminating reverse proxy you operate (not included).

## Quick start (local evaluation)

```sh
cd packaging/platform
cp local.env.example local.env && chmod 600 local.env
# Edit local.env: set openssl-generated secrets and your IdP's values.
docker compose --env-file local.env up -d --build postgres      # 1. database
docker compose --env-file local.env --profile bootstrap run --rm bootstrap   # 2. org + first admin
docker compose --env-file local.env up -d --build               # 3. API
curl -fsS http://127.0.0.1:8766/health                          #    {"ok":true}
```

Open `http://127.0.0.1:8766/console/` (WorkOS provider only).

Prove the packaging without any external service or credentials:

```sh
./packaging/platform/scripts/smoke-test.sh
```

## Local versus production

| | `local.env.example` | `production.env.example` |
| --- | --- | --- |
| Browser origin | `http://127.0.0.1:8766` | `https://<your hostname>` |
| `LAUNCHPAD_COOKIE_SECURE` | `false` (loopback HTTP only) | `true` (the default if unset) |
| TLS | none | terminated by your reverse proxy |
| Publish address | `127.0.0.1` | `127.0.0.1`; your proxy connects to it |
| Secrets | throwaway | from a secret store / `chmod 600` file outside Git |

The application rejects an HTTPS origin with insecure cookies, but not the
reverse. Never set `LAUNCHPAD_COOKIE_SECURE=false` for a real hostname.

## Configuration and secrets

- Real env files (`*.env`, except `*.env.example`), `*.dump`, `*.pem` are
  git-ignored by `packaging/platform/.gitignore`. Keep them mode `0600`.
- Secrets in this deployment: `LAUNCHPAD_POSTGRES_PASSWORD` and
  `WORKOS_COOKIE_PASSWORD` (both `openssl rand -hex 32`), the GitHub App private
  key file (if used). WorkOS client ID/issuer/JWKS values are public metadata.
- **Limitation:** the application reads secrets only from environment variables
  (no `_FILE` variants), so they are visible to anyone who can run
  `docker inspect` or read `/proc` on the host. Restrict Docker access to
  trusted administrators.
- The database password is entered once and interpolated into the connection
  URL by Compose. Use hex or alphanumeric values; the URL is not escaped.
  `sslmode=disable` is used because PostgreSQL is reachable only over the
  internal network. If you move PostgreSQL elsewhere, enable TLS and change the URL.
- `LAUNCHPAD_WORKER_TOKEN` is deliberately **not** passed to the platform, even
  if present in the env file. `LAUNCHPAD_LISTEN_ADDR` is fixed to
  `127.0.0.1:8766`.
- `LAUNCHPAD_BOOTSTRAP_SUBJECT` must be present in the env file for Compose to
  interpolate the file, even for `up` (Compose validates every service,
  including profile-gated ones). Keep it there after bootstrap; it is ignored
  by `serve`.

## External OIDC identity provider requirements

Launchpad does not bundle or create an identity provider. You need:

1. **A provider reachable over HTTPS** from the API container (JWKS and UserInfo
   are fetched at startup and at runtime). Plain `http://` is accepted only for
   loopback, which is meant for tests.
2. **Signed access tokens** using an asymmetric algorithm (RS/ES/EdDSA) with
   the exact configured `iss`, plus `exp` and `iat`.
3. **Token binding**, depending on provider mode:
   - `workos`: tokens carry `client_id` equal to `WORKOS_CLIENT_ID`.
   - `oidc` + Cognito: `client_id` matches `LAUNCHPAD_OIDC_AUDIENCE` and `token_use=access`.
   - generic `oidc`: RFC 9068 access tokens (`typ: at+jwt`) whose `aud` includes `LAUNCHPAD_OIDC_AUDIENCE`.
   ID tokens are rejected as API credentials.
4. **A UserInfo endpoint** (GET for generic OIDC, POST for WorkOS) used to verify
   the invited email when accepting invitations.
5. **A stable subject** (`sub`) per person. Launchpad keys users by issuer and
   subject, not email. The first administrator is created from
   `LAUNCHPAD_BOOTSTRAP_SUBJECT`; the matching account must already exist at the
   provider.
6. **Browser console (WorkOS only).** The console and `/auth/*` routes are only
   registered when `LAUNCHPAD_AUTH_PROVIDER=workos`. With `oidc` the deployment
   is a bearer-token API without a browser UI. Register
   `WORKOS_REDIRECT_URI` (`<origin>/auth/callback`) and
   `WORKOS_LOGOUT_REDIRECT_URI` at the provider. No WorkOS API key is needed.

Launchpad does not check provider-side token revocation; an access token is
valid until it expires, but suspending a Launchpad user takes effect on the next request.

## Database migrations and bootstrap

- Migrations are embedded in the binary, forward-only, numbered, and applied
  automatically by `serve` and `bootstrap` under an advisory lock. A checksum
  mismatch against `schema_migrations` aborts startup instead of rewriting history.
- Run exactly one API instance; do not scale `platform`.
- **Bootstrap** (once): `docker compose --env-file production.env --profile bootstrap run --rm bootstrap`.
  It migrates, then creates the organization and first administrator. It
  refuses to run if any organization already exists.
- To discover your subject with WorkOS, start the stack, sign in at
  `/auth/login?return_to=%2Fauth%2Fsession`, copy `provider_subject`, set
  `LAUNCHPAD_BOOTSTRAP_SUBJECT`, then run bootstrap.

## Health and readiness

| Check | Meaning |
| --- | --- |
| `GET /health` → `{"ok":true}` | Process liveness only. Does **not** query PostgreSQL |
| Container health (`platform`, `edge`) | Probes `/health` inside the namespace and through the relay |
| Startup | The API exits non-zero if it cannot connect to or migrate PostgreSQL, or reach the JWKS URL, so a healthy `platform` implies a working database at boot |

There is no runtime readiness endpoint. A database that fails after startup will
produce `5xx` on authenticated routes while `/health` stays green. Monitor
PostgreSQL separately (its own `pg_isready` health check is enabled).

## Backup and restore

```sh
export LAUNCHPAD_COMPOSE="docker compose --env-file production.env"   # default is production.env
./scripts/backup.sh /secure/backups/launchpad-$(date -u +%F).dump
./scripts/restore.sh /secure/backups/launchpad-2026-01-01.dump       # destructive; asks for RESTORE
```

- Backups are PostgreSQL custom-format dumps (`pg_dump`), created `0600`,
  refused if the file exists, and verified with `pg_restore --list`. They
  contain all Launchpad data including audit history: store and encrypt them
  like secrets, off-host.
- Restore stops `edge`/`platform`, drops and recreates the `launchpad`
  database, restores, and restarts. Migration checksums are re-verified on start.
- Restore only into a stack running the same or a newer image than the dump's
  schema version.
- Test restores regularly on a disposable project (`-p`). `smoke-test.sh` does a
  backup/restore round trip.
- A volume snapshot of `launchpad-postgres-data` is only consistent if
  PostgreSQL is stopped; prefer the logical dump.

## Upgrade

1. `./scripts/backup.sh` and copy the dump off-host.
2. Update the source (`git pull`) or pull your pinned image tag.
3. `docker compose --env-file production.env build` (skip if using a registry image).
4. `docker compose --env-file production.env up -d` — recreates `edge` and
   `platform`; migrations apply automatically before the API listens.
5. Verify `curl -fsS http://127.0.0.1:8766/health` and sign in.

Rollback: migrations have no down-steps. To roll back, run the previous image
and `restore.sh` the pre-upgrade dump.

If you recreate `edge` alone, `platform` still points at the old network
namespace: always restart or recreate them together
(`docker compose restart edge platform`). `restore.sh` and the smoke test do this.

PostgreSQL minor updates: pull `postgres:17-alpine` and `up -d postgres`.
A new **major** version cannot reuse the data directory: dump, create a fresh
volume on the new major, restore.

## Security properties

- Non-root application (UID 65532), read-only root filesystem, `cap_drop: ALL`,
  `no-new-privileges`, PID limits; no privileged containers; no Docker/Podman
  socket mount; no host path mounts (except the optional read-only GitHub key).
- PostgreSQL: internal network only, no published port, minimal capability set
  required by the official entrypoint (`CHOWN`, `DAC_OVERRIDE`, `FOWNER`,
  `SETGID`, `SETUID`), then runs as the `postgres` user.
- Application authentication and authorization are unchanged. Unauthenticated
  and unknown-subject requests are rejected (verified by the smoke test).
- Only one published port, bound to the host's loopback unless you override it.
- No credential in any image layer; all secrets arrive at run time.
- Worker and cloud execution: disabled (below).

Not provided: TLS, rate limiting, resource limits beyond PID caps (add
`mem_limit`/`cpus` for your host), log shipping, monitoring.

## The worker is deferred

`launchpad-worker` is **not packaged**:

- It is a one-shot, `--validate-only` process (`worker.RunOnce`) with no loop or
  scheduler, so there is no service lifecycle to supervise, and it has no cloud
  executor.
- It requires `LAUNCHPAD_WORKER_TOKEN` on the platform, which turns on the
  `/internal/v1/jobs/*` routes on the same listener as the user API. Through the
  published port those would be reachable by anything that can reach it,
  protected only by the bearer token.
- Its client accepts only a literal loopback IP API URL. Satisfying that
  requires sharing the platform's network namespace. That is technically
  possible without weakening any check, but it gives a second token-holding
  process access to the API namespace for no functional benefit while cloud
  execution is disabled.

Revisit when the worker gains a long-running mode and an authenticated,
non-loopback transport.

## Troubleshooting

| Symptom | Cause / fix |
| --- | --- |
| Compose: `required variable X is missing a value` | Pass `--env-file`; fill the named variable. `LAUNCHPAD_BOOTSTRAP_SUBJECT` is required even for `up` |
| `local API must bind to a loopback address` | Something set `LAUNCHPAD_LISTEN_ADDR` to a non-loopback value. Leave it at `127.0.0.1:8766`; do not override it |
| `initialize OIDC signing keys` / platform exits at start | The API cannot fetch `*_JWKS_URL` over HTTPS from the `egress` network: check DNS, proxy, firewall, and the URL |
| `WorkOS client, cookie, redirect, issuer…` | `LAUNCHPAD_BROWSER_ORIGIN`, both redirect URIs must share one origin; callback path must be `/auth/callback`; cookie secret ≥ 32 chars; `https` origin requires `LAUNCHPAD_COOKIE_SECURE=true` |
| `migration N checksum differs` | The database was migrated by a different build of that migration. Run the matching image or restore a backup. Never edit `schema_migrations` |
| `password authentication failed` | The `launchpad-postgres-data` volume was initialized with a different password; the env password only applies to a new volume. Reset the role password in psql or recreate the volume (destroys data) |
| `/health` OK but `5xx` elsewhere | PostgreSQL is unreachable or unhealthy: `docker compose logs postgres` |
| Console loads but sign-in loops | Redirect URI not registered at the provider, or browser origin differs from what the browser uses |
| 401 for a valid sign-in | Subject is not a Launchpad user; bootstrap or provision it. Check `iss`/`client_id` match config |
| Port already in use | Change `LAUNCHPAD_PUBLISH_PORT` and update the origin/redirect URIs to match |
| GitHub key unreadable | `chown 65532 key.pem && chmod 0400 key.pem` on the host |
| `Emulate Docker CLI using podman` message | Harmless; `sudo touch /etc/containers/nodocker` silences it |
| Podman: ports < 1024 | Rootless Podman cannot publish them; keep the high default port and use your reverse proxy |

## Remaining production requirements

1. TLS-terminating reverse proxy with a real hostname, forwarding to the host's `127.0.0.1:8766`.
2. A real external identity provider and registered redirect URIs.
3. Off-host, encrypted, tested backups on a schedule, plus retention.
4. Secret storage and rotation process; restricted engine access.
5. Image pinning (Go base and PostgreSQL by digest), vulnerability scanning, and a rebuild cadence.
6. Host hardening, firewalling, resource limits, disk monitoring for the database volume.
7. Monitoring/alerting (not included), including a database-level check, since `/health` does not cover it.
8. High availability is out of scope: single API instance, single PostgreSQL.
9. A decision on the worker once it has a real executor.

## Application changes recommended (not implemented)

1. Opt-in non-loopback listen setting (or systemd/socket activation) so the relay can be removed.
2. `/ready` endpoint that calls the existing `store.Ping`.
3. `*_FILE` support for the database URL, cookie password, and worker token.
4. A separate `migrate` subcommand (and optionally an option to skip auto-migration on `serve`).
5. A `healthcheck` subcommand in the main binary, to drop `launchpad-helper get`.
6. Browser console support for generic OIDC (currently WorkOS only).
7. A long-running, authenticated worker transport before the worker is packaged.
8. Version/build information in the binary and `/health` for upgrade verification.
