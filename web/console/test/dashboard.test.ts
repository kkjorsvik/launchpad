import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { activityList, chartFrame, dashPanel, loadPanel, metricCard, metricGrid, statusSummary } from "../src/ui/dashboard";
import { resetDom, settle } from "./helpers";

// FIXTURES: everything below is demonstration data used only by these tests. Nothing in src/ ships numbers like these.

let root: HTMLElement;
beforeEach(() => {
  resetDom();
  root = document.createElement("div");
  document.body.append(root);
});
afterEach(resetDom);

describe("metric cards", () => {
  it("shows the value exactly as given, including an unknown value", () => {
    const grid = metricGrid("Organization", metricCard({ label: "Teams", value: 3, detail: "Organization teams" }), metricCard({ label: "Reports", value: "—", tone: "warn" }));
    root.append(grid);
    expect(grid.getAttribute("role")).toBe("group");
    expect([...root.querySelectorAll(".metric-value")].map((n) => n.textContent)).toEqual(["3", "—"]);
    expect(root.querySelector(".metric-warn")).not.toBeNull();
  });

  it("is a single link when it has an address, and never nests a control inside another", () => {
    const card = metricCard({ label: "Failed", value: 2, tone: "danger", href: "#/deployments?state=failed" });
    root.append(card);
    const link = card.querySelector("a")!;
    expect(link.getAttribute("href")).toBe("#/deployments?state=failed");
    expect(link.textContent).toContain("Failed");
    expect(card.querySelectorAll("a, button")).toHaveLength(1);
  });
});

describe("status summary", () => {
  const segments = [
    { key: "succeeded", label: "Succeeded", count: 6, tone: "ok" as const },
    { key: "failed", label: "Failed", count: 2, tone: "danger" as const },
  ];

  it("gives the numbers as text, hides the bar from assistive technology and states its scope", () => {
    root.append(statusSummary(segments, { title: "Outcomes as reported", scope: "Based on the 8 most recent reports." }));
    const figure = root.querySelector("figure")!;
    expect(figure.getAttribute("aria-labelledby")).toBe(figure.querySelector("figcaption")!.id);
    expect(figure.textContent).toContain("Based on the 8 most recent reports.");
    expect([...figure.querySelectorAll(".status-legend li")].map((li) => li.textContent)).toEqual(["Succeeded6 75%", "Failed2 25%"]);
    const bar = figure.querySelector("svg")!;
    expect(bar.getAttribute("aria-hidden")).toBe("true");
    const widths = [...bar.querySelectorAll("rect")].map((r) => Number(r.getAttribute("width")));
    expect(widths.reduce((a, b) => a + b, 0)).toBeCloseTo(100);
    expect(bar.querySelector("rect")!.getAttribute("class")).toContain("seg-ok");
  });

  it("handles no data without drawing a bar or printing NaN", () => {
    root.append(statusSummary([{ key: "x", label: "Succeeded", count: 0, tone: "ok" }], { title: "Outcomes", scope: "No reports." }));
    expect(root.querySelector("svg")).toBeNull();
    expect(root.textContent).not.toContain("NaN");
  });

  it("uses no inline styles, which the page's content security policy forbids", () => {
    root.append(statusSummary(segments, { title: "t", scope: "s" }));
    expect(root.querySelectorAll("[style]")).toHaveLength(0);
  });
});

describe("chart frame, activity list and panel", () => {
  it("keeps a text alternative with every chart", () => {
    const legend = document.createElement("ul");
    legend.textContent = "data as text";
    root.append(chartFrame({ title: "T", summary: "S", chart: document.createElement("div"), legend }));
    expect(root.querySelector("figure .chart-canvas")).not.toBeNull();
    expect(root.querySelector("figure")!.contains(legend)).toBe(true);
  });

  it("lists items with optional links, badges and times", () => {
    root.append(activityList([{ id: "a", title: "Catalog → Production", href: "#/deployments/obs_a", badge: "Succeeded", time: "2 min ago" }, { id: "b", title: "No link" }], { label: "Recent" }));
    const list = root.querySelector("ol")!;
    expect(list.getAttribute("aria-label")).toBe("Recent");
    expect(list.querySelectorAll("li")).toHaveLength(2);
    expect(list.querySelector("a")!.getAttribute("href")).toBe("#/deployments/obs_a");
    expect(list.querySelectorAll("a")).toHaveLength(1);
  });

  it("labels a panel by its title", () => {
    root.append(dashPanel("Recent deployments", "body", { href: "#/deployments", label: "All deployments" }));
    const section = root.querySelector("section")!;
    expect(section.getAttribute("aria-labelledby")).toBe(section.querySelector("h2")!.id);
    expect(section.querySelector("a")!.textContent).toBe("All deployments");
  });
});

describe("loadPanel states", () => {
  const empty = { title: "Nothing yet", detail: "Come back later." };

  it("shows loading, then the data, and marks the region busy only while loading", async () => {
    let finish!: (value: string[]) => void;
    const stop = loadPanel(root, { loadingLabel: "Loading…", load: () => new Promise<string[]>((resolve) => (finish = resolve)), isEmpty: (d) => d.length === 0, empty, render: (d) => d.join(",") });
    expect(root.querySelector(".state-loading")!.textContent).toContain("Loading…");
    expect(root.getAttribute("aria-busy")).toBe("true");
    finish(["a", "b"]);
    await settle();
    expect(root.textContent).toBe("a,b");
    expect(root.hasAttribute("aria-busy")).toBe(false);
    stop();
  });

  it("shows the empty state", async () => {
    loadPanel(root, { loadingLabel: "Loading…", load: async () => [], isEmpty: (d: string[]) => d.length === 0, empty, render: () => "x" });
    await settle();
    expect(root.querySelector(".state-empty")!.textContent).toContain("Nothing yet");
  });

  it("shows an error with a retry that recovers", async () => {
    let attempts = 0;
    loadPanel(root, {
      loadingLabel: "Loading…",
      load: async () => {
        if (++attempts === 1) throw Object.assign(new Error("boom"), { status: 500 });
        return ["ok"];
      },
      isEmpty: () => false,
      empty,
      render: (d: string[]) => d.join(),
    });
    await settle();
    expect(root.querySelector(".state-error")).not.toBeNull();
    root.querySelector<HTMLButtonElement>("button")!.click();
    await settle();
    expect(root.textContent).toBe("ok");
  });

  it("draws nothing after it is disposed", async () => {
    let finish!: (value: string[]) => void;
    const stop = loadPanel(root, { loadingLabel: "Loading…", load: () => new Promise<string[]>((resolve) => (finish = resolve)), isEmpty: () => false, empty, render: () => "late" });
    stop();
    finish(["x"]);
    await settle();
    expect(root.textContent).not.toContain("late");
  });
});
