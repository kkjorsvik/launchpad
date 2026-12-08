import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { parseDashboardSummary, parseServiceSummaryPage } from "../src/api/contract";
import { listAllServiceSummaries } from "../src/api/data";
import { Directory } from "../src/api/directory";
import { ContractError } from "../src/api/errors";
import { parseEnvironmentMetadata, parseServices } from "../src/api/contract";
import { parseHash } from "../src/lib/router";
import { renderOverview } from "../src/pages/overview";
import { defaultView, filterOptions, latestReported, matches, sortItems, viewFromQuery, queryFromView } from "../src/pages/services/catalog-model";
import { barList, correlationSegments, dailyChart, outcomeSegments, parseRange, share } from "../src/ui/operational";
import { activityJson, correlationJson, dashboardJson, envSummaryJson, environments, outcomesJson, serviceSummaries, serviceSummaryJson, services, summaryPage } from "./fixtures";
import { apiError, resetDom, settle, stubFetch } from "./helpers";

let root: HTMLElement;
let dispose: () => void = () => undefined;
const directory = () => new Directory(parseServices(services), parseEnvironmentMetadata(environments));
const route = "GET /v1/dashboard/summary";
const text = () => root.textContent ?? "";
const open = (hash = "#/overview", role: "admin" | "member" = "admin") => {
  dispose = renderOverview(root, { directory: directory(), role }, parseHash(hash));
};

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

