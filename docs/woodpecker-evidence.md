# Check one Woodpecker push

Migration 25 adds independent history on deployment detail. Build from
`platform` with `go build ./cmd/launchpad-check-woodpecker`. Run the
binary with one observation ID in the trusted operator environment.
No schedule, deployment action, reporter permission or browser fetch is involved.

## Review the lane first

Set `LAUNCHPAD_DATABASE_URL` as for the [Argo checker](argo-evidence.md).
The following names have prefix `LAUNCHPAD_WOODPECKER_`.

| Suffix | Operator input |
| --- | --- |
| ORG, SERVICE, ENVIRONMENT | Exact Launchpad IDs |
| INSTANCE | Registered woodpecker source alias, mapped to this server by the operator |
| ORIGIN | HTTPS server base without trailing slash, optionally including the installation prefix |
| CA, TOKEN | Optional PEM trust bundle path and required bearer secret from a dedicated reader without write or admin access |
| REPO_ID, REPO | Positive server-local repository ID and exact owner/name |
| JOB | Exact job used by the reporter when forming the run ID |
| LANE | Choose `direct-push-no-overrides` or `gitops-push` after reviewing the corresponding lane |

Verify the mapping again after a server rebuild. Review the workflow and
report preparation for direct pushes to this repository. Require CI_COMMIT_SHA,
CI_REPO, CI_PIPELINE_NUMBER and the standard attempt mapping. Exclude source
and attempt overrides, merge builds and GitOps-trigger lanes. Schema 1
cannot attest to CLI flags or prove who executed a particular step. Leave
the lane disabled if these conditions cannot be established. Use a separate
reader identity, never the agent, reporter or repository owner's credentials.

The command scopes the immutable header before provider access. It checks
repository name and the reporter's SHA-256 of `repo:number:job`, then reads
only GET /api/repos/{id} and GET /api/repos/{id}/pipelines/{number}.
The reporter URL is display only. Each request has a four-second limit,
a 1 MiB body limit and no redirects. The provider must return the configured
ID and full_name. Pipeline JSON omits repo_id, so the validated repository
path matters. Pipeline id and repository-local number are distinct fields.

Only attempt 1 with explicit rerun_count 0, parent 0, event push and an exact
full SHA is eligible. Compare a single reported source or the single-source
release explicitly named in the direct-source report. Never infer the triggering SHA from
an image match or the expected GitOps revision.

| Result | Interpretation |
| --- | --- |
| confirmed | Run matched. Status success or failure is an independent fact. A failed pipeline can coexist with a successful deployment report. |
| pending | Exact run still pending, blocked or running. Check again manually. |
| mismatched | Definite repository, correlation, number or comparable SHA conflict. |
| ambiguous | Missing reference, uncertain source, unsupported status or attempt, absent counter or restart. No outcome assigned. |
| unavailable | Required read failed, including denial, missing record, redirect or invalid payload. |

A successful command writes one JSON sample to stdout, including failures
to read the provider. Configuration, scope or database errors exit nonzero.
PostgreSQL assigns checked_at at insertion. The authorized detail GET returns
the latest sample plus the last confirmation if distinct, each with its own
timestamp. These snapshots do not change the reporter's result, replay,
selected baseline, Argo CD or Kubernetes evidence.

## Devlab contract and proof

On k3d-devlab in lp-ci, both the running server executable and /api/version
reported **3.21.0**. The deployed image was docker.io/woodpeckerci/woodpecker-server:v3
with runtime image ID
`sha256:54000bd06b022dcac0b8fd987072c43766ed10b7643cf25ad9ff70af51196f08`.
Registration was closed. The existing server's repository 2 pipeline 1
returned explicit zero. To avoid changing registration or existing pipelines,
the push and restart tests used an isolated devlab server at /wp05 pinned
to that same digest, with its own database, OAuth application and local agent.
Both its version endpoint and runtime image ID matched.

