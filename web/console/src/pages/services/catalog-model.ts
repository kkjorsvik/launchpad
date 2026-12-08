// The service catalog's query. Filtering, ordering, paging and the total are the server's (GET /v1/service-summaries):
// this module only turns the address into a query and back. It never filters or sorts a list itself, so what is shown is
// what the server matched, across every page.
import { serviceSummarySorts, type ServiceSummaryQuery, type ServiceSummarySort } from "../../api/data";
import type { SummaryRange } from "../../api/contract";

export type ReportingFilter = "all" | "ever" | "never";
export type SortKey = "name" | "owner" | "last_received" | "failed";
export type SortDir = "asc" | "desc";

export interface CatalogView {
  q: string;
  team: string;
  /** A project ID, or "none". */
  project: string;
  environment: string;
  reporting: ReportingFilter;
  sort: SortKey;
  dir: SortDir;
}

export const defaultView: CatalogView = { q: "", team: "", project: "", environment: "", reporting: "all", sort: "name", dir: "asc" };

const keys: readonly SortKey[] = ["name", "owner", "last_received", "failed"];
/** The direction a column starts in when it is first chosen: names ascending, activity and failures most first. */
export const firstDirection = (key: SortKey): SortDir => (key === "last_received" || key === "failed" ? "desc" : "asc");

/** Turns the server's sort name into a column and a direction. `id` (the server default) is shown as name ascending. */
export function splitSort(sort: string): { sort: SortKey; dir: SortDir } | null {
  const match = /^(name|owner|last_received|failed)_(asc|desc)$/.exec(sort);
  return match ? { sort: match[1] as SortKey, dir: match[2] as SortDir } : null;
}

export function sortName(view: Pick<CatalogView, "sort" | "dir">): ServiceSummarySort {
  return `${view.sort}_${view.dir}` as ServiceSummarySort;
}

/**
 * Reads the address. Unknown values fall back to the defaults. Addresses written by the earlier console are understood:
 * `sort=received|team`, a separate `dir`, and `reporting=reported`.
 */
export function viewFromQuery(query: URLSearchParams): CatalogView {
  const raw = query.get("sort") ?? "";
  let sort: SortKey = "name";
  let dir: SortDir = "asc";
  const split = splitSort(raw);
  if (split) ({ sort, dir } = split);
  else {
    const legacy: Record<string, SortKey> = { name: "name", team: "owner", owner: "owner", received: "last_received", last_received: "last_received", failed: "failed" };
    const key = legacy[raw];
    if (key) {
      sort = key;
      dir = query.get("dir") === "desc" || query.get("dir") === "asc" ? (query.get("dir") as SortDir) : firstDirection(key);
    }
  }
  const reporting = query.get("reporting");
  return {
    q: query.get("q")?.trim() ?? "",
    team: query.get("team") ?? "",
    project: query.get("project") ?? "",
    environment: query.get("environment") ?? "",
    reporting: reporting === "never" ? "never" : reporting === "ever" || reporting === "reported" ? "ever" : "all",
    sort,
    dir,
  };
}

/** Only values that differ from the defaults are written to the address. */
export function queryFromView(view: CatalogView, range: SummaryRange): Record<string, string | undefined> {
  const isDefaultSort = view.sort === "name" && view.dir === "asc";
  return {
    q: view.q || undefined,
    team: view.team || undefined,
    project: view.project || undefined,
    environment: view.environment || undefined,
    reporting: view.reporting === "all" ? undefined : view.reporting,
    sort: isDefaultSort ? undefined : sortName(view),
    range: range === "7d" ? undefined : range,
  };
}

export function isFiltered(view: Pick<CatalogView, "q" | "team" | "project" | "environment" | "reporting">): boolean {
  return Boolean(view.q || view.team || view.project || view.environment || view.reporting !== "all");
}

/** The server query for a view. The cursor is added by the caller and never built here. */
export function serverQuery(view: CatalogView, range: SummaryRange): ServiceSummaryQuery {
  const query: ServiceSummaryQuery = { range, sort: sortName(view) };
  if (view.q) query.search = view.q;
  if (view.team) query.teamId = view.team;
  if (view.project) query.projectId = view.project;
  if (view.environment) query.environmentId = view.environment;
  if (view.reporting !== "all") query.reporting = view.reporting;
  return query;
}

export function sameView(a: CatalogView, b: CatalogView): boolean {
  return keys.length > 0 && JSON.stringify(a) === JSON.stringify(b);
}

export { serviceSummarySorts };

export interface FilterOption {
  value: string;
  label: string;
}

/** The newest reported deployment across a service's environments, by first receipt. */
export function latestReported(item: import("../../api/contract").ServiceOperationalSummary): import("../../api/contract").ActivityRun | null {
  let best: import("../../api/contract").ActivityRun | null = null;
  for (const env of item.environments) {
    const run = env.latestReportedDeployment;
    if (run && (!best || run.firstReceivedAt > best.firstReceivedAt || (run.firstReceivedAt === best.firstReceivedAt && run.id > best.id))) best = run;
  }
  return best;
}
