import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { parseEnvironmentMetadata, parseServices } from "../src/api/contract";
import { Directory } from "../src/api/directory";
import { parseHash } from "../src/lib/router";
import { renderServices } from "../src/pages/services";
import { routingLabel } from "../src/pages/services/repositories";
import { parseRepositoryLink } from "../src/api/contract";
import { adminCapabilities, developerCapabilities, environments, page, releaseJson, serviceSummaryJson, services, summaryPage, viewerCapabilities } from "./fixtures";
import { apiError, jsonResponse, resetDom, settle, stubFetch, type Recorded } from "./helpers";
import { providerJson } from "./platform-fixtures";

let root: HTMLElement;
let dispose: () => void = () => undefined;
type Rec = Record<string, any>;

const link = (overrides: Rec = {}): Rec => ({ id: "link_1", repository_id: "repo_1", repository_url: "https://github.com/example/catalog", service_id: "svc_catalog", source_path: ".", routing_revision: 1, linked_by: "usr_admin", linked_at: "2026-12-01T10:00:00Z", ...overrides });
const forgejoConn = (overrides: Rec = {}) => providerJson({ id: "pc_forgejo", name: "Team Forgejo", provider_type: "forgejo", configuration: { base_url: "https://scm.example.test:8443/git" }, credential_references: { access_token: "env:T" }, capabilities: ["source-verification"], ...overrides });
const giteaConn = () => providerJson({ id: "pc_gitea", name: "Lab Gitea", provider_type: "gitea", configuration: { base_url: "https://git.lab.example.test" }, credential_references: { access_token: "env:G" }, capabilities: ["source-verification"] });

function open(role: "admin" | "member"): void {
  const directory = new Directory(parseServices(services), parseEnvironmentMetadata(environments));
  dispose = renderServices(root, { directory, role, navigate: vi.fn(), refreshDirectory: async () => undefined, openAdminPanel: vi.fn() }, parseHash("#/services/svc_catalog"));
}

function backend(capabilities: Rec, links: Rec[] = [link()], connections: Rec[] = [forgejoConn(), giteaConn()]) {
  const state = { links: [...links] };
  const calls: Recorded[] = [];
  const routes: Record<string, (r: Recorded) => unknown> = {
    "GET /v1/services/svc_catalog": () => services[0],
    "GET /v1/services/svc_catalog/releases": () => ({ items: [releaseJson()], next_after: null }),
    "GET /v1/services/svc_catalog/destination-bindings": () => [],
    "GET /v1/deployment-observations": () => page([]),
    "GET /v1/service-summaries": () => summaryPage([serviceSummaryJson({ capabilities })]),
    "GET /v1/services/svc_catalog/repositories": () => state.links,
    "GET /v1/provider-connections": () => connections,
  };
  return { state, routes, calls };
}
const rows = () => [...root.querySelectorAll<HTMLElement>(".repository-row")];
const section = () => root.querySelector('section[aria-labelledby="section-repositories"]')!;
const buttons = (label: string) => [...section().querySelectorAll<HTMLButtonElement>("button")].filter((b) => b.textContent === label);
const dialogButton = (label: string) => [...document.querySelectorAll<HTMLElement>('[role="dialog"] button')].find((b) => b.textContent === label)!;
const note = () => section().querySelector(".repositories > .status-line")!;

beforeEach(() => {
  resetDom();
  document.cookie = "launchpad_csrf=csrf-1; path=/";
  root = document.createElement("div");
  document.body.append(root);
});
afterEach(() => {
  dispose();
  dispose = () => undefined;
  resetDom();
});

describe("repository links follow the service's capabilities", () => {
  it("gives an administrator every control: link, verify, unlink and provider routing", async () => {
    stubFetch(backend(adminCapabilities).routes);
    open("admin");
    await settle(15);
    expect(rows()).toHaveLength(1);
    expect(buttons("Verify")).toHaveLength(1);
    expect(buttons("Unlink")).toHaveLength(1);
    expect(section().querySelector('[name="repository_url"]')).not.toBeNull();
    expect(section().querySelector(".assign-control")).not.toBeNull();
  });

  it("lets a developer link, verify and unlink, but not choose a provider connection", async () => {
    stubFetch(backend(developerCapabilities).routes);
    open("member");
    await settle(15);
    expect(buttons("Verify")).toHaveLength(1);
    expect(section().querySelector('[name="repository_url"]')).not.toBeNull();
    expect(section().querySelector(".assign-control")).toBeNull();
    expect(section().textContent).not.toContain("Choose a connection");
  });

  it("shows a viewer the links and no control at all, with the reason", async () => {
    const calls = stubFetch(backend(viewerCapabilities).routes);
    open("member");
    await settle(15);
    expect(rows()).toHaveLength(1);
    expect(buttons("Verify")).toHaveLength(0);
    expect(buttons("Unlink")).toHaveLength(0);
    expect(section().querySelector("form")).toBeNull();
    expect(section().textContent).toContain("You can see these links but not change them");
    // A member is never asked for the administrator-only connection list.
    expect(calls.some((c) => c.url.pathname === "/v1/provider-connections")).toBe(false);
  });

  it("offers nothing, and says so, when capabilities could not be read, even to an administrator", async () => {
    const b = backend(adminCapabilities);
    b.routes["GET /v1/service-summaries"] = () => apiError(503, "operational_summary_unavailable");
    stubFetch(b.routes);
    open("admin");
    await settle(15);
    expect(rows()).toHaveLength(1);
    expect(buttons("Verify")).toHaveLength(0);
    expect(section().textContent).toContain("could not be determined");
  });
});

