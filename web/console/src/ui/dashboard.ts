// Reusable building blocks for overview and dashboard pages: metric cards, a status summary, an activity list, a chart
// frame, and a panel that handles its own loading, empty and error states.
//
// They take data as arguments and fetch nothing. A page decides what is true to show: these components must never be
// given invented numbers. Until the dashboard aggregation APIs exist, pages use existing authoritative data and say how
// much of it they are looking at (see statusSummary's `scope`). Development and test fixtures are marked as such.
import { h, mount, type Child } from "../lib/dom";
import { emptyBlock, errorBlock, loadingBlock } from "./states";

export type Tone = "ok" | "warn" | "danger" | "info" | "neutral";

export interface MetricCardOptions {
  label: string;
  /** Shown exactly as given. Pass "—" for a value that is not known, never a guess. */
  value: string | number;
  detail?: string;
  tone?: Tone;
  /** Makes the whole card a link to the page behind the number. */
  href?: string;
}

export function metricCard(options: MetricCardOptions): HTMLElement {
  const body = [
    h("p", { class: "metric-label", text: options.label }),
    h("p", { class: "metric-value", text: String(options.value) }),
    options.detail ? h("p", { class: "metric-detail", text: options.detail }) : null,
  ];
  const tone = options.tone ?? "neutral";
  return h("article", { class: `metric-card metric-${tone}` }, options.href ? h("a", { class: "metric-link", attrs: { href: options.href } }, ...body) : h("div", { class: "metric-body" }, ...body));
}

export function metricGrid(label: string, ...cards: HTMLElement[]): HTMLElement {
  return h("div", { class: "metric-grid", attrs: { role: "group", "aria-label": label } }, ...cards);
}

export interface StatusSegment {
  key: string;
  label: string;
  count: number;
  tone: Tone;
}

const SVG_NS = "http://www.w3.org/2000/svg";

function svgElement(tag: string, attrs: Record<string, string>): SVGElement {
  const element = document.createElementNS(SVG_NS, tag);
  for (const [name, value] of Object.entries(attrs)) element.setAttribute(name, value);
  return element;
}

/**
 * A proportional bar with a legend. The bar is decoration; the legend, with counts and shares as text, is the
 * accessible content. `scope` says how much data the numbers cover, and is always shown.
 */
export function statusSummary(segments: readonly StatusSegment[], options: { title: string; scope: string }): HTMLElement {
  const total = segments.reduce((sum, segment) => sum + segment.count, 0);
  const shown = segments.filter((segment) => segment.count > 0);
  const bar = svgElement("svg", { class: "status-bar", viewBox: "0 0 100 6", preserveAspectRatio: "none", "aria-hidden": "true", focusable: "false" });
  let offset = 0;
  for (const segment of shown) {
    const width = (segment.count / total) * 100;
    bar.append(svgElement("rect", { class: `seg seg-${segment.tone}`, x: String(offset), y: "0", width: String(width), height: "6" }));
    offset += width;
  }
  const legend = h("ul", { class: "status-legend" });
  for (const segment of segments) {
    const share = total === 0 ? 0 : Math.round((segment.count / total) * 100);
    legend.append(
      h("li", null, h("span", { class: `swatch swatch-${segment.tone}`, attrs: { "aria-hidden": "true" } }), h("span", { class: "status-label", text: segment.label }), h("span", { class: "status-count", text: String(segment.count) }), h("span", { class: "muted-text", text: total === 0 ? "" : ` ${share}%` })),
    );
  }
  return chartFrame({ title: options.title, summary: options.scope, chart: total === 0 ? null : bar, legend });
}

export interface ChartFrameOptions {
  title: string;
  /** One sentence for everyone: what the chart shows and how much data it covers. */
  summary: string;
  chart: Element | null;
  /** The same data as text: a legend or a table. Required, so a chart is never the only way to read it. */
  legend: Element;
}

let frames = 0;

/** A figure with a visible caption and a text alternative, so any chart placed in it stays accessible. */
export function chartFrame(options: ChartFrameOptions): HTMLElement {
  const id = `chart-${(frames += 1)}`;
  return h(
    "figure",
    { class: "chart-frame", attrs: { "aria-labelledby": id } },
    h("figcaption", { attrs: { id } }, h("strong", { text: options.title }), h("span", { class: "chart-summary muted-text", text: ` ${options.summary}` })),
    options.chart ? h("div", { class: "chart-canvas" }, options.chart) : null,
    options.legend,
  );
}

export interface ActivityItem {
  id: string;
  title: Child;
  detail?: Child;
  /** A pill or chip describing the item. */
  badge?: Child;
  time?: Child;
  href?: string;
}

/** A short list of recent items, each optionally a link. */
export function activityList(items: readonly ActivityItem[], options: { label: string }): HTMLElement {
  const list = h("ol", { class: "activity-list", attrs: { "aria-label": options.label } });
  for (const item of items) {
    const title = item.href ? h("a", { class: "activity-title", attrs: { href: item.href } }, item.title) : h("span", { class: "activity-title" }, item.title);
    list.append(h("li", { class: "activity-item" }, h("div", { class: "activity-main" }, title, item.detail ? h("span", { class: "activity-detail muted-text" }, item.detail) : null), h("div", { class: "activity-side" }, item.badge, item.time)));
  }
  return list;
}

/** A titled region for dashboard content. */
export function dashPanel(title: string, body: Child, action?: { href: string; label: string }): HTMLElement {
  const id = `dash-${(frames += 1)}`;
  return h(
    "section",
    { class: "dash-panel", attrs: { "aria-labelledby": id } },
    h("header", { class: "dash-panel-header" }, h("h2", { class: "dash-panel-title", text: title, attrs: { id } }), action ? h("a", { class: "dash-panel-action", attrs: { href: action.href }, text: action.label }) : null),
    body,
  );
}

export interface PanelLoader<T> {
  loadingLabel: string;
  load: (signal: AbortSignal) => Promise<T>;
  isEmpty: (data: T) => boolean;
  empty: { title: string; detail: Child };
  render: (data: T) => Child;
}

/**
 * Fills `host` with a loading state, then the data, an empty state or an error with retry. Returns a function that
 * cancels the request, for the page's disposer.
 */
export function loadPanel<T>(host: HTMLElement, loader: PanelLoader<T>): () => void {
  let controller = new AbortController();
  let disposed = false;
  const run = async (): Promise<void> => {
    controller.abort();
    controller = new AbortController();
    host.setAttribute("aria-busy", "true");
    mount(host, loadingBlock(loader.loadingLabel));
    try {
      const data = await loader.load(controller.signal);
      if (disposed) return;
      mount(host, loader.isEmpty(data) ? emptyBlock(loader.empty.title, loader.empty.detail) : loader.render(data));
    } catch (error) {
      if (disposed || (error instanceof DOMException && error.name === "AbortError")) return;
      mount(host, errorBlock(error, () => void run()));
    } finally {
      if (!disposed) host.removeAttribute("aria-busy");
    }
  };
  void run();
  return () => {
    disposed = true;
    controller.abort();
  };
}
