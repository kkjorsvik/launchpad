import type { ActivityRun, DashboardSummary, ObservationRun, SummaryRange } from "../../api/contract";
import { bestEffort, getDashboardSummary, listObservations } from "../../api/data";
import type { Directory } from "../../api/directory";
import { h, mount } from "../../lib/dom";
import { buildHash, replaceHash, type Route } from "../../lib/router";
import { statePill, time } from "../../ui/components";
import { pipelineAnchor } from "../../ui/pipeline";
import { pipelineTitle } from "../../lib/pipeline";
import { activityList, dashPanel, metricCard, metricGrid, statusSummary } from "../../ui/dashboard";
import { correlationChip, evidenceChip } from "../../ui/evidence";
import { barList, correlationSegments, dailyChart, dayWindow, outcomeSegments, parseRange, rangeLabels, rangeTabs, share, summaryProblem, windowText } from "../../ui/operational";
import { describedErrorBlock, emptyBlock, loadingBlock } from "../../ui/states";
import { matchLabel } from "../deployments/labels";

export interface OverviewContext {
  directory: Directory;
  role: "admin" | "member";
}

const overviewHash = (range: SummaryRange): string => buildHash(["overview"], range === "7d" ? undefined : { range });

/**
 * The operational overview: authoritative counts from GET /v1/dashboard/summary for the services this account may view.
 * Counts are of deployment reports (one per observation run, by when Launchpad first received it), never of uptime or
 * verified health. The server scopes everything; the page asks the same question of every role.
 */
export function renderOverview(root: HTMLElement, context: OverviewContext, route: Route): () => void {
  const range = parseRange(route.query.get("range"));
  const controller = new AbortController();
  let disposed = false;
  // A bare #/overview is the default range; keep the address canonical without adding history.
  if (route.query.has("range") && range === "7d") replaceHash(overviewHash(range));

  const body = h("div", { class: "overview-body" });
  mount(root, h("div", { class: "overview-toolbar" }, rangeTabs(range, overviewHash)), body);

  async function load(): Promise<void> {
    body.setAttribute("aria-busy", "true");
    mount(body, loadingBlock("Loading the operational summary…"));
    try {
      const summary = await getDashboardSummary(range, controller.signal);
      if (disposed) return;
      mount(body, ...render(summary, range, context));
      // The summary's activity rows carry no pipeline reference. One bounded read of the same window supplies it for the rows it
      // returns; a row it does not return, or a failed read, simply shows no pipeline, and the summary is unaffected.
      void bestEffort(() => listObservations({ since: summary.window.since, until: summary.window.asOf }, null, controller.signal, 10)).then((page) => {
        const host = body.querySelector<HTMLElement>(".recent-host");
        if (disposed || !page || !host) return;
        host.replaceChildren(recentList(summary.recentActivity, context.directory, new Map(page.items.map((run) => [run.id, run]))));
      });
    } catch (error) {
      if (disposed || (error instanceof DOMException && error.name === "AbortError")) return;
      mount(body, describedErrorBlock(summaryProblem(error, "Operational summaries"), () => void load()));
    } finally {
      if (!disposed) body.removeAttribute("aria-busy");
    }
  }
  void load();
  return () => {
    disposed = true;
    controller.abort();
  };
}

/**
 * A link to the Deployments list for exactly the dashboard's window: `since` is inclusive and `until` exclusive, both by
 * server first-receipt time, so a count here and the list behind it describe the same runs (late events can still change
 * a run's outcome after the dashboard was read).
 */
export function deploymentsLink(window: { since: string; asOf: string }, filters: Record<string, string> = {}): string {
  return buildHash(["deployments"], { ...filters, since: window.since, until: window.asOf });
}

