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
  const panel = doc.querySelector<HTMLDetailsElement>("details#deployment-requests-experimental");

  it("puts the request form inside a collapsed, labelled panel", () => {
    expect(panel).not.toBeNull();
    expect(panel!.hasAttribute("open")).toBe(false);
    expect(panel!.querySelector("summary")!.textContent).toContain("Experimental");
    expect(panel!.querySelector("#deployment-request-form")).not.toBeNull();
    expect(panel!.querySelector("#deployment-request-rows")).not.toBeNull();
  });

  it("says plainly that Launchpad does not deploy and points to the supported workflow", () => {
    const note = panel!.querySelector(".experimental-note")!;
    expect(note.textContent).toContain("Launchpad does not deploy");
    expect(note.textContent).toContain("cloud execution is disabled");
    expect([...note.querySelectorAll("a")].map((a) => a.getAttribute("href"))).toEqual(["#/deployments", "#/onboarding"]);
  });

  it("leaves no request form outside the experimental panel", () => {
    const forms = [...doc.querySelectorAll("#deployment-request-form")];
    expect(forms).toHaveLength(1);
    expect(forms[0]!.closest("details#deployment-requests-experimental")).not.toBeNull();
  });

  it("does not promise deployment management on the overview", () => {
    const delivery = doc.querySelector('[data-open-page="delivery"] small')!.textContent!;
    expect(delivery).not.toMatch(/manage .*deployments/i);
    expect(delivery).toContain("experimental");
  });
});
