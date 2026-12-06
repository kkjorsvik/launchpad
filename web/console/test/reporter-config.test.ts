import { describe, expect, it } from "vitest";
import { reporterConfig, targetPath, workloadFor, type ReporterConfigInput } from "../src/pages/onboarding/reporter-config";

const kubernetes = { id: "binding_k8s", revision: 3, destinationType: "kubernetes", locator: { cluster_id: "homelab-k3s", namespace: "sites", workload_kind: "deployment", workload_name: "website" } };
const ecs = { id: "binding_ecs", revision: 1, destinationType: "aws-ecs", locator: { account_id: "123456789012", region: "us-east-1", cluster: "prod", service: "checkout" } };
const s3 = { id: "binding_s3", revision: 7, destinationType: "aws-s3", locator: { account_id: "123456789012", region: "us-east-1", bucket: "example-site", prefix: "www" } };
const input = (binding: ReporterConfigInput["binding"], system = "github-actions", instance = "github.com"): ReporterConfigInput => ({ serviceId: "svc_catalog", environmentId: "env_prod", binding, source: { system, instance }, apiOrigin: "https://launchpad.example.com" });
const target = (config: ReturnType<typeof reporterConfig>) => JSON.parse(config.target.text);

describe("the reporter target file follows the documented contract", () => {
  it("pins the exact binding revision and the identity's registered source", () => {
    const parsed = target(reporterConfig(input(kubernetes)));
    expect(parsed.header).toEqual({
      schema: 1,
      source: { system: "github-actions", instance: "github.com" },
      kind: "deploy",
      target: { service: { id: "svc_catalog" }, environment: { id: "env_prod" } },
      destination: { type: "kubernetes", locator: kubernetes.locator },
      binding: { id: "binding_k8s", revision: 3 },
    });
  });

  it("describes an OCI image for Kubernetes and ECS, and a static bundle for S3, with the reviewed media types", () => {
    for (const binding of [kubernetes, ecs]) {
      const { artifact } = target(reporterConfig(input(binding)));
      expect(artifact).toMatchObject({ name: "image", type: "oci-image", media_type: "application/vnd.oci.image.manifest.v1+json" });
      expect(Object.keys(artifact.locator).sort()).toEqual(["registry", "repository"]);
    }
    const { artifact } = target(reporterConfig(input(s3)));
    expect(artifact).toMatchObject({ name: "site", type: "static-bundle", media_type: "application/zip" });
    expect(Object.keys(artifact.locator).sort()).toEqual(["bucket", "key"]);
  });

  it("marks everything the pipeline owner must fill in, rather than inventing it", () => {
    expect(reporterConfig(input(kubernetes)).target.placeholders).toEqual(["REPLACE_REGISTRY", "REPLACE_REPOSITORY"]);
    expect(reporterConfig(input(s3)).target.placeholders).toEqual(["REPLACE_ARTIFACT_BUCKET", "REPLACE_PATH/build.zip"]);
  });

  it("puts the destination's own locator in the header, for ECS and S3 as well", () => {
    expect(target(reporterConfig(input(ecs))).header.destination).toEqual({ type: "aws-ecs", locator: ecs.locator });
    expect(target(reporterConfig(input(s3))).header.destination).toEqual({ type: "aws-s3", locator: s3.locator });
  });

  it("is a different file for a different workload, and uses the stable path the snippets reference", () => {
    const [a, b, c] = [kubernetes, ecs, s3].map((binding) => reporterConfig(input(binding)));
    expect(new Set([a!.target.text, b!.target.text, c!.target.text]).size).toBe(3);
    expect(a!.target.filename).toBe(targetPath);
    for (const config of [a!, b!, c!]) expect(config.snippet.text).toContain(targetPath);
  });
});

describe("workloads", () => {
  it("maps each destination type, and falls back for a type this console does not know", () => {
    expect(workloadFor("kubernetes")).toBe("kubernetes");
    expect(workloadFor("aws-ecs")).toBe("ecs");
    expect(workloadFor("aws-s3")).toBe("s3");
    expect(workloadFor("future")).toBe("other");
  });
});

