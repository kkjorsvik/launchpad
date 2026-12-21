# Launchpad distribution

This tooling packages the provider-neutral reporter and the existing
self-hosted platform without provisioning any infrastructure. The platform is
distributed as a source bundle suitable for the existing Compose build;
it is **not** a prebuilt OCI image or managed SaaS installation.

For the v0.3 candidate, follow the [devlab acceptance walkthrough](../../docs/v0.3-devlab-acceptance.md)
to build the three operator commands from the platform source archive,
rehearse migration and verify a reported deployment.

## Assets

For an illustrative version v0.1.0:

| Asset | Contents |
| --- | --- |
| launchpad-report-v0.1.0-linux-amd64.zip | Linux x86-64 reporter |
| launchpad-report-v0.1.0-linux-arm64.zip | Linux AArch64 reporter |
| launchpad-report-v0.1.0-darwin-amd64.zip | macOS Intel reporter |
| launchpad-report-v0.1.0-darwin-arm64.zip | macOS Apple Silicon reporter |
| launchpad-report-v0.1.0-windows-amd64.zip | Windows x86-64 reporter (.exe) |
| launchpad-platform-v0.1.0-source.tar.gz | Exact committed source, including Compose, migrations, operational docs and scripts |
| release-manifest.json | Version, source commit, build tools and target matrix |
| SHA256SUMS | SHA-256 for the six archives and manifest |

Each reporter ZIP contains the executable, BUILD.json and README.md. POSIX
mode 0755 is stored for the executable. ZIP format is the same on every OS;
no cloud SDK or platform database is needed to run the reporter.

### Reproducible local package (no publication)

Requirements: Git, Go 1.27.4 (same full toolchain build for identical bytes),
Python 3.12 or newer, and sufficient temporary disk space. Build from a trusted
committed source, not uncommitted working-tree changes. The version number
below is a **synthetic packaging test**, not a release or tag.

From repository root:

```sh
mkdir -p build
python3 packaging/release/build.py build --version v0.1.0 --ref HEAD --output ./build/dist
python3 packaging/release/build.py verify ./build/dist --native-smoke
python3 packaging/release/build.py build --version v0.1.0 --ref HEAD --output ./build/dist-repeat
diff -r ./build/dist ./build/dist-repeat
```

Create the existing parent directory first with `mkdir -p build` if necessary.
Output must be a new directory; existing outputs are never overwritten.
The build snapshots the resolved Git commit using `git archive` (no local
.env files or generated binaries), sets GOOS/GOARCH explicitly, disables CGO
and ambient VCS metadata, uses trimpath and a blank build ID, and injects
the same version and source commit. ZIP metadata is fixed and ZIP entries
are stored without compression; source tar gzip has a fixed mtime and no
original filename. Rebuilding the same commit/version with identical Go,
Python and zlib versions produces byte-identical assets. Toolchain version
and variant are recorded; identical bytes across different toolchains or
compression libraries are not claimed.

`verify` checks the closed file set, exact checksums, archive contents,
build metadata, Go target settings without executing cross-target binaries,
and presence of the platform source/Compose files. `--native-smoke` additionally
executes the native reporter's `version` and `--help`; only use this on
trusted artifacts you built. It is not a substitute for native execution
testing on all five OS/architecture pairs.

### Tag-triggered workflow (operator procedure, not executed during acceptance)

For v0.1.0 the [exact publication procedure](../../docs/v0.1.0-publication.md)
separates read-only preflight, approved tag creation, draft verification and
separate publication approval. Use the [final release notes](../../docs/v0.1.0-release-notes.md)
from the approved commit.

[Platform Distribution CI](../../.github/workflows/platform-distribution.yml)
runs read-only packaging for relevant PRs and main pushes, verifies checksums,
rebuilds and compares artifacts, and uploads a short-lived CI artifact. It does
not create a release on a PR or main-branch build.

For a future approved release:

