# Staging promotion advisory

Use this read-only comparison for a known decision and an immutable candidate.
It supplies no promotion authority. It cannot start an evaluation, contact a
provider, select a different decision or change deployment state.

## Request

```http
GET /v1/machine/promotion-advisory?service_id=svc_example&source_environment_id=env_staging&decision_id=2&configuration_revision=1&digest=sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
```

Use the [existing machine credential procedure](../policy-decision/README.md)
with only `policy.decision.read` for the chosen service and staging environment.
The grant defines the exact source pair. The server does not infer staging
from a name or accept a caller-selected organization. Reporting-only tokens
cannot read advice. The history endpoint remains available independently.

All five parameters are required exactly once. Supply positive decimal IDs for
the decision and expected configuration revision, without leading zeros.
The digest must be `sha256:` followed by 64 lowercase hex digits. Obtain it
from the original image build. Never resolve a tag or identify a build by Git
commit. Pin the expected revision in the reviewed CI settings.

## Reading the response

HTTP 200 carries `result`, `reason`, `checked_at`, `candidate_digest` and
`decision`. The nested decision is the unchanged historical record including
selection, observation, configuration revision, thresholds, rule explanations
and available evidence IDs and times. Display the **top-level result**. The
nested verdict can still say pass when the advice is insufficient.

One read-only repeatable-read snapshot checks the credential, exact decision,
current baseline selection, enabled configuration and destination. The recorded
and requested revisions must both equal the active revision. The observation
must link to exactly one registered OCI artifact and the recorded runtime
sample must have checked that digest. Both referenced rows must still be the
latest samples for that selection. Each must be younger than its own threshold
at database transaction time. Equality is stale.

| Result | Example reasons |
| --- | --- |
| `pass` | `recorded_pass` |
| `fail` | `recorded_fail` |
| `insufficient_evidence` | `recorded_insufficient_evidence`, `baseline_changed`, `baseline_needs_review`, `configuration_inactive`, `configuration_changed`, `artifact_mismatch`, `artifact_unavailable`, `runtime_digest_mismatch`, `evidence_changed`, `missing_evidence` |

Missing, future or expired rule timestamps also produce insufficient evidence
with a provider prefix, for example `argo_missing_evidence`, `kubernetes_future_evidence`
or `argo_stale`. A manual decision without a configuration revision cannot pass.
Authentication still records credential last use.

Malformed requests return 400, invalid authentication 401, missing or inaccessible
decisions 404 and rate limiting 429. These are lookup errors, never verdicts.

## Run the devlab example

In a trusted, disposable Woodpecker CLI 3.20.0 local workspace with sh, curl and
jq, place [woodpecker.yml](woodpecker.yml) beside [advisory.sh](advisory.sh).
Replace the example HTTPS origin and five values. Keep the origin operator
controlled. Mount a protected YAML secrets map containing `staging_reader`
outside the checkout. Keep tracing and verbose HTTP logging disabled.

```sh
woodpecker-cli exec --pipeline-event manual --backend-engine local --local \
  --secrets-file /run/secrets/reader.yml woodpecker.yml
```

The step prints a result and reason or a distinct `lookup_error` such as
`http_404` or `transport`. It uses a bounded request without redirects and
does not print error bodies. All paths return success and Woodpecker also
ignores step failures. The next step only prints `stand-in-ran`.
