import { expect, it } from "vitest";
import { policySection } from "../src/ui/policy";
import { settle, stubFetch } from "./helpers";

const path = "GET /v1/policy-decisions";
const empty = { configuration: null, baseline_id: null, items: [], next_after: null };
const decision = {
  id: 10, evaluated_at: "2026-01-01T10:00:00Z", verdict: "insufficient_evidence",
  revision: 1, baseline_id: 1, observation_id: "obs", configuration_revision: 2,
  argo_seconds: 120, kubernetes_seconds: 1800,
  argo_revision: { evidence_id: 7, checked_at: "2026-01-01T09:58:00Z", outcome: "insufficient_evidence", reason: "stale" },
  kubernetes_digest: { outcome: "insufficient_evidence", reason: "unchecked" },
};

it("separates absent selection, manual defaults and empty history", async () => {
  stubFetch({ [path]: () => empty });
  const section = policySection("svc", "env", new AbortController().signal);
  await settle();
  for (const text of ["Never configured", "Select a baseline before evaluating manually", "30-minute", "No baseline selected", "No decisions yet"]) expect(section.textContent).toContain(text);
  expect(section.textContent).not.toContain("Manual evaluation is available");
});

it("offers manual defaults when a baseline is selected without configuration", async () => {
  stubFetch({ [path]: () => ({ ...empty, baseline_id: 1 }) });
  const section = policySection("svc", "env", new AbortController().signal);
  await settle();
  expect(section.textContent).toContain("Manual evaluation is available with built-in 30-minute defaults");
  expect(section.textContent).not.toContain("No baseline selected");
});

it("shows stored rule details and keeps observation scope when paging", async () => {
  const config = { revision: 3, enabled: false, argo_seconds: 60, kubernetes_seconds: 90 };
  const calls = stubFetch({ [path]: ({ url }) => url.searchParams.has("after")
    ? { ...empty, configuration: config, baseline_id: 2, items: [{ ...decision, id: 9, configuration_revision: null, argo_seconds: 1800 }] }
    : { configuration: config, baseline_id: 2, items: [decision], next_after: "10" } });
  const section = policySection("svc", "env", new AbortController().signal, "obs");
  await settle();
  for (const text of ["Disabled", "Historical", "Insufficient evidence", "Selection #1", "Configuration revision 2", "Evidence #7", "Stale", "2 min", "No evidence recorded"]) expect(section.textContent).toContain(text);
  expect(section.querySelector("time[datetime='2026-01-01T09:58:00Z']")).toBeTruthy();
  section.querySelector("button")!.click();
  await settle();
  expect(section.textContent).toContain("Built-in manual evaluation");
  expect(calls[1]!.url.searchParams.get("after")).toBe("10");
  for (const call of calls) {
    expect(call.method).toBe("GET");
    expect(call.url.searchParams.get("observation_id")).toBe("obs");
    expect(call.url.searchParams.get("environment_id")).toBe("env");
    expect(call.url.searchParams.get("service_id")).toBe("svc");
  }
});
