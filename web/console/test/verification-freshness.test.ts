import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { parseServiceSummaryPage } from "../src/api/contract";
import { environmentCards } from "../src/pages/services/glance";
import { envSummaryJson, serviceSummaryJson, summaryPage } from "./fixtures";

const now = Date.parse("2026-12-21T12:00:00Z");
const old = "2026-12-20T10:00:00Z";
const sample = "2026-12-21T11:30:00.001Z";
const baseline = {
  observation_id: "obs_selected", selected_at: old, newer_report: true, destination_status: "eligible",
  application: "argo/lab/sleeper", workload: "lab/ns/sleeper/app",
  argo: { result: "unavailable", checked_at: sample, confirmed_at: old },
  kubernetes: { result: "mismatch", checked_at: old },
};

function render(overrides: object = {}) {
  const environments = [envSummaryJson({ baseline: { ...baseline, ...overrides } }), envSummaryJson({ id: "env_other", name: "Other" })];
  const item = parseServiceSummaryPage(summaryPage([serviceSummaryJson({ environments })])).items[0]!;
  return environmentCards(item, new Map(), new AbortController().signal);
}

beforeEach(() => { vi.useFakeTimers(); vi.setSystemTime(now); });
afterEach(() => { vi.useRealTimers(); });

it("ages only the provider sample at exactly 30 minutes and retains each outcome", () => {
  const cards = render();
  const providers = cards.querySelectorAll(".baseline-providers > div");
  expect(cards.querySelector('[data-evidence=baseline] a')?.getAttribute("href")).toContain("obs_selected");
  expect(cards.textContent).toContain("A newer report");
  expect(cards.textContent).toContain("30 minutes");
  expect(cards.querySelectorAll("[data-evidence=baseline]")).toHaveLength(1);
  expect(providers[0]?.textContent).toContain("Unavailable");
  expect(providers[0]?.textContent).toContain("Recent");
  expect([...providers[0]!.querySelectorAll("time")].map(t => t.dateTime)).toEqual([sample, old]);
  expect(providers[1]?.textContent).toContain("Stale");
  expect(providers[1]?.textContent).toContain("Mismatch");
  vi.advanceTimersByTime(1);
  expect(cards.querySelectorAll(".sample-stale")).toHaveLength(2);
  expect(providers[0]?.textContent).toContain("Unavailable");
  expect(render().querySelectorAll(".sample-stale")).toHaveLength(2);
});

it("keeps invalid evidence historical and never ages an unchecked selection", () => {
  const cards = render({ destination_status: "disabled", argo: { result: "unchecked" } });
  expect(cards.textContent).toContain("Baseline needs review");
  expect(cards.textContent).toContain("Historical result");
  expect(cards.textContent).toContain("Unchecked");
  expect(cards.querySelector(".sample-age")?.textContent).toBe("No sample");
  expect(cards.querySelectorAll(".sample-stale")).toHaveLength(1);
});
