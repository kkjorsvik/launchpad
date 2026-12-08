# Reporting for repository-associated services

The reporting source identifies the CI installation, **not** the SCM
provider. Woodpecker can report a Forgejo, Gitea or GitHub repository;
GitHub Actions can report via a separately configured SCM link. Launchpad
never uses CI reference URLs as network destinations. Its SCM verifier
uses only operator-authorized configured provider connections.

## Before connecting a repository

- Create the service and associate the target environment; register the
  destination binding and its revision if known.
- Register the machine's source (e.g. woodpecker / ci.example.test or
  github-actions / github.com). Grant `release.register` for the service and
  `deployment.observation.report` for that exact service/environment.
  Issue a credential with both grants and a bounded lifetime.
- Set LAUNCHPAD_API_URL to the trusted HTTPS origin, and inject exactly one
  LAUNCHPAD_MACHINE_CREDENTIAL or operator-protected credential file via
  the CI secret store. Never expose this to untrusted pull requests or
  print it. The deployment subprocess does not receive either variable.
- Provide the actual build SHA and immutable digest. For static bundles
  also provide the version ID of the stored archive. No signed URLs or
  registry, S3, Kubernetes or SCM credentials belong in reporting JSON.

## Adding a source-control link to an existing service

1. An administrator configures the SCM connection and operator credential
   policy. For GitHub use the existing GitHub App with read-only metadata
   and contents permissions; for Forgejo/Gitea use the scoped
   read:repository token and exact operator-pinned HTTPS installation URL.
   See [GitHub runtime routing](../../platform/providers/RUNTIME_ROUTING.md)
   and [Forgejo/Gitea](../../platform/providers/SELF_HOSTED_SCM.md).
2. Link the service to the correct canonical HTTPS repository and source
   directory. Assign its configured provider connection and verify the link
   using the existing admin/service management API. Read the service
   repository list (GET /v1/services/{id}/repositories); copy the **link
   ID** and canonical repository URL, not the provider connection or
   repository database ID. No extra machine read permission is required.
3. In the reviewed target file add the two top-level properties below,
   replacing example values. The URL must be exactly the canonical value
   from the link, including case, installation subpath or custom port if
   present; do not use a CI web link or clone URL with credentials.

```json
{
  "service_repository_id": "link_example",
  "service_repository_url": "https://forge.example.test/team/site"
}
```

These are additions to the existing target file, not a separate API payload.
For GitHub the canonical link would instead be e.g.
`https://github.com/team/site`. The native CLI now generates
`sources:[{"service_repository_id":"link_example","commit":"..."}]` in
release.json, and repository-qualified source claims in header.json.
The wrapper retains those claims and checks they agree with the release
artifact/commit inputs. The URL is reporter-supplied evidence; the server
independently verifies the registered commit through the configured link.
The supplied URL cannot substitute another link or authorize registration.

4. Use the native preparation flow only for new runs/attempts. Existing
   in-flight events must retain the original immutable header. Preserve
   historical release IDs; attaching a repository does not alter existing
   releases or observations. Commit-only `source_commit` registration
   remains valid for services with no links, but is rejected for new
   releases on linked services. Do not work around this by unlinking the
   repository or by weakening provider verification.

A new verified release can have the same artifact digest and commit as a
historical unlinked release while carrying a distinct immutable source
snapshot. Without the repository URL, reports with identical evidence for
both remain ambiguous. Repository-qualified claims select the linked
snapshot only when the evidence matches. If registration was refused or
uncertain, reports may remain unmatched, artifact-only or ambiguous;
correlation is frozen on first receipt and never rewritten.

The convenience target supports one linked repository (the actual built
checkout). For services with multiple links, use the generic structured
release and observation contracts, with every link's actual commit and
repository-qualified observations. No automatic guessing of commits,
repository association, provider routing or release identity is performed.

## Woodpecker — Kubernetes

Copy [woodpecker-target.json](woodpecker-target.json) to
ci/woodpecker-target.json and edit its service/environment/binding IDs,
cluster and workload locator and registry/repository. Add the two linked
repository properties above if applicable. The pipeline already produces
image-digest.txt, containing the actual OCI manifest or index digest.

The [Woodpecker template](woodpecker.yml) reads CI_COMMIT_SHA, CI_REPO,
CI_PIPELINE_NUMBER, CI_PIPELINE_RERUNS (when available), CI_WORKFLOW_NAME
and CI_PIPELINE_URL. Use a separate --job for each deployment lane and
explicit --attempt for reruns on older versions without restart metadata.
Keep the existing deploy script and configure its existing credentials
separately. The template unsets Launchpad credentials even if preparation
fails.

## GitHub Actions — S3

Copy [s3-target.json](s3-target.json) to ci/s3-target.json, set the registered
source instance, service/environment/binding IDs, artifact bucket/key and
website destination bucket/prefix. Add the linked source properties if the
service has a repository association. The existing build supplies the
archive SHA-256 digest and actual version ID; the existing deployment
script publishes precisely those bytes.

Use [github-s3.yml](github-s3.yml). Its native preparation consumes
GITHUB_SHA, GITHUB_REPOSITORY, GITHUB_REPOSITORY_ID, GITHUB_RUN_ID,
GITHUB_RUN_NUMBER, GITHUB_RUN_ATTEMPT, GITHUB_JOB, GITHUB_WORKFLOW and
GITHUB_SERVER_URL. Matrix deployments need distinct --job values.
If the built commit is not the runner's event SHA, use the generic JSON
contract with the real built revision rather than fabricating CI metadata.

Both templates leave the existing deployment outcome unchanged. An expired,
revoked or insufficient reporting credential cannot register or report
outside its exact grants. A release-only refusal does not block an otherwise
permitted observation, nor does it block the external deployment.
Replay exact retained start.json/finish.json with `observation submit`; do
not rerun the external deployment just to recover a reporting response.

## Acceptance evidence

- PostgreSQL-backed HTTP test TestLinkedReportingAcceptance: real configured
  GitHub App, Forgejo and Gitea provider clients use only a local TLS fixture;
  a generated GitHub App key and synthetic tokens authorize read verification.
  The test adds a link after commit-only registration, refuses invalid
  commits and commit-only registrations, registers the linked snapshot,
  correlates the native reporter's claims, replays exact events and checks
  that a historical URL-less report remains ambiguous. Reports make no SCM
  calls. Historical release records remain unchanged.
- The disposable packaging reporting evaluation exercises actual Launchpad
  server processes and the reporter binary, including native preparation,
  immutable references, reruns, multiple lanes, outage, refused release
  registration, failed/successful deployment, uncertain replies, replay
  and credential revocation/expiration.
- The existing disposable Forgejo/Gitea interoperability suite tests their
  real pinned server versions; native Woodpecker CLI validation is local
  and network-disabled. No actual external deployment, GitHub workflow or
  operator SCM/CI installation is contacted.
