// The synthetic data a Launchpad demonstration installation is filled with.
//
// This module is PURE: it does no I/O and reads no environment, so its output is deterministic for a given clock and
// can be unit tested (web/console/test/demo-plan.test.ts). Everything here is invented. Hostnames use the reserved
// example.test domain, the AWS account number is the documentation example, and digests and commits are derived from
// fixed seed strings. Never put a real host, account, person or credential in this file.
import { createHash } from "node:crypto";

export const ORGANIZATION = { id: "demo", slug: "demo", name: "Acme Platform (demo)" };
export const ACCOUNT_ID = "123456789012"; // AWS's documentation example account
export const CI_HOSTS = { woodpecker: "ci.example.test", "github-actions": "github.com" };
export const REGISTRY = "registry.example.test";
export const REGION = "us-east-1";

/** Reports must arrive within the platform's 15 minute late-report window to avoid a "late report" flag. */
export const MAX_REPORT_AGE_MINUTES = 15;

export const users = [
  { key: "avery", username: "avery", email: "avery@example.test", name: "Avery Demo", role: "admin" },
  { key: "morgan", username: "morgan", email: "morgan@example.test", name: "Morgan Demo", role: "member", team: "storefront", teamRole: "developer" },
  { key: "riley", username: "riley", email: "riley@example.test", name: "Riley Demo", role: "member", team: "storefront", teamRole: "viewer" },
];

export const teams = [
  { slug: "platform", name: "Platform Engineering" },
  { slug: "storefront", name: "Storefront" },
  { slug: "data", name: "Data Services" },
];

export const projects = [
  { slug: "storefront-platform", name: "Storefront platform" },
  { slug: "core-services", name: "Core services" },
  { slug: "data-pipelines", name: "Data pipelines" },
];

export const environments = [
  { slug: "dev", name: "Development" },
  { slug: "staging", name: "Staging" },
  { slug: "production", name: "Production" },
];

export const clusters = { dev: "dev-k8s", staging: "staging-k8s", production: "prod-east-k8s" };

/** A service the reporter is NOT set up for is registered but left un-onboarded, to show the first-time empty states. */
export const services = [
  { slug: "checkout-api", name: "Checkout API", team: "storefront", project: "storefront-platform", kind: "kubernetes", ci: "woodpecker", envs: ["dev", "staging", "production"], credentialDays: 85 },
  { slug: "catalog-service", name: "Catalog service", team: "storefront", project: "storefront-platform", kind: "kubernetes", ci: "github-actions", envs: ["dev", "staging", "production"], credentialDays: 60 },
  { slug: "web-storefront", name: "Storefront website", team: "storefront", project: "storefront-platform", kind: "s3", ci: "github-actions", envs: ["staging", "production"], credentialDays: 9 },
  { slug: "payments-gateway", name: "Payments gateway", team: "platform", project: "core-services", kind: "kubernetes", ci: "woodpecker", envs: ["staging", "production"], credentialDays: 70 },
  { slug: "orders-worker", name: "Orders worker", team: "data", project: "data-pipelines", kind: "kubernetes", ci: "woodpecker", envs: ["dev", "production"], credentialDays: 45 },
  { slug: "notifications-service", name: "Notifications service", team: "platform", project: "core-services", kind: "kubernetes", ci: "github-actions", envs: ["dev"], onboarded: false },
];

/**
 * Extra reporting identities that leave reporting configuration in a known, instructive state, so the reporting
 * diagnostics, the guided onboarding and the machine identity pages can be seen with complete and incomplete setups.
 * Each is for one service and environment and is built from `steps`, run in order through the public API. `expect`
 * lists issue codes the diagnostic must contain for that pair (an empty list means the configuration is complete).
 * None of them reports a deployment. "Orders worker reporter (second identity)" has complete configuration but has
 * never reported, while another identity has reported for the same pair.
 *
 * An EXPIRED credential cannot be seeded: the API accepts only a future expiry. Expiry is covered by unit tests and by
 * the existing credential that is about to expire (web-storefront).
 */
