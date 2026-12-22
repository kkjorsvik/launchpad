import { parsePolicyPage } from "../src/api/policy";
// Opt-in contract test against a REAL Launchpad control plane. It is skipped
// unless LAUNCHPAD_CONTRACT_URL and LAUNCHPAD_CONTRACT_TOKEN are set, so the
// normal test run needs no server. It runs this console's own parsers over the
// server's actual JSON, which is what catches drift between the TypeScript
// contract and the Go DTOs that hand-written fixtures cannot.
//
//   LAUNCHPAD_CONTRACT_URL=http://127.0.0.1:8766 \
//   LAUNCHPAD_CONTRACT_TOKEN=<human administrator bearer token> \
//   npm test -- live-contract
//
// The server must already hold at least one reported deployment; see
// docs/web-console.md ("Verifying against a live control plane").
import { describe, expect, it } from "vitest";
import {
  parseDashboardSummary,
  parseRepositoryLink,
  parseReportingDiagnostics,
  parseServiceSummaryPage,
  parseDestinationBinding,
  parseEnvironmentMetadata,
  parseMachineCredentials,
  parseMachineGrants,
  parseMachineIdentities,
  parseMe,
  parseObservationEvent,
  parseObservationRun,
  parsePage,
  parseProviderConnections,
  parseCatalogMetadata,
  parseRegisteredRelease,
  parseService,
  parseRevisionPage,
  parseServices,
} from "../src/api/contract";
import { pipelineLink, pipelineTitle } from "../src/lib/pipeline";
import { changedFields } from "../src/pages/destinations/history";
import { bodies } from "../src/api/writes";
import { onboardingProgress, type IdentityFacts } from "../src/pages/onboarding/model";
import { reporterConfig } from "../src/pages/onboarding/reporter-config";
import { parseServiceDestination, parseServiceDestinations } from "../src/api/contract";
import { parseTeams, parseIssuedCredential, parseMachineCredential, parseMachineGrant, parseMachineIdentity, parseProviderConnection } from "../src/api/contract";

const env = (globalThis as { process?: { env?: Record<string, string | undefined> } }).process?.env ?? {};
const base = env.LAUNCHPAD_CONTRACT_URL;
const token = env.LAUNCHPAD_CONTRACT_TOKEN;

async function send(method: string, path: string, body?: unknown): Promise<{ status: number; json: any }> {
  const response = await fetch(`${base}${path}`, { method, headers: { Authorization: `Bearer ${token}`, Accept: "application/json", ...(body === undefined ? {} : { "Content-Type": "application/json" }) }, ...(body === undefined ? {} : { body: JSON.stringify(body) }) });
  return { status: response.status, json: await response.json().catch(() => null) };
}

async function get(path: string): Promise<unknown> {
  const response = await fetch(`${base}${path}`, { headers: { Authorization: `Bearer ${token}`, Accept: "application/json" } });
  if (!response.ok) throw new Error(`GET ${path} -> ${response.status}`);
  return response.json();
}

