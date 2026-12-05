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
import { parseEnvironments, parseObservationEvent, parseObservationRun, parsePage, parseServices } from "../src/api/contract";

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
    expect(parseEnvironments(await get("/v1/environments")).length).toBeGreaterThan(0);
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
});