export const diagnosticScenarios = [
  { key: "no-release-grant", name: "Payments gateway reporter (no release grant)", service: "payments-gateway", env: "staging", ci: "woodpecker", steps: [{ grant: "report" }, { credential: ["report"] }], expect: ["release_grant_missing"] },
  { key: "grant-added-later", name: "Catalog reporter (release grant added later)", service: "catalog-service", env: "dev", ci: "github-actions", steps: [{ grant: "report" }, { credential: ["report"] }, { grant: "release" }], expect: ["release_scope_not_covered"] },
  { key: "credential-revoked", name: "Storefront website reporter (credential revoked)", service: "web-storefront", env: "staging", ci: "github-actions", steps: [{ grant: "report" }, { grant: "release" }, { credential: ["report", "release"] }, { revokeCredential: 0 }], expect: ["no_active_credentials"] },
  { key: "grant-revoked", name: "Payments gateway reporter (reporting grant revoked)", service: "payments-gateway", env: "production", ci: "woodpecker", steps: [{ grant: "report" }, { grant: "release" }, { credential: ["report", "release"] }, { revokeGrant: "report" }], expect: ["observation_grant_revoked"] },
  { key: "split-credentials", name: "Checkout reporter (separate credentials)", service: "checkout-api", env: "dev", ci: "woodpecker", steps: [{ grant: "report" }, { grant: "release" }, { credential: ["report"] }, { credential: ["release"] }], expect: ["combined_credential_missing"] },
  { key: "second-identity", name: "Orders worker reporter (second identity)", service: "orders-worker", env: "dev", ci: "woodpecker", steps: [{ grant: "report" }, { grant: "release" }, { credential: ["report", "release"] }], expect: [] },
  { key: "disabled", name: "Retired reporter (disabled)", service: "checkout-api", env: "staging", ci: "woodpecker", steps: [{ grant: "report" }, { grant: "release" }, { credential: ["report", "release"] }, { disable: true }], expect: ["identity_disabled"] },
];

/**
 * Source-control provider connections. The token variables named here are NOT set in the demonstration platform and
 * nothing is on its credential allowlist, so verifying a link routed through Forgejo or Gitea fails with "not
 * configured": the missing-operator-setup case, on purpose. The hosts are reserved example.test names and never contacted.
 */
export const providerConnections = [
  { key: "forgejo", name: "Team Forgejo (demo)", type: "forgejo", configuration: { base_url: "https://scm.example.test:8443/git" }, references: { access_token: "env:DEMO_FORGEJO_TOKEN" } },
  { key: "gitea", name: "Lab Gitea (demo)", type: "gitea", configuration: { base_url: "https://gitea.example.test" }, references: { access_token: "env:DEMO_GITEA_TOKEN" } },
  { key: "github", name: "Corporate GitHub (demo)", type: "github", configuration: { app_id: "123456", endpoint: "https://api.github.com" }, references: { private_key: "env:DEMO_GITHUB_APP_KEY" } },
];

/** Repository links, one routed through each kind of connection and one left on the original GitHub routing. */
export const repositoryLinks = [
  { service: "checkout-api", url: "https://github.com/example/checkout-api", path: ".", via: null },
  { service: "checkout-api", url: "https://scm.example.test:8443/git/storefront/checkout-api", path: "deploy", via: "forgejo" },
  { service: "catalog-service", url: "https://gitea.example.test/storefront/catalog-service", path: ".", via: "gitea" },
  { service: "payments-gateway", url: "https://scm.example.test:8443/git/platform/payments-gateway", path: ".", via: "forgejo" },
];

/**
 * Extra, quiet services so the catalog has more than one page. Off by default (the demonstration stays small); turn on with
 * LAUNCHPAD_DEMO_FILLER_SERVICES=N (0 to 200). They belong to the platform team, which the demonstration team member and
 * viewer are not part of, and they are never reported on.
 */
export function fillerServices(count) {
  const n = Math.max(0, Math.min(200, Math.trunc(Number(count) || 0)));
  return Array.from({ length: n }, (_, i) => {
    const id = String(i + 1).padStart(2, "0");
    return { slug: `sandbox-${id}`, name: `Sandbox service ${id}`, team: "platform", envs: ["dev"] };
  });
}

export function sourceFor(service) {
  return { system: service.ci, instance: CI_HOSTS[service.ci] };
}