describe("the CI snippets", () => {
  it("uses the real wrapper and flags for each workload", () => {
    const k8s = reporterConfig(input(kubernetes)).snippet.text;
    expect(k8s).toContain("examples/reporting/prepare.py");
    expect(k8s).toContain("examples/reporting/observe.py");
    expect(k8s).toContain('--digest "$IMAGE_DIGEST"');
    expect(k8s).toContain("./ci/deploy-kubernetes");
    expect(reporterConfig(input(ecs)).snippet.text).toContain("./ci/deploy-ecs");
    const s3Text = reporterConfig(input(s3)).snippet.text;
    expect(s3Text).toContain('--digest "$BUNDLE_DIGEST" --object-version "$BUNDLE_VERSION"');
    expect(s3Text).toContain("./ci/deploy-s3");
  });

  it("is written for the CI system the identity is registered for", () => {
    const github = reporterConfig(input(kubernetes, "github-actions"));
    expect(github.snippet.title).toBe("GitHub Actions step");
    expect(github.snippet.text).toContain("${{ secrets.LAUNCHPAD_MACHINE_CREDENTIAL }}");
    expect(github.snippet.text).toContain('--attempt "$GITHUB_RUN_ATTEMPT"');
    const woodpecker = reporterConfig(input(kubernetes, "woodpecker", "ci.example.com"));
    expect(woodpecker.snippet.text).toContain("from_secret: launchpad_machine_credential");
    expect(woodpecker.snippet.text).toContain("$CI_REPO:$CI_PIPELINE_NUMBER");
    const jenkins = reporterConfig(input(kubernetes, "jenkins", "jenkins.example.com"));
    expect(jenkins.snippet.text).toContain("withCredentials");
    expect(jenkins.snippet.text).toContain("$JOB_NAME:$BUILD_NUMBER");
    const other = reporterConfig(input(kubernetes, "gitlab-ci", "gitlab.example.com"));
    expect(other.snippet.title).toContain("any CI system");
    expect(other.snippet.text).toContain("Inject LAUNCHPAD_MACHINE_CREDENTIAL");
  });

  it("never lets a reporting failure block the deployment: on failure it unsets the credential and deploys as before", () => {
    for (const system of ["github-actions", "woodpecker", "jenkins", "gitlab-ci"]) {
      for (const binding of [kubernetes, ecs, s3]) {
        const text = reporterConfig(input(binding, system)).snippet.text;
        const lines = text.split("\n");
        const elseAt = lines.findIndex((line) => line.trim() === "else");
        expect(elseAt, `${system} ${binding.destinationType}`).toBeGreaterThan(-1);
        expect(lines.slice(elseAt).join("\n")).toContain("unset LAUNCHPAD_MACHINE_CREDENTIAL LAUNCHPAD_MACHINE_CREDENTIAL_FILE");
        expect(lines.slice(elseAt).join("\n")).toMatch(/\.\/ci\/deploy-/);
      }
    }
  });

  it("turns shell tracing off around the credential", () => {
    for (const system of ["github-actions", "woodpecker", "jenkins", "gitlab-ci"]) expect(reporterConfig(input(kubernetes, system)).snippet.text).toContain("set +x");
  });
});

