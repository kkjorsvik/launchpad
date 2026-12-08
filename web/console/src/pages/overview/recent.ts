import { listObservations } from "../../api/data";
import type { ObservationRun, Page } from "../../api/contract";
import type { Directory } from "../../api/directory";
import { h, mount } from "../../lib/dom";
import { buildHash } from "../../lib/router";
import { statePill, stateLabel, time } from "../../ui/components";
import { activityList, dashPanel, loadPanel, statusSummary, type StatusSegment, type Tone } from "../../ui/dashboard";
import { evidenceChip } from "../../ui/evidence";

/** How many of the newest reports the overview reads. It is a window onto recent activity, not a count of everything. */
export const RECENT_WINDOW = 25;
const SHOWN = 6;

const tones: Record<string, Tone> = { succeeded: "ok", failed: "danger", disputed: "danger", rolled_back: "warn", refused: "warn", in_progress: "info", no_change: "neutral", cancelled: "neutral" };

/** The outcomes of the reports in the window, most concerning first, then by name. Only outcomes that occur are listed. */
export function summarize(runs: readonly ObservationRun[]): StatusSegment[] {
  const counts = new Map<string, number>();
  for (const run of runs) counts.set(run.derived.state, (counts.get(run.derived.state) ?? 0) + 1);
  const order = ["failed", "disputed", "rolled_back", "refused", "in_progress", "succeeded", "no_change", "cancelled"];
  const rank = (state: string): number => (order.includes(state) ? order.indexOf(state) : order.length);
  return [...counts]
    .sort(([a], [b]) => rank(a) - rank(b) || a.localeCompare(b))
    .map(([state, count]) => ({ key: state, label: stateLabel(state), count, tone: tones[state] ?? "neutral" }));
}

/**
 * The newest reports and their outcomes, from the existing deployment-observation list. Nothing here is computed by a
 * dashboard API: the counts cover only the reports in the window, and the page says so.
 */
export function renderRecentReports(root: HTMLElement, context: { directory: Directory }): () => void {
  const listHost = h("div");
  const summaryHost = h("div");
  mount(
    root,
    h(
      "div",
      { class: "dash-grid" },
      dashPanel("Recent deployments", listHost, { href: buildHash(["deployments"]), label: "All deployments" }),
      dashPanel("Latest reports by outcome", summaryHost),
    ),
  );
  // Both panels read the same page of reports, so the server is asked once. A failed request is forgotten, so a retry asks again.
  const controller = new AbortController();
  let shared: Promise<Page<ObservationRun>> | null = null;
  const recentWindow = (): Promise<Page<ObservationRun>> => {
    shared ??= listObservations({}, null, controller.signal, RECENT_WINDOW).catch((error: unknown) => {
      shared = null;
      throw error;
    });
    return shared;
  };
  const stopList = loadPanel<Page<ObservationRun>>(listHost, {
    loadingLabel: "Loading recent deployments…",
    load: recentWindow,
    isEmpty: (data) => data.items.length === 0,
    empty: { title: "No deployments have been reported yet", detail: h("span", null, "Connect a pipeline with ", h("a", { attrs: { href: buildHash(["onboarding"]) }, text: "Onboarding" }), ".") },
    render: (data) =>
      activityList(
        data.items.slice(0, SHOWN).map((run) => ({
          id: run.id,
          href: buildHash(["deployments", run.id]),
          title: `${context.directory.serviceName(run.derived.serviceId)} → ${context.directory.environmentName(run.derived.environmentId)}`,
          detail: h("span", null, evidenceChip("reported"), ` ${run.identity.source.system}`),
          badge: statePill(run.derived.state, run.derived.stale),
          time: time(run.derived.firstReceivedAt, { compact: true }),
        })),
        { label: "Most recent deployment reports" },
      ),
  });
  const stopSummary = loadPanel<Page<ObservationRun>>(summaryHost, {
    loadingLabel: "Loading outcomes…",
    load: recentWindow,
    isEmpty: (data) => data.items.length === 0,
    empty: { title: "Nothing to summarize yet", detail: "Outcomes appear here once a pipeline has reported." },
    render: (data) =>
      statusSummary(summarize(data.items), {
        title: "Outcomes as reported",
        scope: `Based on the ${data.items.length} most recent report${data.items.length === 1 ? "" : "s"}${data.nextAfter ? "; older reports are not counted" : ""}. These are claims, not verified results.`,
      }),
  });
  return () => {
    controller.abort();
    stopList();
    stopSummary();
  };
}