export function onboardedServices() {
  return services.filter((s) => s.onboarded !== false);
}

/** Where a service's deployment for one environment is registered to go. */
export function destinationFor(service, env) {
  if (service.kind === "s3") {
    return { type: "aws-s3", locator: { account_id: ACCOUNT_ID, region: REGION, bucket: `acme-${service.slug}-${env}`, prefix: "" } };
  }
  return {
    type: "kubernetes",
    locator: { cluster_id: clusters[env], namespace: service.slug.split("-")[0], workload_kind: "deployment", workload_name: service.slug },
  };
}

const digest = (seed) => "sha256:" + createHash("sha256").update(seed).digest("hex");
const commit = (seed) => createHash("sha1").update(seed).digest("hex");

/** The release a pipeline registers for build number `n` of a service. */
export function releaseFor(service, n) {
  const artifact =
    service.kind === "s3"
      ? {
          name: "site",
          type: "static-bundle",
          digest: digest(`${service.slug}-bundle-${n}`),
          media_type: "application/zip",
          locator: { bucket: "acme-artifacts", key: `${service.slug}/site.zip`, version_id: createHash("md5").update(`${service.slug}${n}`).digest("hex").slice(0, 20) },
        }
      : {
          name: "image",
          type: "oci-image",
          digest: digest(`${service.slug}-image-${n}`),
          media_type: "application/vnd.oci.image.manifest.v1+json",
          locator: { registry: REGISTRY, repository: `acme/${service.slug}` },
        };
  return { source_commit: commit(`${service.slug}-${n}`), artifacts: [artifact] };
}

/**
 * Deployment observations, oldest first. `outcome` is one of succeeded, failed, rolled_back, no_change, in_progress,
 * or disputed (two finishing reports that disagree: the platform shows the evidence, not a verdict).
 * `registered: false` reports a release that was never registered, which Launchpad flags as unmatched.
 */
export const observations = [
  // `reference: false` marks a report from before pipeline references existed (or from a pipeline that does not send one).
  { service: "checkout-api", env: "dev", build: 1, run: 211, outcome: "succeeded", reference: false },
  { service: "checkout-api", env: "staging", build: 1, run: 212, outcome: "succeeded" },
  { service: "checkout-api", env: "production", build: 1, run: 213, outcome: "succeeded" },
  { service: "checkout-api", env: "dev", build: 2, run: 218, outcome: "succeeded" },
  { service: "checkout-api", env: "staging", build: 2, run: 219, outcome: "failed" },
  // The same pipeline run, tried again: attempt 2 is a separate observation with its own outcome.
  { service: "checkout-api", env: "staging", build: 2, run: 219, attempt: 2, outcome: "succeeded" },
  { service: "catalog-service", env: "dev", build: 1, run: 540, outcome: "succeeded", reference: false },
  { service: "catalog-service", env: "staging", build: 1, run: 541, outcome: "succeeded" },
  { service: "catalog-service", env: "production", build: 1, run: 542, outcome: "succeeded" },
  { service: "catalog-service", env: "production", build: 2, run: 551, outcome: "rolled_back" },
  { service: "web-storefront", env: "staging", build: 1, run: 88, outcome: "succeeded", reference: false },
  { service: "web-storefront", env: "production", build: 1, run: 89, outcome: "succeeded" },
  { service: "payments-gateway", env: "staging", build: 1, run: 63, outcome: "succeeded" },
  { service: "payments-gateway", env: "production", build: 1, run: 64, outcome: "no_change" },
  { service: "orders-worker", env: "dev", build: 1, run: 301, outcome: "succeeded" },
  { service: "orders-worker", env: "production", build: 1, run: 302, outcome: "succeeded" },
  { service: "orders-worker", env: "production", build: 2, run: 309, outcome: "in_progress" },
  { service: "payments-gateway", env: "staging", build: 2, run: 66, outcome: "disputed" },
  { service: "payments-gateway", env: "production", build: 99, run: 70, outcome: "succeeded", registered: false },
];

export const OUTCOMES = ["succeeded", "failed", "rolled_back", "no_change", "in_progress", "disputed"];

