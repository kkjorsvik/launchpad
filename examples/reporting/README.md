# Existing CI/CD pipelines: best-effort observation

These are **templates, not active workflows**. They do not create a cloud
resource, contact a registry or execute a deployment on their own. Keep your
existing build, upload and deployment scripts, permissions and success
criteria. Run the reporting wrapper only on trusted release jobs with a
reviewed checkout, Python 3 and verified [launchpad-report](../../packaging/release/README.md).
No extra provider SDK or Launchpad deployment authorization is needed.

## Choose a template

| Existing CI | Template | Stable run key |
| --- | --- | --- |
| GitHub Actions / OCI to Kubernetes | [github-kubernetes.yml](github-kubernetes.yml) | repository ID + run ID + job, attempt from GitHub |
| GitHub Actions / static website to S3 | [github-s3.yml](github-s3.yml) | same |
| Forgejo or Gitea / Woodpecker CI | [woodpecker.yml](woodpecker.yml) | repository + pipeline number + deployment lane, attempt from restart counter or explicit override |
| Jenkins / existing external deploy script | [Jenkinsfile.example](Jenkinsfile.example) | registered controller instance + job + build number |

Use a different source instance for each independent CI installation. The
source object in the target JSON must exactly match the machine's registered
source. For Woodpecker set e.g. system=woodpecker, instance=ci.example.com;
for Jenkins set system=jenkins, instance=jenkins.example.com. The repository
host (Forgejo/Gitea) does not require a Launchpad SCM provider adapter. If you
configure a repository verification link, use the supported source contract
instead of the unlinked legacy commit field.

Create a separate least-privilege machine per service or pipeline boundary.
Set LAUNCHPAD_API_URL to the trusted HTTPS origin and configure its one-time
credential as a CI secret (GitHub Actions secret, Woodpecker from_secret, or
Jenkins Secret Text). Do not expose secrets to untrusted forks, print them,
put them in JSON, export them as build artifacts or enable shell tracing.
The helper passes neither reporting secret variable to the deployment command.

Copy [kubernetes-target.json](kubernetes-target.json) or
[s3-target.json](s3-target.json) to a reviewed pipeline configuration file;
replace service/environment/binding IDs, binding revision and locator.
A Kubernetes destination uses a stable cluster ID, namespace, workload kind
and name. For an OCI artifact supply the **registry manifest/index digest**,
not a local image ID or tag; adjust the manifest/index media type appropriately.
Your existing deployment must actually use that digest. For a static bundle,
hash the exact ZIP/gzip bytes before deployment, store those immutable bytes
in a versioned artifacts bucket, and capture the actual object version.
The artifact bucket/key/version is distinct from the website destination
bucket/prefix and expected account. Do not use an S3 ETag as SHA-256. The
existing process must deploy those bytes and check its own success. No signed
URLs, provider credentials or access tokens belong in either target file.
If a service is linked to a verified repository, configure
service_repository_id and service_repository_url in the reviewed target JSON.
See [repository-associated migration](linked-repositories.md) for exact steps.

The templates assume the existing build supplies a verified digest/version
and the existing deployment script waits for its real terminal outcome.
Replace placeholder scripts with your already-approved process. Do not paste
the templates into a live pipeline without reviewing and testing them in
a non-production environment. Separate deployment jobs can use the same
public reporting CLI and an immutable header instead of this wrapper.

## Failure contract

observe.py performs at most one three-second CLI HTTP attempt per operation
(outer budget eight seconds each), around the existing command:
registration, start, deployment, terminal report. Missing or malformed
reporting input skips reporting, not deployment. The wrapper returns the
deployment command's exit status, including 127 if the command cannot start;
a signal to a child is translated to 128 + signal number. It does not invent
a successful rollback and assumes a zero exit means the existing script
completed a changed deployment. If a deployment is a no-op, has an explicitly
verified restoration, or uses other semantics, use the CLI's explicit
no_change/rollback/advanced event contracts instead.

