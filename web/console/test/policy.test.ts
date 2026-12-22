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

it("keeps the exact scheduled explanation and distinguishes a gap from a known failure", async () => {
  const slot = "2026-01-01T03:58:00-06:00";
  const schedule = {
    state: "disabled", last_decision: { ...decision, scheduled_for: slot },
    activity: [
      { status: "no_recorded_outcome", scheduled_for: "2026-01-01T10:01:00Z" },
      { status: "duplicate", scheduled_for: slot },
      { status: "recorded", scheduled_for: slot, decision_id: 10, reason: "insufficient_evidence" },
      { status: "failed", scheduled_for: slot, reason: "evaluation_error" },
      { status: "skipped", scheduled_for: slot, reason: "overlap" },
    ],
  };
  const calls = stubFetch({ [path]: () => ({ ...empty, schedule, items: [{ ...decision, id: 11, configuration_revision: null }] }) });
  const section = policySection("svc", "env", new AbortController().signal);
  await settle();
  const panel = section.querySelector(".policy-schedule")!;
  expect(panel.textContent).toContain("Schedule · Disabled");
  expect(panel.textContent).toContain("Slot 2026-01-01 09:58 UTC");
  expect(panel.querySelector("time")?.dateTime).toBe(decision.evaluated_at);
  const explain = panel.querySelector("details")!;
  explain.querySelector("summary")!.click();
  expect(explain.open).toBe(true);
  for (const text of ["Explain decision #10", "Configuration revision 2", "Evidence #7"]) expect(explain.textContent).toContain(text);
  expect(panel.textContent).not.toContain("#11");
  const rows = panel.querySelectorAll("li");
  expect(rows[0]?.textContent).toContain("No recorded outcome");
  expect(rows[0]?.textContent).not.toMatch(/fail|stopped|disconnect/i);
  expect(rows[1]?.textContent).toContain("Duplicate retry");
  expect(rows[3]?.textContent).toContain("Operational failure");
  expect(rows[4]?.textContent).toContain("Skipped · Overlap");
  expect(calls.map(c => c.method)).toEqual(["GET"]);
});

it.each(["never_enabled", "enabled"])("shows %s without inventing a scheduled decision", async state => {
  stubFetch({ [path]: () => ({ ...empty, schedule: { state, last_decision: null, activity: [] } }) });
  const section = policySection("svc", "env", new AbortController().signal);
  await settle();
  expect(section.textContent).toContain(state === "enabled" ? "Schedule · Enabled" : "Schedule · Never enabled");
  expect(section.textContent).toContain("No scheduled decisions yet");
});
