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
  parseProjects,
  parseProviderConnections,
  parseRegisteredReleases,
  parseRevisionPage,
  parseServices,
  parseTeams,
} from "../src/api/contract";
import { changedFields } from "../src/pages/destinations/history";

const env = (globalThis as { process?: { env?: Record<string, string | undefined> } }).process?.env ?? {};
const base = env.LAUNCHPAD_CONTRACT_URL;
const token = env.LAUNCHPAD_CONTRACT_TOKEN;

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

  it("parses the real release registry for every service, including typed and legacy artifacts", async () => {
    const serviceList = parseServices(await get("/v1/services"));
    const seen = new Set<string>();
    let total = 0;
    for (const service of serviceList) {
      const releases = parseRegisteredReleases(await get(`/v1/services/${service.id}/releases`));
      for (const release of releases) {
        total += 1;
        expect(release.serviceId).toBe(service.id);
        expect(release.artifacts.length).toBeGreaterThan(0);
        for (const artifact of release.artifacts) {
          seen.add(artifact.type);
          expect(artifact.digest).toMatch(/^sha256:[0-9a-f]{64}$/);
        }
      }
    }
    expect(total).toBeGreaterThan(0);
    console.log(`live contract: parsed ${total} releases with artifact types: ${[...seen].sort().join(", ")}`);
  });

  it("resolves ownership names from the real team and project lists", async () => {
    const teams = parseTeams(await get("/v1/teams"));
    parseProjects(await get("/v1/projects"));
    const owners = new Set(parseServices(await get("/v1/services")).map((service) => service.owningTeamId));
    for (const owner of owners) expect(teams.some((team) => team.id === owner)).toBe(true);
  });

  it("links every observation matched to a release to a release the registry actually lists", async () => {
    const runs = parsePage(await get("/v1/deployment-observations?limit=100"), "list", parseObservationRun).items;
    let linked = 0;
    for (const run of runs) {
      const releaseId = run.derived.release.id;
      if (!releaseId) continue;
      linked += 1;
      const releases = parseRegisteredReleases(await get(`/v1/services/${run.derived.serviceId}/releases`));
      expect(releases.some((release) => release.id === releaseId)).toBe(true);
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
});
