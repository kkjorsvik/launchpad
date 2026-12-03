# Launchpad runtime health and observability

Scope: one self-hosted platform instance, its PostgreSQL pool, and external
CI/CD reporters. No monitoring SaaS is required. Nothing in readiness,
logs or metrics grants deployment authority. Cloud execution remains disabled.

## Runtime contracts

| Probe | Response | Meaning |
| --- | --- | --- |
| GET /health | 200 {"ok":true} | HTTP process liveness. Unchanged; no dependency reads. |
| GET /ready | 200 {"ready":true} | The database pool returned a successful PostgreSQL ping within the probe deadline, and the process is not draining. |
| GET /ready | 503 {"ready":false} | Database unavailable, pool acquisition timed out, or draining. No raw error, address, database name, configuration, tenant or credential is disclosed. |

Both are unauthenticated, non-cacheable and available on the normal API
listener. Readiness is implemented at the executable's outer runtime HTTP
boundary, so it covers the entire deployed application, not a particular
human or machine route. HEAD has the same status; other methods receive
405 for /ready.

A readiness request has a **one-second overall deadline**, including waiting
for a probe slot and acquiring a pool connection. At most two probes can
hold database connections simultaneously. Probe contention or cancellation
fails closed. Each check queries the same pool as API requests; no cached
success is returned. This detects database outage, disconnection, exhausted
pool and recovery without restarting the API. Readiness is not an
authorization check, schema-integrity revalidation or proof that every
transaction will succeed.

Migrations still complete before listeners open. The database is the
dependency shared by all stateful API operations. Readiness deliberately
does not make live OIDC/JWKS, GitHub, artifact registry or infrastructure
requests (which could amplify probe traffic and cause unrelated machine
reporting outages). Monitor human sign-in and provider availability separately;
cached keys and machine credentials may remain usable during an IdP outage.
A failed signing-key refresh is logged as a fixed event and preserves the
existing cache/refresh behavior.

### Self-hosted Compose

- PostgreSQL: its own pg_isready health check.
- Platform: /ready from within its network namespace. Compose startup and
  restore wait for this readiness check, not just liveness.
- Edge relay: /health via its relay port. This proves the relay and API are
  alive even when database operations are unavailable.
- Metrics: separate numeric-loopback listener at 127.0.0.1:8767 within
  the shared namespace. The relay targets only port 8766 and does not publish
  metrics. Container health status is diagnostic; Docker restart policies
  do not restart an unhealthy but running container. Do not turn a transient
  PostgreSQL outage into a restart loop.

Example read-only checks on a local evaluation stack:

```sh
curl -fsS --max-time 3 http://127.0.0.1:8766/health
curl -fsS --max-time 3 http://127.0.0.1:8766/ready
docker compose --env-file /secure/launchpad/prod.env ps
docker compose --env-file /secure/launchpad/prod.env exec -T platform \
  /launchpad-helper get http://127.0.0.1:8767/metrics
```

Use the actual private env file and project name and your trusted HTTPS
origin in a real installation. Do not expose port 8767 or route /metrics
through the public reverse proxy.

## Timeouts, shutdown and pool budget

| Setting | Default |
| --- | --- |
| API read header / read (including body) | 5s / 15s |
| API write / idle keepalive | 30s / 60s |
| API request context deadline | 25s |
| API maximum header bytes | 16 KiB (Go HTTP server) |
| Readiness deadline / concurrent DB probes | 1s / 2 |
| Startup PostgreSQL open + migrations | 60s |
| New DB connection timeout | at most 5s; respects a shorter configured value |
| DB pool maximum / minimum connections | 8 / 0 |
| DB connection lifetime / jitter / idle | 1h / 5m / 10m |
| DB pool maintenance interval | 30s |
| OIDC JWKS HTTP timeout | 5s |
| API + metrics graceful drain | 20s total |
| Compose platform stop grace | 30s |

The pool remains deliberately fixed at eight connections per process.
PostgreSQL must have capacity for the platform, backup/restore and operator
connections. Do not scale the platform or increase database connections
arbitrarily to hide pressure. A context deadline bounds cooperative handler
work independently of network read/write deadlines; it cannot interrupt a
non-cooperative dependency or guarantee client delivery. Request deadlines
are not transaction-level idempotency. If a release response is lost, use
the existing conflict/reconciliation rules; observation retries must reuse
the exact immutable event body.

