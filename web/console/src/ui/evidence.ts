import { h, type Child } from "../lib/dom";

/**
 * The classes of information on a deployment record. They are never mixed in one panel, and each carries its own
 * plain-language qualifier, so a pipeline's claim cannot be mistaken for something Launchpad established.
 *
 *   identity    who sent the reports (an authenticated machine identity)
 *   reported    claims made by the external pipeline, stored as received
 *   derived     computed by Launchpad from its own records
 *   registered  configuration an administrator registered (releases, destination bindings)
 *   verified    facts Launchpad itself confirmed against the real destination (none in v0.1)
 *
 * An externally reported "succeeded" is a claim. It is never shown as verified runtime health.
 */
export type Evidence = "identity" | "reported" | "derived" | "registered" | "verified";

export const evidenceCopy: Record<Evidence, { label: string; chip: string; short: string; help: string }> = {
  identity: {
    label: "Authenticated reporter",
    chip: "Reporter",
    short: "Who sent the reports. It does not show the content is true.",
    help: "Who sent these reports. It shows the sender held a valid Launchpad machine credential for this service and environment. It does not show that the content is true.",
  },
  reported: {
    label: "Reported by the pipeline",
    chip: "Reported",
    short: "Claims from the external system, stored as received.",
    help: "Claims made by the external system that ran the deployment. Launchpad stores them as received and has not checked them against the real destination.",
  },
  derived: {
    label: "Derived by Launchpad",
    chip: "Derived",
    short: "Computed from Launchpad's own records. The destination is not inspected.",
    help: "Computed by Launchpad from its own records (registered releases, destination bindings, receipt times). It compares the claims with what Launchpad knows. It does not inspect the destination.",
  },
  registered: {
    label: "Registered configuration",
    chip: "Registered",
    short: "Configuration an administrator registered. Not checked against infrastructure.",
    help: "Configuration an administrator registered in Launchpad, such as a release or a destination. Launchpad has not looked at the account, cluster or bucket it names.",
  },
  verified: {
    label: "Independently verified",
    chip: "Verified",
    short: "Facts Launchpad confirmed against the real destination.",
    help: "Facts Launchpad itself confirmed against the real destination.",
  },
};

/** The long label, used as the heading badge of an evidence panel. */
export function evidenceBadge(kind: Evidence): HTMLElement {
  return h("span", { class: `evidence-badge evidence-badge-${kind}`, text: evidenceCopy[kind].label });
}

/** A small marker for dense places (table headers, list rows): which class of information a value belongs to. */
export function evidenceChip(kind: Evidence): HTMLElement {
  return h("span", { class: `chip chip-${kind}`, text: evidenceCopy[kind].chip, attrs: { title: evidenceCopy[kind].short } });
}

/** "Authorization: Not evaluated". Launchpad does not evaluate whether a reported deployment was authorized. */
export function authorizationChip(label: string): HTMLElement {
  return h("span", { class: "chip chip-authorization", text: `Authorization: ${label}`, attrs: { title: "Launchpad did not authorize or approve this deployment, and has not assessed whether it was authorized." } });
}

const correlation: Record<string, { text: string; tone: "ok" | "warn" | "info" }> = {
  matched: { text: "Matched", tone: "ok" },
  artifacts_only: { text: "Artifacts match", tone: "ok" },
  reference_only: { text: "ID only", tone: "info" },
  ambiguous: { text: "Ambiguous", tone: "warn" },
  unmatched: { text: "Unmatched", tone: "warn" },
  mismatch: { text: "Mismatch", tone: "warn" },
  no_binding: { text: "No binding", tone: "info" },
};

/** How a reported release compares with Launchpad's registered releases. `full` is the sentence shown on hover. */
export function correlationChip(match: string, full: string): HTMLElement {
  const known = correlation[match];
  const tone = known?.tone ?? "info";
  const safe = /^[a-z_]{1,32}$/.test(match) ? match : "unknown";
  return h("span", { class: `chip chip-correlation chip-tone-${tone} correlation-${safe}`, text: known?.text ?? full, attrs: { title: full } });
}

/** A reported release no registered release matches. Launchpad never creates a release from a claim. */
export function unmatchedChip(): HTMLElement {
  return correlationChip("unmatched", "No registered release matches the reported artifacts. Launchpad never creates a release from a claim.");
}

/** In progress for a day or more with no finishing report. The outcome is unknown; it is not a failure. */
export function staleChip(): HTMLElement {
  return h("span", { class: "chip chip-stale", text: "Stale", attrs: { title: "No finishing report arrived within 24 hours of the first report. The outcome is unknown; it is not recorded as a failure." } });
}

/** Reports disagree about the outcome. Launchpad shows the evidence rather than choosing a verdict. */
export function disputedChip(): HTMLElement {
  return h("span", { class: "chip chip-disputed", text: "Disputed", attrs: { title: "Reports disagree about the outcome. The reported evidence is shown; Launchpad does not pick a verdict." } });
}

/** The statement that nothing has been independently verified, in one consistent form. */
export function verifiedNone(): HTMLElement {
  return h("p", { class: "verified-empty" }, evidenceChip("verified"), " Nothing. Launchpad has not independently checked this deployment against the destination. Everything else on this page is reported by the pipeline or derived from those reports.");
}

/** "Externally reported": the whole record came from a system Launchpad does not control. */
export function externallyReportedChip(): HTMLElement {
  return h("span", { class: "chip chip-reported", text: "Externally reported", attrs: { title: evidenceCopy.reported.short } });
}

/** A one-line key to the markers, for pages that use them. Shown once per page, not once per row. */
export function evidenceLegend(kinds: readonly Evidence[] = ["reported", "derived", "registered", "verified"]): HTMLElement {
  const list = h("ul", { class: "evidence-legend", attrs: { "aria-label": "Key to the markers on this page" } });
  for (const kind of kinds) list.append(h("li", null, evidenceChip(kind), h("span", { class: "muted-text", text: ` ${evidenceCopy[kind].short}` })));
  return list;
}

let counter = 0;

/**
 * A titled region for exactly one class of information. Shows a one-line qualifier; the full explanation is one
 * disclosure away rather than repeated in every panel.
 */
export function evidenceSection(kind: Evidence, title: string, ...body: Child[]): HTMLElement {
  const headingId = `evidence-${kind}-${(counter += 1)}`;
  const copy = evidenceCopy[kind];
  return h(
    "section",
    { class: `evidence evidence-${kind}`, attrs: { "aria-labelledby": headingId, "data-evidence": kind } },
    h("header", { class: "evidence-header" }, evidenceBadge(kind), h("h3", { text: title, attrs: { id: headingId } })),
    h("p", { class: "evidence-help", text: copy.short }),
    copy.help === copy.short ? null : h("details", { class: "evidence-more" }, h("summary", { text: "What this means" }), h("p", { text: copy.help })),
    ...body,
  );
}

/** Label/value rows. A value of `null`/`undefined` renders as an explicit "—". */
export function facts(rows: readonly (readonly [string, Child])[]): HTMLElement {
  const list = h("dl", { class: "facts" });
  for (const [label, value] of rows) {
    list.append(h("dt", { text: label }), h("dd", null, value === null || value === undefined || value === "" ? "—" : value));
  }
  return list;
}
