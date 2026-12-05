# Launchpad control plane: self-hosted packaging

Container packaging for the Go control plane (`launchpad-platform`: API,
embedded console, PostgreSQL storage) plus PostgreSQL 17, run with Docker
Compose. It adds no platform functionality. **Cloud execution stays disabled**:
no worker runs and the internal worker endpoints are off.

For an alternative single-instance Kubernetes installation, see the [Kubernetes packaging guide](../kubernetes/README.md). This Compose option remains supported.

For distribution assets, version metadata and installation from a verified release
see the [v0.1 distribution guide](../release/README.md). For initial configuration
and a disposable reporting evaluation see the [operational guide](../../docs/operational-readiness.md).

## Status

**Experimental local/homelab deployment.** Verified by the disposable smoke test
on Docker Engine (CI) and rootless Podman (manual). It is not a hardened
production distribution: see "Remaining production requirements". Cloud
execution is disabled.

## Contents

| File | Purpose |
| --- | --- |
| `Dockerfile` | Multi-stage build → `scratch` image, non-root UID 65532, ~19 MB. Targets: `platform` (default), `smoke-idp-stub` (test only) |
| `Dockerfile.dockerignore` | Allow-list build context; `.env`, keys, and tests never enter the build |
| `compose.yaml` | PostgreSQL 17, the API, and the loopback relay (`edge`); one-time `bootstrap` job |
| `compose.github-app.yaml` | Optional overlay for read-only GitHub App verification |
| `compose.smoke.yaml` | **Test-only** overlay with a throwaway identity-provider stub |
| `local.env.example` / `production.env.example` | Configuration templates (see "Local versus production") |
| `helper/` | Separate stdlib-only Go module: `get` (health probe), `uid`, and `forward` (temporary loopback relay), with tests |
| `smoke/idp-stub/main.go` | **Test-only** fake IdP used by the smoke test |
| `scripts/backup.sh`, `scripts/restore.sh` | Verified, checksummed logical backup; restore through a staging database with rollback |
| `scripts/oidc-interop-test.sh`, `compose.keycloak-interop.yaml` | Real-provider (Keycloak) login interoperability test; test only |
| `scripts/smoke-test.sh` | Disposable end-to-end validation (68 assertions), run in CI on Docker Engine |
| `../../.github/workflows/platform-packaging-ci.yml` | CI: relay tests, shellcheck, Compose validation, smoke test on Docker Engine |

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
(out of scope); both are worse. **The relay is a temporary compatibility mechanism.** A proper opt-in listen
setting in the application would remove it (see "Application changes
recommended"); it should be deleted then. Its behavior is covered by tests in
`helper/main_test.go` (run in CI with the race detector): 256-connection cap
(extras closed immediately), 2-minute idle limit shared by both directions (a
silent client does not cut off a streaming response), 30-second per-write
deadline, correct half-close (a client that finishes its request can still read
the whole response), prompt release of the upstream leg when either side
resets, loopback-only target, and graceful `SIGTERM` shutdown (stop accepting,
10-second grace, then close stragglers). Client addresses are not visible to
the application, because every connection arrives from loopback.

**Networks.** PostgreSQL is only on `backend`, an `internal: true` network: no
published port and no route out. The `edge` namespace is on `backend` (to reach
the database) and `egress` (to reach your identity provider's JWKS/UserInfo and
GitHub). Only the relay port is published.

**Startup order.** `serve` and `bootstrap` both run the embedded migrations on
startup under a PostgreSQL advisory lock, with checksum verification. Compose
waits for the database to be healthy first.

## Prerequisites and engine compatibility

- Docker Engine **or** rootless Podman with the Compose plugin/provider,
  curl, openssl, Go 1.27.4 and Python 3.12+ for the disposable smoke test; an external identity provider reachable over HTTPS; for
  production, a TLS reverse proxy you operate.

| Engine | Status | Evidence |
| --- | --- | --- |
| Docker Engine 29.4.2 + Compose v5.1.3 (GitHub-hosted `ubuntu-latest`, rootful) | **Verified**, 68/68 smoke assertions | `platform-packaging-ci.yml`, every relevant PR/push; the job fails unless `docker version` reports "Docker Engine" |
| Podman 6.2.1 rootless + Docker Compose 5.8.1 provider (developer workstation) | **Verified**, 68/68 smoke assertions | run manually with `scripts/smoke-test.sh` |
| Docker rootless, Docker Desktop, other Podman/Compose versions, Podman-native `podman-compose` | Not tested | |

Engine-specific behavior the packaging accounts for (no compatibility layer is
needed beyond these):

- **Capability inspection differs.** Docker records `CapDrop=[ALL]`; Podman
  expands it and does not record `CapAdd`. The smoke test reads the effective
  set on Podman and `CapDrop`/`CapAdd` on Docker.
- **Build-context ignore file.** Podman applies `Dockerfile.dockerignore` only
  when `-f` has a directory component (`-f Dockerfile` leaks `.env*` and tests
  into the build stage; `-f ./Dockerfile` or an absolute path does not). Compose
  passes a resolved path, so `docker compose build` is safe; if you build by
  hand, use `-f packaging/platform/Dockerfile` from the repository root. The
  root .dockerignore mirrors the Dockerfile-specific allowlist, so legacy
  client-side context archiving (including Podman Compose) does not transfer
  unrelated Terraform caches, virtual environments or root-level secrets to the
  engine. Keep the two files identical; CI checks this. The smoke test plants decoy `.env`/`.pem`/test files and fails if any enter the image build.
- **Container removal chatter.** Podman prints "Emulate Docker CLI using
  podman"; harmless (`sudo touch /etc/containers/nodocker`).
- Rootless engines cannot publish ports below 1024; the default is 8766.

## Quick start (local evaluation)

```sh
cd packaging/platform
cp local.env.example local.env && chmod 600 local.env
# Edit local.env: set openssl-generated secrets and your IdP's values.
docker compose --env-file local.env up -d --build postgres      # 1. database
docker compose --env-file local.env --profile bootstrap run --rm bootstrap   # 2. org + first admin
docker compose --env-file local.env up -d --build               # 3. API
curl -fsS http://127.0.0.1:8766/health                          #    {"ok":true}
curl -fsS http://127.0.0.1:8766/ready                           #    {"ready":true}
```

Open `http://127.0.0.1:8766/console/` (WorkOS or generic OIDC with browser client configured).

Prove the packaging without any external service or credentials (from repository root):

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
6. **Browser console.** Two providers can sign people in to the console:
   `workos` (WorkOS AuthKit) and generic `oidc` with a configured client (see
   "Generic OIDC browser login" below). With `oidc` and no client ID the
   deployment is bearer-token only, without a browser UI.
   For WorkOS, register `WORKOS_REDIRECT_URI` (`<origin>/auth/callback`) and
   `WORKOS_LOGOUT_REDIRECT_URI` at the provider; no WorkOS API key is needed.

Launchpad does not check provider-side token revocation; an access token is
valid until it expires, but suspending a Launchpad user takes effect on the next request.

## Generic OIDC browser login (Keycloak, Authentik, ...)

Set `LAUNCHPAD_AUTH_PROVIDER=oidc` and `LAUNCHPAD_OIDC_CLIENT_ID` (plus the
client secret, redirect URI, `LAUNCHPAD_SESSION_SECRET`; see
`production.env.example` and `platform/auth/README.md` for every setting, the
endpoint security policy, the login/session lifecycle and the security
properties). The console then offers a plain "Sign in" button that runs
Authorization Code + PKCE (S256) against your provider.

Provider-side setup:

1. Create a confidential client (`launchpad-console`), standard flow only,
   PKCE method S256.
2. Valid redirect URI: `<LAUNCHPAD_BROWSER_ORIGIN>/auth/callback`. For logout
   through the provider, also allow `<LAUNCHPAD_BROWSER_ORIGIN>/` as a
   post-logout redirect.
3. Give users a verified email and include the `email` scope if they will accept
   invitations.
4. The provider's discovery document and endpoints must be on the issuer's host
   (or listed in `LAUNCHPAD_OIDC_EXTRA_ENDPOINT_HOSTS`), reachable over HTTPS
   **from the API container**, and the issuer must equal `LAUNCHPAD_OIDC_ISSUER`.

First administrator: start the stack, sign in once at
`/auth/login?return_to=%2Fauth%2Fsession`, copy `provider_subject`, set
`LAUNCHPAD_BOOTSTRAP_SUBJECT`, run the bootstrap job. The same signed-in
session becomes authorized immediately after bootstrap. A successful sign-in
never grants Launchpad access by itself; users still need an account,
invitation or membership.

Tests:

| Test | What it proves |
| --- | --- |
| `go test ./auth/... ./api ./cmd/...` (in `platform/`) | **Mock-provider** protocol, security, session, and configuration tests |
| `scripts/oidc-interop-test.sh` | **Real-provider interoperability** with a disposable Keycloak 26.8.2: discovery, PKCE, login form, RFC 9207 `iss`, ID-token signature, bootstrap, CSRF, logout (22 assertions). Verified on rootless Podman 6.2.1; not run in CI; Docker Engine not tested locally; Authentik not tested |

The interop test needs the Keycloak image (~480 MB, pulled on first run) and
~1 GB of memory. Keycloak runs in the API's network namespace
(`compose.keycloak-interop.yaml`) so the issuer URL is the same from the host
and from the API; production deployments should instead use a real hostname.

Known limitation: Keycloak's default access tokens (`typ: Bearer`) are not
accepted by the bearer-token API path, which requires RFC 9068 `at+jwt` tokens
(or the WorkOS/Cognito shapes). Browser login is unaffected.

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
| `GET /health` → `{"ok":true}` | Process liveness only. Unchanged; does not query PostgreSQL |
| `GET /ready` → 200 `{"ready":true}` or 503 `{"ready":false}` | A bounded database-pool ping (one second, at most two concurrent probes); no sensitive details |
| Platform container health | Probes /ready; Compose startup and restore wait for database readiness |
| Edge container health | Probes /health through the loopback relay |
| Startup | PostgreSQL connection and migration must succeed before the API listens; monitor OIDC signing-key refresh errors separately |

A database outage leaves liveness green while readiness fails; on recovery
readiness returns without an API restart. Docker's restart policy does not
restart a running unhealthy container. The platform drains requests for up to
20 seconds, with a 30-second Compose stop grace period.

The metrics listener is fixed to 127.0.0.1:8767 inside the platform/edge
namespace; no port is published and the relay still targets only the API.
Inspect it via:

```sh
docker compose --env-file production.env exec -T platform /launchpad-helper get http://127.0.0.1:8767/metrics
```

JSON access logs include a server-generated X-Request-ID, bounded route label,
method, status and duration. See [runtime observability](../../docs/runtime-observability.md)
for metric contracts, timeouts, alerting and troubleshooting.

## Backup and restore

```sh
export LAUNCHPAD_COMPOSE="docker compose --env-file production.env"   # default is production.env
./scripts/backup.sh /secure/backups/launchpad-$(date -u +%F).dump
./scripts/restore.sh /secure/backups/launchpad-2026-01-01.dump       # asks for RESTORE
```

**Backups** are PostgreSQL custom-format dumps. `backup.sh` writes a private
(`0600`) temporary file in the target directory, checks that PostgreSQL is ready,
that the dump is non-empty, lists with `pg_restore --list`, and contains the
migration ledger, then writes `<dump>.sha256` and publishes both files
atomically. It never overwrites, removes partial files on failure, and exits
non-zero. Dumps contain all Launchpad data including audit history: encrypt them
and keep them off-host.

**Restore never destroys the live database first.** `restore.sh`:

1. validates the dump: checksum (if the `.sha256` sits beside it), readable
   listing, migration ledger present. Failure here changes nothing;
2. restores it into a **new temporary database** and sanity-checks it. Failure
   drops only the temporary database;
3. takes a **verified pre-restore backup** of the current database
   (`pre-restore-<stamp>.dump` in `LAUNCHPAD_BACKUP_DIR`, default beside the
   dump); if that fails, nothing is changed. `--skip-pre-backup` exists only for
   a live database too damaged to dump;
4. asks for explicit confirmation (type `RESTORE`, or pass `--yes`);
5. stops only `platform`, **renames** the live database to
   `launchpad_pre_restore_<stamp>` and the restored copy to `launchpad`;
6. starts `platform` and waits (`LAUNCHPAD_START_TIMEOUT`, default 120 s). If it
   does not become ready (for example the application rejects the restored
   migration ledger), the names are **swapped back automatically**, the rejected
   copy is kept as `launchpad_failed_restore_<stamp>`, and the script exits 1.

After a successful restore the previous data stays in
`launchpad_pre_restore_<stamp>` until you drop it (the exact command is printed).
Disk use doubles until then.

### Recovery

| Situation | What to do |
| --- | --- |
| Restore reported a rollback | The original database is live again. Inspect `docker compose logs platform` and the kept `launchpad_failed_restore_*` database; fix the dump or image and retry |
| `ROLLBACK FAILED` message | Your original data is the database named `launchpad_pre_restore_<stamp>` and the restored copy is `launchpad`. Stop `platform`, then in `psql -d postgres`: `ALTER DATABASE launchpad RENAME TO launchpad_bad; ALTER DATABASE launchpad_pre_restore_<stamp> RENAME TO launchpad;` and start `platform` |
| You restored the wrong dump | Restore the verified `pre-restore-<stamp>.dump` the same way, or rename `launchpad_pre_restore_<stamp>` back as above while it still exists |
| Database volume lost | New stack on a fresh volume (`up -d postgres`), then `restore.sh <dump> --skip-pre-backup` (a fresh database has no migration ledger, so a pre-restore backup of it is refused as invalid; the empty database is kept renamed; this path follows from the script logic but is not exercised by the smoke test) |

Notes: restore only into a stack running the same or a newer image than the
dump's schema version. A volume snapshot of `launchpad-postgres-data` is only
consistent if PostgreSQL is stopped; prefer the logical dump. Run restore
drills only against a disposable project (`docker compose -p drill ...`); the
smoke test does a full backup, refusal, rollback, and restore cycle on a
throwaway stack.

## Upgrade

1. `./scripts/backup.sh` and copy the dump off-host.
2. Update the source (`git pull`) or pull your pinned image tag.
3. `docker compose --env-file production.env build` (skip if using a registry image).
4. `docker compose --env-file production.env up -d` — recreates `edge` and
   `platform`; migrations apply automatically before the API listens.
5. Verify `docker compose --env-file production.env exec platform /launchpad-platform version`,
   `curl -fsS http://127.0.0.1:8766/health`, `curl -fsS http://127.0.0.1:8766/ready` and sign in. Compare the version and
   revision to the verified release manifest. See the operational guide for a
   quiesced-backup, upgrade and rollback checklist.

Rollback: migrations have no down-steps. To roll back, run the previous image
and `restore.sh` the pre-upgrade dump.

If you recreate `edge` alone, `platform` still points at the old network
namespace: always restart or recreate them together
(`docker compose restart edge platform`). `restore.sh` stops and starts only
`platform`, which does not change the namespace.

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
| Startup stage `configuration` | Check required settings; keep the API bind address at 127.0.0.1:8766 in Compose |
| `oidc_jwks_refresh_error` | Signing-key refresh failed; check the configured JWKS endpoint, DNS, egress and TLS without exposing credentials |
| Startup stage `identity_provider` | `LAUNCHPAD_BROWSER_ORIGIN`, both redirect URIs must share one origin; callback path must be `/auth/callback`; cookie secret ≥ 32 chars; `https` origin requires `LAUNCHPAD_COOKIE_SECURE=true` |
| Startup log stage `migration` | Check PostgreSQL and compare migration ledger checksums to the verified source. Run a matching image or restore a verified backup; never edit `schema_migrations` |
| `password authentication failed` | The `launchpad-postgres-data` volume was initialized with a different password; the env password only applies to a new volume. Reset the role password in psql or recreate the volume (destroys data) |
| `/health` OK but `/ready` 503 | PostgreSQL is unreachable, the pool exhausted or API draining: check PostgreSQL and metrics |
| Console loads but sign-in loops | Redirect URI not registered at the provider, or browser origin differs from what the browser uses |
| 401 for a valid sign-in | Subject is not a Launchpad user; bootstrap or provision it. Check `iss`/`client_id` match config |
| Port already in use | Change `LAUNCHPAD_PUBLISH_PORT` and update the origin/redirect URIs to match |
| GitHub key unreadable | `chown 65532 key.pem && chmod 0400 key.pem` on the host |
| Build leaks `.env`/test files into the build stage (Podman, hand-run `-f Dockerfile`) | Use `-f packaging/platform/Dockerfile` from the repo root, or `docker compose build` |
| `Emulate Docker CLI using podman` message | Harmless; `sudo touch /etc/containers/nodocker` silences it |
| Podman: ports < 1024 | Rootless Podman cannot publish them; keep the high default port and use your reverse proxy |

## Remaining production requirements

1. TLS-terminating reverse proxy with a real hostname, forwarding to the host's `127.0.0.1:8766`.
2. A real external identity provider and registered redirect URIs.
3. Off-host, encrypted, tested backups on a schedule, plus retention.
4. Secret storage and rotation process; restricted engine access.
5. Image pinning (Go base and PostgreSQL by digest), vulnerability scanning, and a rebuild cadence.
6. Host hardening, firewalling, resource limits, disk monitoring for the database volume.
7. Operator-owned monitoring and alerting (no mandatory external service); probe /health and /ready and use local metrics.
8. High availability is out of scope: single API instance, single PostgreSQL.
9. A decision on the worker once it has a real executor.

## Application changes recommended (not implemented)

1. Opt-in non-loopback listen setting (or systemd/socket activation) so the relay can be removed.
2. Database-backed readiness is implemented; future work may add richer dependency checks without exposing sensitive details.
3. `*_FILE` support for the database URL, cookie password, and worker token.
4. A separate `migrate` subcommand (and optionally an option to skip auto-migration on `serve`).
5. A `healthcheck` subcommand in the main binary, to drop `launchpad-helper get`.
6. A long-running, authenticated worker transport before the worker is packaged.
7. Optional distributed tracing/OpenTelemetry export; local readiness, metrics and structured logs are implemented.