The [published API](https://woodpecker-ci.org/api) tracks development.
Checked the [3.21.0 repository handler](https://github.com/woodpecker-ci/woodpecker/blob/v3.21.0/server/api/repo.go),
[pipeline handler](https://github.com/woodpecker-ci/woodpecker/blob/v3.21.0/server/api/pipeline.go),
[response model](https://github.com/woodpecker-ci/woodpecker/blob/v3.21.0/server/model/pipeline.go)
and [restart code](https://github.com/woodpecker-ci/woodpecker/blob/v3.21.0/server/pipeline/restart.go).
Restart creates a new number, points parent at the previous number and
increments the counter. The original number remains readable. The checker
never follows a parent or selects latest.

Sanitized reads from the disposable fixture (repository and selected pipeline fields):

```json
{"id":1,"full_name":"lp05test/lp05"}
{"id":4,"number":4,"parent":0,"event":"push","commit":"75f35ef5f018467bfa434736e92c7f97edaf68a1","status":"failure","rerun_count":0}
{"id":5,"number":5,"parent":0,"event":"push","commit":"a73b6efc60e925549665be643b40da0fd2066d51","status":"success","rerun_count":0}
{"id":6,"number":6,"parent":5,"event":"push","commit":"a73b6efc60e925549665be643b40da0fd2066d51","status":"success","rerun_count":1}
```

A dedicated non-admin reader queried a public repository. The fixture
owner activated it and requested restarts separately. Fresh Gitea pushes
ran a shell test of CI_COMMIT_SHA, without cloning or deploying.
The integration harness created disposable schema-1 reports from the push
SHA and pipeline number using the adapter's job hash. It submitted them via
the authenticated Go handler against isolated PostgreSQL 17. The real operator
binary read the provider over TLS. The harness checked stored timestamps,
detail and replay. Captured detail responses for 4, 5 and 6 were also rendered
through the console's jsdom deployment tests. No live Launchpad installation
was upgraded. The report itself was synthetic, including the deliberate
attempt-1 claim for the restarted pipeline.

* 4 matched / pipeline failed, with the original success report intact.
* 5 matched / pipeline succeeded both before and after restart.
* 6 ambiguous / no outcome attached even though Woodpecker reported success.
* An extra shell assertion expecting the environment variable
  CI_PIPELINE_RERUNS to equal zero failed on push 7. The API still showed
  explicit zero. Do not depend on shell variable presence for confirmation.

For a repeatable sequence the final workflow used a delay instead of the
environment assertion. Three operator invocations against one observation
`obs_3b449da3-4dc7-4898-99f6-b8a5a06b690c` returned pending / running,
confirmed / success and (after restart) confirmed / success for number 9.
The child 10 returned ambiguous / restart with empty status when claimed
as attempt 1. Both used commit `e9b3b8b55711e8714140df87b306a05664f522f7`.
At 2026-12-22 06:01:50 UTC the original still had zero reruns. The child
had parent 9 and one rerun.

TLS fixtures cover repository, run and SHA conflicts, missing counters,
redirects, untrusted display URLs, response limits and provider failures.
The PostgreSQL fixture compares detail before and after reads with seeded
Argo, runtime and baseline rows, denies a different tenant and checks that
later unavailable and ambiguous samples retain the earlier confirmation.

To repeat the live read in an isolated PostgreSQL integration environment,
set the normal ORIGIN, TOKEN and CA variables above and the test runner's
loopback LAUNCHPAD_TEST_DATABASE_URL. The opt-in TestWoodpeckerObservation
uses repository 1 named lp05test/lp05, alias wp05.devlab and job deploy.
Set LP_WOOD_BINARY to the absolute checker path, LP_WOOD_NUMBER and
LP_WOOD_SHA from the push, and LP_WOOD_RESULT and LP_WOOD_STATUS to the
expected result and outcome. Run from platform with
`go test -count=1 -tags=integration ./storage/postgres -run '^TestWoodpeckerObservation$'`.
Use a new fixture and reviewed mapping if IDs differ.

## Reviewed GitOps pushes

Use `LAUNCHPAD_WOODPECKER_LANE=gitops-push` only for a reviewed push
workflow with the same scope, reader, attempt and repository requirements
above. Configure REPO and REPO_ID for the repository **running the workflow**.
Configure Argo separately for the repository holding the landed manifest.
Require the original CI_COMMIT_SHA and standard attempt mapping without
overrides. Review how the job obtains the release source and verifies the
landed file. Launchpad cannot establish these workflow properties from a
report alone.

```sh
launchpad-report prepare woodpecker --target target.json --output prepared \
  --job gitops-landed --digest "$IMAGE_DIGEST" \
  --source-commit "$ARTIFACT_SOURCE" --expected-gitops-commit "$LANDED_SHA"
```

The adapter snapshots CI_COMMIT_SHA before applying the source override.
Save the resulting header and event payloads for retries, including across
reporting CLI upgrades. The adapter hashes the job into run.id and omits
the optional run.job. For this lane the operator's JOB must reproduce the
hash even when run.job is absent. A supplied job must agree. The existing
direct lane retains its explicit job requirement.

Only the immutable run.pipeline_trigger_commit can match Woodpecker on
this lane. Missing trigger or GitOps metadata is ambiguous. A mismatch
with the trigger stands even if the provider commit equals the release
source or landed revision. Argo compares run.expected_gitops_commit and
Kubernetes compares the correlated OCI digest independently.

### Devlab evidence, 2026-12-22 UTC

Before the change, push 2 on a disposable Woodpecker 3.21.0 installation
in k3d-devlab recorded `e4a817fe2e0f8cb84ec03a026d75d7a9eb60d5c5`.
The schema-1 report carried the Alpine source below and landed commit
`662d5151e18c008697f6dfdddcf3e50dec17409d`. Argo synced that revision
and two running containers reported the registered digest. Neither commit
in the header identified the push. The existing checker excluded GitOps.

After the change, push 4 in lp05test/lp05 wrote the three-replica manifest
to lp05test/landed, read it back by commit and submitted start and finish.
It reused the release registered by push 3. The operator pinned the fixture
Application to the new revision and Argo auto-synced it. All checks below
refer to `obs_6f8a006c-4949-413b-ade7-3b76118209bc`.

| Evidence | Value | Checked UTC |
| --- | --- | --- |
| Woodpecker repo 1, pipeline 4, push, parent 0, reruns 0, matched success | `ffda9909ca9caa0e633b0de3ac1a179be0e09e83` | 06:19:54.154718 |
| Release source from the Alpine 3.22.8 amd64 OCI revision annotation | `4e376baa03cfee6fbebd5ca593e980899807e975` | registration |
| Argo lp-argo/lp-g05/lp-g05, Synced and Healthy | `4d289d915b5df25099b15489bcb13bde371ad0d7` | 06:19:54.187556 |
| Kubernetes lp-g05/sleeper, app, 3 of 3 running | `sha256:9db2934886712d877c932e07249c75a59e6ca27adfbccc05261987a17bef2d63` | 06:19:54.364194 |

The authenticated detail response retained both events, matched release
`rel_acdfa51c-87b0-4131-ab56-27d109e222d7` and matched binding
`binding_8228d54b-cee4-40de-9789-f50001cf6c4c` revision 1.
The workflow used the reporter against the Go API and PostgreSQL in a
disposable pod. Human authentication and SCM verification used test
adapters. Scoped provider reads were live. The console rendered captured
detail and events in jsdom. The fixture was removed.