describe("operational overview", () => {
  it("shows the server's counts, framed as reports and never as uptime or verified health", async () => {
    const calls = stubFetch({ [route]: () => dashboardJson() });
    open();
    await settle();
    expect(calls).toHaveLength(1);
    expect(calls[0]!.url.searchParams.get("range")).toBe("7d");
    const metrics = Object.fromEntries([...root.querySelectorAll(".metric-card")].map((c) => [c.querySelector(".metric-label")!.textContent, c.querySelector(".metric-value")!.textContent]));
    expect(metrics).toMatchObject({ Services: "2", Environments: "2", "Registered destinations": "1", "Never reported": "1", "Reports received": "6", "Reported succeeded": "3", "Reported failed": "1", "In progress": "1" });
    expect(text()).toContain("not uptime and not independently verified");
    expect(text()).not.toMatch(/uptime: |healthy|availability/i);
    expect(text()).toContain("50% of reports; a claim, not verified");
  });

  it("does not count stale runs twice: it is a note on In progress, not a ninth outcome", async () => {
    stubFetch({ [route]: () => dashboardJson() });
    open();
    await settle();
    const legend = [...root.querySelectorAll(".status-legend")][0]!;
    const rows = [...legend.querySelectorAll("li")].map((li) => [li.querySelector(".status-label")!.textContent, li.querySelector(".status-count")!.textContent]);
    expect(rows).toHaveLength(8);
    expect(rows.find(([k]) => /stale/i.test(k ?? ""))).toBeUndefined();
    expect(rows.reduce((sum, [, n]) => sum + Number(n), 0)).toBe(6);
    expect(text()).toContain("Stale runs (1) are counted within In progress");
    const inProgress = [...root.querySelectorAll(".metric-card")].find((c) => c.querySelector(".metric-label")!.textContent === "In progress")!;
    expect(inProgress.querySelector(".metric-detail")!.textContent).toContain("1 stale");
  });

  it("lists what needs attention with links limited to the window, and says when a filter does not exist yet", async () => {
    stubFetch({ [route]: () => dashboardJson() });
    open();
    await settle();
    const hrefs = [...root.querySelectorAll(".attention-link")].map((a) => a.getAttribute("href"));
    expect(hrefs).toContain("#/deployments?state=failed&since=2026-12-01T10%3A00%3A00Z");
    expect(hrefs.some((h) => h?.includes("stale=true"))).toBe(true);
    expect(text()).toContain("cannot filter on this yet");
    expect(hrefs).toContain("#/services?reporting=never");
  });

  it("says nothing needs attention, with zero counts shown as zeros, not as fake outcomes", async () => {
    stubFetch({ [route]: () => dashboardJson({ never_reported_services: 0, observations: outcomesJson({ total: 2, succeeded: 2 }), release_correlation: correlationJson({ matched: 2 }) }) });
    open();
    await settle();
    expect(text()).toContain("Nothing needs attention");
    expect(root.querySelector(".attention-list")).toBeNull();
  });

  it("uses a dash, never 0% or 100%, where there are no reports, and keeps the zero day buckets", async () => {
    stubFetch({ [route]: () => dashboardJson({ observations: outcomesJson(), release_correlation: correlationJson(), recent_activity: [], by_day: [{ day: "2026-12-07", count: 0 }, { day: "2026-12-08", count: 0 }], by_source_system: [], by_destination_type: [] }) });
    open();
    await settle();
    expect(text()).toContain("No reports in this window");
    expect(text()).not.toContain("0%");
    expect(root.querySelector(".daily-bar")).toBeNull();
    expect(root.querySelectorAll(".chart-table tbody tr")).toHaveLength(2);
    expect(share(0, 0)).toBe("—");
  });

  it("links recent reports to their detail, with names, the reporting system and a reported-outcome label", async () => {
    stubFetch({ [route]: () => dashboardJson() });
    open();
    await settle();
    const items = [...root.querySelectorAll(".activity-item")];
    expect(items).toHaveLength(2);
    expect(items[0]!.textContent).toContain("Catalog API → Development");
    expect(items[0]!.textContent).toContain("woodpecker · kubernetes");
    expect(items[0]!.textContent).toContain("Reported outcome: Succeeded");
    expect(items[0]!.querySelector("a")!.getAttribute("href")).toBe("#/deployments/obs_example");
    expect(items[1]!.textContent).toContain("Unmatched");
  });

  it("groups reporting systems beyond the top list as 'All other systems', not as a system name", async () => {
    stubFetch({ [route]: () => dashboardJson({ other_source_system_count: 3 }) });
    open();
    await settle();
    const list = root.querySelector('[aria-label="Reports by reporting system"]')!;
    expect(list.textContent).toContain("woodpecker");
    expect(list.textContent).toContain("All other systems");
    expect(list.querySelector("a")!.getAttribute("href")).toContain("source_system=woodpecker");
  });

  it("asks for the selected range, keeps it in the address, and marks the current one", async () => {
    const calls = stubFetch({ [route]: () => dashboardJson({ window: { range: "30d", since: "2026-11-08T10:00:00Z", as_of: "2026-12-08T10:00:00Z" } }) });
    open("#/overview?range=30d");
    await settle();
    expect(calls[0]!.url.searchParams.get("range")).toBe("30d");
    expect(root.querySelector('.range-tab[aria-current="true"]')!.textContent).toBe("Last 30 days");
    expect([...root.querySelectorAll(".range-tab")].map((a) => a.getAttribute("href"))).toEqual(["#/overview?range=24h", "#/overview", "#/overview?range=30d"]);
    expect(parseRange("bogus")).toBe("7d");
  });

  it("shows the empty-organization state for administrators and members, without any number", async () => {
    stubFetch({ [route]: () => dashboardJson({ visible_services: 0, associated_environments: 0, registered_destinations: 0, never_reported_services: 0, observations: outcomesJson(), release_correlation: correlationJson(), recent_activity: [], by_day: [] }) });
    open("#/overview", "admin");
    await settle();
    expect(text()).toContain("No services are registered yet");
    expect(root.querySelector('a[href="#/onboarding"]')).not.toBeNull();
    expect(root.querySelector(".metric-card")).toBeNull();
    dispose();
    open("#/overview", "member");
    await settle();
    expect(text()).toContain("No services are visible to you");
    expect(root.querySelector('a[href="#/onboarding"]')).toBeNull();
  });

  it("explains a refused account (403) without a retry, and an installation without summaries (503) with one", async () => {
    stubFetch({ [route]: () => apiError(403, "access_denied") });
    open();
    await settle();
    expect(root.querySelector(".state-forbidden")).not.toBeNull();
    expect(text()).toContain("not available to this account");
    expect(root.querySelector(".state-block button")).toBeNull();
    dispose();
    stubFetch({ [route]: () => apiError(503, "operational_summary_unavailable") });
    open();
    await settle();
    expect(text()).toContain("not available on this installation");
  });

  it("shows a temporary failure with a working retry and rejects a malformed response instead of guessing", async () => {
    let fail = true;
    stubFetch({ [route]: () => (fail ? apiError(500, "internal_error") : dashboardJson()) });
    open();
    await settle();
    expect(root.querySelector('[role="alert"]')).not.toBeNull();
    expect(root.querySelector(".metric-card")).toBeNull();
    fail = false;
    root.querySelector<HTMLButtonElement>(".state-error button")!.click();
    await settle();
    expect(root.querySelector(".metric-card")).not.toBeNull();
    dispose();
    stubFetch({ [route]: () => dashboardJson({ visible_services: -1 }) });
    open();
    await settle();
    expect(text()).toContain("Unexpected response");
  });

  it("renders unknown outcome and correlation values as text instead of failing", async () => {
    stubFetch({ [route]: () => dashboardJson({ recent_activity: [activityJson({ state: "paused<b>", release_match: "future_match" })] }) });
    open();
    await settle();
    expect(root.querySelector(".activity-item b")).toBeNull();
    expect(text()).toContain("Paused<b>");
  });
});