| Scenario | Behavior |
| --- | --- |
| API unavailable | bounded reporting failures; still run deployment |
| uncertain registration (75/130) | never retry blindly; report known digest and commit, not a guessed release ID |
| duplicate registration (73) | warn; no general machine read permission; still report known evidence |
| observation replay | same immutable header and exact event ID/sequence/time/body accepted idempotently |
| success + reporting failure | job remains success; alert/reconcile separately |
| failure + reporting success | job remains failed; Launchpad records external failed claim |
| expired/revoked credential (77) | no reports accepted; deployment remains independent; alert operator and rotate |
| network interruption or cancellation | report may be missing; never assume failure or completion from absence |

The wrapper deliberately keeps the observation header independent of
registration result (artifact and source claims only). Correlation is frozen
on first accepted receipt; a late registration does not retroactively link a
previously unmatched run. An operator with service read access can reconcile
uncertain registration by metadata. Never turn a 409 into success.

The run key is SHA-256 of the original repository/job-qualified key, with
the explicit attempt; stable event IDs are start sequence 1 and finish
sequence 2. Use a **new** CI attempt for a new deployment. Do not retry the
whole wrapper for a report delivery failure: it would deploy again and
generate fresh timestamps. For replay, retain your original non-secret
observation JSON and timestamps in your existing job evidence and use
launchpad-report observation submit --input original.json. The templates use --evidence-dir lp-report to retain exact start.json and
finish.json in the current job's private directory (exclusive creation).
These contain only reviewed, non-secret metadata, not credential material;
review before archiving them with your existing CI evidence. There is no
persistent queue, background retry process or automatic replay. If a start or
finish is lost, history may be incomplete or stale, not failed. No automatic
repair is promised. A canceled CI job may interrupt the wrapper before a
terminal event; report cancellation only if your source can establish it.

Neither a successful report nor a matched release constitutes independent
verification, approval or authorization of a deployment. Alert on the fixed
warning prefix and use separate monitoring; do not gate a deployment on
Launchpad availability.

## Automated evaluation

The disposable Compose and Kubernetes smoke harnesses create actual scoped
machines, both target types, one-time credentials, typed releases and
historical bindings using the real API. The synthetic deployment subprocess
returns controlled exit statuses (no infrastructure calls). They assert
service-scoped history, release and binding correlation, duplicate release,
network unavailability and revoked credential behavior. The existing
reporter integration also tests exact observation replay and rollback.


### Woodpecker setup (v0.2)

Copy [woodpecker-target.json](woodpecker-target.json) into the reviewed
repository as ci/woodpecker-target.json. Replace the source instance with the
registered CI hostname, target IDs and artifact/destination details. Secret
configuration and grants are unchanged. The Woodpecker template calls
`launchpad-report prepare woodpecker`, which reads the injected commit,
repository, pipeline number, restart counter, workflow name and pipeline URL.
The [reporter command reference](../../platform/reporting/README.md#woodpecker-offline-preparation)
specifies compatibility and overrides. If the registered instance is an alias,
add `--omit-url`. On older versions, provide `--attempt` for restarts.
The template's default event filter is a push to main; adjust it only to your
reviewed release triggers. Keep launchpad-report and the existing Python
observe.py wrapper in the reviewed job image (no Woodpecker SDK required).
The GitHub templates use the matching native GitHub preparation command;
Jenkins and other CI tools can continue using the generic JSON workflow.

Preparation itself is offline. If it fails, the template unsets reporting
credential variables and invokes the existing deployment script; the job
status is still the deployment's status. Retain the exact original event
bodies, including the reference, for observation replay. In-progress runs
created before this update must finish with their original header.

For an optional native Woodpecker validation (Linux with local Podman and
Go), run `bash examples/reporting/test-woodpecker-local.sh` from the repository
root. The pinned Woodpecker CLI v3.20.0 strictly lints the example and runs only
a synthetic preparation step inside a network-disabled disposable container.
The local CLI populated commit, pipeline number, workflow and navigation URL;
it did not populate CI_REPO from --repo, so the fixture explicitly supplies
that synthetic field. The real server's documented runtime contract supplies
CI_REPO. This test does not prove Woodpecker server/agent or forge OAuth
interoperability; the PostgreSQL HTTP tests exercise the real Launchpad
reporting API and the Python template tests use controlled deployment exits.
