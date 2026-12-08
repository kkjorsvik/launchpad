import { describe, expect, it } from "vitest";
import indexHtml from "../index.html?raw";
import servicesList from "../src/pages/services/list.ts?raw";

const doc = new DOMParser().parseFromString(indexHtml, "text/html");

describe("console shell markup", () => {
  it("has no duplicate element ids", () => {
    const seen = new Map<string, number>();
    for (const element of doc.querySelectorAll("[id]")) seen.set(element.id, (seen.get(element.id) ?? 0) + 1);
    expect([...seen].filter(([, count]) => count > 1).map(([id]) => id)).toEqual([]);
  });

  it("keeps the legacy Catalog search id out of the Services page", () => {
    // Two elements with the same id made both labels point at the first input (finding F4 of the v0.1 console review).
    expect(doc.querySelectorAll("#service-search")).toHaveLength(1);
    expect(servicesList).not.toContain('id: "service-search"');
    expect(servicesList).not.toContain('for: "service-search"');
  });
});

describe("experimental deployment requests (finding F13)", () => {
  const requests = doc.querySelector<HTMLElement>("#experimental-requests");

  it("puts the request form on the experimental page, away from releases and observed deployments", () => {
    expect(requests).not.toBeNull();
    expect(requests!.dataset.consolePage).toBe("experimental");
    expect(requests!.querySelector("#deployment-request-form")).not.toBeNull();
    expect(requests!.querySelector("#deployment-request-rows")).not.toBeNull();
    expect(requests!.querySelector("#experimental-service")).not.toBeNull();
    // The release panel on the Services page no longer carries it.
    expect(doc.querySelector('#service-release-detail [id^="deployment-request"]')).toBeNull();
    expect(doc.querySelector("#service-release-detail")!.getAttribute("data-console-page")).toBe("services");
  });

  it("says plainly that Launchpad does not deploy and points to the supported workflow", () => {
    const intro = [...doc.querySelectorAll<HTMLElement>('[data-console-page="experimental"] .experimental-note')].map((n) => n.textContent).join(" ");
    expect(intro).toContain("Launchpad does not deploy");
    expect(intro).toContain("cloud execution is disabled");
    expect(intro).toContain("Nothing on this page is part of observed mode");
    const links = [...doc.querySelectorAll<HTMLAnchorElement>('[data-console-page="experimental"] .experimental-note a')].map((a) => a.getAttribute("href"));
    expect(links).toEqual(expect.arrayContaining(["#/deployments", "#/onboarding", "#/machines"]));
  });

  it("keeps every request and access control on the experimental page and nowhere else", () => {
    for (const id of ["deployment-request-form", "environment-grant-form", "environment-grant-detail"]) {
      const element = doc.getElementById(id)!;
      expect(element.closest("[data-console-page]")!.getAttribute("data-console-page"), id).toBe("experimental");
    }
  });

  it("does not promise deployment management on the overview", () => {
    const text = [...doc.querySelectorAll('[data-console-page="overview"] .overview-link small')].map((n) => n.textContent).join(" ");
    expect(text).not.toMatch(/manage .*deployments/i);
    expect(doc.querySelector('[data-open-page="delivery"]')).toBeNull();
    expect(doc.querySelector('[data-open-page="catalog"]')).toBeNull();
  });
});

describe("navigation", () => {
  const groups = [...doc.querySelectorAll<HTMLElement>(".nav-group")].map((g) => ({
    label: g.querySelector(".nav-group-label")!.textContent,
    items: [...g.querySelectorAll<HTMLElement>(".nav-item")].map((a) => a.querySelector(".nav-label")!.textContent),
  }));

  it("is grouped by workflow and links to routes that exist", () => {
    expect(groups).toEqual([
      { label: "Workspace", items: ["Overview", "Services", "Deployments", "Onboarding"] },
      { label: "Platform", items: ["Destinations", "Providers", "Machine identities"] },
      { label: "Administration", items: ["Projects", "Environments", "Organization and access", "Experimental delivery configuration"] },
    ]);
    for (const link of doc.querySelectorAll<HTMLAnchorElement>(".nav-item")) {
      expect(link.getAttribute("href"), link.textContent!).toBe(`#/${link.dataset.page}`);
      expect(doc.querySelector(`[data-console-page="${link.dataset.page}"]`), link.dataset.page).not.toBeNull();
    }
  });

  it("marks every administrator-only entry, and Overview, Services and Deployments are open to members", () => {
    const open = [...doc.querySelectorAll<HTMLElement>(".nav-item")].filter((a) => !a.hasAttribute("data-admin-page") && !a.hasAttribute("data-legacy-page")).map((a) => a.dataset.page);
    expect(open).toEqual(["overview", "services", "deployments"]);
  });

  it("marks the old organization counts and administration shortcuts on the overview as administrator-only", () => {
    const marked = [...doc.querySelectorAll('[data-console-page="overview"][data-admin-only]')];
    expect(marked.length).toBe(3);
    expect(doc.querySelector('#overview-recent-root[data-console-page="overview"]')).not.toBeNull();
    expect(doc.querySelector("#overview-recent-root")!.hasAttribute("data-admin-only")).toBe(false);
  });

  it("gives every table header a name: an action column is announced as Actions, never as an empty header", () => {
    const empty = [...doc.querySelectorAll("th")].filter((th) => (th.textContent ?? "").trim() === "");
    expect(empty).toHaveLength(0);
    expect(doc.querySelectorAll("th .visually-hidden").length).toBeGreaterThan(0);
  });

  it("declares its own icon, so no browser asks the server for /favicon.ico and is answered with a 404", () => {
    const icon = doc.querySelector('head link[rel="icon"]');
    expect(icon).not.toBeNull();
    // The content security policy allows img-src 'self' data:, and the console is three files, so the icon is inline.
    expect(icon!.getAttribute("href")).toMatch(/^data:image\/svg\+xml,/);
  });

  it("keeps the footer inside the content column, so the sticky sidebar is never pushed up at the end of a page", () => {
    const footer = doc.querySelector(".page-footer")!;
    expect(footer.closest(".app-content")).not.toBeNull();
    expect(footer.closest("#app-layout")).not.toBeNull();
    expect(doc.querySelector("#console-main")!.closest(".app-content")).not.toBeNull();
  });

  it("has an accessible name on every icon-only control and hides decorative icons", () => {
    for (const id of ["nav-toggle", "nav-close"]) expect(doc.getElementById(id)!.getAttribute("aria-label"), id).toBeTruthy();
    for (const icon of doc.querySelectorAll(".nav-icon")) expect(icon.getAttribute("aria-hidden")).toBe("true");
  });
});