1. Review and merge the release changes; require green combined-main CI.
2. Protect version tags with repository rulesets and restrict tag creation
   and release publication to operators. Select the reviewed main commit.
3. Explicitly create and push the stable version tag (for example v0.1.0)
   **only when authorized to prepare that release**. The workflow rejects
   malformed version tags and tags not reachable from main.
4. The read-only job builds the assets from the exact tag commit and verifies
   a byte-for-byte rebuild. A separate job with only contents:write checks
   the remote tag/commit and artifact checksums, then creates a **draft** with
   all eight assets. No registry image push, credentials for providers, or
   deployment occurs. The draft job is skipped on PRs and main branch pushes.
5. Review the draft manifest, five reporter targets, checksums, source commit
   and release notes. Review security scan results and run a disposable
   platform evaluation. Publish manually only after a separate operator
   decision. Never reuse or move an existing release tag; if a release
   needs correction, use a new patch version.

No act of tagging, draft creation or publication is necessary for packaging
tests. The PR workflow and local commands exercise the read-only job only.
Use repository rules to prevent tag movement, including between the final
remote tag check and draft creation. A failed or duplicate draft attempt
requires operator review; assets are not automatically overwritten.

## Disposable archive acceptance

From a reviewed committed source checkout on Linux, run
`bash packaging/release/acceptance.sh HEAD`. It builds and verifies all
assets, extracts the source into a private temporary directory and installs
it via disposable Compose. The packaged native reporter (not a new build)
exercises the real API with matching manifest metadata. All infrastructure
and temporary assets are removed. No tag, release, registry push or external
workload is created. See the [acceptance checklist](../../docs/v0.1-acceptance.md).

## Verify and install

Download the assets from the trusted release together with SHA256SUMS.
Verify checksums before extracting or executing. Checksums detect corruption,
not publisher authenticity: independently verify the release origin, reviewed
tag/commit and manifest. Signed artifacts, SBOMs and attestations are future work.

Linux:

```sh
sha256sum --strict -c SHA256SUMS
unzip launchpad-report-v0.1.0-linux-amd64.zip -d reporter
./reporter/launchpad-report version
```

On macOS, substitute the correct Darwin archive and run
`shasum -a 256 -c SHA256SUMS`. On Windows PowerShell, compare every downloaded
asset with its recorded hash using `Get-FileHash -Algorithm SHA256 <file>`, then
use `Expand-Archive` and run `./reporter/launchpad-report.exe version`.
The full checksum-list commands expect all seven listed files present.
If downloading only your selected ZIP, compare its single hash to the exact
filename's line in SHA256SUMS. Do not ignore mismatches.

The executable's JSON version should match its BUILD.json and release manifest:

```json
{"version":"v0.1.0","revision":"0123456789abcdef0123456789abcdef01234567","go_version":"go1.27.4","os":"linux","arch":"amd64"}
```

Example only; the actual commit and build variant come from your release.
Unstamped local builds report dev/unknown. Both `launchpad-platform version`
and `launchpad-report version` (also --version) use the same schema and need
no configuration, network, credentials or database.

### Platform source installation

After checksum verification, extract the platform source bundle into a fresh
directory. Keep runtime configuration and backups outside the source tree.
In the private Compose env file, set LAUNCHPAD_VERSION and LAUNCHPAD_REVISION
to the verified manifest's values, and choose a distinct local
LAUNCHPAD_IMAGE (for example launchpad-platform:v0.1.0). The Compose build
passes these metadata values into the platform binary and OCI labels.
For production-like evaluation, pin LAUNCHPAD_GO_IMAGE by verified digest
and pin the PostgreSQL image using a reviewed Compose override. The source
bundle is reproducible; OCI builds also depend on base-image bytes, module
availability and the container engine and are not claimed bit-reproducible.

Follow the [self-hosted installation guide](../platform/README.md) and
[operational readiness checklist](../../docs/operational-readiness.md).
The same source bundle supports local upgrade/rollback with the existing
backup/restore tooling. Cloud execution remains disabled.
