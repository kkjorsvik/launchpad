import { h, type Child } from "../lib/dom";

/**
 * The four classes of information on a deployment record. They are never
 * mixed in one panel, and each carries its own plain-language qualifier, so a
 * pipeline's claim cannot be mistaken for something Launchpad established.
 */
export type Evidence = "identity" | "reported" | "derived" | "verified";

export const evidenceCopy: Record<Evidence, { label: string; help: string }> = {
  identity: {
    label: "Authenticated reporter",
    help: "Who sent these reports. It shows the sender held a valid Launchpad machine credential for this service and environment. It does not show that the content is true.",
  },
  reported: {
    label: "Reported by the pipeline",
    help: "Claims made by the external system that ran the deployment. Launchpad stores them as received and has not checked them against the real destination.",
  },
  derived: {
    label: "Derived by Launchpad",
    help: "Computed by Launchpad from its own records (registered releases, destination bindings, receipt times). It compares the claims with what Launchpad knows. It does not inspect the destination.",
  },
  verified: {
    label: "Independently verified",
    help: "Facts Launchpad itself confirmed against the real destination.",
  },
};

export function evidenceBadge(kind: Evidence): HTMLElement {
  return h("span", { class: `evidence-badge evidence-badge-${kind}`, text: evidenceCopy[kind].label });
}

let counter = 0;

/** A titled region for exactly one class of information. */
export function evidenceSection(kind: Evidence, title: string, ...body: Child[]): HTMLElement {
  const headingId = `evidence-${kind}-${(counter += 1)}`;
  return h(
    "section",
    { class: `evidence evidence-${kind}`, attrs: { "aria-labelledby": headingId, "data-evidence": kind } },
    h("header", { class: "evidence-header" }, evidenceBadge(kind), h("h3", { text: title, attrs: { id: headingId } })),
    h("p", { class: "evidence-help", text: evidenceCopy[kind].help }),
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
