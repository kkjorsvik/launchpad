// Presentation of the operational summaries (GET /v1/dashboard/summary and /v1/service-summaries). Everything here takes
// the server's numbers as given: it never recomputes a total, never adds `stale` to an outcome (it is a subset of
// in-progress), and shows a dash, not 0% or 100%, where a share has no denominator.
import { ApiError, describeError, type DescribedError } from "../api/errors";
import { summaryRanges, type CorrelationCounts, type OutcomeCounts, type SummaryRange, type SummaryWindow } from "../api/contract";
import { h, type Child } from "../lib/dom";
import { formatUtcMinute } from "../lib/format";
import { stateLabel } from "./components";
import { chartFrame, type StatusSegment, type Tone } from "./dashboard";

export const rangeLabels: Record<SummaryRange, string> = { "24h": "Last 24 hours", "7d": "Last 7 days", "30d": "Last 30 days" };

export function parseRange(value: string | null | undefined): SummaryRange {
  return (summaryRanges as readonly string[]).includes(value ?? "") ? (value as SummaryRange) : "7d";
}

const outcomeTones: Record<string, Tone> = { succeeded: "ok", failed: "danger", disputed: "danger", rolled_back: "warn", refused: "warn", in_progress: "info", no_change: "neutral", cancelled: "neutral" };
export const outcomeTone = (state: string): Tone => outcomeTones[state] ?? "neutral";

/** All eight outcomes, most concerning first. They sum to `total`; stale is not among them. */
export function outcomeSegments(c: OutcomeCounts): StatusSegment[] {
  const rows: [string, number][] = [["failed", c.failed], ["disputed", c.disputed], ["rolled_back", c.rolledBack], ["refused", c.refused], ["in_progress", c.inProgress], ["succeeded", c.succeeded], ["no_change", c.noChange], ["cancelled", c.cancelled]];
  return rows.map(([key, count]) => ({ key, label: stateLabel(key), count, tone: outcomeTone(key) }));
}

const correlationLabels: Record<string, string> = {
  matched: "Matches a registered release",
  artifacts_only: "Artifacts match a registered release",
  reference_only: "Release ID only, not compared",
  ambiguous: "Several registered releases match",
  unmatched: "No registered release matches",
};

export function correlationSegments(c: CorrelationCounts): StatusSegment[] {
  const rows: [string, number, Tone][] = [["matched", c.matched, "ok"], ["artifacts_only", c.artifactsOnly, "ok"], ["reference_only", c.referenceOnly, "info"], ["ambiguous", c.ambiguous, "warn"], ["unmatched", c.unmatched, "warn"]];
  return rows.map(([key, count, tone]) => ({ key, label: correlationLabels[key] ?? key, count, tone }));
}

/** "42%" of all runs in the window, or "—" when there are none. Rounded down so 99.6% never reads as 100%. */
export function share(part: number, total: number): string {
  if (total <= 0) return "—";
  return `${Math.floor((part / total) * 100)}%`;
}

export function windowText(window: SummaryWindow): string {
  return `${formatUtcMinute(window.since)} to ${formatUtcMinute(window.asOf)}, counted by when Launchpad received each report`;
}

/** The three ranges as links, so a range is part of the address and survives a reload. */
export function rangeTabs(current: SummaryRange, hrefFor: (range: SummaryRange) => string, onSelect?: (range: SummaryRange) => void): HTMLElement {
  const nav = h("nav", { class: "range-tabs", attrs: { "aria-label": "Time range" } });
  for (const range of summaryRanges) {
    const link = h("a", { class: `range-tab${range === current ? " is-current" : ""}`, attrs: { href: hrefFor(range), ...(range === current ? { "aria-current": "true" } : {}) }, text: rangeLabels[range] });
    // A page that changes in place handles a plain click itself; a modified click still opens the address normally.
    if (onSelect) {
      link.addEventListener("click", (event) => {
        if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
        event.preventDefault();
        onSelect(range);
      });
    }
    nav.append(link);
  }
  return nav;
}

/** A day-by-day bar chart of reports received. The table behind it carries the same numbers as text. */
/** One UTC day's receipt bounds, clamped to a summary window: the start is inclusive, the end exclusive. */
export function dayWindow(day: string, window: { since: string; asOf: string }): { since: string; until: string } {
  const start = new Date(`${day}T00:00:00Z`);
  const end = new Date(start.getTime() + 86_400_000);
  const iso = (d: Date): string => d.toISOString().replace(/\.\d{3}Z$/, "Z");
  const since = Date.parse(window.since) > start.getTime() ? window.since : iso(start);
  const until = Date.parse(window.asOf) < end.getTime() ? window.asOf : iso(end);
  return { since, until };
}

