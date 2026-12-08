import type { ServiceOperationalSummary, SummaryRange } from "../../api/contract";
import { listAllServiceSummaries } from "../../api/data";
import { h, mount } from "../../lib/dom";
import { shortRunId } from "../../lib/format";
import { buildHash, replaceHash } from "../../lib/router";
import { statePill, time } from "../../ui/components";
import { evidenceChip } from "../../ui/evidence";
import { parseRange, rangeTabs, summaryProblem } from "../../ui/operational";
import { describedErrorBlock, emptyBlock, loadingBlock } from "../../ui/states";
import { defaultView, filterOptions, isFiltered, latestReported, matches, queryFromView, sortItems, viewFromQuery, type CatalogView, type FilterOption, type SortKey } from "./catalog-model";
import { isAbort, releaseHash, serviceHash, type ServicesContext } from "./shared";

/**
 * The service catalog, from GET /v1/service-summaries: every service the signed-in user may view with its owner, its
 * environments and destinations, the latest registered release, the latest reported deployment and windowed counts.
 *
 * The server pages by service ID and cannot filter by team, project, environment or reporting. So the page reads every
 * page first, and only then filters and sorts, which makes a filtered list complete. If the read is cut short the page
 * says so on the list instead of presenting a partial list as the whole.
 */
export function renderServiceList(root: HTMLElement, context: ServicesContext, query: URLSearchParams): () => void {
  const controller = new AbortController();
  let disposed = false;
  const range = parseRange(query.get("range"));
  let view = viewFromQuery(query);

  async function load(): Promise<void> {
    mount(root, loadingBlock("Loading services…"));
    try {
      const result = await listAllServiceSummaries(range, controller.signal);
      if (disposed) return;
      if (result.items.length === 0) {
        mount(root, registerAction(context), emptyServices(context));
        return;
      }
      mount(root, registerAction(context), catalog(result.items, result.complete, range, view, context, (next) => (view = next)));
    } catch (error) {
      if (disposed || isAbort(error)) return;
      mount(root, describedErrorBlock(summaryProblem(error, "Service summaries"), () => void load()));
    }
  }
  void load();
  return () => {
    disposed = true;
    controller.abort();
  };
}

/** The one administrator action on the catalog. Members never see it, and the server refuses it for them anyway. */
function registerAction(context: ServicesContext): HTMLElement | null {
  return context.role === "admin" ? h("p", { class: "page-actions" }, h("a", { class: "button button-primary", attrs: { href: "#/services/new" }, text: "Register a service" }), h("a", { class: "button button-secondary", attrs: { href: "#/onboarding" }, text: "Onboard a service into observed mode" })) : null;
}

function emptyServices(context: ServicesContext): HTMLElement {
  if (context.role === "admin") {
    return emptyBlock("No services are registered yet", h("span", null, "Register a service with the button above. Services appear here once they exist."));
  }
  return emptyBlock("No services are visible to you", "You can see services that belong to your teams. Ask a team owner or an organization administrator if you expect to see one.");
}

function select(id: string, label: string, options: readonly FilterOption[], value: string, allLabel: string, onChange: (value: string) => void): HTMLElement {
  const control = h("select", { attrs: { id, name: id } }, h("option", { attrs: { value: "" }, text: allLabel }), ...options.map((o) => h("option", { attrs: { value: o.value }, text: o.label })));
  control.value = options.some((o) => o.value === value) ? value : "";
  control.addEventListener("change", () => onChange(control.value));
  return h("div", { class: "field" }, h("label", { attrs: { for: id }, text: label }), control);
}