On SIGINT/SIGTERM, readiness is marked false, listeners stop accepting API
connections, and active requests are allowed to complete without canceling
their contexts immediately. The metrics listener stays available during that
drain. Unfinished requests are canceled and connections closed after the
common 20-second deadline; shutdown logs a fixed forced-shutdown event and
returns an error. Both listeners are closed before the pool is closed.
In-flight work that committed before a forced stop may have done so without
delivering a response. The host/Compose must allow more than 20 seconds for
shutdown. There is no high-availability or zero-downtime upgrade guarantee.

## Structured logs and correlation

The platform executable emits JSON to stderr using Go log/slog. Every handled
API request (including auth and console routes, readiness and liveness)
returns an additive X-Request-ID header: a 32-character server-generated
random hex ID. Incoming correlation IDs are ignored, not logged or reflected.
Use this ID to locate the corresponding completion log and any safe auth
diagnostic:

```json
{"time":"2026-12-02T10:00:01Z","level":"INFO","msg":"http_request","request_id":"0123456789abcdef0123456789abcdef","route":"observation_reporting","method":"POST","status":201,"duration_ms":12.8,"panicked":false,"context_done":false}
```

This is a synthetic example. The logged status is the response status
attempted by the handler; it does not guarantee delivery to the client or
that a downstream transaction committed. Request cancellations, panics and
5xx merit inspection. A panic before writing headers produces a sanitized
500; after response commitment the connection is aborted and the original
status plus panicked=true is logged. The context_done flag identifies requests whose context was already canceled or expired at completion. Raw panic values and stacks are
intentionally excluded from routine logs.

Fixed route labels: health, ready, machine_release_registration,
human_release_registration, observation_reporting, machine, auth, console,
api, internal, other. Method is a known HTTP method or OTHER. No raw paths,
query strings, request or response bodies, headers, cookie/credential
material, principals, client IPs, provider URLs or SQL are logged.
The existing auth diagnostic messages were replaced by fixed codes with
request IDs; OIDC JWKS refresh errors suppress raw dependency errors.
Pre-handler transport errors emit only http_transport_error.
Startup failures log platform_command_failed with a fixed stage (configuration,
database, migration, identity_provider, metrics_configuration, api_listener,
metrics_listener, http_server, shutdown, bootstrap). Do not enable raw
request or body logging at reverse proxies. Protect Docker/Podman and log
read access, configure log rotation and appropriate retention; operational
logs are not replacements for transactional audit records.

For example:

```sh
docker compose --env-file /secure/launchpad/prod.env logs --since 5m platform
```

Filter those JSON records for the exact returned request_id in your local
log processor. Do not search or paste raw credentials or sensitive payloads.

## Metrics (optional collection)

Native executable: set LAUNCHPAD_METRICS_LISTEN_ADDR=127.0.0.1:8767
(or another unused numeric loopback address) to enable a separate listener.
Empty/unset disables the listener; a non-loopback address is rejected.
Compose fixes it to the namespace-local listener above. This is a privileged
local operator interface, not part of the public API or a tenant-specific
read privilege. The /metrics handler only accepts GET/HEAD and returns the
Prometheus text format with fixed, bounded labels. It performs no network
calls and has its own short HTTP deadlines; no required collector.
Counters reset on process restart. Scrapes themselves are not instrumented.

| Metric | Meaning |
| --- | --- |
| launchpad_http_requests_total{route,status} | Completed response attempts, using fixed status buckets (200, 201, 2xx_other, 3xx, 401, 403, 409, 429, 4xx_other, 500, 503, 5xx_other, other) |
| launchpad_http_request_duration_seconds | Fixed-route histogram (5ms, 25ms, 100ms, 250ms, 1s, 5s, 30s, +Inf) plus sum/count |
| launchpad_http_inflight | Current in-flight API requests |
| launchpad_ready | Last observed readiness result, starts at zero; zero while draining |
| launchpad_readiness_last_check_timestamp_seconds | Server timestamp of last completed readiness check (zero until first) |
| launchpad_readiness_checks_total{result} | Counts ready, unavailable, timeout, draining checks |
| launchpad_db_connections{state} | max, total, acquired, idle, constructing |
| launchpad_db_acquires_total | Successful pool acquisitions |
| launchpad_db_empty_acquires_total | Successful acquisitions that had to wait for resources |
| launchpad_db_canceled_acquires_total | Canceled acquisitions |
| launchpad_db_acquire_duration_seconds_total | Cumulative time spent on successful acquisitions |

