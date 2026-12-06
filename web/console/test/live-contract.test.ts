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
  parseDestinationBinding,
  parseDestinationBindings,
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
import { changedFields } from "../src/pages/destinations/history";
import { bodies } from "../src/api/writes";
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
    const bindings = parseDestinationBindings(await get("/v1/destination-bindings"));
    expect(bindings.length).toBeGreaterThan(1);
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
});
