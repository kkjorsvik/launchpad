// Filtering and sorting of the service catalog. The server returns service summaries in service-ID order and has no
// team, project, environment or reporting filter, so these run here, over the COMPLETE catalog the page has read.
// A caller must not apply them to a partial read and call the result a search: see listAllServiceSummaries.
import type { ActivityRun, ServiceOperationalSummary } from "../../api/contract";
import type { Directory } from "../../api/directory";

export type SortKey = "name" | "team" | "received" | "failed";
export type SortDir = "asc" | "desc";
export type ReportingFilter = "all" | "never" | "reported";

export interface CatalogFilters {
  q: string;
  team: string;
  /** A project ID, or "none" for services without one. */
  project: string;
  environment: string;
  reporting: ReportingFilter;
}

export interface CatalogView extends CatalogFilters {
  sort: SortKey;
  dir: SortDir;
}

export const defaultView: CatalogView = { q: "", team: "", project: "", environment: "", reporting: "all", sort: "name", dir: "asc" };
const sortKeys: readonly SortKey[] = ["name", "team", "received", "failed"];

export function viewFromQuery(query: URLSearchParams): CatalogView {
  const sort = query.get("sort") as SortKey | null;
  const reporting = query.get("reporting");
  const dir = query.get("dir");
  return {
    q: query.get("q")?.trim() ?? "",
    team: query.get("team") ?? "",
    project: query.get("project") ?? "",
    environment: query.get("environment") ?? "",
    reporting: reporting === "never" || reporting === "reported" ? reporting : "all",
    sort: sort && sortKeys.includes(sort) ? sort : "name",
    dir: dir === "desc" || dir === "asc" ? dir : sort === "received" || sort === "failed" ? "desc" : "asc",
  };
}

/** Only values that differ from the defaults are written to the address. */
export function queryFromView(view: CatalogView): Record<string, string | undefined> {
  return {
    q: view.q || undefined,
    team: view.team || undefined,
    project: view.project || undefined,
    environment: view.environment || undefined,
    reporting: view.reporting === "all" ? undefined : view.reporting,
    sort: view.sort === "name" ? undefined : view.sort,
    dir: view.dir === defaultView.dir && view.sort === "name" ? undefined : view.dir,
  };
}

export function isFiltered(view: CatalogFilters): boolean {
  return Boolean(view.q || view.team || view.project || view.environment || view.reporting !== "all");
}

export function matches(item: ServiceOperationalSummary, view: CatalogFilters, directory: Directory): boolean {
  const { service } = item;
  if (view.team && service.owningTeamId !== view.team) return false;
  if (view.project === "none" ? service.projectId !== null : view.project && service.projectId !== view.project) return false;
  if (view.environment && !item.environments.some((e) => e.id === view.environment)) return false;
  if (view.reporting === "never" && !item.neverReported) return false;
  if (view.reporting === "reported" && item.neverReported) return false;
  if (view.q) {
    const haystack = `${service.name} ${service.slug} ${directory.teamName(service.owningTeamId)}`.toLowerCase();
    if (!haystack.includes(view.q.toLowerCase())) return false;
  }
  return true;
}

/** The newest reported deployment across the service's environments, by first receipt. */
export function latestReported(item: ServiceOperationalSummary): ActivityRun | null {
  let best: ActivityRun | null = null;
  for (const env of item.environments) {
    const run = env.latestReportedDeployment;
    if (run && (!best || run.firstReceivedAt > best.firstReceivedAt || (run.firstReceivedAt === best.firstReceivedAt && run.id > best.id))) best = run;
  }
  return best;
}

/** Stable sort; a missing value (never reported) sorts last in either direction. */
export function sortItems(items: readonly ServiceOperationalSummary[], view: CatalogView, directory: Directory): ServiceOperationalSummary[] {
  const sign = view.dir === "asc" ? 1 : -1;
  const byName = (a: ServiceOperationalSummary, b: ServiceOperationalSummary): number => a.service.name.localeCompare(b.service.name) || a.service.id.localeCompare(b.service.id);
  return [...items].sort((a, b) => {
    switch (view.sort) {
      case "team":
        return sign * directory.teamName(a.service.owningTeamId).localeCompare(directory.teamName(b.service.owningTeamId)) || byName(a, b);
      case "received": {
        if (a.lastReceivedAt === null || b.lastReceivedAt === null) return a.lastReceivedAt === b.lastReceivedAt ? byName(a, b) : a.lastReceivedAt === null ? 1 : -1;
        return sign * a.lastReceivedAt.localeCompare(b.lastReceivedAt) || byName(a, b);
      }
      case "failed":
        return sign * (a.observations.failed - b.observations.failed) || byName(a, b);
      default:
        return sign * byName(a, b);
    }
  });
}

export interface FilterOption {
  value: string;
  label: string;
}

/** The choices each filter offers: only values that exist in the catalog that was read, named where a name is known. */
export function filterOptions(items: readonly ServiceOperationalSummary[], directory: Directory): { teams: FilterOption[]; projects: FilterOption[]; environments: FilterOption[] } {
  const teams = new Map<string, string>();
  const projects = new Map<string, string>();
  const environments = new Map<string, string>();
  let withoutProject = false;
  for (const item of items) {
    teams.set(item.service.owningTeamId, directory.teamName(item.service.owningTeamId));
    if (item.service.projectId) projects.set(item.service.projectId, directory.projectName(item.service.projectId));
    else withoutProject = true;
    for (const env of item.environments) environments.set(env.id, env.name);
  }
  const toOptions = (map: Map<string, string>): FilterOption[] => [...map].map(([value, label]) => ({ value, label })).sort((a, b) => a.label.localeCompare(b.label));
  const projectOptions = toOptions(projects);
  if (withoutProject) projectOptions.push({ value: "none", label: "No project" });
  return { teams: toOptions(teams), projects: projectOptions, environments: toOptions(environments) };
}
