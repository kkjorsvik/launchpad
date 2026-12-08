// How a reported pipeline is shown. It is evidence the pipeline reported about itself: nothing here asks the CI system
// anything, and a link is only ever an explicit choice by the person, to a host named beside it.
import type { ObservationRun } from "../api/contract";
import { h, type Child } from "../lib/dom";
import { pipelineLink, pipelineParts, pipelineTitle, type SafePipelineLink } from "../lib/pipeline";
import { shortRun } from "./components";

/** An anchor to an external address. Built here, not by `h`, which refuses non-local links on purpose: the address was checked by `pipelineLink`. */
export function externalAnchor(link: SafePipelineLink, text: string, label: string, className = "pipeline-link"): HTMLAnchorElement {
  const a = document.createElement("a");
  a.className = className;
  a.setAttribute("href", link.href);
  a.setAttribute("target", "_blank");
  a.setAttribute("rel", "noopener noreferrer external");
  a.setAttribute("aria-label", label);
  a.textContent = text;
  return a;
}

function linkLabel(title: string, host: string): string {
  return `Open ${title} on ${host}. This is an external site and opens in a new tab.`;
}

/** The pipeline link for a run, or null. The host is part of the visible text, so it is known before following it. */
export function pipelineAnchor(run: ObservationRun): HTMLElement | null {
  const reference = run.reported.run.reference;
  if (!reference) return null;
  const result = pipelineLink(reference, run.identity.source.instance);
  if (!result.link) return null;
  return externalAnchor(result.link, `Open on ${result.link.host} ↗`, linkLabel(pipelineTitle(reference), result.link.host));
}

/**
 * Compact: the pipeline's name, its workflow and attempt, and the link, for lists and cards. A run with no reference keeps the
 * earlier form (the reporting system and a short run ID), so old observations look exactly as they did.
 */
export function pipelineCell(run: ObservationRun): HTMLElement {
  const reference = run.reported.run.reference;
  if (!reference) return h("span", { class: "obs-reporter" }, h("span", { text: run.identity.source.system }), shortRun(run.reported.run.id, run.reported.run.attempt));
  const parts = pipelineParts(reference, run.reported.run.attempt);
  return h(
    "span",
    { class: "obs-reporter pipeline-cell" },
    h("span", { class: "pipeline-title", text: pipelineTitle(reference), attrs: { title: `Reported by ${run.identity.source.system}. Run ID ${run.reported.run.id}` } }),
    parts.length ? h("span", { class: "muted-text pipeline-parts", text: parts.join(" · ") }) : null,
    h("span", { class: "muted-text pipeline-system", text: run.identity.source.system }),
    pipelineAnchor(run),
  );
}

const reasons: Record<string, string> = {
  unsafe: "The reported address is not a plain HTTPS address, so it is shown as text and not offered as a link.",
  other_host: "The reported address is on a different host from the reporting system's registered installation, so it is shown as text and not offered as a link.",
};

/** The full description for a detail page: every field, the link, the complete run ID, and what none of it proves. */
export function pipelineFacts(run: ObservationRun): [string, Child][] {
  const reference = run.reported.run.reference;
  const r = run.reported.run;
  const rows: [string, Child][] = [];
  if (reference) {
    rows.push(["Pipeline", h("strong", { text: pipelineTitle(reference) })]);
    rows.push(["Repository", h("code", { text: reference.repository })]);
    rows.push(["Run number", h("span", null, h("code", { text: reference.number }), h("span", { class: "muted-text", text: " as the pipeline numbered it; not the run's identity" }))]);
    if (reference.workflow) rows.push(["Workflow", reference.workflow]);
  }
  rows.push(["Attempt", r.attempt !== undefined ? String(r.attempt) : h("span", { class: "muted-text", text: "Not reported" })]);
  if (r.job) rows.push(["Job", r.job]);
  if (reference) {
    const result = pipelineLink(reference, run.identity.source.instance);
    if (result.link) {
      rows.push([
        "Link",
        h("span", { class: "pipeline-link-row" }, externalAnchor(result.link, `${result.link.host}${new URL(result.link.href).pathname}`, linkLabel(pipelineTitle(reference), result.link.host), "pipeline-link pipeline-link-full"), h("div", { class: "field-hint", text: `Opens ${result.link.host}, an external site, in a new tab, only if you choose to. Launchpad has not fetched it, and does not know whether the run exists or what state it is in.` })),
      ]);
    } else if (result.reason !== "none") {
      rows.push(["Link", h("span", null, h("code", { text: reference.url ?? "" }), h("div", { class: "field-hint", text: reasons[result.reason] ?? "" }))]);
    } else {
      rows.push(["Link", h("span", { class: "muted-text", text: "The pipeline reported no link." })]);
    }
  } else {
    rows.push(["Pipeline details", h("span", { class: "muted-text", text: "This report carries no pipeline reference (reports from before the field existed, and pipelines that do not send it)." })]);
  }
  return rows;
}
