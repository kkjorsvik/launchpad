// Integration tests of the console shell: the real index.html, the real legacy
// administrator module and the new Deployments area, against a stubbed API that
// answers with server-shaped JSON.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import html from "../index.html?raw";
import { detectSession } from "../src/api/data";
import { dashboardJson, environments, page, releaseJson, runJson, serviceSummaries, services, summaryPage } from "./fixtures";
import { apiError, resetDom, settle, stubFetch, type Handler, type Recorded } from "./helpers";

let stop: () => void = () => undefined;

function loadPage(): void {
  const doc = new DOMParser().parseFromString(html, "text/html");
  document.body.replaceChildren(...Array.from(doc.body.childNodes).map((node) => document.importNode(node, true)));
}

async function boot(routes: Record<string, Handler>): Promise<Recorded[]> {
  vi.resetModules();
  loadPage();
  const calls = stubFetch(routes);
  const app = await import("../src/app");
  stop = await app.start();
  await settle(10);
  return calls;
}

const visible = (id: string) => !(document.getElementById(id) as HTMLElement).hidden;
const activePage = () => document.querySelector('[data-console-page]:not(.page-inactive)')?.getAttribute("data-console-page");
const navLabels = () => [...document.querySelectorAll<HTMLElement>("#console-navigation .nav-item")].filter((b) => !b.hidden).map((b) => b.textContent);
const paths = (calls: Recorded[]) => calls.map((c) => `${c.method} ${c.url.pathname}`);

const signedIn = { "GET /auth/session": () => ({ authenticated: true, provider_subject: "subject" }) };
const meJson = (role: "admin" | "member") => ({ user_id: "usr_example", organization: { id: "org_example", slug: "acme", name: "Acme Platform" }, organization_role: role });
const member: Record<string, Handler> = {
  ...signedIn,
  "GET /v1/me": () => meJson("member"),
  "GET /v1/environment-metadata": () => [{ id: "env_dev", slug: "dev", name: "Development" }],
  "GET /v1/services": () => services,
  "GET /v1/dashboard/summary": () => dashboardJson(),
  "GET /v1/service-summaries": () => summaryPage(serviceSummaries()),
  "GET /v1/catalog-metadata": () => ({ teams: [{ id: "team_a", slug: "platform", name: "Platform" }], projects: [] }),
  "GET /v1/deployment-observations": () => page([runJson()]),
  "GET /v1/deployment-observations/obs_example": () => runJson(),
  "GET /v1/deployment-observations/obs_example/events": () => page([]),
};
const admin: Record<string, Handler> = {
  ...member,
  "GET /v1/me": () => meJson("admin"),
  "GET /v1/environment-metadata": () => environments,
  "GET /v1/users": () => [],
  "GET /v1/invitations": () => [],
  "GET /v1/teams": () => [],
  "GET /v1/projects": () => [],
  "GET /v1/environments": () => environments,
};

beforeEach(resetDom);
afterEach(() => {
  stop();
  stop = () => undefined;
  resetDom();
});

