import type { DestinationClaim, ReleaseClaim } from "../api/contract";
import { h, type Child } from "../lib/dom";
import { formatTimestamp, formatUtc, humanize, relativeTime, shortCommit, shortDigest } from "../lib/format";
import { flagInfo, sortFlags } from "./flags";

/** Observation states understood by this console; unknown values still render. */
export const observationStates = ["in_progress", "succeeded", "failed", "rolled_back", "cancelled", "no_change", "refused", "disputed"] as const;

const stateLabels: Record<string, string> = {
  in_progress: "In progress",
  succeeded: "Succeeded",
  failed: "Failed",
  rolled_back: "Rolled back",
  cancelled: "Cancelled",
  no_change: "No change",
  refused: "Refused",
  disputed: "Disputed",
};

export function stateLabel(state: string): string {
  return stateLabels[state] ?? humanize(state);
}

/** The reported outcome as a pill. `stale` is a separate, additional qualifier, never an outcome. */
export function statePill(state: string, stale = false): HTMLElement {
  const safe = /^[a-z_]{1,32}$/.test(state) ? state : "unknown";
  const wrap = h("span", { class: "state-pills" }, h("span", { class: `state-pill state-${safe}`, text: stateLabel(state) }));
  if (stale && state === "in_progress") {
    wrap.append(h("span", { class: "state-pill state-stale", text: "Stale", attrs: { title: "No finishing report was received within 24 hours of the first report. This is not a failure; the outcome is simply unknown." } }));
  }
  return wrap;
}

export function flagPills(flags: readonly string[], limit = Infinity): HTMLElement {
  const wrap = h("span", { class: "flag-pills" });
  const sorted = sortFlags(flags);
  for (const flag of sorted.slice(0, limit)) {
    const info = flagInfo(flag);
    wrap.append(h("span", { class: `flag-pill flag-${info.severity}`, text: info.label, attrs: { title: info.explanation } }));
  }
  if (sorted.length > limit) wrap.append(h("span", { class: "flag-pill flag-more", text: `+${sorted.length - limit}` }));
  return wrap;
}

export function copyButton(value: string, label = "Copy"): HTMLButtonElement {
  const button = h("button", {
    class: "button button-quiet button-copy",
    attrs: { type: "button", "aria-label": `${label} to clipboard` },
    text: label,
    on: {
      click: () => {
        void navigator.clipboard?.writeText(value).then(
          () => {
            button.textContent = "Copied";
            window.setTimeout(() => (button.textContent = label), 1500);
          },
          () => {
            button.textContent = "Copy failed";
            window.setTimeout(() => (button.textContent = label), 1500);
          },
        );
      },
    },
  });
  return button;
}

/** A digest or commit shown short, with the full value one hover or copy away. */
export function identifier(value: string, kind: "digest" | "commit" | "id" = "id"): HTMLElement {
  const short = kind === "digest" ? shortDigest(value) : kind === "commit" ? shortCommit(value) : value;
  return h("span", { class: "identifier" }, h("code", { text: short, attrs: { title: value } }), copyButton(value));
}

export function time(value: string | null | undefined, options: { relative?: boolean } = {}): HTMLElement {
  if (!value) return h("span", { class: "muted-text", text: "—" });
  const element = h("time", { attrs: { datetime: value, title: `${formatUtc(value)} (UTC)` }, text: formatTimestamp(value) });
  return options.relative ? h("span", { class: "time-with-relative" }, element, h("span", { class: "muted-text", text: ` · ${relativeTime(value)}` })) : element;
}

export function destinationSummary(destination: DestinationClaim): HTMLElement {
  const entries = Object.entries(destination.locator).sort(([a], [b]) => a.localeCompare(b));
  return h("span", { class: "destination" }, h("span", { class: "destination-type", text: destination.type }), h("span", { class: "destination-locator", text: entries.map(([key, value]) => `${key}=${value}`).join(" ") }));
}

export function releaseClaimSummary(release: ReleaseClaim): HTMLElement {
  const wrap = h("span", { class: "release-claim" });
  if (release.artifacts.length === 0 && release.id) wrap.append(h("span", { text: `release ${release.id}` }));
  for (const artifact of release.artifacts) {
    wrap.append(h("span", { class: "claim-line" }, h("span", { class: "artifact-name", text: artifact.name }), h("span", { class: "muted-text", text: ` ${artifact.type} ` }), h("code", { text: shortDigest(artifact.digest), attrs: { title: artifact.digest } })));
  }
  if (release.artifacts.length === 0 && !release.id) wrap.append(h("span", { class: "muted-text", text: "—" }));
  return wrap;
}

export function yesNoUnknown(value: boolean | null | undefined): string {
  return value === true ? "Yes" : value === false ? "No" : "Not stated";
}

export function textList(items: readonly Child[]): HTMLElement {
  return h("ul", { class: "plain-list" }, ...items.map((item) => h("li", null, item)));
}