export function render(summary: DashboardSummary, range: SummaryRange, context: OverviewContext): HTMLElement[] {
  const { observations: o, releaseCorrelation: c, window } = summary;
  if (summary.visibleServices === 0) {
    return [
      emptyBlock(
        context.role === "admin" ? "No services are registered yet" : "No services are visible to you",
        context.role === "admin"
          ? h("span", null, "Register a service under ", h("a", { attrs: { href: buildHash(["services"]) }, text: "Services" }), ", then connect a pipeline with ", h("a", { attrs: { href: buildHash(["onboarding"]) }, text: "Onboarding" }), ". Nothing is counted until a service exists.")
          : "Overview shows the services that belong to your teams. Ask a team owner or an organization administrator if you expect to see one.",
      ),
    ];
  }

  const scope = h("p", { class: "overview-window muted-text" }, evidenceChip("reported"), ` ${rangeLabels[range]}: ${windowText(window)}. Counts are deployment reports your CI/CD systems sent, not uptime and not independently verified.`);

  const catalog = metricGrid(
    "Your services",
    metricCard({ label: "Services", value: summary.visibleServices, detail: "visible to you", href: buildHash(["services"]) }),
    metricCard({ label: "Environments", value: summary.associatedEnvironments, detail: "associated with them" }),
    metricCard({ label: "Registered destinations", value: summary.registeredDestinations, detail: "including disabled" }),
    metricCard({ label: "Never reported", value: summary.neverReportedServices, detail: summary.neverReportedServices === 0 ? "every service has reported" : "services with no report, ever", tone: summary.neverReportedServices > 0 ? "warn" : "ok", href: buildHash(["services"], { reporting: "never" }) }),
  );
  const activity = metricGrid(
    `Deployment reports, ${rangeLabels[range].toLowerCase()}`,
    metricCard({ label: "Reports received", value: o.total, detail: rangeLabels[range].toLowerCase(), href: deploymentsLink(window) }),
    metricCard({ label: "Reported succeeded", value: o.succeeded, detail: o.total === 0 ? "no reports" : `${share(o.succeeded, o.total)} of reports; a claim, not verified`, tone: o.succeeded > 0 ? "ok" : "neutral", href: o.succeeded > 0 ? deploymentsLink(window, { state: "succeeded" }) : undefined }),
    metricCard({ label: "Reported failed", value: o.failed, detail: o.total === 0 ? "no reports" : `${share(o.failed, o.total)} of reports`, tone: o.failed > 0 ? "danger" : "neutral", href: o.failed > 0 ? deploymentsLink(window, { state: "failed" }) : undefined }),
    metricCard({ label: "In progress", value: o.inProgress, detail: o.stale > 0 ? `${o.stale} stale (no finish in 24 h)` : "none stale", tone: o.stale > 0 ? "warn" : "info", href: o.inProgress > 0 ? deploymentsLink(window, { state: "in_progress" }) : undefined }),
  );

  const attention = attentionList(summary);
  const recent = recentList(summary.recentActivity, context.directory);

  const outcomes = statusSummary(outcomeSegments(o), {
    title: "Reported outcomes",
    scope: `${o.total} report${o.total === 1 ? "" : "s"}. Stale runs (${o.stale}) are counted within In progress, not separately. Outcomes are claims.`,
  });
  const correlation = statusSummary(correlationSegments(c), {
    title: "Release correlation",
    scope: `${c.matched} matched, ${c.notMatched} not matched, as stored when each report arrived. Correlation compares a report with registered releases; it does not verify the destination.`,
  });

  const daily = dailyChart(summary.byDay, { title: "Reports received per day", summary: `Counted by UTC day of first receipt, ${summary.byDay.length} days. A later event can change the outcome of an earlier day's run.`, hrefFor: (day) => dayLink(day, window) });
  const bySystem = barList(summary.bySourceSystem.map((s) => ({ ...s, href: deploymentsLink(window, { source_system: s.key }) })), { label: "Reports by reporting system", other: summary.otherSourceSystemCount });
  const byType = barList(summary.byDestinationType.map((t) => ({ ...t, href: deploymentsLink(window, { destination_type: t.key }) })), { label: "Reports by destination type" });

  return [
    scope,
    catalog,
    activity,
    h("div", { class: "dash-grid dash-spaced" }, dashPanel("Needs attention", attention), dashPanel("Recent deployment reports", h("div", { class: "recent-host" }, recent), { href: buildHash(["deployments"]), label: "All deployments" })),
    h("div", { class: "dash-grid" }, dashPanel("Outcomes", o.total === 0 ? emptyBlock("No reports in this window", "Reports appear here once a pipeline sends one.") : outcomes), dashPanel("Release correlation", o.total === 0 ? emptyBlock("No reports in this window", "Nothing to correlate yet.") : correlation)),
    h("div", { class: "dash-grid dash-single" }, dashPanel("Activity by day", daily)),
    h(
      "div",
      { class: "dash-grid" },
      dashPanel("Reporting systems", o.total === 0 ? emptyBlock("No reports in this window", "") : h("div", null, bySystem, h("p", { class: "field-hint", text: "The system each pipeline reported itself as. Launchpad lists up to 20 and groups the rest." }))),
      dashPanel("Destination types", o.total === 0 ? emptyBlock("No reports in this window", "") : h("div", null, byType, h("p", { class: "field-hint", text: "The destination type each report named. It is reported, not inspected." }))),
    ),
  ];
}