function catalog(items: readonly ServiceOperationalSummary[], complete: boolean, range: SummaryRange, initial: CatalogView, context: ServicesContext, remember: (view: CatalogView) => void): HTMLElement {
  const { directory } = context;
  const options = filterOptions(items, directory);
  let view = { ...initial };
  const count = h("p", { class: "muted-text list-count", attrs: { role: "status", "aria-live": "polite" } });
  const tbody = h("tbody");
  const headers = new Map<SortKey, HTMLButtonElement>();

  const apply = (): void => {
    remember(view);
    const shown = sortItems(items.filter((item) => matches(item, view, directory)), view, directory);
    tbody.replaceChildren(...shown.map((item) => row(item, context)));
    if (shown.length === 0) tbody.append(h("tr", { class: "empty-row" }, h("td", { attrs: { colspan: "6" } }, h("span", { class: "muted-text", text: "No services match these filters." }))));
    count.textContent = isFiltered(view) ? `${shown.length} of ${items.length} service${items.length === 1 ? "" : "s"}${complete ? "" : " loaded"}` : `${items.length} service${items.length === 1 ? "" : "s"}${complete ? "" : " loaded"}`;
    for (const [key, button] of headers) {
      button.setAttribute("aria-pressed", String(view.sort === key));
      button.dataset.dir = view.sort === key ? view.dir : "";
      button.closest("th")?.setAttribute("aria-sort", view.sort === key ? (view.dir === "asc" ? "ascending" : "descending") : "none");
    }
    clear.hidden = !isFiltered(view);
    replaceHash(buildHash(["services"], { ...queryFromView(view), range: range === "7d" ? undefined : range }));
  };
  const set = (patch: Partial<CatalogView>): void => {
    view = { ...view, ...patch };
    apply();
  };

  const search = h("input", { attrs: { id: "services-page-search", type: "search", name: "q", autocomplete: "off", maxlength: "80", placeholder: "Name, slug or team" } });
  search.value = view.q;
  search.addEventListener("input", () => set({ q: search.value.trim() }));
  const reporting = select("services-filter-reporting", "Reporting", [{ value: "reported", label: "Has reported" }, { value: "never", label: "Never reported" }], view.reporting === "all" ? "" : view.reporting, "All services", (v) => set({ reporting: v === "never" || v === "reported" ? v : "all" }));
  const clear = h("button", { class: "button button-secondary", attrs: { type: "button" }, text: "Clear filters" });
  clear.addEventListener("click", () => {
    view = { ...defaultView, sort: view.sort, dir: view.dir };
    search.value = "";
    for (const el of toolbar.querySelectorAll("select")) el.value = "";
    apply();
  });
  const toolbar = h(
    "div",
    { class: "catalog-toolbar" },
    h("div", { class: "field field-search" }, h("label", { text: "Find a service", attrs: { for: "services-page-search" } }), search),
    select("services-filter-team", "Team", options.teams, view.team, "All teams", (v) => set({ team: v })),
    select("services-filter-project", "Project", options.projects, view.project, "All projects", (v) => set({ project: v })),
    select("services-filter-environment", "Environment", options.environments, view.environment, "All environments", (v) => set({ environment: v })),
    reporting,
    clear,
    rangeTabs(range, (r) => buildHash(["services"], { ...queryFromView(view), range: r === "7d" ? undefined : r })),
  );

  const sortable = (key: SortKey, label: string): HTMLElement => {
    const button = h("button", { class: "sort-button", attrs: { type: "button", "aria-pressed": "false" }, text: label });
    button.addEventListener("click", () => set(view.sort === key ? { dir: view.dir === "asc" ? "desc" : "asc" } : { sort: key, dir: key === "received" || key === "failed" ? "desc" : "asc" }));
    headers.set(key, button);
    return h("th", { attrs: { scope: "col", "aria-sort": "none" } }, button);
  };
  const plain = (label: string): HTMLElement => h("th", { text: label, attrs: { scope: "col" } });

  const table = h(
    "table",
    { class: "data-table services-table" },
    h("caption", { class: "visually-hidden", text: "Services you can view" }),
    h("thead", null, h("tr", null, sortable("name", "Service"), sortable("team", "Owner"), plain("Environments"), plain("Latest release"), sortable("received", "Latest report"), sortable("failed", `Reports (${range})`))),
    tbody,
  );
  apply();

  return h(
    "div",
    null,
    toolbar,
    count,
    complete ? null : h("div", { class: "status-line status-warning", attrs: { role: "status" }, text: `Only the first ${items.length} services could be loaded. Filters and sorting apply to those, not to the whole catalog.` }),
    h("div", { class: "results-host" }, table),
    h("p", { class: "field-hint" }, evidenceChip("registered"), " is what an administrator or a pipeline recorded. ", evidenceChip("reported"), " is what a CI/CD system said happened: Launchpad did not run it and has not verified it. Neither says what is running now."),
    context.role === "member" ? h("p", { class: "field-hint", text: "Project names are visible to administrators, and team names to the teams you belong to; this view shows IDs where a name is not available to you." }) : null,
  );
}