Release registration and observation reporting have separate fixed HTTP route
labels rather than separate duplicate metrics: use
machine_release_registration / human_release_registration and
observation_reporting with status 201 (creation/accepted response),
200 (observation replay), 409 (conflict), 401/403 (authorization denial),
429 (rate-limited). These are **HTTP request counts**, not a database count
of releases, observed deployment events or successful deployments. An
observation can report a failed deployment yet return 201. The durable
audit history and observation state remain authoritative. The metrics
exporter neither reads sensitive payloads nor creates per-machine,
per-request, per-service or per-tenant labels.

## Recommended monitoring and alerts

Use an operator-owned probe or local monitoring stack; the following are
starting points to tune to actual workloads, not default enforced SLOs.

- Probe /health and /ready independently every 15–30s. Alert on sustained
  liveness failure (process/relay), or 3–4 consecutive readiness failures
  (database/pool/drain). A stale readiness gauge without recent checks is
  not evidence of a healthy database.
- Monitor PostgreSQL health, disk, connection usage, backup age and restore
  drills. A consistently acquired/max ratio near 1, rising canceled/empty
  acquires and increased latency indicate contention, not a reason to
  immediately restart the service.
- Alert on sustained non-probe 5xx error rate (e.g. 5% for five minutes
  with a minimum request count) or increased histogram latency. Investigate
  before changing runtime timeouts.
- Watch creation/replay/conflict and denial patterns for reporting routes.
  Sustained 429s mean the reporter must back off; conflicts can indicate
  duplicate releases or inconsistent event IDs. Absence of recent requests
  is not by itself a deployment failure. Use known pipeline schedules and
  observation history for workload-specific freshness checks.
- Monitor external IdP availability and credential expiration/rotation via
  operator procedure; investigate oidc_jwks_refresh_error. Test sign-in and
  authorized human reads after an upgrade/restore. Keep off-host encrypted
  backups and reconcile revived revoked credentials after restore.
- Retain and protect operational logs separately from database audits; do
  not export raw request fields to monitoring systems.

## Troubleshooting

| Symptom | Action |
| --- | --- |
| /health unavailable | Inspect Compose platform/edge state, startup stage logs and local listener; confirm actual project and origin. |
| /health 200, /ready 503 | Check postgres service, disk, pool gauge/canceled acquisitions and readiness timeout counts. No automatic restart is necessary for transient DB recovery. |
| /ready 200, human 401/503 | Check IdP issuer/audience/session configuration and fixed auth logs. The probe does not contact IdP; machine auth is separate. |
| Reporter 409 | Inspect release or observation history using authorized human reads; don't assume a duplicate is success. |
| Metrics unavailable on API port | Expected. Inspect the separate loopback listener via Compose exec. |
| Startup stage migration | Check migration ledger checksums and expected image revision; never edit migrations/ledger to force an upgrade. |
| Shutdown forced | Inspect correlated duration/error logs and DB pressure; reconcile potentially committed operations before retry. |

## Future OpenTelemetry integration

The runtime HTTP wrapper, readiness probe and numeric pool snapshot are
small interfaces around the existing API and storage. A later increment
can introduce an optional OpenTelemetry SDK/OTLP exporter and context
propagation, keeping the same bounded route/outcome dimensions. Use
operator-controlled destinations, bounded queues/timeouts, redaction and
sampling; never export tokens, raw request URLs/bodies or identity IDs.
Adopt trace/span correlation only through validated propagation at an
explicit trust boundary (never blindly trust incoming trace headers).
Instrument database calls with operations rather than SQL/parameters,
and separate durable business event/audit counts from HTTP responses.
Do not make the exporter a readiness dependency. No external monitoring
service, collector, distributed tracing or remote exporter is introduced
in this increment.
