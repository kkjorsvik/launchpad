# launchpad-report — provider-neutral CI/CD reporting CLI

This standalone Go executable registers immutable release metadata and reports
external deployment observations. It never builds, uploads, deploys, rolls back,
calls infrastructure APIs, or independently verifies runtime state. Existing
pipelines continue doing all of those operations themselves.

The existing Python [launchpad-release](../../tools/release/README.md) wrapper
has deployment execution responsibilities. It is intentionally unchanged;
launchpad-report uses only the [machine identity](../api/machine-identities.md),
[release](../api/releases.md#machine-authorized-release-registration) and
[observation](../api/deployment-observations.md) API contracts.

## Build and configuration

For verified prebuilt archives and version metadata, see the [distribution guide](../../packaging/release/README.md).

From the repository root:

```sh
cd platform
mkdir -p build
go build -o build/launchpad-report ./cmd/launchpad-report
./build/launchpad-report --help
```

Distribute the reviewed binary to your CI runner. No additional runtime
libraries, vendor SDKs, cloud credentials or CI-specific assumptions are required.

Set `LAUNCHPAD_API_URL` to the trusted platform HTTPS origin (no path, query,
fragment or user information). Alternatively use `--url` before the command.
TLS certificate and hostname validation use the operating system trust store,
minimum TLS 1.2. No insecure TLS flag, proxy environment variables or HTTP
redirects are supported. The sole plaintext exception is explicit
`--allow-local-http` with a numeric loopback IP (e.g. 127.0.0.1 or [::1]) for
disposable development/test infrastructure. Never use that exception with a
real credential.

Configure **exactly one** of:

- `LAUNCHPAD_MACHINE_CREDENTIAL`: the CI secret manager injects the credential
  as an environment variable.
- `LAUNCHPAD_MACHINE_CREDENTIAL_FILE`: path to an operator-protected credential
  file, owned by the reporter's effective user with no group/other permission
  bits (0600/0400), regular file only, no final symlink, at most 256 bytes.
  One trailing newline (LF or CRLF) is accepted. Use a trusted, private parent
  directory; parent symlinks are not prohibited. On platforms without the
  supported POSIX mode/owner checks, file credentials fail closed; use the
  environment option.

Never pass a credential as a CLI argument, place it in a JSON payload, enable
shell xtrace around secrets, or store it in a repository or build artifact.
The reporter never prints auth headers, raw server errors, URLs or raw response
bodies. Output is a narrow projection of known API fields; reflected credential
material is rejected. This does not protect against a compromised CI runner,
privileged process inspection or deliberate secret encoding/transformation.
Use a least-privilege machine credential and rotate/revoke it as appropriate.

## Command reference

Global flags precede the command:

| Flag | Default | Limit |
| --- | --- | --- |
| --url | LAUNCHPAD_API_URL | HTTPS origin |
| --timeout | 15s | 1ms–2m per HTTP attempt, including response body |
| --retries | 2 | 0–5 additional attempts |
| --allow-local-http | false | numeric loopback HTTP only |

| Command | Input | Meaning |
| --- | --- | --- |
| version / --version | none | Show version, source revision and build target (no credentials required) |
| identity | none | Inspect the authenticated machine, organization, credential ID and registered source |
| prepare woodpecker / prepare github-actions | reviewed target JSON, digest and CI metadata | Offline creation of release.json and header.json (see below) |
| release register --service ID --input FILE | legacy or typed release DTO | Register immutable release metadata |
| observation submit --input FILE | complete observation DTO with events | Submit advanced, multi-event or custom observation claims |
| observation start | header + event options | Report started |
| observation progress | header + event options + --stage CODE | Report progress |
| observation complete | header + event options + --effect changed/unchanged | Report succeeded or no_change |
| observation fail | header + event options + --failure-code CODE, optional --effect unknown/changed/unchanged | Report failed |
| observation rollback | header + event options + --failure-code CODE | Report a failed deployment whose restoration was verified by the reporter |

All file options accept `-` for stdin. The five convenience observation
commands require `--header FILE`, `--event-id ID`, `--sequence N` and
`--occurred-at RFC3339`. The header is the API observation object **without**
the events field. Use the same immutable header for every event in one run.
The explicit timestamp prevents a retry from accidentally changing event
identity. The release and advanced observation JSON formats are exactly those
of the platform API; validation and authorization remain server-side.

For an independent rollback deployment, set header kind=rollback and report
its own start/completion/failure. The rollback convenience command is a claim
of successful restoration after a failed deployment, not a command that
performs or checks restoration. For an unsuccessful rollback, cancelled/refused
outcomes, verification claims or resulting releases, use observation submit.

## Release registration

The machine needs release.register for the exact service. A different grant is
needed to report observations for a service/environment pair.

A synthetic image plus static bundle transaction:

```json
{
  "sources":[{"service_repository_id":"link_example","commit":"0123456789abcdef0123456789abcdef01234567"}],
  "artifacts":[
    {"name":"image","type":"oci-image","digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","media_type":"application/vnd.oci.image.manifest.v1+json","locator":{"registry":"registry.example.com","repository":"acme/site"}},
    {"name":"site","type":"static-bundle","digest":"sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","media_type":"application/zip","locator":{"bucket":"example-artifacts","key":"site/v1.zip","version_id":"example-v1"}}
  ]
}
```

Save that as release.json, supplying actual values from the completed build.
Use one artifact for an image-only or static-only release. Legacy image_digest
and source_commit for services without linked repositories also remain supported
according to the API contract.

```sh
launchpad-report identity
launchpad-report release register --service svc_example --input release.json > registration.json
```

Synthetic release output:

```json
{"id":"rel_example","service_id":"svc_example"}
```

The CLI does **not** introduce a new API idempotency contract. HTTP 409
conflict is not a successful registration or necessarily an exact metadata
match. A network failure, invalid success response or server 5xx during
release registration yields release_outcome_unknown; the release might
already have committed. It does not automatically retry that POST. A canceled
registration may likewise have committed. Only explicit API rate_limited 429
is automatically retried. Reconcile ambiguous or conflicting registration
with a human authorized to view the service; there is no machine release-read
privilege. Do not blindly turn conflict into success.

A release ID is optional for observation correlation: a pipeline can instead
report the independently known artifact names/types/digests and source
commits, even when a registration was not possible. This is an external
claim, not a guarantee of correlation. Unmatched observations never create
a release. This is why a new release lookup or idempotency API is not required
for this first reporting increment.

## Deployment observations

Save a header (synthetic example) as observation-header.json, with real IDs,
source, run identity and destination supplied by your pipeline.

```json
{
  "schema":1,
  "source":{"system":"ci","instance":"example"},
  "run":{"id":"repo-example:987","attempt":1,"job":"deploy"},
  "kind":"deploy",
  "target":{"service":{"id":"svc_example"},"environment":{"slug":"dev"}},
  "release":{"id":"rel_example"},
  "destination":{"type":"kubernetes","locator":{"cluster_id":"homelab","namespace":"apps","workload_kind":"deployment","workload_name":"site"}},
  "binding":{"id":"binding_example","revision":1}
}
```

Choose the actual destination type and locator accepted by the
[destination contract](../api/destination-bindings.md). An optional binding
pins a particular historical revision; do not silently substitute the current
revision in subsequent events. The registered machine source must match the
source object. External run IDs must uniquely represent the originating
repository/pipeline, build/run number and (where applicable) attempt and job.

Example after the existing pipeline records its source timestamps:

```sh
launchpad-report observation start --header observation-header.json \
  --event-id started --sequence 1 --occurred-at "$STARTED_AT"
launchpad-report observation progress --header observation-header.json \
  --event-id rollout --sequence 2 --occurred-at "$ROLLOUT_AT" --stage rollout
launchpad-report observation complete --header observation-header.json \
  --event-id finished --sequence 3 --occurred-at "$FINISHED_AT"
```

Choose **one** terminal result according to what the pipeline actually reports.
For failure:

```sh
launchpad-report observation fail --header observation-header.json \
  --event-id finished --sequence 3 --occurred-at "$FINISHED_AT" --failure-code health
```

Or, when the external pipeline has already restored and verified the previous
release, use observation rollback with the same terminal event ID, sequence
and timestamp and --failure-code health. Never issue both contradictory
terminal events unless intentionally recording distinct disputed claims.

Synthetic response:

```json
{"observation_id":"obs_example","state":"succeeded","replayed":false,"events":[{"event_id":"finished","sequence":3,"outcome":"accepted"}]}
```

A report with state failed or rolled_back can exit 0: the report was accepted,
not necessarily the deployment. The existing pipeline remains responsible for
its deployment result and exit status. Derived state can include disputed,
stale runs remain in_progress, and no Launchpad verification/approval is implied.

## Retries, cancellation and output

Identity GET and observation POST retry transient network/response-read
failures, HTTP 500/502/503/504, and explicit rate_limited 429, up to --retries.
The exact serialized observation body is reused (including timestamp, event
IDs, sequence and header). Retry-After is honored up to 60 seconds; larger
or malformed values stop the retry rather than send too early. Exponential
backoff starts at 200ms. Requests, response reads and retry waits are cancellable
with SIGINT/SIGTERM. No unbounded network retry; maximum elapsed network time
is the configured attempts times their timeout plus bounded delays.
Persist the original report payload/source timestamps for retry in a later
CI invocation. Don't generate a new event ID or timestamp for the same event.

Success is one JSON object on stdout; errors are one JSON object on stderr
and no stdout. --help alone is human-readable. No raw HTTP bodies or input
values are included in errors.

| Exit | Meaning |
| --- | --- |
| 0 | API operation accepted, or observation replay accepted |
| 64 | Usage/configuration/secure transport requirement |
| 65 | Invalid input or non-auth/non-conflict client API error |
| 70 | Unsafe response, unexpected HTTP status, output/internal error |
| 73 | Conflict (release duplicate, observation identity/event/sequence conflict) |
| 75 | Temporary/uncertain network or server failure, or rate limit |
| 77 | Invalid credential or authentication/authorization refusal |
| 130 | Canceled |

Request bodies are limited to 16 KiB legacy release, 128 KiB typed release,
and 64 KiB observation. The maximum response body is 2 MiB. The server applies
its own field, batch, grant and rate limits. No general human or worker
endpoints are exposed by the CLI.

## Provider-neutral CI integration examples

These are illustrative **reporting-only snippets**, not changes to existing
pipelines. Each assumes a reviewed reporter binary, registered machine source,
appropriate scope, and an existing build/deploy step providing release.json,
observation-header.json and an exact observation.json (including actual
source timestamps and stable IDs). Persist those non-secret payloads before
sending. Never archive credential files. The JSON source system and instance in
each report are operator-assigned and must match identity.

### GitHub Actions

```yaml
# Example reporting steps in an existing job; no deployment changes.
- name: Register build metadata
  env:
    LAUNCHPAD_API_URL: ${{ vars.LAUNCHPAD_API_URL }}
    LAUNCHPAD_MACHINE_CREDENTIAL: ${{ secrets.LAUNCHPAD_MACHINE_CREDENTIAL }}
  run: launchpad-report release register --service svc_example --input release.json
- name: Report recorded deployment
  if: ${{ always() }}
  env:
    LAUNCHPAD_API_URL: ${{ vars.LAUNCHPAD_API_URL }}
    LAUNCHPAD_MACHINE_CREDENTIAL: ${{ secrets.LAUNCHPAD_MACHINE_CREDENTIAL }}
  run: launchpad-report observation submit --input observation.json
```

Use a repository-qualified run ID such as repository ID + GITHUB_RUN_ID,
GITHUB_RUN_ATTEMPT as attempt, and GITHUB_JOB as job. Build and deployment
status are supplied by the existing job, not inferred by this CLI.

### Woodpecker CI

```yaml
# Example reporting step. Use your reviewed reporter image/binary.
steps:
  - name: report
    image: registry.example.com/ci/reporter:reviewed
    environment:
      LAUNCHPAD_API_URL: https://launchpad.example.com
      LAUNCHPAD_MACHINE_CREDENTIAL:
        from_secret: launchpad_machine_credential
    commands:
      - launchpad-report release register --service svc_example --input release.json
      - launchpad-report observation submit --input observation.json
```

Use a repository-qualified pipeline number (e.g. CI_REPO and
CI_PIPELINE_NUMBER) and stable step/event identifiers in prepared JSON.

### Jenkins

```groovy
// Example reporting stage; use Secret Text credentials binding.
withCredentials([string(credentialsId: 'launchpad-reporter',
                        variable: 'LAUNCHPAD_MACHINE_CREDENTIAL')]) {
    withEnv(['LAUNCHPAD_API_URL=https://launchpad.example.com']) {
        sh '''
          set +x
          launchpad-report release register --service svc_example --input release.json
          launchpad-report observation submit --input observation.json
        '''
    }
}
```

Use a stable controller/job/build identifier (e.g. an explicitly registered
instance, JOB_NAME and BUILD_NUMBER), normalized to the API's run-ID charset
or hashed to a stable non-secret token. Use only the existing pipeline's
actual result as observation input.

Neither example introduces cloud credentials, a deployment step, workload OIDC,
or release execution. Artifact provenance and runtime authenticity are outside
the scope of these reports.


## Woodpecker offline preparation

The new command removes the repeated Python preparation and run-key
construction from Woodpecker jobs, while keeping the generic reporter and
the existing best-effort example wrapper independent of deployment tooling.

```sh
launchpad-report prepare woodpecker --target ci/woodpecker-target.json \
  --output lp-report --digest "$DIGEST"
```

See the [reviewed target template](../../examples/reporting/woodpecker-target.json)
and [Woodpecker example](../../examples/reporting/woodpecker.yml). The output
directory must not exist. The command writes private (0700 directory, 0600
files on POSIX) release.json and header.json; it emits only
`{"prepared":true}` on success. It makes no network calls, invokes no
deployment commands, and requires no credential (if configured, the CLI
validates it and prevents accidental inclusion). On error, the output
directory may contain incomplete non-secret inputs; discard it or choose a
new directory. Never reuse an existing evidence directory. If the reviewed target includes service_repository_url, the header includes
matching artifact and repository-qualified source claims. Otherwise it retains
the original behavior (no release claims): observe.py derives them from
release.json independent of the registration result. For direct CLI submission
without a prepared release claim, add claims first.

The reviewed target contains the exact registered source, target IDs, binding
revision, reported destination and artifact locator. Set `service_repository_id` when source-control verification is configured,
and also set the exact canonical `service_repository_url` to produce
repository-qualified claims for correlation. The URL is optional for older
targets, and cannot be used without a link ID. See the [migration guide](../../examples/reporting/linked-repositories.md).
For static bundles supply `--object-version` with the real stored object
version. Multi-artifact releases continue using generic JSON input.

Metadata comes from the documented
[Woodpecker 3.20 environment](https://woodpecker-ci.org/docs/3.20/usage/environment):

| Variable | Purpose |
| --- | --- |
| CI_COMMIT_SHA | Required full source commit |
| CI_REPO | Required repository name |
| CI_PIPELINE_NUMBER | Required positive repository-scoped run number |
| CI_PIPELINE_RERUNS | Number of restarts, if present; attempt = restarts + 1 |
| CI_WORKFLOW_NAME | Optional display workflow |
| CI_PIPELINE_URL | Optional navigation URL (not CI_PIPELINE_FORGE_URL, which goes to the forge) |

Run ID remains SHA-256 of CI_REPO + ':' + CI_PIPELINE_NUMBER + ':' + job
(default deploy), matching the earlier example. Use a distinct explicit
`--job` for each deployment lane in a pipeline; retain it on retries.
`--attempt N` overrides the inferred attempt; older Woodpecker versions
without restart metadata need an explicitly tracked attempt for reruns.
The target's registered source remains authoritative, not CI_SYSTEM_HOST.
For source aliases, non-HTTPS/custom-port installations or unsupported link
paths, use `--omit-url` (other metadata is retained). Invalid present URL
otherwise fails preparation; the example still performs the independent
deployment. Adopt the new header only for new run identities; replay retained
old bodies unchanged. No new machine permissions and no Woodpecker SDK,
server token or API calls are required.


## GitHub Actions offline preparation

```sh
launchpad-report prepare github-actions --target ci/s3-target.json \
  --output lp-report --digest "$BUNDLE_DIGEST" --object-version "$BUNDLE_VERSION"
```

The same reviewed target, output files, security and failure behavior apply.
GitHub preparation uses [documented runner variables](https://docs.github.com/en/actions/reference/workflows-and-actions/variables):

| Variable | Purpose |
| --- | --- |
| GITHUB_SHA | Full source commit (actual built revision) |
| GITHUB_REPOSITORY | Reported owner/repository |
| GITHUB_REPOSITORY_ID, GITHUB_RUN_ID | Stable identity components |
| GITHUB_RUN_NUMBER | Positive display number |
| GITHUB_RUN_ATTEMPT | Positive attempt, unless explicitly overridden |
| GITHUB_JOB | Default deployment lane (override --job for matrix/parallel lanes) |
| GITHUB_WORKFLOW | Optional workflow display |
| GITHUB_SERVER_URL | HTTPS origin used to construct the documented run link |

The run hash is unchanged from the v0.1 wrapper:
SHA-256(repository ID + ':' + run ID + ':' + job). The displayed number
is not the run ID. Optional workflow names outside the bounded display
alphabet (e.g. an unnamed workflow's dot-prefixed path) are omitted.
The URL is GITHUB_SERVER_URL/GITHUB_REPOSITORY/actions/runs/GITHUB_RUN_ID,
validated against the registered source hostname. Use --omit-url for aliases
or unsupported URLs. This is not GitHub API access or source verification.
The server separately verifies linked source revisions through its configured
SCM connection. Start the new preparation flow with a new run/attempt; never
rebuild historical event bodies to add metadata.