describe("summary contract", () => {
  it("parses the documented dashboard and rejects counts that are not non-negative integers", () => {
    expect(parseDashboardSummary(dashboardJson()).observations).toMatchObject({ total: 6, rolledBack: 1, inProgress: 1, stale: 1 });
    expect(() => parseDashboardSummary(dashboardJson({ observations: outcomesJson({ failed: 1.5 }) }))).toThrow(ContractError);
    expect(() => parseDashboardSummary(dashboardJson({ visible_services: "2" }))).toThrow(ContractError);
  });

  it("treats a missing latest release and a null last receipt as 'none', not as an error", () => {
    const page = parseServiceSummaryPage(summaryPage(serviceSummaries()));
    expect(page.items[1]).toMatchObject({ neverReported: true, latestRegisteredRelease: null, lastReceivedAt: null });
    expect(page.items[0]!.environments[1]!.destination).toBeNull();
  });

  it("follows the cursor until it is empty and reports a read cut short as incomplete", async () => {
    let n = 0;
    stubFetch({ "GET /v1/service-summaries": () => summaryPage([serviceSummaryJson({ service: { id: `svc_${n}`, name: "S", slug: "s", owning_team_id: "t", project_id: null, revision: 1 } })], ++n < 3 ? `svc_${n - 1}` : null) });
    expect(await listAllServiceSummaries("7d")).toMatchObject({ complete: true, items: { length: 3 } });
    n = -1000;
    const cut = await listAllServiceSummaries("7d", undefined, 2);
    expect(cut).toMatchObject({ complete: false, items: { length: 2 } });
  });
});

describe("operational presentation", () => {
  it("lists all eight outcomes and five correlation categories, summing to the server's totals", () => {
    const o = parseDashboardSummary(dashboardJson()).observations;
    expect(outcomeSegments(o).reduce((s, x) => s + x.count, 0)).toBe(o.total);
    const c = parseDashboardSummary(dashboardJson()).releaseCorrelation;
    expect(correlationSegments(c).reduce((s, x) => s + x.count, 0)).toBe(c.matched + c.notMatched);
  });

  it("rounds a share down so a near-total never reads as 100%", () => {
    expect(share(199, 200)).toBe("99%");
    expect(share(1, 3)).toBe("33%");
  });

  it("draws one bar per non-empty day and keeps the numbers as a table", () => {
    const figure = dailyChart([{ day: "2026-12-06", count: 0 }, { day: "2026-12-07", count: 2 }, { day: "2026-12-08", count: 4 }], { title: "Per day", summary: "x" });
    expect(figure.querySelectorAll(".daily-bar")).toHaveLength(2);
    expect(figure.querySelector("svg")!.getAttribute("aria-hidden")).toBe("true");
    expect([...figure.querySelectorAll("tbody tr")].map((r) => r.textContent)).toEqual(["2026-12-060", "2026-12-072", "2026-12-084"]);
    expect(figure.textContent).toContain("Busiest day: 2026-12-08 (4)");
  });

  it("sizes bars by SVG attributes, never inline styles", () => {
    const list = barList([{ key: "a", count: 3 }], { label: "x", other: 1 });
    expect(list.querySelector("[style]")).toBeNull();
    expect(list.querySelector("rect")!.getAttribute("width")).toBe("75");
  });
});

