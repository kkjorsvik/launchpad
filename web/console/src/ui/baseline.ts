import type { BaselineResult, ObservationRun } from "../api/contract";
import { h } from "../lib/dom";
import { humanize, parseTime } from "../lib/format";
import { buildHash } from "../lib/router";
import { identifier, time } from "./components";
import { facts } from "./evidence";

const freshMinutes = 30;

function freshness(check: BaselineResult, signal: AbortSignal): HTMLElement {
  const checked = parseTime(check.checkedAt);
  const label = h("strong", { class: "sample-age" });
  if (!checked || check.result === "unchecked") {
    label.textContent = "No sample";
    return label;
  }
  const age = Date.now() - checked.getTime();
  const remaining = freshMinutes * 60_000 - age;
  const stale = () => {
    label.textContent = "Stale";
    label.classList.add("sample-stale");
  };
  if (age < 0) label.textContent = "Clock discrepancy";
  else if (remaining <= 0) stale();
  else {
    label.textContent = "Recent";
    // Age the displayed sample without polling or modifying its outcome.
    const timer = window.setTimeout(stale, remaining);
    signal.addEventListener("abort", () => window.clearTimeout(timer), { once: true });
  }
  return label;
}

export function baselineSection(b: NonNullable<ObservationRun["baseline"]>, signal: AbortSignal, runId?: string): HTMLElement {
  const here = b.observationId === runId;
  // Older APIs omit the destination status. Never infer it from provider results.
  const warning = b.destinationStatus === "disabled"
    ? "The destination binding is disabled. Select an observation that matches an enabled destination."
    : b.destinationStatus === "revision_changed"
      ? "The destination binding changed. Select an observation that matches the current destination."
      : b.destinationStatus && b.destinationStatus !== "eligible"
        ? "The destination binding is unavailable. Review the registered destination before selecting a baseline."
        : null;
  function sample(name: string, target: string, check: BaselineResult): HTMLElement {
    const result = check.result === "mixed_digests" ? "Mixed runtime digests" : humanize(check.result);
    return h("div", null,
      h("h4", { text: name }),
      h("p", { class: "evidence-help", text: target }),
      facts([
        [warning ? "Historical result" : "Latest result", h("strong", { text: result })],
        ["Sample age", freshness(check, signal)],
        ["Last checked", check.checkedAt ? time(check.checkedAt) : "Not checked"],
        ["Last confirmed", check.confirmedAt ? time(check.confirmedAt) : "No confirmation"],
      ]),
    );
  }
  return h("section", { class: "evidence evidence-verified", attrs: { "data-evidence": "baseline", "aria-label": "Verification baseline" } },
    h("h3", { text: "Verification baseline" }),
    h("p", { class: "evidence-help", text: `Samples become stale after ${freshMinutes} minutes. A recent check does not establish current health or schedule activity.` }),
    facts([
      ["Selected observation", here ? h("span", null, "This deployment · ", identifier(b.observationId))
        : h("a", { text: b.observationId, attrs: { href: buildHash(["deployments", b.observationId]) } })],
      ["Selected", time(b.selectedAt)],
      ["Destination binding", warning ? "Needs review" : b.destinationStatus === "eligible" ? "Eligible" : "Status not reported"],
    ]),
    warning ? h("div", { class: "baseline-invalid" },
      h("strong", { text: "Baseline needs review. " }), warning,
      h("p", { text: "This selection cannot be checked again. The results and times below are historical." }),
    ) : null,
    b.newerReport ? h("p", { class: "baseline-review", text: "A newer report is available for this destination. Review the baseline before changing it." }) : null,
    h("div", { class: "baseline-providers" },
      sample("Argo CD revision", b.application, b.argo),
      sample("Kubernetes runtime", b.workload, b.kubernetes)),
    !runId ? null : h("p", { class: "evidence-help", text: here
      ? "Only checks for this selection appear here. Deployment history below includes earlier and individual checks."
      : "These checks belong to the selected observation. The evidence below belongs to the deployment you opened." }),
  );
}
