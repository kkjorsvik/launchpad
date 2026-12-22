# Read one recorded policy decision from CI

Use a decision ID from an operator evaluation or a scheduled tick. The lookup
does no evaluation, evidence refresh, deployment or approval. It cannot select
the latest decision. Treat the result as a historical report.

## Provision once

Follow [machine administration](../../platform/api/machine-identities.md)
with an organization administrator session on the private HTTPS listener.

1. POST `{"name":"Policy reader"}` to `/v1/machine-identities`. Under
   `/v1/machine-identities/{returned_id}`, PUT `/source` with the real CI
   system and instance, e.g. `{"system":"woodpecker","instance":"ci.example.com"}`.
2. POST `/grants` with
   `{"capability":"policy.decision.read","service_id":"svc_example","environment_id":"env_example"}`.
   Use the exact associated pair. Reporting and release grants confer no read access.
3. POST `/credentials` with `{"grant_ids":["<returned grant ID>"],"expires_at":"<future RFC3339 timestamp>"}`.
   Store the one-time secret directly in a protected CI secret named
   `launchpad_policy_reader`. Issue only this grant. Existing credentials retain
   their original grant IDs. Keep tracing and HTTP debugging off and never
   log the issuance response. Rotate before expiry.

## Woodpecker example

Check in [read.sh](read.sh) under `examples/policy-decision/`. Replace the
origin, pair and known decision ID. Restrict the secret and workflow to
trusted code and keep the origin under operator control.

```yaml
when:
  - event: push
    branch: main
steps:
  - name: recorded-decision
    image: curlimages/curl:8.12.1
    environment:
      LAUNCHPAD_ORIGIN: https://launchpad.example.com
      LAUNCHPAD_MACHINE_TOKEN:
        from_secret: launchpad_policy_reader
    commands:
      - sh examples/policy-decision/read.sh svc_example env_example 42
```

The script sends the bearer header on stdin and prints the original JSON on
HTTP 200. All verdicts exit zero, including `fail` and `insufficient_evidence`.
With the required inputs set, exit 2 means transport failure, 3 authentication
failure, 4 missing or inaccessible decision and 5 another HTTP error.

## Contract

`GET /v1/machine/policy-decisions?service_id=svc_example&environment_id=env_example&decision_id=42`

Supply each parameter exactly once. Use a positive decimal signed 64-bit ID
without leading zeros. Invalid queries return 400. Missing or invalid credentials
return 401. An authenticated caller lacking the exact grant gets the same 404
as a missing decision or a decision outside the pair. Rate limits return 429
with Retry-After. Machine authentication updates last-use metadata as usual.

The response is one history item with `id`, `policy_id`, `revision`, `evaluated_at`,
`verdict`, `baseline_id`, `observation_id`, `destination_status`, `argo_revision`
and `kubernetes_digest` (stored outcomes, reasons and available evidence IDs
and times). `argo_seconds` and `kubernetes_seconds` reflect the original
`configuration_revision` or the built-in revision 1 defaults of 1800 seconds
when unconfigured. Only scheduled decisions include `scheduled_for`, the
intended UTC slot.