export function dailyChart(byDay: readonly { day: string; count: number }[], options: { title: string; summary: string; hrefFor?: (day: string) => string }): HTMLElement {
  const total = byDay.reduce((sum, d) => sum + d.count, 0);
  const max = Math.max(1, ...byDay.map((d) => d.count));
  const peak = byDay.reduce<{ day: string; count: number } | null>((best, d) => (d.count > (best?.count ?? 0) ? d : best), null);
  const slot = 100 / Math.max(1, byDay.length);
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  for (const [name, value] of Object.entries({ class: "daily-bars", viewBox: "0 0 100 40", preserveAspectRatio: "none", "aria-hidden": "true", focusable: "false" })) svg.setAttribute(name, value);
  svg.append(rect({ class: "daily-baseline", x: "0", y: "39.6", width: "100", height: "0.4" }));
  byDay.forEach((d, i) => {
    if (d.count === 0) return;
    const height = Math.max(1, (d.count / max) * 38);
    const bar = rect({ class: "daily-bar", x: String(i * slot + slot * 0.12), y: String(39.4 - height), width: String(slot * 0.76), height: String(height) });
    svg.append(bar);
  });
  // The table is the accessible way in: each non-empty day links to that day's reports.
  const rows = byDay.map((d) => h("tr", null, h("th", { attrs: { scope: "row" } }, options.hrefFor && d.count > 0 ? h("a", { attrs: { href: options.hrefFor(d.day) } }, h("time", { attrs: { datetime: d.day }, text: d.day })) : h("time", { attrs: { datetime: d.day }, text: d.day })), h("td", { class: "num", text: String(d.count) })));
  const table = h(
    "details",
    { class: "chart-table" },
    h("summary", { text: "Show the daily counts as a table" }),
    h("table", { class: "data-table" }, h("caption", { class: "visually-hidden", text: "Reports first received per UTC day" }), h("thead", null, h("tr", null, h("th", { text: "Day (UTC)", attrs: { scope: "col" } }), h("th", { text: "Reports", attrs: { scope: "col" } }))), h("tbody", null, ...rows)),
  );
  const first = byDay[0];
  const last = byDay[byDay.length - 1];
  const legend = h(
    "div",
    null,
    h("p", { class: "chart-axis muted-text" }, h("span", { text: first?.day ?? "" }), h("span", { text: total === 0 ? "No reports in this window" : `Busiest day: ${peak?.day} (${peak?.count})` }), h("span", { text: last?.day ?? "" })),
    table,
  );
  return chartFrame({ title: options.title, summary: options.summary, chart: total === 0 ? null : svg, legend });
}

function rect(attrs: Record<string, string>): SVGElement {
  const el = document.createElementNS("http://www.w3.org/2000/svg", "rect");
  for (const [name, value] of Object.entries(attrs)) el.setAttribute(name, value);
  return el;
}

/** Labelled counts with proportional bars. `other` is an aggregate, not a label the server reported. */
export function barList(items: readonly { key: string; count: number; href?: string }[], options: { label: string; other?: number }): HTMLElement {
  const total = items.reduce((sum, i) => sum + i.count, 0) + (options.other ?? 0);
  const list = h("ul", { class: "bar-list", attrs: { "aria-label": options.label } });
  const row = (label: Child, count: number, extra?: string): HTMLElement =>
    h(
      "li",
      null,
      h("span", { class: "bar-label" }, label),
      h("span", { class: "bar-count", text: String(count) }),
      barTrack(total === 0 ? 0 : (count / total) * 100, extra),
    );
  for (const item of items) list.append(row(item.href ? h("a", { attrs: { href: item.href }, text: item.key }) : item.key, item.count));
  if (options.other) list.append(row(h("span", { class: "muted-text", text: "All other systems" }), options.other, "bar-other"));
  return list;
}

function barTrack(percent: number, extra?: string): SVGElement {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  for (const [name, value] of Object.entries({ class: "bar-track", viewBox: "0 0 100 4", preserveAspectRatio: "none", "aria-hidden": "true", focusable: "false" })) svg.setAttribute(name, value);
  svg.append(rect({ class: `bar-fill${extra ? ` ${extra}` : ""}`, x: "0", y: "0", width: String(percent), height: "4" }));
  return svg;
}

/**
 * What a failed summary request means for this page. A member with no access, an installation whose store does not
 * implement summaries, and a transient failure each get their own explanation; nothing is invented.
 */
export function summaryProblem(error: unknown, noun: string): DescribedError {
  if (error instanceof ApiError && error.status === 503) {
    return { kind: "unavailable", title: `${noun} are not available on this installation`, detail: "The server reports that operational summaries are not implemented by its storage. Deployment reports and the service pages still work." };
  }
  if (error instanceof ApiError && error.status === 403) {
    return { kind: "forbidden", title: `${noun} are not available to this account`, detail: "Launchpad did not find an active organization membership for this sign-in. Ask an organization administrator." };
  }
  return describeError(error);
}