describe("no generated text can contain a credential", () => {
  const everything = (config: ReturnType<typeof reporterConfig>) => [config.target.text, config.snippet.text, config.verify, ...config.variables.flatMap((variable) => [variable.name, variable.value ?? "", variable.note])].join("\n");

  it("takes no credential input, and the credential variable has no value", () => {
    const config = reporterConfig(input(kubernetes));
    const credential = config.variables.find((variable) => variable.name === "LAUNCHPAD_MACHINE_CREDENTIAL")!;
    expect(credential.value).toBeNull();
    expect(credential.note).toContain("not part of any generated text");
    expect(reporterConfig.length).toBe(1);
  });

  it("holds no credential-shaped text for any workload and CI system", () => {
    for (const system of ["github-actions", "woodpecker", "jenkins", "gitlab-ci"]) {
      for (const binding of [kubernetes, ecs, s3]) {
        const text = everything(reporterConfig(input(binding, system)));
        expect(text).not.toMatch(/lpm1/i);
        // A secret reference such as `from_secret: launchpad_machine_credential` names where the value lives; it is not a value.
        expect(text.replaceAll("launchpad_machine_credential", "REF")).not.toMatch(/(secret|token|password)\s*[:=]\s*["']?[A-Za-z0-9+/=_-]{16,}/i);
        // The only mention of the credential variable is its name, in a secret reference or an unset.
        for (const line of text.split("\n").filter((l) => l.includes("LAUNCHPAD_MACHINE_CREDENTIAL"))) expect(line).not.toMatch(/LAUNCHPAD_MACHINE_CREDENTIAL\s*[:=]\s*["']?[A-Za-z0-9]{12,}/);
      }
    }
  });

  it("carries only the trusted origin as a value", () => {
    const config = reporterConfig(input(kubernetes));
    expect(config.variables.filter((variable) => variable.value !== null).map((variable) => variable.value)).toEqual(["https://launchpad.example.com"]);
  });

  it("offers the identity check as the one command to run first", () => {
    expect(reporterConfig(input(kubernetes)).verify).toBe("launchpad-report identity");
  });
});

describe("guidance goes only as far as the reviewed examples do", () => {
  it("lists what must exist before the step can run, the same for every workload", () => {
    for (const binding of [kubernetes, ecs, s3]) {
      const { prerequisites } = reporterConfig(input(binding));
      expect(prerequisites.join("\n")).toContain("launchpad-report binary");
      expect(prerequisites.join("\n")).toContain("packaging/release/README.md");
      expect(prerequisites.join("\n")).toContain("prepare.py and observe.py copied from examples/reporting");
      expect(prerequisites.join("\n")).toContain("relative to your checkout");
      expect(prerequisites.join("\n")).toContain("unchanged");
    }
  });

  it("has no qualification for the workloads that have a reviewed example", () => {
    expect(reporterConfig(input(kubernetes)).qualifications).toEqual([]);
    expect(reporterConfig(input(s3)).qualifications).toEqual([]);
  });

  it("qualifies ECS plainly: there is no reviewed example, the deploy command is a placeholder, and the digest is the person's responsibility", () => {
    const text = reporterConfig(input(ecs)).qualifications.join("\n");
    expect(text).toContain("There is no reviewed ECS example in examples/reporting");
    expect(text).toContain("Kubernetes and S3");
    expect(text).toContain("have not been exercised against an ECS pipeline");
    expect(text).toContain("./ci/deploy-ecs is a placeholder");
    expect(text).toContain("Launchpad does not provide it");
    expect(text).toContain("Do not use launchpad-release");
    expect(text).toContain("it executes deployments");
    expect(text).toContain("manifest or index digest of the image your ECS task definition actually runs, never a tag");
    expect(text).toContain("Launchpad does not read the task definition or the running service");
    expect(text).toContain("has not checked that the service exists");
  });

  it("does not describe ECS as an existing template anywhere", () => {
    for (const system of ["github-actions", "woodpecker", "jenkins", "gitlab-ci"]) {
      const config = reporterConfig(input(ecs, system));
      expect([config.snippet.text, ...config.variables.map((variable) => variable.note)].join("\n")).not.toMatch(/reviewed template for ecs/i);
    }
  });

  it("qualifies a destination type it has no example for, instead of presenting a Kubernetes example as its own", () => {
    const config = reporterConfig(input({ id: "b", revision: 1, destinationType: "future-type", locator: { x: "y" } }));
    expect(config.workload).toBe("other");
    expect(config.qualifications.join("\n")).toContain("no reviewed example");
  });
});