/** Concerning reports in the window, with a link to the filtered Deployments list wherever the list can filter on it. */
function attentionList(summary: DashboardSummary): HTMLElement {
  const { observations: o, releaseCorrelation: c, window } = summary;
  const rows: { key: string; label: string; count: number; href?: string; note?: string }[] = [
    { key: "failed", label: "Reported failed", count: o.failed, href: deploymentsLink(window, { state: "failed" }) },
    { key: "disputed", label: "Disputed: reports disagree", count: o.disputed, href: deploymentsLink(window, { state: "disputed" }) },
    { key: "rolled_back", label: "Reported rolled back", count: o.rolledBack, href: deploymentsLink(window, { state: "rolled_back" }) },
    { key: "refused", label: "Reported refused", count: o.refused, href: deploymentsLink(window, { state: "refused" }) },
    { key: "stale", label: "Stale: in progress for 24 h or more", count: o.stale, href: deploymentsLink(window, { state: "in_progress", stale: "true" }), note: "Outcome unknown, not a failure." },
    { key: "unmatched", label: "Did not match a registered release", count: c.notMatched, href: deploymentsLink(window, { release_match: "not_matched" }), note: `${c.unmatched} with no match at all; the rest matched only in part.` },
    { key: "never", label: "Services that have never reported", count: summary.neverReportedServices, href: buildHash(["services"], { reporting: "never" }) },
  ].filter((r) => r.count > 0);
  if (rows.length === 0) return emptyBlock("Nothing needs attention", "No failed, disputed, rolled back, refused, stale or unmatched reports in this window, and every service has reported at least once.");
  const list = h("ul", { class: "attention-list", attrs: { "aria-label": "Reports and services needing attention" } });
  for (const r of rows) {
    list.append(h("li", null, h("a", { class: "attention-link", attrs: { href: r.href ?? "#" } }, h("span", { class: "attention-count", text: String(r.count) }), h("span", { class: "attention-text" }, h("span", { text: r.label }), r.note ? h("span", { class: "muted-text", text: ` ${r.note}` }) : null))));
  }
  return list;
}

/** The reports first received on one UTC day, clamped to the dashboard's window so the first and last (partial) days are exact. */
function dayLink(day: string, window: { since: string; asOf: string }): string {
  const bounds = dayWindow(day, window);
  return buildHash(["deployments"], { since: bounds.since, until: bounds.until });
}

function recentList(runs: readonly ActivityRun[], directory: Directory, observations: ReadonlyMap<string, ObservationRun> = new Map()): HTMLElement {
  if (runs.length === 0) return emptyBlock("No reports in this window", "The newest reports appear here, newest first.");
  return activityList(
    runs.map((run) => ({
      id: run.id,
      href: buildHash(["deployments", run.id]),
      title: `${directory.serviceName(run.serviceId)} → ${directory.environmentName(run.environmentId)}`,
      detail: h("span", null, evidenceChip("reported"), ` ${run.sourceSystem} · ${run.destinationType} `, correlationChip(run.releaseMatch, matchLabel(run.releaseMatch)), pipelineNote(observations.get(run.id))),
      badge: statePill(run.state, run.stale),
      time: time(run.firstReceivedAt, { compact: true }),
    })),
    { label: "Most recent deployment reports" },
  );
}

/** The pipeline the run reported, when its full record is at hand: its name and an explicit link, after the other evidence. */
function pipelineNote(run: ObservationRun | undefined): HTMLElement | null {
  const reference = run?.reported.run.reference;
  if (!run || !reference) return null;
  return h("span", { class: "pipeline-note" }, " · ", h("span", { text: pipelineTitle(reference) }), " ", pipelineAnchor(run));
}