describe("detectSession", () => {
  it("distinguishes signed out, no membership, denied, member and administrator", async () => {
    stubFetch({ "GET /auth/session": () => apiError(401, "authentication_required") });
    await expect(detectSession()).resolves.toEqual({ kind: "signed_out" });

    stubFetch({ ...signedIn, "GET /v1/me": () => apiError(401, "authentication_required") });
    await expect(detectSession()).resolves.toEqual({ kind: "no_membership" });

    stubFetch({ ...signedIn, "GET /v1/me": () => apiError(403, "access_denied") });
    await expect(detectSession()).resolves.toEqual({ kind: "denied" });

    stubFetch(member);
    await expect(detectSession()).resolves.toMatchObject({ kind: "ready", role: "member", me: { organization: { name: "Acme Platform" } } });

    stubFetch(admin);
    await expect(detectSession()).resolves.toMatchObject({ kind: "ready", role: "admin" });
  });

  it("takes the role from /v1/me and never probes administrator endpoints", async () => {
    const calls = stubFetch({ ...admin, "GET /v1/users": () => apiError(403, "access_denied") });
    await expect(detectSession()).resolves.toMatchObject({ role: "admin" });
    expect(calls.map((c) => c.url.pathname).sort()).toEqual(["/auth/session", "/v1/environment-metadata", "/v1/me", "/v1/services"]);
  });

  it("treats a temporary failure at /v1/me as an error to retry, not as signed out or denied", async () => {
    for (const status of [500, 503]) {
      stubFetch({ ...member, "GET /v1/me": () => apiError(status, "internal_error") });
      await expect(detectSession()).rejects.toMatchObject({ status });
    }
    stubFetch({
      ...member,
      "GET /v1/me": () => {
        throw new TypeError("offline");
      },
    });
    await expect(detectSession()).rejects.toMatchObject({ name: "NetworkError" });
  });

  it("refuses a role it does not know instead of guessing one", async () => {
    stubFetch({ ...member, "GET /v1/me": () => ({ ...meJson("member"), organization_role: "owner" }) });
    await expect(detectSession()).rejects.toMatchObject({ name: "ContractError" });
  });

  it("keeps working with IDs when environment metadata cannot be loaded", async () => {
    stubFetch({ ...member, "GET /v1/environment-metadata": () => apiError(500, "internal_error") });
    await expect(detectSession()).resolves.toMatchObject({ kind: "ready", environments: null });
  });
});

