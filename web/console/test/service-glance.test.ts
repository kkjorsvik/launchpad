import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { parseEnvironmentMetadata, parseProjects, parseServices, parseTeams } from "../src/api/contract";
import { Directory } from "../src/api/directory";
import { parseHash } from "../src/lib/router";
import { renderServices, type ServicesContext } from "../src/pages/services";
import { activityJson, developerCapabilities, envSummaryJson, environments, outcomesJson, page, projects, releaseJson, serviceSummaries, serviceSummaryJson, services, summaryPage, teams } from "./fixtures";
import { apiError, resetDom, settle, stubFetch, type Recorded } from "./helpers";

let root: HTMLElement;
let dispose: () => void = () => undefined;

function open(role: "admin" | "member" = "admin"): void {
  const directory = role === "admin" ? new Directory(parseServices(services), parseEnvironmentMetadata(environments), { teams: parseTeams(teams), projects: parseProjects(projects) }) : new Directory(parseServices(services), null, { teams: parseTeams(teams), projects: null });
  const context: ServicesContext = { directory, role, navigate: vi.fn(), refreshDirectory: async () => undefined };
  dispose = renderServices(root, context, parseHash("#/services/svc_catalog"));
}

const summaryRoute = "GET /v1/service-summaries";
const routes = (item: unknown = serviceSummaries()[0], extra: Record<string, (r: Recorded) => unknown> = {}) => ({
  "GET /v1/services/svc_catalog": () => services[0],
  "GET /v1/services/svc_catalog/releases": () => ({ items: [releaseJson()], next_after: null }),
  "GET /v1/deployment-observations": () => page([]),
  "GET /v1/services/svc_catalog/destination-bindings": () => [],
  [summaryRoute]: () => summaryPage([item]),
  ...extra,
});
const text = (selector = "") => (selector ? root.querySelector(selector)!.textContent! : root.textContent!);

beforeEach(() => {
  resetDom();
  root = document.createElement("div");
  document.body.append(root);
});
afterEach(() => {
  dispose();
  dispose = () => undefined;
  resetDom();
});