describe.skipIf(!base || !token)("live control plane contract", () => {
  it("parses the real dashboard summary for every range and keeps its documented invariants", async () => {
    for (const range of ["24h", "7d", "30d"]) {
      const summary = parseDashboardSummary(await get(`/v1/dashboard/summary?range=${range}`));
      const o = summary.observations;
      expect(summary.window.range).toBe(range);
      // The eight outcomes sum to the total; stale is a subset of in-progress, never an extra outcome.
      expect(o.succeeded + o.failed + o.rolledBack + o.disputed + o.inProgress + o.cancelled + o.noChange + o.refused).toBe(o.total);
      expect(o.stale).toBeLessThanOrEqual(o.inProgress);
      const c = summary.releaseCorrelation;
      expect(c.matched + c.notMatched).toBe(o.total);
      expect(c.artifactsOnly + c.referenceOnly + c.ambiguous + c.unmatched).toBe(c.notMatched);
      expect(summary.byDay.reduce((n, d) => n + d.count, 0)).toBe(o.total);
      expect(summary.bySourceSystem.reduce((n, d) => n + d.count, 0) + summary.otherSourceSystemCount).toBe(o.total);
      expect(summary.byDestinationType.reduce((n, d) => n + d.count, 0)).toBe(o.total);
      expect(summary.recentActivity.length).toBeLessThanOrEqual(10);
      expect(summary.neverReportedServices).toBeLessThanOrEqual(summary.visibleServices);
    }
  });

  it("parses real service summaries, follows the cursor, and finds one service by ID", async () => {
    const all: ReturnType<typeof parseServiceSummaryPage>["items"] = [];
    let after = "";
    for (let i = 0; i < 50; i += 1) {
      const page = parseServiceSummaryPage(await get(`/v1/service-summaries?range=7d&limit=2${after ? `&after=${encodeURIComponent(after)}` : ""}`));
      expect(page.items.length).toBeLessThanOrEqual(2);
      all.push(...page.items);
      if (!page.nextAfter) break;
      after = page.nextAfter;
    }
    expect(all.length).toBeGreaterThan(0);
    const ids = all.map((i) => i.service.id);
    expect(ids).toEqual([...ids].sort()); // service ID order
    expect(new Set(ids).size).toBe(ids.length);
    for (const item of all) {
      expect(item.neverReported).toBe(item.lastReceivedAt === null);
      expect(item.observations.stale).toBeLessThanOrEqual(item.observations.inProgress);
    }
    const one = parseServiceSummaryPage(await get(`/v1/service-summaries?service_id=${encodeURIComponent(all[0]!.service.id)}`));
    expect(one.items.map((i) => i.service.id)).toEqual([all[0]!.service.id]);
    expect((await send("GET", "/v1/service-summaries?service_id=svc_does_not_exist")).status).toBe(404);
    expect((await send("GET", "/v1/dashboard/summary?range=1y")).status).toBe(400);
  });

  it("parses real service and environment lists", async () => {
    expect(parseServices(await get("/v1/services")).length).toBeGreaterThan(0);
    expect(parseEnvironmentMetadata(await get("/v1/environment-metadata")).length).toBeGreaterThan(0);
    expect(parseMe(await get("/v1/me")).role).toBe("admin");
  });

  it("parses every real observation, its detail view, and its events", async () => {
    const list = parsePage(await get("/v1/deployment-observations?limit=100"), "list", parseObservationRun);
    expect(list.items.length).toBeGreaterThan(0);
    const states = new Set<string>();
    for (const run of list.items) {
      states.add(run.derived.state);
      expect(run.provenance).toBe("externally_observed");
      expect(run.authorizationAssessment).toBe("not_evaluated");
      expect(run.verified).toEqual([]);
      const query = new URLSearchParams({ service_id: run.derived.serviceId, environment_id: run.derived.environmentId, observation_id: run.id });
      const decisions = parsePolicyPage(await get(`/v1/policy-decisions?${query}`));
      expect(decisions.schedule).toBeNull();
      query.delete("observation_id");
      const pair = parsePolicyPage(await get(`/v1/policy-decisions?${query}`));
      expect(pair.schedule).toEqual({ state: "never_enabled", last: null, activity: [] });
      expect(decisions.items.every(d => d.observation === run.id)).toBe(true);
      const detail = parseObservationRun(await get(`/v1/deployment-observations/${run.id}`));
      expect(detail.id).toBe(run.id);
      expect(detail.derived.eventCount).toBe(run.derived.eventCount);
      const events = parsePage(await get(`/v1/deployment-observations/${run.id}/events`), "events", parseObservationEvent);
      expect(events.items.length).toBe(run.derived.eventCount);
    }
    console.log(`live contract: parsed ${list.items.length} observations covering states: ${[...states].sort().join(", ")}`);
  });

  it("parses filtered and paginated lists", async () => {
    const first = parsePage(await get("/v1/deployment-observations?limit=1"), "page", parseObservationRun);
    expect(first.items).toHaveLength(1);
    if (first.nextAfter) {
      const second = parsePage(await get(`/v1/deployment-observations?limit=1&after=${encodeURIComponent(first.nextAfter)}`), "page", parseObservationRun);
      expect(second.items[0]?.id).not.toBe(first.items[0]?.id);
    }
    parsePage(await get("/v1/deployment-observations?state=failed"), "filtered", parseObservationRun);
  });

  it("parses the real release history through the server's keyset pagination, including typed and legacy artifacts", async () => {
    const serviceList = parseServices(await get("/v1/services"));
    const seen = new Set<string>();
    let total = 0;
    for (const service of serviceList) {
      const full: string[] = [];
      let after: string | null = null;
      let pages = 0;
      do {
        // A page size of 2 forces several pages out of the seeded history.
        const query: string = `limit=2${after ? `&after=${encodeURIComponent(after)}` : ""}`;
        const page = parsePage(await get(`/v1/services/${service.id}/releases?${query}`), "releases", parseRegisteredRelease);
        pages += 1;
        expect(page.items.length).toBeLessThanOrEqual(2);
        for (const release of page.items) {
          full.push(release.id);
          total += 1;
          expect(release.serviceId).toBe(service.id);
          expect(release.artifacts.length).toBeGreaterThan(0);
          for (const artifact of release.artifacts) {
            seen.add(artifact.type);
            expect(artifact.digest).toMatch(/^sha256:[0-9a-f]{64}$/);
          }
        }
        after = page.nextAfter;
      } while (after && pages < 50);
      expect(new Set(full).size).toBe(full.length);
      // The legacy no-query array lists the same releases in the same order.
      expect((await get(`/v1/services/${service.id}/releases`) as { id: string }[]).map((release) => release.id)).toEqual(full);
    }
    expect(total).toBeGreaterThan(2);
    console.log(`live contract: parsed ${total} releases with artifact types: ${[...seen].sort().join(", ")}`);
  });

  it("reads one service and one release through the scoped detail endpoints, and 404s on a foreign pair", async () => {
    const [service] = parseServices(await get("/v1/services"));
    expect(parseService(await get(`/v1/services/${service!.id}`))).toEqual(service);
    const first = parsePage(await get(`/v1/services/${service!.id}/releases?limit=1`), "releases", parseRegisteredRelease).items[0]!;
    expect(parseRegisteredRelease(await get(`/v1/services/${service!.id}/releases/${first.id}`))).toEqual(first);
    const missing = await fetch(`${base}/v1/services/${service!.id}/releases/rel_does_not_exist`, { headers: { Authorization: `Bearer ${token}` } });
    expect(missing.status).toBe(404);
  });

  it("resolves team and project names from the scoped catalog metadata", async () => {
    const metadata = parseCatalogMetadata(await get("/v1/catalog-metadata"));
    const owners = new Set(parseServices(await get("/v1/services")).map((service) => service.owningTeamId));
    for (const owner of owners) expect(metadata.teams.some((team) => team.id === owner)).toBe(true);
    // Only records referenced by visible services are returned, never the whole directory.
    expect(metadata.teams.length).toBeLessThanOrEqual(owners.size);
  });

  it("links every observation matched to a release to a release the registry actually lists", async () => {
    const runs = parsePage(await get("/v1/deployment-observations?limit=100"), "list", parseObservationRun).items;
    let linked = 0;
    for (const run of runs) {
      const releaseId = run.derived.release.id;
      if (!releaseId) continue;
      linked += 1;
      expect(parseRegisteredRelease(await get(`/v1/services/${run.derived.serviceId}/releases/${releaseId}`)).id).toBe(releaseId);
      const filtered = parsePage(await get(`/v1/deployment-observations?service_id=${run.derived.serviceId}&release_id=${releaseId}`), "filtered", parseObservationRun);
      expect(filtered.items.some((item) => item.id === run.id)).toBe(true);
    }
    expect(linked).toBeGreaterThan(0);
  });

  it("parses the real destination bindings, their immutable revision history, and the history's changes", async () => {
    // The administrator inventory, a page of two at a time, must visit every binding exactly once in the server's order.
    const bindings: ReturnType<typeof parseDestinationBinding>[] = [];
    let cursor: string | null = null;
    for (let pages = 0; pages < 50; pages += 1) {
      const query: string = `limit=2${cursor ? `&after=${encodeURIComponent(cursor)}` : ""}`;
      const result = parsePage(await get(`/v1/destination-bindings?${query}`), "bindings", parseDestinationBinding);
      expect(result.items.length).toBeLessThanOrEqual(2);
      bindings.push(...result.items);
      cursor = result.nextAfter;
      if (!cursor) break;
    }
    expect(bindings.length).toBeGreaterThan(1);
    expect(new Set(bindings.map((binding) => binding.id)).size).toBe(bindings.length);
    expect(bindings.map((binding) => binding.id)).toEqual(((await get("/v1/destination-bindings")) as { id: string }[]).map((binding) => binding.id));
    const services = new Set(parseServices(await get("/v1/services")).map((service) => service.id));
    for (const binding of bindings) {
      expect(services.has(binding.serviceId)).toBe(true);
      expect(parseDestinationBinding(await get(`/v1/destination-bindings/${binding.id}`)).revision).toBe(binding.revision);
      const page = parseRevisionPage(await get(`/v1/destination-bindings/${binding.id}/revisions`));
      expect(page.revisions.map((r) => r.revision)).toEqual(Array.from({ length: binding.revision }, (_, i) => i + 1));
      expect(page.revisions.at(-1)!.enabled).toBe(binding.enabled);
    }
    const revised = bindings.find((binding) => binding.revision === 3)!;
    expect(revised.enabled).toBe(false);
    const history = parseRevisionPage(await get(`/v1/destination-bindings/${revised.id}/revisions`)).revisions;
    expect(changedFields(history[0]!, history[1]!)).toEqual(["service: catalog → catalog-v2"]);
    expect(changedFields(history[1]!, history[2]!)).toEqual(["disabled"]);
    const paged = parseRevisionPage(await get(`/v1/destination-bindings/${revised.id}/revisions?limit=2`));
    expect(paged.revisions).toHaveLength(2);
    expect(paged.nextAfterRevision).toBe(2);
    expect(parseRevisionPage(await get(`/v1/destination-bindings/${revised.id}/revisions?limit=2&after_revision=2`)).revisions.map((r) => r.revision)).toEqual([3]);
  });

  it("parses real provider connections and keeps credential reference text out of the parsed result", async () => {
    const connections = parseProviderConnections(await get("/v1/provider-connections"));
    expect(connections.length).toBeGreaterThan(0);
    expect(connections[0]!.credentialSlots).toEqual([{ slot: "private_key", referenceKind: "file" }]);
    expect(JSON.stringify(connections)).not.toContain("github-app.pem");
    expect(connections[0]!.capabilities).toContain("source-verification");
  });

  it("parses real machine identities, grants and credential metadata without any secret", async () => {
    const identities = parseMachineIdentities(await get("/v1/machine-identities"));
    const reporter = identities.find((identity) => identity.lastReportedAt !== null)!;
    expect(reporter.source).toEqual({ system: "github-actions", instance: "github.com" });
    const grants = parseMachineGrants(await get(`/v1/machine-identities/${reporter.id}/grants`));
    expect(grants.some((grant) => grant.capability === "deployment.observation.report")).toBe(true);
    const raw = await get(`/v1/machine-identities/${reporter.id}/credentials`);
    const credentials = parseMachineCredentials(raw);
    expect(credentials.length).toBeGreaterThan(0);
    expect(JSON.stringify(raw)).not.toContain("lpm1_");
    expect(JSON.stringify(credentials)).not.toContain("lpm1_");
  });

  // The write layer's request bodies, sent to the real server. The seeded data is disposable, so these create real records.
  it("accepts the bodies the administrative pages send, and parses the real responses", async () => {
    const unique = Date.now().toString(36);
    const [team] = parseTeams(await get("/v1/teams"));
    const [env] = (await get("/v1/environments")) as { id: string }[];
    expect(team && env).toBeTruthy();

    // Service: created with its environments, and visible through the scoped read.
    const created = await send("POST", "/v1/services", bodies.service({ slug: `live-${unique}`, name: `Live ${unique}`, owningTeamId: team!.id, environmentIds: [env!.id] }));
    expect(created.status).toBe(201);
    const service = parseService(created.json);
    expect(service.environmentIds).toEqual([env!.id]);
    expect(parseService(await get(`/v1/services/${service.id}`)).slug).toBe(`live-${unique}`);
    expect((await send("POST", "/v1/services", bodies.service({ slug: `live-${unique}`, name: "Duplicate", owningTeamId: team!.id, environmentIds: [] }))).status).toBe(409);

    // Destination: create, revise with the revision it was shown at, a stale revise is refused, then disable.
    const settings = { destinationType: "aws-ecs", locator: { account_id: "123456789012", region: "us-east-1", cluster: "live", service: unique }, executionConnectionId: null, enabled: true };
    const binding = await send("POST", "/v1/destination-bindings", bodies.bindingCreate(service.id, env!.id, settings));
    expect(binding.status).toBe(201);
    const bound = parseDestinationBinding(binding.json);
    expect(bound.revision).toBe(1);
    const revised = await send("PUT", `/v1/destination-bindings/${bound.id}`, bodies.bindingRevise(1, { ...settings, locator: { ...settings.locator, service: `${unique}-v2` } }));
    expect(revised.status).toBe(200);
    expect(parseDestinationBinding(revised.json).revision).toBe(2);
    expect((await send("PUT", `/v1/destination-bindings/${bound.id}`, bodies.bindingRevise(1, settings))).status).toBe(409);
    const disabled = await send("POST", `/v1/destination-bindings/${bound.id}/disable`, bodies.bindingDisable(2));
    expect(parseDestinationBinding(disabled.json)).toMatchObject({ revision: 3, enabled: false });

    // Provider connection: the reference goes in, and never comes back as text the parser keeps.
    const provider = { name: `Live ${unique}`, providerType: "github", enabled: true, configuration: { app_id: "999", endpoint: "https://api.github.com" }, credentialReferences: { private_key: "env:LIVE_TEST_KEY" } };
    const connection = parseProviderConnection((await send("POST", "/v1/provider-connections", bodies.provider(provider))).json);
    expect(JSON.stringify(connection)).not.toContain("LIVE_TEST_KEY");
    expect((await send("PUT", `/v1/provider-connections/${connection.id}`, bodies.provider({ ...provider, name: `Renamed ${unique}` }))).status).toBe(200);
    expect(parseProviderConnection((await send("POST", `/v1/provider-connections/${connection.id}/disable`)).json).enabled).toBe(false);

    // Machine identity: create, source, grant, credential (secret once), rotate, revoke, revoke grant, disable.
    const identity = parseMachineIdentity((await send("POST", "/v1/machine-identities", bodies.machineName(`Live ${unique}`))).json);
    expect(parseMachineIdentity((await send("PUT", `/v1/machine-identities/${identity.id}`, bodies.machineName(`Live renamed ${unique}`))).json).name).toBe(`Live renamed ${unique}`);
    expect(parseMachineIdentity((await send("PUT", `/v1/machine-identities/${identity.id}/source`, bodies.machineSource("github-actions", "github.com"))).json).source).toEqual({ system: "github-actions", instance: "github.com" });
    const grant = parseMachineGrant((await send("POST", `/v1/machine-identities/${identity.id}/grants`, bodies.grant("deployment.observation.report", service.id, env!.id))).json);
    const expiresAt = new Date(Date.now() + 14 * 24 * 3600 * 1000).toISOString().replace(/\.\d{3}Z$/, "Z");
    const issuedResponse = await send("POST", `/v1/machine-identities/${identity.id}/credentials`, bodies.credentialIssue([grant.id], expiresAt));
    expect(issuedResponse.status).toBe(201);
    const issued = parseIssuedCredential(issuedResponse.json);
    expect(issued.secret).toMatch(/^lpm1/);
    // The secret is in the issuing response only: not in the credential list, and not in the parsed metadata.
    const listed = await get(`/v1/machine-identities/${identity.id}/credentials`);
    expect(JSON.stringify(listed)).not.toContain(issued.secret);
    expect(JSON.stringify(parseMachineCredentials(listed))).not.toContain(issued.secret);
    const rotated = parseIssuedCredential((await send("POST", `/v1/machine-identities/${identity.id}/credentials/${issued.credential.id}/rotate`, bodies.credentialRotate(expiresAt))).json);
    expect(rotated.secret).not.toBe(issued.secret);
    expect(rotated.credential.rotatedFrom).toBe(issued.credential.id);
    const relisted = parseMachineCredentials(await get(`/v1/machine-identities/${identity.id}/credentials`));
    expect(relisted.find((credential) => credential.id === issued.credential.id)!.revokedAt).not.toBeNull();
    expect(parseMachineCredential((await send("POST", `/v1/machine-identities/${identity.id}/credentials/${rotated.credential.id}/revoke`)).json).revokedAt).not.toBeNull();
    expect(parseMachineGrant((await send("POST", `/v1/machine-identities/${identity.id}/grants/${grant.id}/revoke`)).json).revokedAt).not.toBeNull();
    expect(parseMachineIdentity((await send("POST", `/v1/machine-identities/${identity.id}/disable`)).json).status).toBe("disabled");

    // Refusals carry a fixed error code, which is all the console ever shows.
    const refused = await send("POST", "/v1/services", { slug: "Bad Slug", name: "x", owning_team_id: team!.id });
    expect(refused.status).toBe(400);
    expect(refused.json).toEqual({ error: "invalid_service" });
  });

  it("reads the reduced service destinations, the exact historical revision, and never confuses it with the current one", async () => {
    const bindings = ((await get("/v1/destination-bindings")) as { id: string; service_id: string; revision: number; locator: Record<string, string> }[]).filter((binding) => binding.revision === 3 && binding.locator.service === "catalog-v2");
    expect(bindings.length).toBeGreaterThan(0);
    const revised = bindings[0]!;
    const list = parseServiceDestinations(await get(`/v1/services/${revised.service_id}/destination-bindings`));
    const current = list.find((destination) => destination.id === revised.id)!;
    expect(current).toMatchObject({ revision: 3, enabled: false });
    // The exact revision 1 is the enabled one with the original service name, while the current revision is disabled and revised.
    const first = parseServiceDestination(await get(`/v1/services/${revised.service_id}/destination-bindings/${revised.id}/revisions/1`));
    expect(first).toMatchObject({ id: revised.id, revision: 1, enabled: true });
    expect(first.display.service).toBe("catalog");
    expect(current.display.service).toBe("catalog-v2");
    const middle = parseServiceDestination(await get(`/v1/services/${revised.service_id}/destination-bindings/${revised.id}/revisions/2`));
    expect(middle).toMatchObject({ revision: 2, enabled: true });
    // Withheld fields never appear in the reduced read.
    expect(JSON.stringify([first, middle, current])).not.toContain("123456789012");
    expect(JSON.stringify([first, middle, current])).not.toContain("catalog-prod");
    expect((await fetch(`${base}/v1/services/${revised.service_id}/destination-bindings/${revised.id}/revisions/99`, { headers: { Authorization: `Bearer ${token}` } })).status).toBe(404);
  });

  it("onboards a service for each destination type: progress derived from real records, a generated header the real server accepts, and a report that completes the checklist", async () => {
    const unique = Date.now().toString(36);
    const [team] = parseTeams(await get("/v1/teams"));
    const envs = (await get("/v1/environments")) as { id: string; slug: string }[];
    const env = envs[0]!;
    const types: [string, Record<string, string>][] = [
      ["kubernetes", { cluster_id: "live-cluster", namespace: "sites", workload_kind: "deployment", workload_name: `site-${unique}` }],
      ["aws-s3", { account_id: "123456789012", region: "us-east-1", bucket: `live-site-${unique}`, prefix: "" }],
      ["aws-ecs", { account_id: "123456789012", region: "us-east-1", cluster: "live", service: `svc-${unique}` }],
    ];
    for (const [type, locator] of types) {
      const slug = `onb-${type.replace("aws-", "")}-${unique}`;
      const service = parseService((await send("POST", "/v1/services", bodies.service({ slug, name: slug, owningTeamId: team!.id, environmentIds: [env.id] }))).json);
      const binding = parseDestinationBinding((await send("POST", "/v1/destination-bindings", bodies.bindingCreate(service.id, env.id, { destinationType: type, locator, executionConnectionId: null, enabled: true }))).json);
      expect(binding.destinationType).toBe(type);
      // The reduced read shows labels for this type and no withheld field.
      const reduced = parseServiceDestinations(await get(`/v1/services/${service.id}/destination-bindings`));
      expect(reduced).toHaveLength(1);
      expect(Object.keys(reduced[0]!.display).sort()).toEqual(type === "kubernetes" ? ["namespace", "workload_kind", "workload_name"] : type === "aws-s3" ? ["prefix", "region"] : ["region", "service"]);

      const identity = parseMachineIdentity((await send("POST", "/v1/machine-identities", bodies.machineName(`Onboarding ${slug}`))).json);
      parseMachineIdentity((await send("PUT", `/v1/machine-identities/${identity.id}/source`, bodies.machineSource("github-actions", "github.com"))).json);
      const grant = parseMachineGrant((await send("POST", `/v1/machine-identities/${identity.id}/grants`, bodies.grant("deployment.observation.report", service.id, env.id))).json);
      const expiresAt = new Date(Date.now() + 7 * 24 * 3600 * 1000).toISOString().replace(/\.\d{3}Z$/, "Z");
      const issued = parseIssuedCredential((await send("POST", `/v1/machine-identities/${identity.id}/credentials`, bodies.credentialIssue([grant.id], expiresAt))).json);

      const loadFacts = async () => {
        const identities: IdentityFacts[] = [];
        for (const item of parseMachineIdentities(await get("/v1/machine-identities")).filter((entry) => entry.id === identity.id)) {
          identities.push({ identity: item, grants: parseMachineGrants(await get(`/v1/machine-identities/${item.id}/grants`)), credentials: parseMachineCredentials(await get(`/v1/machine-identities/${item.id}/credentials`)) });
        }
        const bindings: ReturnType<typeof parseDestinationBinding>[] = [];
        for (const raw of ((await get(`/v1/destination-bindings?service_id=${service.id}`)) as unknown[])) bindings.push(parseDestinationBinding(raw));
        const diagnostics = parseReportingDiagnostics(await get(`/v1/machine-identities/${identity.id}/reporting-diagnostics?service_id=${service.id}&environment_id=${env.id}`));
        return { service: parseService(await get(`/v1/services/${service.id}`)), environmentId: env.id, bindings, identities, selectedIdentityId: identity.id, evidence: { status: "ready" as const, diagnostics, otherReport: null } };
      };

      // Everything up to the pipeline is done, from the real records, and the pipeline is the next step.
      const before = onboardingProgress(await loadFacts());
      expect(before.currentStepId).toBe("reporting");
      expect(before.credentials).toHaveLength(1);

      // The generated target header, completed the way a pipeline would, is accepted by the real server and pins the binding revision.
      const config = reporterConfig({ serviceId: service.id, environmentId: env.id, binding, source: { system: "github-actions", instance: "github.com" }, apiOrigin: base! });
      const header = JSON.parse(config.target.text).header;
      const when = new Date().toISOString().replace(/\.\d{3}Z$/, "Z");
      const report = { ...header, run: { id: `live-${unique}-${type}`, attempt: 1, job: "deploy" }, release: { artifacts: [{ name: "image", type: "oci-image", digest: `sha256:${"d".repeat(64)}` }], sources: [{ commit: "0123456789abcdef0123456789abcdef01234567" }] }, events: [{ event_id: "started", sequence: 1, kind: "started", occurred_at: when, data: {} }, { event_id: "finished", sequence: 2, kind: "finished", occurred_at: when, data: { result: "succeeded", destination_effect: "changed" } }] };
      const response = await fetch(`${base}/v1/deployment-observations`, { method: "POST", headers: { Authorization: `Bearer ${issued.secret}`, "Content-Type": "application/json" }, body: JSON.stringify(report) });
      expect(response.status, type).toBeLessThan(300);

      const after = onboardingProgress(await loadFacts());
      expect(after.currentStepId, type).toBeNull();
      // Completion comes from the identity's own accepted history for exactly this pair, not from a window of recent reports.
      const latest = after.received!;
      expect(after.diagnostics!.machine.id).toBe(identity.id);
      expect(latest.bindingId).toBe(binding.id);
      expect(latest.bindingRevision).toBe(1);
      expect(latest.bindingMatch).toBe("matched");
      // The exact-revision read the observation page uses returns that revision.
      expect(parseServiceDestination(await get(`/v1/services/${service.id}/destination-bindings/${binding.id}/revisions/1`)).revision).toBe(1);
    }
  });

  it("reads real reporting diagnostics through a grant and credential lifecycle, keeping configuration and history apart", async () => {
    const unique = Date.now().toString(36);
    const [team] = parseTeams(await get("/v1/teams"));
    const envs = (await get("/v1/environments")) as { id: string }[];
    const env = envs[0]!;
    const service = parseService((await send("POST", "/v1/services", bodies.service({ slug: `diag-${unique}`, name: `Diag ${unique}`, owningTeamId: team!.id, environmentIds: [env.id] }))).json);
    const diagnose = async (machineId: string) => parseReportingDiagnostics(await get(`/v1/machine-identities/${machineId}/reporting-diagnostics?service_id=${service.id}&environment_id=${env.id}`));
    const identity = parseMachineIdentity((await send("POST", "/v1/machine-identities", bodies.machineName(`Diagnostics ${unique}`))).json);

    // Nothing is configured: the codes explain it, in the server's order, and nothing has reported.
    const bare = await diagnose(identity.id);
    expect(bare.configurationComplete).toBe(false);
    expect(bare.issues).toEqual(expect.arrayContaining(["destination_missing", "source_missing", "release_grant_missing", "observation_grant_missing", "credentials_missing"]));
    expect(bare.reporting).toEqual({ everReported: false, latest: null });

    parseMachineIdentity((await send("PUT", `/v1/machine-identities/${identity.id}/source`, bodies.machineSource("woodpecker", "ci.example.test"))).json);
    parseDestinationBinding((await send("POST", "/v1/destination-bindings", bodies.bindingCreate(service.id, env.id, { destinationType: "kubernetes", locator: { cluster_id: "diag", namespace: "sites", workload_kind: "deployment", workload_name: `d-${unique}` }, executionConnectionId: null, enabled: true }))).json);
    const reportGrant = parseMachineGrant((await send("POST", `/v1/machine-identities/${identity.id}/grants`, bodies.grant("deployment.observation.report", service.id, env.id))).json);
    const expiresAt = new Date(Date.now() + 7 * 24 * 3600 * 1000).toISOString().replace(/\.\d{3}Z$/, "Z");
    const reportOnly = parseIssuedCredential((await send("POST", `/v1/machine-identities/${identity.id}/credentials`, bodies.credentialIssue([reportGrant.id], expiresAt))).json);

    // Observation-only: usable, but not the single-credential workflow, and the release grant is the thing to fix.
    const observationOnly = await diagnose(identity.id);
    expect(observationOnly.issues).toEqual(["release_grant_missing"]);
    expect(observationOnly.credentials.counts).toMatchObject({ total: 1, active: 1, activeWithObservationScope: 1, activeWithReleaseScope: 0, activeWithBothScopes: 0 });

    // A grant added later does not extend the credential issued earlier.
    const releaseGrant = parseMachineGrant((await send("POST", `/v1/machine-identities/${identity.id}/grants`, bodies.grant("release.register", service.id, null))).json);
    const immutable = await diagnose(identity.id);
    expect(immutable.issues).toContain("release_scope_not_covered");
    expect(immutable.credentials.items[0]).toMatchObject({ releaseScope: "missing", observationScope: "active" });

    // A new credential that carries both completes the configuration, which still says nothing about a report.
    const both = parseIssuedCredential((await send("POST", `/v1/machine-identities/${identity.id}/credentials`, bodies.credentialIssue([reportGrant.id, releaseGrant.id], expiresAt))).json);
    const complete = await diagnose(identity.id);
    expect(complete).toMatchObject({ configurationComplete: true, issues: [] });
    expect(complete.credentials.counts.activeWithBothScopes).toBe(1);
    expect(complete.reporting.everReported).toBe(false);
    expect(JSON.stringify(complete)).not.toContain(both.secret);
    expect(JSON.stringify(complete)).not.toContain(reportOnly.secret);

    // Revoking the release grant is history on the credential that carried it, and a different issue code from "never granted".
    expect((await send("POST", `/v1/machine-identities/${identity.id}/grants/${releaseGrant.id}/revoke`)).status).toBe(200);
    const revoked = await diagnose(identity.id);
    expect(revoked.issues).toContain("release_grant_revoked");
    expect(revoked.releaseGrant).toMatchObject({ status: "revoked", revokedCount: 1 });
    expect(revoked.credentials.items.find((c) => c.id === both.credential.id)!.releaseScope).toBe("revoked");

    // Unknown and foreign inputs are not found, and a non-administrator path is the server's to refuse.
    expect((await send("GET", `/v1/machine-identities/${identity.id}/reporting-diagnostics?service_id=svc_nope&environment_id=${env.id}`)).status).toBe(404);
    expect((await send("GET", `/v1/machine-identities/${identity.id}/reporting-diagnostics?service_id=${service.id}`)).status).toBe(400);
  });

  it("pages, filters and orders the service catalog on the server, with an exact total and opaque cursors", async () => {
    const unique = Date.now().toString(36);
    const [team] = parseTeams(await get("/v1/teams"));
    const envs = (await get("/v1/environments")) as { id: string }[];
    const env = envs[0]!;
    for (const letter of ["c", "a", "b"]) await send("POST", "/v1/services", bodies.service({ slug: `cat-${unique}-${letter}`, name: `Cat ${unique} ${letter.toUpperCase()}`, owningTeamId: team!.id, environmentIds: [env.id] }));
    const q = (params: string) => get(`/v1/service-summaries?${params}`).then((raw) => parseServiceSummaryPage(raw));
    const search = encodeURIComponent(`cat ${unique}`);

    // The search matches display name or slug, case-insensitively; the total is exact whatever the page size.
    const first = await q(`search=${search}&sort=name_asc&limit=2`);
    expect(first.total).toBe(3);
    expect(first.items.map((i) => i.service.name)).toEqual([`Cat ${unique} A`, `Cat ${unique} B`]);
    expect(typeof first.nextAfter).toBe("string");
    for (const item of first.items) expect(item.capabilities).toEqual({ rename: true, associateEnvironment: true, manageRepositoryAssociations: true, manageRepositoryProviderConnection: true, registerRelease: true, manageTrustedDestinations: true });
    // The cursor goes back untouched and continues the same ordering.
    const second = await q(`search=${search}&sort=name_asc&limit=2&after=${encodeURIComponent(first.nextAfter!)}`);
    expect(second.items.map((i) => i.service.name)).toEqual([`Cat ${unique} C`]);
    expect(second.nextAfter).toBeNull();
    expect(second.total).toBe(3);
    // A cursor belongs to its query: a changed sort, filter or range is refused, and starting again works.
    for (const changed of [`search=${search}&sort=name_desc`, `search=${search}&sort=name_asc&reporting=never`, `search=${search}&sort=name_asc&range=30d`]) {
      expect((await send("GET", `/v1/service-summaries?${changed}&after=${encodeURIComponent(first.nextAfter!)}`)).status, changed).toBe(400);
    }
    expect((await q(`search=${search}&sort=name_desc&limit=1`)).items[0]!.service.name).toBe(`Cat ${unique} C`);
    // Filters intersect, and an unknown or foreign value gives an empty page, not an error and not inventory.
    expect((await q(`search=${search}&team_id=${team!.id}&environment_id=${env.id}&project_id=none&reporting=never`)).total).toBe(3);
    expect((await q(`search=${search}&reporting=ever`)).total).toBe(0);
    expect((await q(`search=${search}&team_id=team_does_not_exist`)).total).toBe(0);
    expect((await q(`search=${search}&environment_id=env_does_not_exist`)).total).toBe(0);
    // Every documented sort is accepted; an undocumented one is refused.
    for (const sort of ["id", "name_asc", "name_desc", "owner_asc", "owner_desc", "last_received_asc", "last_received_desc", "failed_asc", "failed_desc"]) expect((await send("GET", `/v1/service-summaries?sort=${sort}&limit=3`)).status, sort).toBe(200);
    expect((await send("GET", "/v1/service-summaries?sort=colour")).status).toBe(400);
    expect((await send("GET", `/v1/service-summaries?search=${"x".repeat(201)}`)).status).toBe(400);
  });

  it("drills the observation list into the dashboard window with until, release_match and destination_type", async () => {
    const dashboard = parseDashboardSummary(await get("/v1/dashboard/summary?range=30d"));
    const { since, asOf } = dashboard.window;
    const list = async (params: string) => parsePage(await get(`/v1/deployment-observations?${params}&limit=100`), "observations", parseObservationRun);
    const window = `since=${encodeURIComponent(since)}&until=${encodeURIComponent(asOf)}`;
    const all = await list(window);
    expect(all.items.length).toBe(dashboard.observations.total);
    // The aggregate drill-down counts what the dashboard counted: not_matched is the sum of the four non-matching categories.
    const notMatched = await list(`${window}&release_match=not_matched`);
    expect(notMatched.items.length).toBe(dashboard.releaseCorrelation.notMatched);
    for (const run of notMatched.items) expect(["artifacts_only", "reference_only", "ambiguous", "unmatched"]).toContain(run.derived.release.match);
    expect((await list(`${window}&release_match=matched`)).items.length).toBe(dashboard.releaseCorrelation.matched);
    expect((await list(`${window}&release_match=unmatched`)).items.length).toBe(dashboard.releaseCorrelation.unmatched);
    // Each reported destination type in the breakdown has exactly that many runs.
    for (const type of dashboard.byDestinationType) {
      const runs = await list(`${window}&destination_type=${encodeURIComponent(type.key)}`);
      expect(runs.items.length, type.key).toBe(type.count);
      for (const run of runs.items) expect(run.reported.destination.type).toBe(type.key);
    }
    // The upper bound is exclusive and the bounds must be ordered.
    expect((await list("since=2000-01-01T00:00:00Z&until=2000-01-02T00:00:00Z")).items).toHaveLength(0);
    expect((await send("GET", `/v1/deployment-observations?since=${encodeURIComponent(since)}&until=${encodeURIComponent(since)}`)).status).toBe(400); // since must precede until
    expect((await send("GET", `/v1/deployment-observations?since=${encodeURIComponent(asOf)}&until=${encodeURIComponent(since)}`)).status).toBe(400);
    expect((await send("GET", "/v1/deployment-observations?release_match=bogus")).status).toBe(400);
  });

  it("registers Forgejo and Gitea connections exactly as the form sends them, and routes and verifies a repository link", async () => {
    const unique = Date.now().toString(36);
    const forgejoBody = bodies.provider({ name: `Forgejo ${unique}`, providerType: "forgejo", enabled: true, configuration: { base_url: `https://scm-${unique}.example.test:8443/git` }, credentialReferences: { access_token: "env:LIVE_CONTRACT_NO_SUCH_TOKEN" } });
    const forgejo = await send("POST", "/v1/provider-connections", forgejoBody);
    expect(forgejo.status).toBe(201);
    const parsed = parseProviderConnection(forgejo.json);
    expect(parsed).toMatchObject({ providerType: "forgejo", capabilities: ["source-verification"], configuration: { base_url: `https://scm-${unique}.example.test:8443/git` }, credentialSlots: [{ slot: "access_token", referenceKind: "env" }] });
    // The administrator API returns the reference (a name, not a secret); the console's parsed record keeps only its slot and kind.
    expect(JSON.stringify(parsed)).not.toContain("LIVE_CONTRACT_NO_SUCH_TOKEN");
    const gitea = await send("POST", "/v1/provider-connections", bodies.provider({ name: `Gitea ${unique}`, providerType: "gitea", enabled: true, configuration: { base_url: `https://git-${unique}.example.test` }, credentialReferences: { access_token: "env:LIVE_CONTRACT_NO_SUCH_TOKEN_2" } }));
    expect(gitea.status).toBe(201);
    // The client-side checks agree with the server: each of these form mistakes is also refused on save.
    for (const bad of [{ base_url: "http://scm.example.test" }, { base_url: "https://scm.example.test/" }, { base_url: "https://SCM.example.test" }, { base_url: "https://scm.example.test/api/v1/" }]) {
      const response = await send("POST", "/v1/provider-connections", bodies.provider({ name: "Bad", providerType: "forgejo", enabled: true, configuration: bad, credentialReferences: { access_token: "env:X_TOKEN" } }));
      expect(response.status, bad.base_url).toBe(400);
    }
    expect((await send("POST", "/v1/provider-connections", bodies.provider({ name: "File", providerType: "gitea", enabled: true, configuration: { base_url: "https://git.example.test" }, credentialReferences: { access_token: "file:/run/secrets/t" } }))).status).toBe(400);

    // A repository link routed through the connection. Nothing is contacted until verification, and the platform here has
    // no token, allowlist entry or private CA for it, so verification says it is not configured.
    const [team] = parseTeams(await get("/v1/teams"));
    const env = ((await get("/v1/environments")) as { id: string }[])[0]!;
    const service = parseService((await send("POST", "/v1/services", bodies.service({ slug: `scm-${unique}`, name: `Scm ${unique}`, owningTeamId: team!.id, environmentIds: [env.id] }))).json);
    const url = `https://scm-${unique}.example.test:8443/git/team/repo`;
    const linked = await send("POST", `/v1/services/${service.id}/repositories`, { repository_url: url, source_path: "." });
    expect(linked.status).toBe(201);
    const link = parseRepositoryLink(linked.json);
    expect(link.providerConnectionId).toBe("");
    expect((await send("PUT", `/v1/services/${service.id}/repositories/${link.id}/provider-connection`, { provider_connection_id: parsed.id })).status).toBe(204);
    const links = (await get(`/v1/services/${service.id}/repositories`)) as unknown[];
    expect(links.map((l) => parseRepositoryLink(l).providerConnectionId)).toEqual([parsed.id]);
    const verified = await send("POST", `/v1/services/${service.id}/repositories/${link.id}/verify`);
    expect([503, 502, 422]).toContain(verified.status);
    expect(["source_control_not_configured", "source_control_provider_unavailable", "unsupported_repository_host", "repository_unavailable"]).toContain(verified.json.error);
    expect(parseRepositoryLink(((await get(`/v1/services/${service.id}/repositories`)) as unknown[])[0]).verifiedAt).toBeNull();
  });

  it("accepts, returns and links a pipeline reference only as documented, and keeps older reports readable", async () => {
    const unique = Date.now().toString(36);
    const [team] = parseTeams(await get("/v1/teams"));
    const env = ((await get("/v1/environments")) as { id: string }[])[0]!;
    const service = parseService((await send("POST", "/v1/services", bodies.service({ slug: `pipe-${unique}`, name: `Pipe ${unique}`, owningTeamId: team!.id, environmentIds: [env.id] }))).json);
    parseDestinationBinding((await send("POST", "/v1/destination-bindings", bodies.bindingCreate(service.id, env.id, { destinationType: "kubernetes", locator: { cluster_id: "pipe", namespace: "sites", workload_kind: "deployment", workload_name: `p-${unique}` }, executionConnectionId: null, enabled: true }))).json);
    const identity = parseMachineIdentity((await send("POST", "/v1/machine-identities", bodies.machineName(`Pipelines ${unique}`))).json);
    await send("PUT", `/v1/machine-identities/${identity.id}/source`, bodies.machineSource("woodpecker", "ci.example.test"));
    const grant = parseMachineGrant((await send("POST", `/v1/machine-identities/${identity.id}/grants`, bodies.grant("deployment.observation.report", service.id, env.id))).json);
    const expiresAt = new Date(Date.now() + 7 * 24 * 3600 * 1000).toISOString().replace(/\.\d{3}Z$/, "Z");
    const issued = parseIssuedCredential((await send("POST", `/v1/machine-identities/${identity.id}/credentials`, bodies.credentialIssue([grant.id], expiresAt))).json);
    const when = new Date().toISOString().replace(/\.\d{3}Z$/, "Z");
    const report = (runId: string, attempt: number, reference?: Record<string, unknown>) => ({
      schema: 1,
      source: { system: "woodpecker", instance: "ci.example.test" },
      run: { id: runId, attempt, job: "deploy", ...(reference ? { reference } : {}) },
      kind: "deploy",
      target: { service: { id: service.id }, environment: { id: env.id } },
      release: { artifacts: [{ name: "image", type: "oci-image", digest: `sha256:${"e".repeat(64)}` }], sources: [{ commit: "0123456789abcdef0123456789abcdef01234567" }] },
      destination: { type: "kubernetes", locator: { cluster_id: "pipe", namespace: "sites", workload_kind: "deployment", workload_name: `p-${unique}` } },
      events: [{ event_id: "started", sequence: 1, kind: "started", occurred_at: when, data: {} }, { event_id: "finished", sequence: 2, kind: "finished", occurred_at: when, data: { result: "succeeded", destination_effect: "changed" } }],
    });
    const post = (body: unknown) => fetch(`${base}/v1/deployment-observations`, { method: "POST", headers: { Authorization: `Bearer ${issued.secret}`, "Content-Type": "application/json" }, body: JSON.stringify(body) });
    const reference = { repository: "team/website", workflow: "release", number: "42", label: "Pipeline #42", url: "https://ci.example.test/repos/7/pipeline/42" };

    // The same pipeline run, tried twice, and an older report with no reference at all.
    expect((await post(report(`pipe-${unique}-a`, 1, reference))).status).toBeLessThan(300);
    expect((await post(report(`pipe-${unique}-a`, 2, reference))).status).toBeLessThan(300);
    expect((await post(report(`pipe-${unique}-old`, 1))).status).toBeLessThan(300);

    const list = parsePage(await get(`/v1/deployment-observations?service_id=${service.id}&limit=100`), "observations", parseObservationRun).items;
    const withRef = list.filter((r) => r.reported.run.reference);
    expect(withRef.map((r) => r.reported.run.attempt).sort()).toEqual([1, 2]);
    expect(list.filter((r) => !r.reported.run.reference)).toHaveLength(1);
    const detail = parseObservationRun(await get(`/v1/deployment-observations/${withRef[0]!.id}`));
    expect(detail.reported.run.reference).toEqual({ repository: "team/website", number: "42", workflow: "release", label: "Pipeline #42", url: "https://ci.example.test/repos/7/pipeline/42" });
    // What the console shows follows from the real record: a link on the registered host, named by its label, and no run number inferred from the opaque ID.
    expect(pipelineTitle(detail.reported.run.reference!)).toBe("Pipeline #42");
    expect(pipelineLink(detail.reported.run.reference!, detail.identity.source.instance)).toMatchObject({ link: { host: "ci.example.test" } });

    // Refusals: another host, plain HTTP, a missing number, and changing a reference once the run exists.
    for (const bad of [{ ...reference, url: "https://evil.example.test/x" }, { ...reference, url: "http://ci.example.test/x" }, { repository: "team/website" }]) {
      expect((await post(report(`pipe-${unique}-bad`, 1, bad))).status, JSON.stringify(bad)).toBe(422);
    }
    const changed = await post(report(`pipe-${unique}-a`, 1, { ...reference, number: "43" }));
    expect(changed.status).toBe(409);
    expect((await changed.json()).error).toBe("run_identity_conflict");
  });

  it("follows the service lifecycle contract: revisions, idempotence, stale conflicts and onboarding's association step", async () => {
    const unique = Date.now().toString(36);
    const [team] = parseTeams(await get("/v1/teams"));
    const envs = (await get("/v1/environments")) as { id: string }[];
    const slug = `life-${unique}`;
    const created = await send("POST", "/v1/services", bodies.service({ slug, name: `Life ${unique}`, owningTeamId: team!.id, environmentIds: [] }));
    expect(created.status).toBe(201);
    const service = parseService(created.json);
    expect(service.revision).toBe(1);
    expect(parseService(await get(`/v1/services/${service.id}`)).revision).toBe(1);

    // Rename: the revision goes up exactly once; the same name at the current revision changes nothing; a stale revision is refused.
    const renamed = await send("PUT", `/v1/services/${service.id}`, bodies.serviceRename(1, `Renamed ${unique}`));
    expect(renamed.status).toBe(200);
    expect(parseService(renamed.json)).toMatchObject({ name: `Renamed ${unique}`, revision: 2, slug });
    expect(parseService((await send("PUT", `/v1/services/${service.id}`, bodies.serviceRename(2, `Renamed ${unique}`))).json).revision).toBe(2);
    expect((await send("PUT", `/v1/services/${service.id}`, bodies.serviceRename(1, "Stale"))).status).toBe(409);
    expect(parseService(await get(`/v1/services/${service.id}`)).name).toBe(`Renamed ${unique}`);
    const invalid = await send("PUT", `/v1/services/${service.id}`, { name: "No revision" });
    expect([invalid.status, invalid.json]).toEqual([400, { error: "invalid_service_lifecycle" }]);

    // Onboarding sees a service with no environment as needing association, from the real record.
    const facts = async (environmentId: string | null) => ({ service: parseService(await get(`/v1/services/${service.id}`)), environmentId, bindings: [], identities: [], observations: [] });
    const before = onboardingProgress(await facts(null));
    expect(before.noEnvironments).toBe(true);
    expect(before.currentStepId).toBe("environment");

    // Associate: revision 3, and the environment appears in the record the checklist reads.
    const env = envs[0]!;
    const associated = await send("POST", `/v1/services/${service.id}/environments`, bodies.serviceEnvironment(2, env.id));
    expect(associated.status).toBe(200);
    expect(parseService(associated.json)).toMatchObject({ revision: 3, environmentIds: [env.id] });
    const after = onboardingProgress(await facts(env.id));
    expect(after.noEnvironments).toBe(false);
    expect(after.currentStepId).toBe("destination");

    // Already associated at the current revision: success without a new revision. At a stale revision: a conflict even though it is present.
    expect(parseService((await send("POST", `/v1/services/${service.id}/environments`, bodies.serviceEnvironment(3, env.id))).json).revision).toBe(3);
    expect((await send("POST", `/v1/services/${service.id}/environments`, bodies.serviceEnvironment(2, env.id))).status).toBe(409);
    expect((await send("POST", `/v1/services/${service.id}/environments`, bodies.serviceEnvironment(3, "env_does_not_exist"))).status).toBe(404);
    expect(parseService(await get(`/v1/services/${service.id}`)).environmentIds).toEqual([env.id]);
  });
});