describe("catalog filtering and sorting", () => {
  const items = parseServiceSummaryPage(summaryPage([
    ...serviceSummaries(),
    serviceSummaryJson({ service: { id: "svc_zeta", name: "Zeta", slug: "zeta", owning_team_id: "team_b", project_id: "proj_b", revision: 1 }, last_received_at: "2026-12-08T11:00:00Z", observations: outcomesJson({ total: 3, failed: 2, succeeded: 1 }) }),
  ])).items;

  it("filters by team, project (including none), environment and reporting", () => {
    const d = directory();
    const ids = (patch: Partial<typeof defaultView>) => items.filter((i) => matches(i, { ...defaultView, ...patch }, d)).map((i) => i.service.id);
    expect(ids({ team: "team_b" })).toEqual(["svc_zeta"]);
    expect(ids({ project: "none" })).toEqual(["svc_web"]);
    expect(ids({ project: "proj_a" })).toEqual(["svc_catalog"]);
    expect(ids({ environment: "env_prod" })).toEqual(["svc_catalog", "svc_zeta"]);
    expect(ids({ reporting: "never" })).toEqual(["svc_web"]);
    expect(ids({ reporting: "reported" })).toEqual(["svc_catalog", "svc_zeta"]);
    expect(ids({ team: "team_a", reporting: "reported" })).toEqual(["svc_catalog"]);
  });

  it("sorts with never-reported services last in both directions, and by failures", () => {
    const d = directory();
    const order = (patch: Partial<typeof defaultView>) => sortItems(items, { ...defaultView, ...patch }, d).map((i) => i.service.id);
    expect(order({ sort: "received", dir: "desc" })).toEqual(["svc_zeta", "svc_catalog", "svc_web"]);
    expect(order({ sort: "received", dir: "asc" })).toEqual(["svc_catalog", "svc_zeta", "svc_web"]);
    expect(order({ sort: "failed", dir: "desc" })[0]).toBe("svc_zeta");
    expect(order({ sort: "name", dir: "desc" })).toEqual(["svc_zeta", "svc_web", "svc_catalog"]);
  });

  it("offers only the teams, projects and environments that exist in the catalog read", () => {
    const options = filterOptions(items, directory());
    expect(options.teams.map((o) => o.value)).toEqual(["team_a", "team_b"]);
    expect(options.projects.at(-1)).toEqual({ value: "none", label: "No project" });
    expect(options.environments.map((o) => o.value).sort()).toEqual(["env_dev", "env_prod"]);
  });

  it("round-trips the view through the address and ignores unknown values", () => {
    const view = viewFromQuery(new URLSearchParams("team=team_a&reporting=never&sort=failed&dir=asc&q=%20web "));
    expect(view).toMatchObject({ team: "team_a", reporting: "never", sort: "failed", dir: "asc", q: "web" });
    expect(queryFromView(view)).toMatchObject({ team: "team_a", reporting: "never", sort: "failed", dir: "asc", q: "web" });
    expect(viewFromQuery(new URLSearchParams("sort=evil&reporting=x&dir=up"))).toMatchObject({ sort: "name", reporting: "all", dir: "asc" });
    expect(viewFromQuery(new URLSearchParams("sort=received")).dir).toBe("desc");
  });

  it("finds the latest reported deployment across environments by first receipt", () => {
    const item = parseServiceSummaryPage(summaryPage([serviceSummaryJson({ environments: [envSummaryJson({ latest_reported_deployment: activityJson({ id: "a", first_received_at: "2026-12-08T09:00:00Z" }) }), envSummaryJson({ id: "env_prod", name: "Production", latest_reported_deployment: activityJson({ id: "b", first_received_at: "2026-12-08T10:00:00Z" }) })] })])).items[0]!;
    expect(latestReported(item)!.id).toBe("b");
  });
});
