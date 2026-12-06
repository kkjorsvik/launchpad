// Platform engineering pages: destinations, providers, machine identities, and
// the links between them, services and deployments. All against a stubbed API
// that answers with server-shaped JSON.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { parseEnvironmentMetadata, parseProjects, parseServices, parseTeams } from "../src/api/contract";
import { Directory } from "../src/api/directory";
import { parseHash } from "../src/lib/router";
import { renderDestinations } from "../src/pages/destinations";
import { renderMachines } from "../src/pages/machines";
import { reportingState } from "../src/pages/machines/status";
import { renderProviders } from "../src/pages/providers";
import { renderServices } from "../src/pages/services";
import { environments, page, projects, releaseJson, runJson, services, teams } from "./fixtures";
import { bindingJson, credentialJson, grantJson, machineJson, providerJson, revisionJson } from "./platform-fixtures";
import { apiError, resetDom, settle, stubFetch, type Recorded } from "./helpers";
import { parseMachineIdentities } from "../src/api/contract";

let root: HTMLElement;
let dispose: () => void = () => undefined;
const navigate = vi.fn<(hash: string) => void>();

function context(role: "admin" | "member" = "admin") {
  const directory = new Directory(parseServices(services), parseEnvironmentMetadata(environments), { teams: parseTeams(teams), projects: role === "admin" ? parseProjects(projects) : null });
  return { directory, role, navigate, refreshDirectory: async () => undefined };
}

const text = () => root.textContent ?? "";
const bindingsRoute = "GET /v1/destination-bindings";
const bindingRoute = "GET /v1/destination-bindings/binding_example";
const revisionsRoute = "GET /v1/destination-bindings/binding_example/revisions";
const providersRoute = "GET /v1/provider-connections";
const machinesRoute = "GET /v1/machine-identities";
const grantsRoute = "GET /v1/machine-identities/machine_example/grants";
const credentialsRoute = "GET /v1/machine-identities/machine_example/credentials";

beforeEach(() => {
  resetDom();
  root = document.createElement("div");
  document.body.append(root);
});
afterEach(() => {
  dispose();
  dispose = () => undefined;
  resetDom();
  vi.unstubAllGlobals();
});

const calledPaths = (calls: Recorded[]) => calls.map((c) => `${c.method} ${c.url.pathname}`);
const links = () => [...root.querySelectorAll("a")].map((a) => a.getAttribute("href"));