describe("service detail: the developer's questions", () => {
  it("asks for this one service by ID, not by paging the catalog", async () => {
    const calls = stubFetch(routes());
    open();
    await settle();
    const request = calls.find((c) => c.url.pathname === "/v1/service-summaries")!;
    expect(request.url.searchParams.get("service_id")).toBe("svc_catalog");
    expect(request.url.searchParams.has("after")).toBe(false);
    expect(calls.filter((c) => c.url.pathname === "/v1/service-summaries")).toHaveLength(1); // one request feeds both blocks
  });

  it("answers who owns it, where it deploys, what was registered, what was reported, and whether it ever reported", async () => {
    stubFetch(routes());
    open();
    await settle();
    const glance = text('section[aria-labelledby="section-glance"]');
    expect(glance).toContain("Who owns it");
    expect(glance).toContain("Platform");
    expect(glance).toContain("Storefront");
    expect(glance).toContain("Where it is expected to deploy");
    expect(glance).toContain("1 of 2 environments");
    expect(glance).toContain("Development: kubernetes");
    expect(glance).toContain("Latest registered release");
    expect(glance).toContain("rel_new");
    expect(glance).toContain("Latest reported deployment");
    expect(glance).toContain("Reported outcome: Succeeded");
    expect(glance).toContain("Has it ever reported");
    expect(glance).toContain("Yes");
    expect(root.querySelector('section[aria-labelledby="section-glance"] a[href="#/services/svc_catalog/releases/rel_new"]')).not.toBeNull();
  });

  it("never says what is running, and labels registered and reported values differently", async () => {
    stubFetch(routes());
    open();
    await settle();
    expect(text()).not.toMatch(/currently running|currently deployed|now running|live version/i);
    const glance = root.querySelector('section[aria-labelledby="section-glance"]')!;
    expect(glance.querySelectorAll(".chip-registered").length).toBeGreaterThan(0);
    expect(glance.querySelectorAll(".chip-reported").length).toBeGreaterThan(0);
    expect(text('section[aria-labelledby="section-glance"]')).toContain("not necessarily what is running now");
  });

  it("shows one card per environment, keeping the registered destination and the reported deployment apart", async () => {
    stubFetch(routes());
    open();
    await settle();
    const cards = [...root.querySelectorAll('section[aria-labelledby="section-environments"] .env-card')];
    expect(cards.map((c) => c.querySelector("h4")!.textContent)).toEqual(["Development", "Production"]);
    expect(cards[0]!.textContent).toContain("kubernetes · revision 2 · enabled");
    expect(cards[0]!.textContent).toContain("Reported outcome: Succeeded");
    // The report referred to revision 1; the registered destination is now revision 2. Both are said.
    expect(cards[0]!.textContent).toContain("Reported against destination revision 1; the registered destination is now revision 2.");
    expect(cards[1]!.textContent).toContain("No destination is registered for this environment.");
    expect(cards[1]!.textContent).toContain("Nothing has been reported for this environment.");
  });

  it("links each environment to its reports, the latest report and, for administrators, the destination", async () => {
    stubFetch(routes());
    open("admin");
    await settle();
    const card = root.querySelector('section[aria-label="Environment Development"]')!;
    const hrefs = [...card.querySelectorAll("a")].map((a) => a.getAttribute("href"));
    expect(hrefs).toContain("#/deployments?service_id=svc_catalog&environment_id=env_dev");
    expect(hrefs).toContain("#/deployments/obs_example");
    expect(hrefs).toContain("#/destinations/bind_dev");
    const prod = [...root.querySelector('section[aria-label="Environment Production"]')!.querySelectorAll("a")].map((a) => a.getAttribute("href"));
    expect(prod).toContain("#/destinations/new?service_id=svc_catalog&environment_id=env_prod");
  });

  it("offers no destination settings or registration links to an account whose capabilities do not include them", async () => {
    stubFetch(routes(serviceSummaries()[0], { [summaryRoute]: () => summaryPage([serviceSummaryJson({ capabilities: developerCapabilities })]) }));
    open("member");
    await settle();
    expect(root.querySelector('a[href^="#/destinations"]')).toBeNull();
    expect(root.querySelector('section[aria-label="Environment Development"] a[href^="#/deployments"]')).not.toBeNull();
  });

  it("says a service has never reported, with no invented outcome or time", async () => {
    stubFetch(routes(serviceSummaries()[1]));
    open();
    await settle();
    const glance = text('section[aria-labelledby="section-glance"]');
    expect(glance).toContain("Never");
    expect(glance).toContain("Nothing reported yet");
    expect(glance).toContain("None registered");
    expect(root.querySelector('section[aria-labelledby="section-glance"] .state-pill')).toBeNull();
  });

  it("shows old reports as zero in the window without calling the service never-reported", async () => {
    stubFetch(routes(serviceSummaryJson({ observations: outcomesJson(), last_received_at: "2026-10-01T09:00:00Z", never_reported: false })));
    open();
    await settle();
    expect(text('section[aria-labelledby="section-glance"]')).toContain("None in this window");
    expect(text('section[aria-labelledby="section-glance"]')).not.toContain("Never");
  });

  it("marks a stale in-progress report as stale, not as a failure", async () => {
    const run = activityJson({ state: "in_progress", stale: true });
    stubFetch(routes(serviceSummaryJson({ environments: [envSummaryJson({ latest_reported_deployment: run })] })));
    open();
    await settle();
    expect(text('section[aria-labelledby="section-glance"]')).toContain("Stale");
    expect(text('section[aria-labelledby="section-glance"]')).not.toContain("Failed");
  });

  it("keeps the rest of the page when the summary fails, and retries just that block", async () => {
    let fail = true;
    stubFetch(routes(undefined, { [summaryRoute]: () => (fail ? apiError(503, "operational_summary_unavailable") : summaryPage([serviceSummaries()[0]])) }));
    open();
    await settle();
    expect(root.querySelector('section[aria-labelledby="section-glance"] .state-error')).not.toBeNull();
    expect(root.querySelector('section[aria-labelledby="section-releases"] .release-row')).not.toBeNull();
    expect(root.querySelector("h2")!.textContent).toBe("Catalog API");
    fail = false;
    root.querySelector<HTMLButtonElement>('section[aria-labelledby="section-glance"] .state-error button')!.click();
    await settle();
    expect(root.querySelector('section[aria-labelledby="section-glance"] .answer-grid')).not.toBeNull();
  });

  it("keeps existing management, onboarding and administration actions", async () => {
    stubFetch(routes());
    open("admin");
    await settle();
    expect(text()).toContain("Onboard into observed mode");
    expect(root.querySelector('section[aria-labelledby="section-manage"]')).not.toBeNull();
    expect(root.querySelector('section[aria-labelledby="section-destinations"]')).not.toBeNull();
  });
});