describe("console shell", () => {
  it("shows the sign-in view and calls nothing else when signed out", async () => {
    const calls = await boot({ "GET /auth/session": () => apiError(401, "authentication_required") });
    expect(visible("login-view")).toBe(true);
    expect(visible("admin-view")).toBe(false);
    expect(visible("console-navigation")).toBe(false);
    expect(paths(calls)).toEqual(["GET /auth/session"]);
    expect(document.querySelector('#login-view a')!.getAttribute("href")).toBe("/auth/login?return_to=%2Fconsole%2F");
  });

  it("asks an authenticated but unlinked identity for an invitation", async () => {
    await boot({ ...signedIn, "GET /v1/me": () => apiError(401, "authentication_required") });
    expect(visible("access-view")).toBe(true);
    expect(visible("admin-view")).toBe(false);
    expect(visible("account-actions")).toBe(true);
  });

  it("moves a newly linked member straight to the Overview after accepting an invitation, not to the old dead end", async () => {
    // Found in a real browser: the legacy accept handler used to call the
    // administrator loader, which 403s for members and showed "for administrators".
    let linked = false;
    const calls = await boot({
      ...member,
      "GET /v1/me": () => (linked ? meJson("member") : apiError(401, "authentication_required")),
      "POST /v1/invitations/accept": () => {
        linked = true;
        return {};
      },
    });
    expect(visible("access-view")).toBe(true);
    (document.getElementById("acceptance-token") as HTMLTextAreaElement).value = "test-token";
    document.getElementById("accept-form")!.dispatchEvent(new Event("submit", { cancelable: true }));
    await settle(20);
    expect(visible("access-view")).toBe(false);
    expect(visible("member-view")).toBe(false);
    expect(visible("admin-view")).toBe(true);
    expect(navLabels()).toEqual(["Overview", "Services", "Deployments"]);
    expect(activePage()).toBe("overview");
    expect(document.getElementById("role-badge")!.textContent).toBe("Member");
    expect(document.querySelector("#overview-recent-root .metric-card")).not.toBeNull();
    const notice = document.getElementById("notice")!;
    expect(notice.textContent).toContain("Invitation accepted");
    expect(notice.className).toContain("notice-success");
    expect(paths(calls)).not.toContain("GET /v1/invitations");
  });

  it("reports a server failure during sign-in check instead of a blank page, with a retry", async () => {
    let healthy = false;
    await boot({ ...member, "GET /auth/session": () => (healthy ? { authenticated: true } : apiError(500, "internal_error")) });
    expect(visible("problem-view")).toBe(true);
    expect(visible("login-view")).toBe(false);
    expect(visible("access-view")).toBe(false);
    expect(document.getElementById("problem-title")!.textContent).toContain("could not complete the request");
    // Only the fixed, validated error code is shown; never a response body.
    expect(document.getElementById("problem-detail")!.textContent).toContain("500, internal_error");
    expect(visible("problem-retry")).toBe(true);
    expect(document.activeElement?.id).toBe("problem-title");
    healthy = true;
    document.getElementById("problem-retry")!.click();
    await settle(20);
    expect(visible("problem-view")).toBe(false);
    expect(visible("admin-view")).toBe(true);
  });

  it("tells a temporary /v1/me failure apart from lost access, and offers a retry only for the former", async () => {
    await boot({ ...member, "GET /v1/me": () => apiError(503, "authentication_unavailable") });
    expect(visible("problem-view")).toBe(true);
    expect(visible("access-view")).toBe(false);
    expect(visible("problem-retry")).toBe(true);
    expect(document.getElementById("problem-detail")!.textContent).toContain("authentication_unavailable");
    stop();

    await boot({ ...member, "GET /v1/me": () => apiError(403, "access_denied") });
    expect(visible("problem-view")).toBe(true);
    expect(visible("access-view")).toBe(false);
    expect(visible("problem-retry")).toBe(false);
    expect(document.getElementById("problem-title")!.textContent).toContain("denied");
    expect(visible("account-actions")).toBe(true);
  });

  it("does not claim the person is definitely unlinked when /v1/me answers 401", async () => {
    await boot({ ...signedIn, "GET /v1/me": () => apiError(401, "authentication_required") });
    const text = document.getElementById("access-description")!.textContent!;
    expect(text).toContain("did not find an active membership");
    expect(text).not.toContain("not linked");
  });

  it("shows the organization name from /v1/me and clears it when the session ends", async () => {
    await boot(member);
    expect(document.querySelector(".brand-context")!.textContent).toBe("Acme Platform");
    expect(document.getElementById("role-badge")!.title).toContain("as reported by Launchpad");
    stop();
    await boot({ "GET /auth/session": () => apiError(401, "authentication_required") });
    expect(document.querySelector(".brand-context")!.textContent).toBe("Platform");
  });

  it("renders an organization name containing markup as text", async () => {
    const hostile = "<img src=x onerror=alert(1)>";
    await boot({ ...member, "GET /v1/me": () => ({ ...meJson("member"), organization: { id: "o", slug: "o", name: hostile } }) });
    expect(document.querySelector(".brand-context")!.textContent).toBe(hostile);
    expect(document.querySelector(".brand-context img")).toBeNull();
  });

  describe("member", () => {
    it("lands on the operational Overview, built from the authorization-aware summary and no administrator endpoint", async () => {
      const calls = await boot(member);
      expect(visible("admin-view")).toBe(true);
      expect(visible("member-view")).toBe(false);
      expect(navLabels()).toEqual(["Overview", "Services", "Deployments"]);
      expect(activePage()).toBe("overview");
      expect(document.getElementById("workspace-title")!.textContent).toBe("Overview");
      expect(document.getElementById("role-badge")!.textContent).toBe("Member");
      expect(document.querySelector("#overview-recent-root .metric-card")).not.toBeNull();
      expect(paths(calls)).toContain("GET /v1/dashboard/summary");
      // The organization counts and administration shortcuts of the old overview are administrator-only, and not shown.
      for (const el of document.querySelectorAll<HTMLElement>("[data-admin-only]")) expect(el.hidden).toBe(true);
    });

    it("gets a working Deployments view from the address", async () => {
      window.location.hash = "#/deployments";
      const calls = await boot(member);
      expect(activePage()).toBe("deployments");
      expect(document.getElementById("workspace-title")!.textContent).toBe("Deployments");
      expect(document.querySelectorAll("#deployments-root tbody tr")).toHaveLength(1);
      expect(paths(calls)).toContain("GET /v1/deployment-observations");
    });

    it("never calls administrator-only endpoints, and not even a role probe", async () => {
      const calls = await boot(member);
      const adminOnly = ["/v1/users", "/v1/invitations", "/v1/projects", "/v1/environments", "/v1/destination-bindings", "/v1/provider-connections", "/v1/machine-identities"];
      for (const path of adminOnly) expect(paths(calls)).not.toContain(`GET ${path}`);
      expect(paths(calls)).not.toContain("GET /v1/teams");
      expect(paths(calls)).toContain("GET /v1/catalog-metadata");
      expect(paths(calls)).toContain("GET /v1/environment-metadata");
    });

    it("sees environment names from the metadata endpoint", async () => {
      window.location.hash = "#/deployments";
      await boot(member);
      expect(document.querySelector("#deployments-root tbody")!.textContent).toContain("Development");
    });

    it("cannot open the platform pages, which would only answer 403", async () => {
      for (const page of ["destinations", "providers", "machines", "onboarding"]) {
        window.location.hash = `#/${page}`;
        const calls = await boot(member);
        expect(activePage()).toBe("overview");
        expect(paths(calls).filter((p) => /destination-bindings|provider-connections|machine-identities|onboarding/.test(p))).toEqual([]);
        stop();
      }
    });

    it("cannot reach administrator pages by editing the address", async () => {
      window.location.hash = "#/organization";
      await boot(member);
      expect(activePage()).toBe("overview");
    });

    it("opens a deployment from a shared link", async () => {
      window.location.hash = "#/deployments/obs_example";
      const calls = await boot(member);
      expect(paths(calls)).toContain("GET /v1/deployment-observations/obs_example");
      expect(document.querySelectorAll("#deployments-root [data-evidence]")).toHaveLength(4);
    });

    it("moves between list and detail with the address bar", async () => {
      window.location.hash = "#/deployments";
      await boot(member);
      const link = document.querySelector<HTMLAnchorElement>("#deployments-root tbody a")!;
      expect(link.getAttribute("href")).toBe("#/deployments/obs_example");
      window.location.hash = "#/deployments/obs_example";
      await settle(10);
      expect(document.querySelector("#deployments-root .detail-header")).not.toBeNull();
      window.location.hash = "#/deployments";
      await settle(10);
      expect(document.querySelector("#deployments-root .filter-form")).not.toBeNull();
    });

    it("keeps the filter state in the address and re-queries", async () => {
      const calls = await boot(member);
      window.location.hash = "#/deployments?state=failed";
      await settle(10);
      expect(calls.filter((c) => c.url.pathname === "/v1/deployment-observations").at(-1)!.url.searchParams.get("state")).toBe("failed");
    });
  });

  describe("services", () => {
    const releasesRoute = "GET /v1/services/svc_catalog/releases";
    const catalog = (base: Record<string, Handler>): Record<string, Handler> => ({
      ...base,
      "GET /v1/services/svc_catalog": () => services[0],
      [releasesRoute]: () => ({ items: [releaseJson()], next_after: null }),
      "GET /v1/services/svc_catalog/releases/rel_example": () => releaseJson(),
    });

    it("lets a member open the service catalog, a service and a release from the address", async () => {
      window.location.hash = "#/services";
      await boot(catalog(member));
      expect(activePage()).toBe("services");
      expect(document.getElementById("workspace-title")!.textContent).toBe("Services");
      expect(document.querySelectorAll("#services-root tbody tr.service-row")).toHaveLength(2);
      window.location.hash = "#/services/svc_catalog";
      await settle(15);
      expect(document.querySelector("#services-root h2")!.textContent).toBe("Catalog API");
      window.location.hash = "#/services/svc_catalog/releases/rel_example";
      await settle(15);
      expect(document.querySelector("#services-root h2")!.textContent).toBe("rel_example");
      expect(document.querySelector("#services-root .registered-banner")).not.toBeNull();
    });

    it("opens a service from a shared link on first load", async () => {
      window.location.hash = "#/services/svc_catalog";
      const calls = await boot(catalog(member));
      expect(activePage()).toBe("services");
      expect(paths(calls)).toContain("GET /v1/services/svc_catalog/releases");
      expect(document.querySelector("#services-root h2")!.textContent).toBe("Catalog API");
    });

    it("is reachable from the navigation, and Deployments stays", async () => {
      await boot(catalog(admin));
      const click = (label: string) => [...document.querySelectorAll<HTMLElement>("#console-navigation .nav-item")].find((b) => b.textContent === label)!.click();
      click("Services");
      await settle(15);
      expect(window.location.hash).toBe("#/services");
      expect(activePage()).toBe("services");
      click("Deployments");
      await settle(15);
      expect(activePage()).toBe("deployments");
      expect(document.querySelectorAll("#deployments-root tbody tr")).toHaveLength(1);
    });

    it("still keeps members off the administrator pages", async () => {
      window.location.hash = "#/organization";
      await boot(catalog(member));
      expect(activePage()).toBe("overview");
      stop();
      window.location.hash = "#/experimental";
      await boot(catalog(member));
      expect(activePage()).toBe("overview");
    });

    it("shows a member only the workspace group, with its heading", async () => {
      await boot(catalog(member));
      expect(navLabels()).toEqual(["Overview", "Services", "Deployments"]);
      const visibleGroups = [...document.querySelectorAll<HTMLElement>(".nav-group")].filter((g) => !g.hidden).map((g) => g.querySelector(".nav-group-label")!.textContent);
      expect(visibleGroups).toEqual(["Workspace"]);
    });

    it("sends an old Catalog address to Services and corrects the address bar", async () => {
      window.location.hash = "#/catalog";
      await boot(catalog(member));
      expect(activePage()).toBe("services");
      expect(window.location.hash).toBe("#/services");
    });

    it("moves from a deployment to its registered release", async () => {
      window.location.hash = "#/deployments/obs_example";
      await boot(catalog(member));
      const link = document.querySelector<HTMLAnchorElement>('#deployments-root a[href="#/services/svc_catalog/releases/rel_example"]')!;
      window.location.hash = new URL(link.href).hash;
      await settle(15);
      expect(activePage()).toBe("services");
      expect(document.querySelector("#services-root h2")!.textContent).toBe("rel_example");
    });
  });

  describe("administrator", () => {
    it("keeps the existing administration pages and adds Deployments", async () => {
      const calls = await boot(admin);
      expect(navLabels()).toEqual(["Overview", "Services", "Deployments", "Onboarding", "Destinations", "Providers", "Machine identities", "Projects", "Environments", "Organization and access", "Experimental delivery configuration"]);
      expect([...document.querySelectorAll<HTMLElement>(".nav-group")].filter((g) => !g.hidden)).toHaveLength(3);
      expect(activePage()).toBe("overview");
      expect(document.getElementById("role-badge")!.textContent).toBe("Administrator");
      for (const path of ["/v1/me", "/v1/environment-metadata", "/v1/users", "/v1/invitations", "/v1/teams", "/v1/projects", "/v1/services"]) expect(paths(calls)).toContain(`GET ${path}`);
    });

    it("switches pages from the navigation and reflects it in the address", async () => {
      await boot(admin);
      const click = (label: string) => [...document.querySelectorAll<HTMLElement>("#console-navigation .nav-item")].find((b) => b.textContent === label)!.click();
      click("Deployments");
      await settle(10);
      expect(window.location.hash).toBe("#/deployments");
      expect(activePage()).toBe("deployments");
      expect(document.querySelectorAll("#deployments-root tbody tr")).toHaveLength(1);
      click("Projects");
      await settle(10);
      expect(window.location.hash).toBe("#/projects");
      expect(activePage()).toBe("projects");
      expect(document.getElementById("workspace-title")!.textContent).toBe("Projects");
      expect(document.getElementById("workspace-eyebrow")!.textContent).toBe("Administration");
      expect(document.querySelector('#console-navigation [data-page="projects"]')!.getAttribute("aria-current")).toBe("page");
      expect(document.querySelector('#console-navigation [data-page="deployments"]')!.hasAttribute("aria-current")).toBe(false);
    });

    it("sends the old Catalog and Delivery addresses to the pages that replaced them", async () => {
      window.location.hash = "#/catalog";
      await boot(admin);
      expect(activePage()).toBe("services");
      expect(window.location.hash).toBe("#/services");
      stop();
      window.location.hash = "#/delivery";
      await boot(admin);
      expect(activePage()).toBe("environments");
      expect(window.location.hash).toBe("#/environments");
    });

    it("keeps experimental delivery configuration on its own page, away from observed workflows", async () => {
      window.location.hash = "#/experimental";
      await boot(admin);
      expect(activePage()).toBe("experimental");
      expect(document.getElementById("workspace-title")!.textContent).toBe("Experimental delivery configuration");
      expect(document.getElementById("workspace-subtitle")!.textContent).toContain("does not deploy");
      // Environments, the observed-mode entity, are on their own page and carry no request controls.
      window.location.hash = "#/environments";
      await settle(10);
      expect(activePage()).toBe("environments");
      expect(document.querySelector('[data-console-page="environments"] #deployment-request-form')).toBeNull();
    });

    it("returns to the list when Deployments is chosen while viewing a deployment", async () => {
      window.location.hash = "#/deployments/obs_example";
      await boot(admin);
      expect(document.querySelector("#deployments-root .detail-header")).not.toBeNull();
      [...document.querySelectorAll<HTMLElement>("#console-navigation .nav-item")].find((b) => b.textContent === "Deployments")!.click();
      await settle(10);
      expect(window.location.hash).toBe("#/deployments");
      expect(document.querySelector("#deployments-root .filter-form")).not.toBeNull();
    });

    it("shows environment names to administrators", async () => {
      window.location.hash = "#/deployments";
      await boot(admin);
      expect(document.querySelector("#deployments-root tbody")!.textContent).toContain("Development");
    });

    it("still shows deployments if environment names cannot be loaded", async () => {
      window.location.hash = "#/deployments";
      await boot({ ...admin, "GET /v1/environment-metadata": () => apiError(500, "internal_error") });
      expect(document.querySelector("#deployments-root tbody")!.textContent).toContain("env_dev");
    });
  });

  it("detaches its listeners when stopped", async () => {
    const calls = await boot(member);
    stop();
    const before = calls.length;
    window.location.hash = "#/deployments?state=failed";
    await settle(10);
    expect(calls.length).toBe(before);
  });
});