describe("destinations inventory", () => {
  const open = (hash = "#/destinations") => {
    dispose = renderDestinations(root, context(), parseHash(hash));
  };

  it("lists registered destinations with their service, environment, locator and state", async () => {
    stubFetch({ [bindingsRoute]: () => [bindingJson(), bindingJson({ id: "binding_two", service_id: "svc_web", environment_id: "env_dev", enabled: false, revision: 3 })] });
    open();
    await settle();
    const rows = [...root.querySelectorAll("tr.destination-row")];
    expect(rows).toHaveLength(2);
    expect(rows[0]!.textContent).toContain("Catalog API");
    expect(rows[0]!.textContent).toContain("Development");
    expect(rows[0]!.textContent).toContain("aws-ecs");
    expect(rows[0]!.textContent).toContain("cluster");
    expect(rows[0]!.textContent).toContain("Enabled");
    expect(rows[1]!.textContent).toContain("Disabled");
    expect(rows[0]!.querySelector("a")!.getAttribute("href")).toBe("#/destinations/binding_example");
  });

  it("says plainly that this is registered configuration and not discovered infrastructure", async () => {
    stubFetch({ [bindingsRoute]: () => [bindingJson()] });
    open();
    await settle();
    const banner = root.querySelector(".registered-banner")!;
    expect(banner.textContent).toContain("not discovered infrastructure");
    expect(banner.textContent).toContain("has not looked at");
    expect(banner.textContent).toContain("shows no health");
    // No health, status or reachability column for the infrastructure exists.
    const headers = [...root.querySelectorAll("th[scope=col]")].map((th) => th.textContent);
    expect(headers).not.toContain("Health");
    expect(headers).not.toContain("Status");
    expect(text()).toContain("does not mean the destination was checked");
  });

  it("never renders a locator as a link", async () => {
    stubFetch({ [bindingsRoute]: () => [bindingJson({ locator: { account_id: "123456789012", region: "us-east-1", cluster: "https://evil.example/x", service: "javascript:alert(1)" } })] });
    open();
    await settle();
    for (const href of links()) expect(href).toMatch(/^#\//);
    expect(root.querySelectorAll("a[href^='http'], a[href^='javascript']")).toHaveLength(0);
    expect(text()).toContain("javascript:alert(1)");
  });

  it("lists associated environments that have no destination", async () => {
    // svc_catalog: dev + prod; only dev has a destination. svc_web: dev, none registered.
    stubFetch({ [bindingsRoute]: () => [bindingJson()] });
    open();
    await settle();
    const unbound = root.querySelector('section[aria-labelledby="section-unbound"]')!;
    const rows = [...unbound.querySelectorAll("tbody tr")].map((row) => row.textContent);
    expect(rows).toHaveLength(2);
    expect(rows.join("|")).toContain("Catalog API");
    expect(rows.join("|")).toContain("Production");
    expect(rows.join("|")).toContain("Web frontend");
  });

  it("filters by service, environment or locator without calling the server again", async () => {
    const calls = stubFetch({ [bindingsRoute]: () => [bindingJson(), bindingJson({ id: "binding_two", service_id: "svc_web", locator: { account_id: "123456789012", region: "eu-west-1", cluster: "web", service: "web" } })] });
    open();
    await settle();
    const input = root.querySelector<HTMLInputElement>("#destination-search")!;
    input.value = "eu-west";
    input.dispatchEvent(new Event("input"));
    expect(root.querySelectorAll("tr.destination-row")).toHaveLength(1);
    expect(root.querySelector(".list-count")!.textContent).toContain("1 of 2");
    input.value = "nothing-like-this";
    input.dispatchEvent(new Event("input"));
    expect(text()).toContain("No destination matches your search");
    expect(calls.filter((c) => c.url.pathname === "/v1/destination-bindings")).toHaveLength(1);
  });

  it("has an empty state that offers to register one", async () => {
    stubFetch({ [bindingsRoute]: () => [] });
    open();
    await settle();
    expect(text()).toContain("No destinations are registered");
    expect(root.querySelector(`a[href="#/destinations/new"]`)).not.toBeNull();
  });

  it("shows loading first, then an error with a working retry", async () => {
    let fail = true;
    stubFetch({ [bindingsRoute]: () => (fail ? apiError(500, "internal_error") : [bindingJson()]) });
    open();
    expect(root.querySelector(".state-loading")).not.toBeNull();
    await settle();
    expect(root.querySelector(".state-error")).not.toBeNull();
    expect(text()).toContain("500, internal_error");
    fail = false;
    [...root.querySelectorAll("button")].find((b) => b.textContent === "Try again")!.click();
    await settle();
    expect(root.querySelectorAll("tr.destination-row")).toHaveLength(1);
  });

  it("shows an unauthorized state, with no retry, when the server refuses", async () => {
    stubFetch({ [bindingsRoute]: () => apiError(403, "access_denied") });
    open();
    await settle();
    expect(root.querySelector(".state-forbidden")).not.toBeNull();
    expect(text()).toContain("don't have access");
    expect([...root.querySelectorAll("button")].some((b) => b.textContent === "Try again")).toBe(false);
  });

  it("gives each table a caption and column scopes for assistive technology", async () => {
    stubFetch({ [bindingsRoute]: () => [bindingJson()] });
    open();
    await settle();
    for (const table of root.querySelectorAll("table")) {
      expect(table.querySelector("caption")).not.toBeNull();
      expect(table.querySelectorAll("th[scope=col]").length).toBeGreaterThan(0);
    }
    expect(root.querySelector("label[for=destination-search]")).not.toBeNull();
  });
});

describe("destination detail and revision history", () => {
  const open = (hash = "#/destinations/binding_example") => {
    dispose = renderDestinations(root, context(), parseHash(hash));
  };
  const detailRoutes = () => ({
    [bindingRoute]: () => bindingJson({ execution_connection_id: "pc_example", revision: 3 }),
    [revisionsRoute]: () => ({
      revisions: [revisionJson(1), revisionJson(2, { locator: { account_id: "123456789012", region: "us-east-1", cluster: "prod", service: "checkout-v2" } }), revisionJson(3, { enabled: false, execution_connection_id: "pc_example", locator: { account_id: "123456789012", region: "us-east-1", cluster: "prod", service: "checkout-v2" } })],
      next_after_revision: null,
    }),
    [providersRoute]: () => [providerJson()],
    "GET /v1/deployment-observations": () => page([runJson()]),
  });

  it("shows the settings, the current revision and where the destination is used", async () => {
    stubFetch(detailRoutes());
    open();
    await settle(15);
    expect(root.querySelector("h2")!.textContent).toBe("Catalog API · Development");
    const settings = root.querySelector('section[aria-labelledby="section-settings"]')!.textContent!;
    expect(settings).toContain("aws-ecs");
    expect(settings).toContain("123456789012");
    expect(settings).toContain("Current revision3");
    expect(settings).toContain("Not checked against the real destination");
    expect(settings).toContain("Corporate GitHub");
    expect(root.querySelector('a[href="#/providers"]')).not.toBeNull();
    expect(root.querySelector('a[href="#/services/svc_catalog"]')).not.toBeNull();
    expect(root.querySelector(".registered-banner")!.textContent).toContain("not discovered infrastructure");
  });

  it("lists every revision oldest first, marks the current one, and says what changed", async () => {
    stubFetch(detailRoutes());
    open();
    await settle(15);
    const rows = [...root.querySelectorAll("tr.revision-row")];
    expect(rows.map((row) => row.getAttribute("data-revision"))).toEqual(["1", "2", "3"]);
    expect(rows[0]!.textContent).toContain("created");
    expect(rows[1]!.textContent).toContain("service: checkout → checkout-v2");
    expect(rows[2]!.textContent).toContain("disabled");
    expect(rows[2]!.textContent).toContain("execution connection: none → pc_example");
    expect(rows[2]!.querySelector(".kind-tag")!.textContent).toBe("current");
    expect(rows[0]!.querySelector(".kind-tag")).toBeNull();
    expect(text()).toContain("never edited or deleted");
  });

  it("pages revisions with the server's cursor and keeps comparing across the page boundary", async () => {
    const calls = stubFetch({
      ...detailRoutes(),
      [revisionsRoute]: (request) =>
        request.url.searchParams.get("after_revision") === "1"
          ? { revisions: [revisionJson(2, { enabled: false })], next_after_revision: null }
          : { revisions: [revisionJson(1)], next_after_revision: 1 },
      [bindingRoute]: () => bindingJson({ revision: 2 }),
    });
    open();
    await settle(15);
    expect(root.querySelectorAll("tr.revision-row")).toHaveLength(1);
    [...root.querySelectorAll("button")].find((b) => b.textContent === "Show more")!.click();
    await settle(10);
    const rows = [...root.querySelectorAll("tr.revision-row")];
    expect(rows).toHaveLength(2);
    expect(rows[1]!.textContent).toContain("disabled");
    expect(rows[1]!.textContent).not.toContain("created");
    const revisionCalls = calls.filter((c) => c.url.pathname.endsWith("/revisions"));
    expect(revisionCalls.map((c) => c.url.searchParams.get("after_revision"))).toEqual([null, "1"]);
    expect([...root.querySelectorAll("button")].some((b) => b.textContent === "Show more")).toBe(false);
  });

  it("shows reported deployments for the same service and environment, labelled as reports", async () => {
    const calls = stubFetch(detailRoutes());
    open();
    await settle(15);
    const call = calls.find((c) => c.url.pathname === "/v1/deployment-observations")!;
    expect(call.url.searchParams.get("service_id")).toBe("svc_catalog");
    expect(call.url.searchParams.get("environment_id")).toBe("env_dev");
    const section = root.querySelector('section[aria-labelledby="section-deployments"]')!;
    expect(section.textContent).toContain("Launchpad did not run or approve these deployments");
    expect(section.querySelector('a[href="#/deployments/obs_example"]')).not.toBeNull();
  });

  it("still shows the destination when its provider connection cannot be read", async () => {
    stubFetch({ ...detailRoutes(), [providersRoute]: () => apiError(500, "internal_error") });
    open();
    await settle(15);
    expect(root.querySelector('section[aria-labelledby="section-settings"]')!.textContent).toContain("pc_example");
  });

  it("keeps the rest of the page when history cannot be loaded, and can retry", async () => {
    let fail = true;
    stubFetch({ ...detailRoutes(), [revisionsRoute]: () => (fail ? apiError(500, "internal_error") : { revisions: [revisionJson(1)], next_after_revision: null }), [bindingRoute]: () => bindingJson({ revision: 1 }) });
    open();
    await settle(15);
    expect(root.querySelector('section[aria-labelledby="section-settings"]')).not.toBeNull();
    expect(root.querySelector('section[aria-labelledby="section-history"] .state-error')).not.toBeNull();
    fail = false;
    [...root.querySelectorAll("button")].find((b) => b.textContent === "Try again")!.click();
    await settle(10);
    expect(root.querySelectorAll("tr.revision-row")).toHaveLength(1);
  });

  it("explains a missing destination and offers the way back", async () => {
    stubFetch({ [bindingRoute]: () => apiError(404, "not_found") });
    open();
    await settle();
    expect(text()).toContain("Not found");
    expect(root.querySelector('a[href="#/destinations"]')).not.toBeNull();
  });

  it("marks a disabled destination as kept for history, not acceptable for new work", async () => {
    stubFetch({ ...detailRoutes(), [bindingRoute]: () => bindingJson({ enabled: false }) });
    open();
    await settle(15);
    expect(root.querySelector('section[aria-labelledby="section-settings"]')!.textContent).toContain("Not acceptable for new work");
  });

  it("aborts its requests when the page is left", async () => {
    stubFetch(detailRoutes());
    open();
    dispose();
    await settle(15);
    expect(root.querySelector('section[aria-labelledby="section-settings"]')).toBeNull();
  });
});

describe("provider connections", () => {
  const open = () => {
    dispose = renderProviders(root, context(), parseHash("#/providers"));
  };

  it("lists connections with type, state, capabilities and settings", async () => {
    stubFetch({ [providersRoute]: () => [providerJson(), providerJson({ id: "pc_two", name: "Archive", enabled: false })], [bindingsRoute]: () => [bindingJson({ execution_connection_id: "pc_example" })] });
    open();
    await settle(10);
    const cards = [...root.querySelectorAll("article.provider-card")];
    expect(cards).toHaveLength(2);
    expect(cards[0]!.textContent).toContain("Archive");
    const github = cards.find((card) => card.getAttribute("data-provider-id") === "pc_example")!;
    expect(github.textContent).toContain("Corporate GitHub");
    expect(github.textContent).toContain("github");
    expect(github.textContent).toContain("Source-verification");
    expect(github.textContent).toContain("app_id");
    expect(github.textContent).toContain("12345");
    expect(cards.find((c) => c.getAttribute("data-provider-id") === "pc_two")!.textContent).toContain("Disabled");
  });

  it("never shows where a credential is read from, only that a reference is configured", async () => {
    stubFetch({ [providersRoute]: () => [providerJson()], [bindingsRoute]: () => [] });
    open();
    await settle(10);
    expect(root.innerHTML).not.toContain("github-app-private-key");
    expect(root.innerHTML).not.toContain("/run/secrets");
    expect(text()).toContain("private_key");
    expect(text()).toContain("file reference configured (not shown)");
  });

  it("distinguishes registered configuration from a working connection", async () => {
    stubFetch({ [providersRoute]: () => [providerJson()], [bindingsRoute]: () => [] });
    open();
    await settle(10);
    expect(root.querySelector(".registered-banner")!.textContent).toContain("not a connection test");
    expect(text()).toContain("Launchpad has not read or tested it here");
    expect(text()).toContain("a check of form, not of connectivity or permissions");
    expect(text()).toContain("It is not a statement that it is working");
  });

  it("links the destinations that use a connection, and degrades when destinations cannot be loaded", async () => {
    stubFetch({ [providersRoute]: () => [providerJson()], [bindingsRoute]: () => [bindingJson({ execution_connection_id: "pc_example" }), bindingJson({ id: "other", execution_connection_id: null })] });
    open();
    await settle(10);
    expect(root.querySelectorAll('a[href="#/destinations/binding_example"]')).toHaveLength(1);
    expect(root.querySelector('a[href="#/destinations/other"]')).toBeNull();
    dispose();

    stubFetch({ [providersRoute]: () => [providerJson()], [bindingsRoute]: () => apiError(500, "internal_error") });
    open();
    await settle(10);
    expect(root.querySelectorAll("article.provider-card")).toHaveLength(1);
    expect(text()).toContain("Could not be loaded");
  });

  it("has empty, error and unauthorized states", async () => {
    stubFetch({ [providersRoute]: () => [] });
    open();
    await settle(10);
    expect(text()).toContain("No provider connections are registered");
    dispose();

    stubFetch({ [providersRoute]: () => apiError(503, "provider_connections_unavailable") });
    open();
    await settle(10);
    expect(root.querySelector(".state-error")).not.toBeNull();
    expect(text()).toContain("provider_connections_unavailable");
    dispose();

    stubFetch({ [providersRoute]: () => apiError(403, "access_denied") });
    open();
    await settle(10);
    expect(root.querySelector(".state-forbidden")).not.toBeNull();
  });

  it("renders configuration text from the server as text only", async () => {
    stubFetch({ [providersRoute]: () => [providerJson({ name: "<img src=x onerror=alert(1)>", configuration: { app_id: "<script>1</script>" } })], [bindingsRoute]: () => [] });
    open();
    await settle(10);
    expect(root.querySelector("img, script")).toBeNull();
    expect(text()).toContain("<script>1</script>");
  });
});

describe("machine identities", () => {
  const openList = () => {
    dispose = renderMachines(root, context(), parseHash("#/machines"));
  };
  const openDetail = () => {
    dispose = renderMachines(root, context(), parseHash("#/machines/machine_example"));
  };

  it("derives the reporting status from the two timestamps without conflating them", () => {
    const [reported, never, disabled] = parseMachineIdentities([machineJson(), machineJson({ last_reported_at: null }), machineJson({ status: "disabled" })]);
    expect(reportingState(reported!)).toBe("reported");
    expect(reportingState(never!)).toBe("never_reported");
    expect(reportingState(disabled!)).toBe("disabled");
    // Authentication alone (last_used_at) is not reporting.
    expect(reportingState(parseMachineIdentities([machineJson({ last_reported_at: null, last_used_at: "2026-12-03T10:00:00Z" })])[0]!)).toBe("never_reported");
  });

  it("lists identities with source, reporting status and last authenticated time", async () => {
    stubFetch({ [machinesRoute]: () => [machineJson(), machineJson({ id: "m2", name: "Quiet pipeline", last_reported_at: null, last_used_at: null, source: null })] });
    openList();
    await settle(10);
    const rows = [...root.querySelectorAll("tr.machine-row")];
    expect(rows).toHaveLength(2);
    const reported = rows.find((row) => row.getAttribute("data-machine-id") === "machine_example")!;
    expect(reported.textContent).toContain("github-actions");
    expect(reported.textContent).toContain("Has reported");
    expect(reported.querySelector("a")!.getAttribute("href")).toBe("#/machines/machine_example");
    const quiet = rows.find((row) => row.getAttribute("data-machine-id") === "m2")!;
    expect(quiet.textContent).toContain("Has not reported");
    expect(quiet.textContent).toContain("Not registered");
  });

  it("says that a report is receipt, not pipeline health", async () => {
    stubFetch({ [machinesRoute]: () => [machineJson()] });
    openList();
    await settle(10);
    const banner = root.querySelector(".registered-banner")!.textContent!;
    expect(banner).toContain("not the health of the pipeline");
    expect(banner).toContain("says nothing about whether the deployments succeeded");
  });

  it("has empty, error and unauthorized states", async () => {
    stubFetch({ [machinesRoute]: () => [] });
    openList();
    await settle(10);
    expect(text()).toContain("No machine identities are registered");
    dispose();
    stubFetch({ [machinesRoute]: () => apiError(500, "internal_error") });
    openList();
    await settle(10);
    expect(root.querySelector(".state-error")).not.toBeNull();
    dispose();
    stubFetch({ [machinesRoute]: () => apiError(403, "access_denied") });
    openList();
    await settle(10);
    expect(root.querySelector(".state-forbidden")).not.toBeNull();
  });

  it("shows grants and credential metadata, and never a secret, even if the response carried one", async () => {
    stubFetch({
      [machinesRoute]: () => [machineJson()],
      [grantsRoute]: () => [grantJson(), grantJson({ id: "g2", capability: "release.register", environment_id: null, revoked_at: "2026-12-02T00:00:00Z" })],
      [credentialsRoute]: () => [credentialJson(), credentialJson({ id: "cred_old", expires_at: "2020-01-01T00:00:00Z" }), credentialJson({ id: "cred_revoked", revoked_at: "2026-12-01T00:00:00Z", rotated_from: "cred_older" })],
    });
    openDetail();
    await settle(15);
    expect(root.querySelector("h2")!.textContent).toBe("GitHub Actions reporter");
    const grants = [...root.querySelectorAll("tr.grant-row")];
    expect(grants).toHaveLength(2);
    expect(grants[0]!.textContent).toContain("Catalog API");
    expect(grants[0]!.textContent).toContain("Development");
    expect(grants[0]!.textContent).toContain("Active");
    expect(grants[1]!.textContent).toContain("Revoked");
    expect(grants[1]!.textContent).toContain("Not environment-specific");
    const credentials = Object.fromEntries([...root.querySelectorAll("tr.credential-row")].map((row) => [row.getAttribute("data-credential-id"), row.textContent!]));
    expect(credentials["cred_example"]).toContain("active");
    expect(credentials["cred_old"]).toContain("expired");
    expect(credentials["cred_revoked"]).toContain("revoked");
    expect(credentials["cred_revoked"]).toContain("Replaced cred_older");
    expect(root.innerHTML).not.toContain("SHOULD_NEVER_BE_RENDERED");
    expect(text()).toContain("cannot be retrieved afterwards");
  });

  it("never calls a route that could return a secret", async () => {
    const calls = stubFetch({ [machinesRoute]: () => [machineJson()], [grantsRoute]: () => [], [credentialsRoute]: () => [] });
    openDetail();
    await settle(15);
    for (const call of calls) {
      expect(call.method).toBe("GET");
      expect(call.url.pathname).not.toMatch(/rotate|revoke/);
    }
    expect(calledPaths(calls)).toContain("GET /v1/machine-identities/machine_example/credentials");
  });

  it("links to the deployments reported by the identity's source system", async () => {
    stubFetch({ [machinesRoute]: () => [machineJson()], [grantsRoute]: () => [], [credentialsRoute]: () => [] });
    openDetail();
    await settle(15);
    expect(root.querySelector('a[href="#/deployments?source_system=github-actions"]')).not.toBeNull();
    expect(text()).toContain("Any successful use of a credential. Not a report.");
  });

  it("isolates a failure in one section, and says when the identity does not exist", async () => {
    stubFetch({ [machinesRoute]: () => [machineJson()], [grantsRoute]: () => apiError(500, "internal_error"), [credentialsRoute]: () => [credentialJson()] });
    openDetail();
    await settle(15);
    expect(root.querySelector('section[aria-labelledby="section-grants"] .state-error')).not.toBeNull();
    expect(root.querySelectorAll("tr.credential-row")).toHaveLength(1);
    dispose();

    stubFetch({ [machinesRoute]: () => [] });
    openDetail();
    await settle(10);
    expect(text()).toContain("Machine identity not found");
    expect(root.querySelector('a[href="#/machines"]')).not.toBeNull();
  });
});

describe("services and deployments link to the platform views", () => {
  const openService = (role: "admin" | "member") => {
    dispose = renderServices(root, context(role), parseHash("#/services/svc_catalog"));
  };
  const serviceRoutes = (extra = {}) => ({
    "GET /v1/services": () => services,
    "GET /v1/services/svc_catalog": () => services[0],
    "GET /v1/services/svc_catalog/releases": () => ({ items: [releaseJson()], next_after: null }),
    "GET /v1/deployment-observations": () => page([]),
    ...extra,
  });

  it("shows an administrator each associated environment beside its registered destination", async () => {
    const calls = stubFetch(serviceRoutes({ [bindingsRoute]: () => [bindingJson()] }));
    openService("admin");
    await settle(15);
    const rows = [...root.querySelectorAll("tr.service-destination-row")];
    expect(rows).toHaveLength(2);
    const dev = rows.find((row) => row.getAttribute("data-environment-id") === "env_dev")!;
    expect(dev.textContent).toContain("aws-ecs");
    expect(dev.querySelector("a")!.getAttribute("href")).toBe("#/destinations/binding_example");
    const prod = rows.find((row) => row.getAttribute("data-environment-id") === "env_prod")!;
    expect(prod.textContent).toContain("No destination registered");
    expect(calls.find((c) => c.url.pathname === "/v1/destination-bindings")!.url.searchParams.get("service_id")).toBe("svc_catalog");
    expect(root.querySelector('section[aria-labelledby="section-destinations"]')!.textContent).toContain("registered configuration");
  });

  it("does not show members the section and does not call the administrator endpoint", async () => {
    const calls = stubFetch(serviceRoutes());
    openService("member");
    await settle(15);
    expect(root.querySelector('section[aria-labelledby="section-destinations"]')).toBeNull();
    expect(calledPaths(calls).some((p) => p.includes("destination-bindings"))).toBe(false);
  });

  it("keeps the service page working if destinations cannot be loaded", async () => {
    stubFetch(serviceRoutes({ [bindingsRoute]: () => apiError(500, "internal_error") }));
    openService("admin");
    await settle(15);
    expect(root.querySelector('section[aria-labelledby="section-destinations"] .state-error')).not.toBeNull();
    expect(root.querySelector("tr.release-row")).not.toBeNull();
  });
});
