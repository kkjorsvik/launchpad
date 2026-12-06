// Non-secret reporter configuration for the guided onboarding. It follows the real
// contracts in platform/reporting/README.md and examples/reporting: a reviewed target
// file read by prepare.py, and a wrapper (observe.py) around the pipeline's own
// deployment command that calls launchpad-report.
//
// Nothing here can contain a credential. The functions take no credential
// argument, so there is nothing to leak; the generated text names the CI secret
// the credential must be stored in, and the credential's value is never part of
// any file, snippet or example. Destination locators, service and environment IDs
// and binding revisions are identities, not secrets.
import type { DestinationBinding } from "../../api/contract";

export type Workload = "kubernetes" | "ecs" | "s3" | "other";

export interface ReporterConfigInput {
  serviceId: string;
  environmentId: string;
  /** The administrator binding: the exact revision is pinned in the header, as the reporter docs require. */
  binding: Pick<DestinationBinding, "id" | "revision" | "destinationType" | "locator">;
  /** The identity's registered source. The reports' source must match it exactly. */
  source: { system: string; instance: string };
  /** The trusted HTTPS origin of this Launchpad. */
  apiOrigin: string;
}

export function workloadFor(destinationType: string): Workload {
  switch (destinationType) {
    case "kubernetes":
      return "kubernetes";
    case "aws-ecs":
      return "ecs";
    case "aws-s3":
      return "s3";
    default:
      return "other";
  }
}

export const targetPath = "ci/launchpad-target.json";

export interface ReporterConfig {
  workload: Workload;
  /** The reviewed target file, as text. Contains placeholders the pipeline owner must replace. */
  target: { filename: string; text: string; placeholders: string[] };
  /** Variables the reporter reads. The credential's row carries no value on purpose. */
  variables: { name: string; value: string | null; note: string }[];
  /** A CI job step in the CI system the identity is registered for. */
  snippet: { title: string; language: string; text: string };
  /** The one command that proves the credential and source before any deployment depends on it. */
  verify: string;
}

function artifactFor(workload: Workload): Record<string, unknown> {
  if (workload === "s3") {
    return { name: "site", type: "static-bundle", media_type: "application/zip", locator: { bucket: "REPLACE_ARTIFACT_BUCKET", key: "REPLACE_PATH/build.zip" } };
  }
  return { name: "image", type: "oci-image", media_type: "application/vnd.oci.image.manifest.v1+json", locator: { registry: "REPLACE_REGISTRY", repository: "REPLACE_REPOSITORY" } };
}

/** Everything the pipeline owner must still fill in, so the UI can list it. */
function placeholdersIn(value: unknown): string[] {
  const found = new Set<string>();
  const walk = (item: unknown): void => {
    if (typeof item === "string" && item.startsWith("REPLACE_")) found.add(item);
    else if (item && typeof item === "object") Object.values(item).forEach(walk);
  };
  walk(value);
  return [...found].sort();
}

interface Variant {
  prepare: string;
  deploy: string;
  digestNote: string;
}

function variantFor(workload: Workload): Variant {
  if (workload === "s3") {
    return {
      prepare: '--digest "$BUNDLE_DIGEST" --object-version "$BUNDLE_VERSION"',
      deploy: './ci/deploy-s3 "$BUNDLE_VERSION" "$BUNDLE_DIGEST"',
      digestNote: "BUNDLE_DIGEST is the SHA-256 of the exact archive bytes; BUNDLE_VERSION is the immutable object version of that archive in your versioned artifacts bucket.",
    };
  }
  return {
    prepare: '--digest "$IMAGE_DIGEST"',
    deploy: workload === "ecs" ? './ci/deploy-ecs "$IMAGE_DIGEST"' : workload === "kubernetes" ? './ci/deploy-kubernetes "$IMAGE_DIGEST"' : './ci/existing-deploy "$IMAGE_DIGEST"',
    digestNote: "IMAGE_DIGEST is the registry manifest or index digest your deployment actually uses, never a tag or a local image ID.",
  };
}