describe("shell navigation and orientation", () => {
  const nav = (label: string) => [...document.querySelectorAll<HTMLElement>("#console-navigation .nav-item")].find((b) => b.textContent === label)!;

  it("names the current page in the document title, and updates it as the person moves", async () => {
    await boot(admin);
    expect(document.title).toBe("Overview · Launchpad");
    nav("Services").click();
    await settle(15);
    expect(document.title).toBe("Services · Launchpad");
    nav("Machine identities").click();
    await settle(15);
    expect(document.title).toBe("Machine identities · Launchpad");
  });

  it("moves focus to the new page's heading when the person goes to another page, so assistive technology announces it", async () => {
    await boot(admin);
    expect(document.activeElement).not.toBe(document.getElementById("workspace-title"));
    nav("Deployments").click();
    await settle(15);
    expect(document.activeElement).toBe(document.getElementById("workspace-title"));
    expect(document.getElementById("workspace-title")!.getAttribute("tabindex")).toBe("-1");
  });

  it("does not take focus when only a filter in the address changed", async () => {
    window.location.hash = "#/deployments";
    await boot(member);
    const input = document.createElement("input");
    document.body.append(input);
    input.focus();
    window.location.hash = "#/deployments?state=failed";
    await settle(15);
    expect(document.activeElement).toBe(input);
  });

  it("does not take focus on the first load", async () => {
    window.location.hash = "#/services";
    await boot(admin);
    expect(document.activeElement).not.toBe(document.getElementById("workspace-title"));
  });

  it("has a skip link that moves focus to the content without touching the address", async () => {
    await boot(admin);
    window.location.hash = "#/services";
    await settle(15);
    const hash = window.location.hash;
    const skip = document.getElementById("skip-link") as HTMLButtonElement;
    expect(skip.tagName).toBe("BUTTON");
    expect(skip.textContent).toBe("Skip to content");
    skip.click();
    expect(document.activeElement).toBe(document.getElementById("console-main"));
    expect(window.location.hash).toBe(hash);
    expect(document.querySelector("main")!.id).toBe("console-main");
  });

  it("is the first thing reachable by keyboard", async () => {
    await boot(admin);
    const focusable = [...document.querySelectorAll<HTMLElement>("button, a[href], input, select, textarea, [tabindex='0']")].filter((el) => !el.hidden && el.tabIndex >= 0);
    expect(focusable[0]!.id).toBe("skip-link");
  });
});