/**
 * When each observation finished, in minutes before `now`. Spread over the last ~11 minutes, newest last, and always
 * inside MAX_REPORT_AGE_MINUTES (the start event is three minutes earlier than the finish).
 */
export function finishedMinutesAgo(index, total = observations.length) {
  const span = 10;
  return 1 + Math.round(((total - 1 - index) / Math.max(total - 1, 1)) * span);
}

const iso = (now, minutesAgo) => new Date(now.getTime() - minutesAgo * 60_000).toISOString().replace(/\.\d{3}Z$/, "Z");

/** The run id real reporters send: a SHA-256 of "<repository>:<pipeline number>:deploy". */
/**
 * What the pipeline reports about itself (`run.reference`): a name, a repository and run number, a workflow and a link on the
 * registered CI host. Invented, on reserved or documentation hosts.
 */
export function pipelineReference(service, runNumber) {
  const index = services.findIndex((s) => s.slug === service.slug) + 1;
  const repository = `acme/${service.slug}`;
  if (service.ci === "github-actions") {
    return { repository, workflow: "deploy", number: String(runNumber), label: `Run #${runNumber}`, url: `https://${CI_HOSTS["github-actions"]}/${repository}/actions/runs/${1_000_000 + runNumber}` };
  }
  return { repository, workflow: "deploy", number: String(runNumber), label: `Pipeline #${runNumber}`, url: `https://${CI_HOSTS.woodpecker}/repos/${index}/pipeline/${runNumber}` };
}

export function runIdFor(service, runNumber) {
  return createHash("sha256").update(`acme/${service.slug}:${runNumber}:deploy`).digest("hex");
}

/**
 * The request body for one observation. `ids` maps slugs to IDs: { services, environments, bindings } where bindings
 * is keyed "<service>/<env>" to { id, revision }.
 */
export function observationRequest(obs, index, ids, now = new Date()) {
  const service = services.find((s) => s.slug === obs.service);
  if (!service) throw new Error(`unknown service ${obs.service}`);
  const release = releaseFor(service, obs.build);
  const artifact = release.artifacts[0];
  const source = sourceFor(service);
  const finish = obs.outcome === "in_progress" ? 4 : finishedMinutesAgo(index);
  const events = [{ event_id: "start", sequence: 1, kind: "started", occurred_at: iso(now, finish + 3), data: {} }];
  const done = (data) => events.push({ event_id: "finish", sequence: 2, kind: "finished", occurred_at: iso(now, finish), data });
  if (obs.outcome === "succeeded") done({ result: "succeeded", destination_effect: "changed" });
  else if (obs.outcome === "no_change") done({ result: "no_change", destination_effect: "unchanged" });
  else if (obs.outcome === "failed") done({ result: "failed", destination_effect: "unknown", failure: { code: "health" } });
  else if (obs.outcome === "rolled_back") {
    done({ result: "rolled_back", destination_effect: "restored", failure: { code: "health" }, rollback: { attempted: true, verified: true } });
  } else if (obs.outcome === "disputed") {
    // The same run reports success and then failure. Launchpad derives "disputed" and keeps both.
    done({ result: "succeeded", destination_effect: "changed" });
    events.push({ event_id: "finish-retry", sequence: 3, kind: "finished", occurred_at: iso(now, Math.max(finish - 1, 0)), data: { result: "failed", destination_effect: "unknown", failure: { code: "health" } } });
  } else if (obs.outcome !== "in_progress") throw new Error(`unknown outcome ${obs.outcome}`);
  const binding = ids.bindings[`${obs.service}/${obs.env}`];
  return {
    schema: 1,
    source,
    run: { id: runIdFor(service, obs.run), attempt: obs.attempt ?? 1, job: "deploy", ...(obs.reference === false ? {} : { reference: pipelineReference(service, obs.run) }) },
    kind: "deploy",
    target: { service: { id: ids.services[obs.service] }, environment: { id: ids.environments[obs.env] } },
    release: { artifacts: [{ name: artifact.name, type: artifact.type, digest: artifact.digest }], sources: [{ commit: release.source_commit }] },
    destination: destinationFor(service, obs.env),
    binding: { id: binding.id, revision: binding.revision ?? 1 },
    events,
  };
}