function githubSnippet(workload: Workload, apiOrigin: string): string {
  const v = variantFor(workload);
  const inputs = workload === "s3" ? ["BUNDLE_DIGEST: ${{ steps.build.outputs.sha256_digest }}", "BUNDLE_VERSION: ${{ steps.build.outputs.object_version }}"] : ["IMAGE_DIGEST: ${{ steps.build.outputs.digest }}"];
  return [
    "# Add to an existing trusted job after its build step. Never run on untrusted pull requests.",
    "# Set the repository variable LAUNCHPAD_API_URL and the repository secret LAUNCHPAD_MACHINE_CREDENTIAL.",
    `- name: Deploy and report to Launchpad`,
    "  env:",
    `    LAUNCHPAD_API_URL: \${{ vars.LAUNCHPAD_API_URL }}  # ${apiOrigin}`,
    "    LAUNCHPAD_MACHINE_CREDENTIAL: ${{ secrets.LAUNCHPAD_MACHINE_CREDENTIAL }}",
    ...inputs.map((line) => `    ${line}`),
    "  shell: bash",
    "  run: |",
    "    set +x",
    `    if python3 examples/reporting/prepare.py --target ${targetPath} \\`,
    `      --output lp-report --commit "$GITHUB_SHA" ${v.prepare}; then`,
    "      python3 examples/reporting/observe.py --release lp-report/release.json \\",
    '        --header lp-report/header.json --evidence-dir lp-report --run-id "$GITHUB_REPOSITORY_ID:$GITHUB_RUN_ID:$GITHUB_JOB" \\',
    `        --attempt "$GITHUB_RUN_ATTEMPT" -- ${v.deploy}`,
    "    else",
    "      # Reporting could not be prepared: deploy exactly as before, without the credential.",
    "      unset LAUNCHPAD_MACHINE_CREDENTIAL LAUNCHPAD_MACHINE_CREDENTIAL_FILE",
    `      ${v.deploy}`,
    "    fi",
  ].join("\n");
}

function woodpeckerSnippet(workload: Workload, apiOrigin: string): string {
  const v = variantFor(workload);
  const prelude = workload === "s3" ? ['BUNDLE_DIGEST=$(cat bundle-digest.txt)', 'BUNDLE_VERSION=$(cat bundle-version.txt)'] : ["IMAGE_DIGEST=$(cat image-digest.txt)"];
  return [
    "# Add to an existing pipeline. Use a reviewed job image with Python, launchpad-report and your deployment tool.",
    "# Store the credential as the Woodpecker secret launchpad_machine_credential.",
    "steps:",
    "  - name: deploy-and-report",
    "    image: registry.example.com/ci/deployer:reviewed",
    "    environment:",
    `      LAUNCHPAD_API_URL: ${apiOrigin}`,
    "      LAUNCHPAD_MACHINE_CREDENTIAL:",
    "        from_secret: launchpad_machine_credential",
    "    commands:",
    "      - |",
    "        set +x",
    ...prelude.map((line) => `        ${line}`),
    `        if python3 examples/reporting/prepare.py --target ${targetPath} \\`,
    `          --output lp-report --commit "$CI_COMMIT_SHA" ${v.prepare}; then`,
    "          python3 examples/reporting/observe.py --release lp-report/release.json \\",
    '            --header lp-report/header.json --evidence-dir lp-report --run-id "$CI_REPO:$CI_PIPELINE_NUMBER:deploy" \\',
    `            -- ${v.deploy}`,
    "        else",
    "          unset LAUNCHPAD_MACHINE_CREDENTIAL LAUNCHPAD_MACHINE_CREDENTIAL_FILE",
    `          ${v.deploy}`,
    "        fi",
  ].join("\n");
}