describe("routing and verification, per provider", () => {
  it("names how each link is routed: the original GitHub routing, or a connection with its base URL", async () => {
    const b = backend(adminCapabilities, [link(), link({ id: "link_2", repository_url: "https://scm.example.test:8443/git/team/repo", provider_connection_id: "pc_forgejo" })]);
    stubFetch(b.routes);
    open("admin");
    await settle(15);
    expect(rows()[0]!.textContent).toContain("GitHub, original routing");
    expect(rows()[1]!.textContent).toContain("Team Forgejo (Forgejo)");
    expect(rows()[1]!.textContent).toContain("https://scm.example.test:8443/git");
    expect(rows()[1]!.textContent).not.toContain("env:T");
  });

  it("shows only the connection ID, as a short value, to someone who cannot read connections", async () => {
    const b = backend(developerCapabilities, [link({ provider_connection_id: "pc_0123456789abcdef0123" })]);
    stubFetch(b.routes);
    open("member");
    await settle(15);
    expect(rows()[0]!.textContent).toContain("Provider connection pc_0123456789ab");
  });

  it("assigns a connection after a confirmation that says it cannot be undone and contacts nothing", async () => {
    const b = backend(adminCapabilities);
    const calls = stubFetch({ ...b.routes, "PUT /v1/services/svc_catalog/repositories/link_1/provider-connection": () => new Response(null, { status: 204 }) });
    open("admin");
    await settle(15);
    const select = section().querySelector<HTMLSelectElement>('[name="route_link_1"]')!;
    expect([...select.options].map((o) => o.textContent)).toEqual(["Choose a connection", "Team Forgejo (Forgejo, https://scm.example.test:8443/git)", "Lab Gitea (Gitea, https://git.lab.example.test)"]);
    select.value = "pc_forgejo";
    select.dispatchEvent(new Event("change"));
    section().querySelector<HTMLButtonElement>(".assign-control button")!.click();
    await settle();
    expect(document.querySelector('[role="dialog"]')!.textContent).toContain("cannot be removed afterwards");
    expect(document.querySelector('[role="dialog"]')!.textContent).toContain("Nothing is contacted now");
    dialogButton("Assign").click();
    await settle(15);
    const write = calls.find((c) => c.method === "PUT")!;
    expect(JSON.parse(write.body!)).toEqual({ provider_connection_id: "pc_forgejo" });
    expect(note().textContent).toContain("Nothing was contacted: verify the link to test it");
  });

  it("does not offer a disabled connection or one that cannot verify sources", async () => {
    const b = backend(adminCapabilities, [link()], [forgejoConn({ enabled: false }), forgejoConn({ id: "pc_exec", name: "Runner", capabilities: ["deployment-execution"] }), giteaConn()]);
    stubFetch(b.routes);
    open("admin");
    await settle(15);
    const options = [...section().querySelectorAll<HTMLOptionElement>('[name="route_link_1"] option')].map((o) => o.value);
    expect(options).toEqual(["", "pc_gitea"]);
  });

  it("says the assignment was refused, in words, when the server rejects the connection", async () => {
    const b = backend(adminCapabilities);
    stubFetch({ ...b.routes, "PUT /v1/services/svc_catalog/repositories/link_1/provider-connection": () => apiError(400, "invalid_provider_connection") });
    open("admin");
    await settle(15);
    const select = section().querySelector<HTMLSelectElement>('[name="route_link_1"]')!;
    select.value = "pc_gitea";
    section().querySelector<HTMLButtonElement>(".assign-control button")!.click();
    await settle();
    dialogButton("Assign").click();
    await settle(15);
    expect(note().textContent).toContain("Could not assign the connection");
    expect(note().className).toContain("status-error");
  });

  it("shows the verified provider and default branch after a successful verification, without claiming more", async () => {
    const b = backend(adminCapabilities, [link({ repository_url: "https://scm.example.test:8443/git/team/repo", provider_connection_id: "pc_forgejo" })]);
    stubFetch({
      ...b.routes,
      "POST /v1/services/svc_catalog/repositories/link_1/verify": () => {
        b.state.links = [link({ repository_url: "https://scm.example.test:8443/git/team/repo", provider_connection_id: "pc_forgejo", provider: "forgejo", default_branch: "main", verified_at: "2026-12-08T10:00:00Z" })];
        return b.state.links[0];
      },
    });
    open("admin");
    await settle(15);
    expect(rows()[0]!.textContent).toContain("Not verified");
    buttons("Verify")[0]!.click();
    await settle(15);
    expect(note().textContent).toContain("Forgejo confirmed the repository and the source directory on main");
    expect(note().textContent).toContain("anything about builds or deployments");
    expect(rows()[0]!.textContent).toContain("Verified");
    expect(rows()[0]!.textContent).toContain("Forgejo · default branch main");
    expect(rows()[0]!.textContent).toContain("Not a statement about builds or deployments");
  });

  it.each([
    [503, "source_control_not_configured", "forgejo", ["allowlist", "restart", "does not do any of that"]],
    [503, "source_control_not_configured", "gitea", ["environment", "Gitea"]],
    [422, "unsupported_repository_host", "forgejo", ["installation base URL"]],
    [422, "repository_unavailable", "gitea", ["read:repository"]],
    [502, "source_control_provider_unavailable", "forgejo", ["private certificate authority", "restart"]],
  ])("explains a %i %s from a %s connection in that provider's terms", async (status, code, kind, phrases) => {
    const connection = kind === "forgejo" ? forgejoConn() : giteaConn();
    const b = backend(adminCapabilities, [link({ repository_url: "https://scm.example.test/team/repo", provider_connection_id: connection.id })], [connection]);
    stubFetch({ ...b.routes, "POST /v1/services/svc_catalog/repositories/link_1/verify": () => apiError(status, code) });
    open("admin");
    await settle(15);
    buttons("Verify")[0]!.click();
    await settle(15);
    expect(note().className).toContain("status-error");
    for (const phrase of phrases) expect(note().textContent).toContain(phrase);
    expect(rows()[0]!.textContent).toContain("Not verified");
  });

  it("keeps the existing GitHub workflow: link, verify through the original routing, and GitHub wording on failure", async () => {
    const b = backend(adminCapabilities);
    stubFetch({ ...b.routes, "POST /v1/services/svc_catalog/repositories/link_1/verify": () => apiError(422, "repository_unavailable") });
    open("admin");
    await settle(15);
    buttons("Verify")[0]!.click();
    await settle(15);
    expect(note().textContent).toContain("app installation");
  });

  it("describes routing without a connection list in words, for the link itself", () => {
    const l = parseRepositoryLink(link());
    expect(routingLabel(l, null).text).toBe("GitHub, original routing");
    expect(routingLabel(parseRepositoryLink(link({ provider_connection_id: "pc_x" })), null).text).toContain("pc_x");
  });
});

