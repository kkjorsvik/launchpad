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

## Run the devlab shadow workflow

Use a fresh, trusted workspace for each run of Woodpecker CLI 3.20.0 with
the local backend, sh, curl and jq. Copy [woodpecker.yml](woodpecker.yml)
and [advisory.sh](advisory.sh) into it. Run only on a dedicated devlab
executor with a protected YAML secrets file outside the checkout. Supply
the exact-pair credential under `staging_reader`. Keep tracing disabled.

1. Pass the [release object](../../platform/api/releases.md#release-object)
   from the staging build's registration response as `staging-release.json`.
   The script reads only the service ID and the single OCI artifact. It
   rejects an ambiguous image set, a different service or a noncanonical digest.
   The reader credential needs no release access. Keep this handoff trusted.
2. Set the private HTTPS origin, service and staging IDs, exact decision ID
   and expected revision in the workflow. The origin and revision are reviewed
   settings. Never populate them from the release file or a reporter URL.
3. Run the command below. Retain **only** `shadow.json` as the run's artifact
   before discarding the workspace. The stand-in step also prints the final
   JSON to the job log. The local CLI does not upload files automatically.

```sh
woodpecker-cli exec --pipeline-event manual --backend-engine local --local \
  --secrets-file /run/secrets/reader.yml woodpecker.yml
```

### Interpret the artifact

The requested decision ID and expected revision are strings from CI.
`baseline_id` and `configuration_revision` come from the recorded decision.
The report uses the **top-level** advisory at server time `checked_at`.
For example, this redacted report shows a previously passing decision
whose evidence was superseded.

```json
{
  "service_id": "svc_example",
  "source_environment_id": "env_staging",
  "candidate_digest": "sha256:644c1ad8fc45cc581ab1b5ea7ec1bebc9b037fd4801ad697ca124deb3f9c9332",
  "decision_id": "2",
  "expected_configuration_revision": "1",
  "attempted_at": "2026-12-23T07:15:15Z",
  "stand_in_ran": true,
  "result": "insufficient_evidence",
  "reason": "evidence_changed",
  "checked_at": "2026-12-23T07:15:15.858911Z",
  "baseline_id": 1,
  "configuration_revision": 1
}
```

For a lookup error, the report keeps the available request context and
client UTC `attempted_at`. It includes `lookup_error` (for example `http_429`
or `transport`) and omits the result, reason and unavailable server fields.
No response body or bearer credential belongs in the report.

Only the harmless step sets `stand_in_ran` to true after printing its marker.
A null flag means execution was unconfirmed. Check the job log if the
artifact is missing or incomplete. A successful step says nothing about
promotion eligibility or a deployment. This workflow has no promotion action.

Run `sh test.sh` for offline checks of the projection, ambiguous release
handling and error redaction with a stub HTTP client.