describe("what an administrator can find from the overview", () => {
  it("lists the common tasks, each leading to a real page, and the older pages remain", async () => {
    await boot(admin);
    const tasks = document.querySelector('section[aria-labelledby="common-tasks-title"]')!;
    expect(tasks.querySelector("h2")!.textContent).toBe("Common tasks");
    const targets = [...tasks.querySelectorAll<HTMLElement>("[data-open-page]")].map((button) => button.dataset.openPage);
    expect(targets).toEqual(["onboarding", "services", "destinations", "machines", "providers", "deployments"]);
    for (const target of targets) expect(document.querySelector(`#console-navigation [data-page="${target}"]`), String(target)).not.toBeNull();
    const administration = [...document.querySelectorAll<HTMLElement>('section[aria-labelledby="admin-tasks-title"] [data-open-page]')].map((b) => b.dataset.openPage);
    expect(administration).toEqual(["projects", "environments", "organization"]);
    for (const target of administration) expect(document.querySelector(`#console-navigation [data-page="${target}"]`), String(target)).not.toBeNull();
  });

  it("opens the page a task card names", async () => {
    await boot(admin);
    (document.querySelector('[data-open-page="onboarding"]') as HTMLElement).click();
    await settle(15);
    expect(window.location.hash).toBe("#/onboarding");
    expect(document.getElementById("workspace-title")!.textContent).toBe("Onboarding");
  });

  it("points from the older Catalog and Delivery pages to where newer operations live, without removing what they do", async () => {
    await boot(admin);
    const pointers = [...document.querySelectorAll(".legacy-pointer")];
    expect(pointers).toHaveLength(2);
    expect(pointers[0]!.textContent).toContain("renamed, given another environment, or onboarded");
    expect(pointers[0]!.textContent).toContain("Both ways create the same record");
    expect(pointers[0]!.querySelector('a[href="#/onboarding"]')).not.toBeNull();
    expect(pointers[1]!.textContent).toContain("Environments are created here");
    for (const href of ["#/destinations", "#/machines", "#/providers"]) expect(pointers[1]!.querySelector(`a[href="${href}"]`)).not.toBeNull();
    // The older forms are still there.
    expect(document.getElementById("service-form")).not.toBeNull();
    expect(document.getElementById("environment-form")).not.toBeNull();
  });
});