describe("linking and unlinking", () => {
  it("links with a trimmed URL and source directory, and says nothing was contacted", async () => {
    const b = backend(developerCapabilities, []);
    const calls = stubFetch({ ...b.routes, "POST /v1/services/svc_catalog/repositories": (r) => { b.state.links = [link({ repository_url: JSON.parse(r.body!).repository_url })]; return jsonResponse(201, b.state.links[0]); } });
    open("member");
    await settle(15);
    const url = section().querySelector<HTMLInputElement>('[name="repository_url"]')!;
    url.value = "  https://scm.example.test/team/repo ";
    url.dispatchEvent(new Event("input"));
    section().querySelector("form")!.dispatchEvent(new Event("submit", { cancelable: true }));
    await settle(15);
    expect(JSON.parse(calls.find((c) => c.method === "POST")!.body!)).toEqual({ repository_url: "https://scm.example.test/team/repo", source_path: "" });
    expect(note().textContent).toContain("has not contacted it");
    expect(rows()).toHaveLength(1);
  });

  it("checks the address before sending", async () => {
    const b = backend(developerCapabilities, []);
    const calls = stubFetch(b.routes);
    open("member");
    await settle(15);
    for (const bad of ["http://scm.example.test/a/b", "https://scm.example.test/only-one", "not a url", "https://u:p@scm.example.test/a/b"]) {
      const url = section().querySelector<HTMLInputElement>('[name="repository_url"]')!;
      url.value = bad;
      section().querySelector("form")!.dispatchEvent(new Event("submit", { cancelable: true }));
      await settle();
      expect(section().querySelector(".field-error:not([hidden])"), bad).not.toBeNull();
    }
    expect(calls.some((c) => c.method === "POST")).toBe(false);
  });

  it("confirms before unlinking, says what it does not undo, and refuses quietly when permission was lost meanwhile", async () => {
    const b = backend(developerCapabilities);
    const calls = stubFetch({ ...b.routes, "DELETE /v1/services/svc_catalog/repositories/link_1": () => apiError(403, "access_denied") });
    open("member");
    await settle(15);
    buttons("Unlink")[0]!.click();
    await settle();
    expect(document.querySelector('[role="dialog"]')!.textContent).toContain("Releases already registered keep their recorded sources");
    dialogButton("Cancel").click();
    await settle();
    expect(calls.some((c) => c.method === "DELETE")).toBe(false);
    buttons("Unlink")[0]!.click();
    await settle();
    dialogButton("Unlink").click();
    await settle(15);
    // A visible action can still be refused: the server decides again.
    expect(note().className).toContain("status-error");
    expect(note().textContent).toContain("Could not unlink");
    expect(rows()).toHaveLength(1);
  });
});