function cell(label: string, ...children: (Node | string | null)[]): HTMLElement {
  return h("td", { attrs: { "data-label": label } }, ...children);
}

function row(item: ServiceOperationalSummary, context: ServicesContext): HTMLElement {
  const { directory } = context;
  const { service } = item;
  const teamKnown = directory.hasTeamName(service.owningTeamId);
  const latest = latestReported(item);
  const envNameOf = (id: string): string => item.environments.find((e) => e.id === id)?.name ?? id;

  const environments = item.environments.length === 0
    ? h("span", { class: "muted-text", text: "None attached" })
    : h("ul", { class: "plain-list env-lines" }, ...item.environments.map((env) => h("li", null, h("span", { text: env.name }), env.destination ? h("span", { class: "muted-text", text: ` · ${env.destination.type}${env.destination.enabled ? "" : " (disabled)"}` }) : h("span", { class: "muted-text", text: " · no destination" }))));

  const release = item.latestRegisteredRelease
    ? h("span", { class: "summary-cell" }, h("a", { class: "row-link", attrs: { href: releaseHash(service.id, item.latestRegisteredRelease.id), title: item.latestRegisteredRelease.id }, text: shortRunId(item.latestRegisteredRelease.id) }), time(item.latestRegisteredRelease.createdAt, { compact: true }))
    : h("span", { class: "muted-text", text: "None registered" });

  const reported = latest
    ? h("span", { class: "summary-cell" }, h("a", { class: "row-link", attrs: { href: buildHash(["deployments", latest.id]), "aria-label": `Open the latest reported deployment of ${service.name}` } }, statePill(latest.state, latest.stale)), h("span", { class: "muted-text" }, `${envNameOf(latest.environmentId)} · `, time(latest.firstReceivedAt, { compact: true })))
    : item.neverReported
      ? h("span", { class: "chip chip-stale", text: "Never reported", attrs: { title: "Launchpad has never received a deployment report for this service." } })
      : h("span", { class: "muted-text", text: "No latest report" });

  const o = item.observations;
  const counts = o.total === 0
    ? h("span", { class: "muted-text", text: item.neverReported ? "—" : "None in this window" })
    : h("span", { class: "summary-cell" }, h("span", { text: `${o.total} report${o.total === 1 ? "" : "s"}` }), h("span", { class: "mini-counts muted-text", text: [o.failed ? `${o.failed} failed` : "", o.rolledBack ? `${o.rolledBack} rolled back` : "", o.disputed ? `${o.disputed} disputed` : "", o.stale ? `${o.stale} stale` : ""].filter(Boolean).join(" · ") || `${o.succeeded} reported succeeded` }));

  return h(
    "tr",
    { class: "service-row", attrs: { "data-service-id": service.id } },
    h("th", { attrs: { scope: "row" } }, h("a", { class: "row-link", attrs: { href: serviceHash(service.id) }, text: service.name }), h("div", { class: "muted-text", text: service.slug })),
    cell("Owner", h("span", { text: directory.teamName(service.owningTeamId), attrs: { title: teamKnown ? service.owningTeamId : "Team names are shown for teams you belong to; showing the ID" } }), h("div", { class: "muted-text", text: service.projectId ? directory.projectName(service.projectId) : "No project" })),
    cell("Environments", environments),
    cell("Latest registered release", release),
    cell("Latest reported deployment", reported),
    cell("Reports", counts),
  );
}