function jenkinsSnippet(workload: Workload, apiOrigin: string): string {
  const v = variantFor(workload);
  const prelude = workload === "s3" ? ['BUNDLE_DIGEST=$(cat bundle-digest.txt)', 'BUNDLE_VERSION=$(cat bundle-version.txt)'] : ["IMAGE_DIGEST=$(cat image-digest.txt)"];
  return [
    "// Add inside the existing trusted deploy stage. Store the credential as the Jenkins Secret Text 'launchpad-reporter'.",
    `withEnv(['LAUNCHPAD_API_URL=${apiOrigin}']) {`,
    "    withCredentials([string(credentialsId: 'launchpad-reporter', variable: 'LAUNCHPAD_MACHINE_CREDENTIAL')]) {",
    "        sh '''",
    "          set +x",
    ...prelude.map((line) => `          ${line}`),
    `          if python3 examples/reporting/prepare.py --target ${targetPath} \\`,
    `            --output lp-report --commit "$GIT_COMMIT" ${v.prepare}; then`,
    "            python3 examples/reporting/observe.py --release lp-report/release.json \\",
    '              --header lp-report/header.json --evidence-dir lp-report --run-id "$JOB_NAME:$BUILD_NUMBER:deploy" \\',
    `              -- ${v.deploy}`,
    "          else",
    "            unset LAUNCHPAD_MACHINE_CREDENTIAL LAUNCHPAD_MACHINE_CREDENTIAL_FILE",
    `            ${v.deploy}`,
    "          fi",
    "        '''",
    "    }",
    "}",
  ].join("\n");
}

function genericSnippet(workload: Workload, apiOrigin: string): string {
  const v = variantFor(workload);
  return [
    "# Run inside your existing trusted deploy job. Inject LAUNCHPAD_MACHINE_CREDENTIAL from your CI system's",
    "# secret store; do not write it to a file in the repository or print it.",
    `export LAUNCHPAD_API_URL=${apiOrigin}`,
    "set +x",
    `if python3 examples/reporting/prepare.py --target ${targetPath} \\`,
    `  --output lp-report --commit "$COMMIT_SHA" ${v.prepare}; then`,
    "  python3 examples/reporting/observe.py --release lp-report/release.json \\",
    '    --header lp-report/header.json --evidence-dir lp-report --run-id "$REPOSITORY:$RUN_NUMBER:deploy" \\',
    `    --attempt "$ATTEMPT" -- ${v.deploy}`,
    "else",
    "  unset LAUNCHPAD_MACHINE_CREDENTIAL LAUNCHPAD_MACHINE_CREDENTIAL_FILE",
    `  ${v.deploy}`,
    "fi",
  ].join("\n");
}

export function reporterConfig(input: ReporterConfigInput): ReporterConfig {
  const workload = workloadFor(input.binding.destinationType);
  const target = {
    artifact: artifactFor(workload),
    header: {
      schema: 1,
      source: { system: input.source.system, instance: input.source.instance },
      kind: "deploy",
      target: { service: { id: input.serviceId }, environment: { id: input.environmentId } },
      destination: { type: input.binding.destinationType, locator: { ...input.binding.locator } },
      binding: { id: input.binding.id, revision: input.binding.revision },
    },
  };
  const system = input.source.system;
  const title = system === "github-actions" ? "GitHub Actions step" : system === "woodpecker" ? "Woodpecker step" : system === "jenkins" ? "Jenkins stage" : "Shell, for any CI system";
  const text = system === "github-actions" ? githubSnippet(workload, input.apiOrigin) : system === "woodpecker" ? woodpeckerSnippet(workload, input.apiOrigin) : system === "jenkins" ? jenkinsSnippet(workload, input.apiOrigin) : genericSnippet(workload, input.apiOrigin);
  return {
    workload,
    target: { filename: targetPath, text: JSON.stringify(target, null, 2), placeholders: placeholdersIn(target) },
    variables: [
      { name: "LAUNCHPAD_API_URL", value: input.apiOrigin, note: "The HTTPS origin of this Launchpad. Not a secret. Plain HTTP is refused except explicitly for loopback test setups." },
      { name: "LAUNCHPAD_MACHINE_CREDENTIAL", value: null, note: "The credential you issue in the previous step. Store it only in your CI system's secret store. It is deliberately not part of any generated text." },
    ],
    snippet: { title, language: system === "github-actions" || system === "woodpecker" ? "yaml" : system === "jenkins" ? "groovy" : "bash", text },
    verify: "launchpad-report identity",
  };
}

export function digestNote(workload: Workload): string {
  return variantFor(workload).digestNote;
}
