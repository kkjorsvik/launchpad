import type { DestinationClaim, ReleaseClaim } from "../api/contract";
import { h, type Child } from "../lib/dom";
import { formatTimestamp, formatUtc, humanize, relativeTime, shortCommit, shortDigest, shortRunId } from "../lib/format";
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

/**
 * The reported outcome as a pill. It is a claim, so assistive technology hears "Reported outcome: Succeeded".
 * `stale` is a separate, additional qualifier, never an outcome.
 */
export function statePill(state: string, stale = false): HTMLElement {
  const safe = /^[a-z_]{1,32}$/.test(state) ? state : "unknown";
  const pill = h("span", { class: `state-pill state-${safe}` }, h("span", { class: "visually-hidden", text: "Reported outcome: " }), stateLabel(state));
  if (state === "disputed") pill.title = "Reports disagree about the outcome. The reported evidence is shown; Launchpad does not pick a verdict.";
  const wrap = h("span", { class: "state-pills" }, pill);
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

export function time(value: string | null | undefined, options: { relative?: boolean; compact?: boolean } = {}): HTMLElement {
  if (!value) return h("span", { class: "muted-text", text: "—" });
  // Compact: only how long ago, for dense tables. The exact time is on the element's title and on the detail page.
  if (options.compact) return h("time", { attrs: { datetime: value, title: `${formatTimestamp(value)} · ${formatUtc(value)} (UTC)` }, text: relativeTime(value) });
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

/** A reporter's run identifier, shortened. The complete value is in the title and on the deployment page. */
export function shortRun(runId: string, attempt?: number | null): HTMLElement {
  return h("code", { class: "run-id", text: `${shortRunId(runId)}${attempt && attempt > 1 ? ` · attempt ${attempt}` : ""}`, attrs: { title: runId } });
}

/**
 * A destination in one line, e.g. "kubernetes · prod-east-k8s / payments / payments-gateway". It is what the pipeline
 * reported, not what is registered. The complete locator is on the title.
 */
export function destinationBrief(destination: DestinationClaim): HTMLElement {
  const l = destination.locator;
  const pick = (...keys: string[]): string => keys.map((key) => l[key]).filter((value): value is string => Boolean(value)).join(" / ");
  const brief =
    destination.type === "kubernetes" ? pick("cluster_id", "namespace", "workload_name")
    : destination.type === "aws-s3" ? pick("bucket", "prefix")
    : destination.type === "aws-ecs" ? pick("cluster", "service")
    : Object.values(l).join(" / ");
  const full = Object.entries(l).sort(([a], [b]) => a.localeCompare(b)).map(([key, value]) => `${key}=${value}`).join(" ");
  return h("span", { class: "destination-brief", attrs: { title: `${destination.type}: ${full}` } }, h("span", { class: "destination-type", text: destination.type }), h("span", { class: "destination-locator", text: brief || "—" }));
}

/** A reported release in one or two lines: artifact, short digest, and how many more. The full digests are on the deployment page. */
export function releaseBrief(release: ReleaseClaim): HTMLElement {
  const wrap = h("span", { class: "release-brief" });
  const [first, ...rest] = release.artifacts;
  if (!first) {
    wrap.append(h("span", { class: release.id ? "" : "muted-text", text: release.id ? `release ${release.id}` : "—" }));
    return wrap;
  }
  wrap.append(
    h("span", { class: "claim-line" }, h("span", { class: "artifact-name", text: first.name }), h("span", { class: "muted-text", text: ` ${first.type}` })),
    h("code", { text: shortDigest(first.digest), attrs: { title: first.digest } }),
  );
  if (rest.length) wrap.append(h("span", { class: "muted-text", text: `+${rest.length} more artifact${rest.length === 1 ? "" : "s"}` }));
  return wrap;
}
