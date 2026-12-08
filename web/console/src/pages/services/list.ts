import type { ServiceOperationalSummary, SummaryRange } from "../../api/contract";
import { listServiceSummaryPage, serviceSummaryPageSize } from "../../api/data";
import { ApiError } from "../../api/errors";
import { h, mount } from "../../lib/dom";
import { shortRunId } from "../../lib/format";
import { buildHash, pushHash, replaceHash } from "../../lib/router";
import { statePill, time } from "../../ui/components";
import { evidenceChip } from "../../ui/evidence";
import { parseRange, rangeTabs, summaryProblem } from "../../ui/operational";
import { describedErrorBlock, emptyBlock, errorBlock, loadingBlock } from "../../ui/states";
import { defaultView, firstDirection, isFiltered, latestReported, queryFromView, serverQuery, viewFromQuery, type CatalogView, type FilterOption, type SortKey } from "./catalog-model";
import { isAbort, releaseHash, serviceHash, type ServicesContext } from "./shared";

/**
 * The service catalog, from GET /v1/service-summaries. The server filters (search, team, project, environment, reporting),
 * orders, pages and counts: this page asks for one bounded page at a time, shows the server's exact total, and follows the
 * opaque cursor it is given without reading it. Changing a filter, the sort or the range always starts again from the
 * first page, because a cursor is only valid for the query that produced it.
 */
export function renderServiceList(root: HTMLElement, context: ServicesContext, query: URLSearchParams): () => void {
  const controller = new AbortController();
  let disposed = false;
  let range = parseRange(query.get("range"));
  let view = viewFromQuery(query);
  let abort = new AbortController();
  let generation = 0;
  let rows: ServiceOperationalSummary[] = [];
  let total: number | null = null;
  let nextAfter: string | null = null;
  let everLoaded = false;

  const { directory } = context;
  const count = h("p", { class: "muted-text list-count", attrs: { role: "status", "aria-live": "polite" } });
  const tbody = h("tbody");
  const footer = h("div", { class: "list-footer" });
  const headers = new Map<SortKey, HTMLButtonElement>();
  const body = h("div", { class: "catalog-body" });
  const host = h("div", { class: "results-host" });
  const emptyHost = h("div");
  const errorHost = h("div");

  // ---- the address ------------------------------------------------------------------------------------------------

  const hash = (): string => buildHash(["services"], queryFromView(view, range));
  /** Typing replaces the entry (one per search, not one per letter); a deliberate choice adds one, so Back undoes it. */
  const commit = (kind: "push" | "replace"): void => (kind === "push" ? pushHash(hash()) : replaceHash(hash()));

  // ---- loading ---------------------------------------------------------------------------------------------------

  async function load(more: boolean): Promise<void> {
    if (!more) {
      generation += 1;
      abort.abort();
      rows = [];
      total = null;
      nextAfter = null;
    }
    if (!more) abort = new AbortController();
    const signal = abort.signal;
    const ours = generation;
    body.setAttribute("aria-busy", "true");
    errorHost.replaceChildren();
    if (!everLoaded) {
      toolbar.hidden = false;
      host.hidden = false;
      count.hidden = false;
    }
    if (!more) paint();
    footer.replaceChildren(loadingBlock(more ? "Loading more services…" : "Loading services…"));
    try {
      const page = await listServiceSummaryPage(serverQuery(view, range), more ? nextAfter : null, signal);
      if (disposed || ours !== generation) return;
      const before = rows.length;
      rows = more ? [...rows, ...page.items] : page.items;
      total = page.total;
      nextAfter = page.nextAfter;
      everLoaded = true;
      paint();
      // After "Show more" the pressed button is replaced: hand focus to the first new row so a keyboard user continues from there.
      if (more) tbody.querySelectorAll<HTMLElement>("tr.service-row")[before]?.querySelector<HTMLElement>("a")?.focus();
    } catch (error) {
      if (disposed || ours !== generation || isAbort(error)) return;
      if (!everLoaded && !more) {
        // Nothing has ever loaded: show the failure where the list would be, with a retry that starts the read again.
        toolbar.hidden = true;
        host.hidden = true;
        count.hidden = true;
        footer.replaceChildren();
        mount(errorHost, describedErrorBlock(summaryProblem(error, "Service summaries"), () => void load(false)));
        return;
      }
      paint();
      // Whatever was loaded stays; the failure sits where the next page would have been.
      const stale = error instanceof ApiError && error.status === 400;
      footer.replaceChildren(
        stale
          ? h("div", { class: "status-line status-warning", attrs: { role: "alert" } }, "The catalog changed since this list was loaded, so the next page can no longer be found. ", h("button", { class: "button button-secondary", attrs: { type: "button" }, text: "Reload the list", on: { click: () => void load(false) } }))
          : errorBlock(error, () => void load(more)),
      );
    } finally {
      if (!disposed && ours === generation) body.removeAttribute("aria-busy");
    }
  }

  // ---- drawing ---------------------------------------------------------------------------------------------------

  function paint(): void {
    const shown = rows.map((item) => row(item, context));
    tbody.replaceChildren(...shown);
    if (rows.length === 0 && nextAfter === null && total !== null) {
      tbody.append(h("tr", { class: "empty-row" }, h("td", { attrs: { colspan: "6" } }, h("span", { class: "muted-text", text: isFiltered(view) ? "No services match these filters." : "No services." }))));
    }
    const noun = (n: number): string => `service${n === 1 ? "" : "s"}`;
    if (total === null) count.textContent = rows.length ? `${rows.length} ${noun(rows.length)} loaded` : "";
    else if (isFiltered(view)) count.textContent = `${total} matching ${noun(total)}${rows.length < total ? `, showing ${rows.length}` : ""}`;
    else count.textContent = rows.length < total ? `Showing ${rows.length} of ${total} services` : `${total} ${noun(total)}`;
    for (const [key, button] of headers) {
      const active = view.sort === key;
      button.setAttribute("aria-pressed", String(active));
      button.dataset.dir = active ? view.dir : "";
      button.closest("th")?.setAttribute("aria-sort", active ? (view.dir === "asc" ? "ascending" : "descending") : "none");
    }
    clear.hidden = !isFiltered(view);
    // A catalog with no services at all is not a filtered-to-nothing list: say so, and drop the controls that need rows.
    const noServices = total === 0 && !isFiltered(view);
    toolbar.hidden = noServices;
    host.hidden = noServices;
    count.hidden = noServices;
    emptyHost.replaceChildren(...(noServices ? [emptyServices(context)] : []));
    footer.replaceChildren();
    if (nextAfter !== null) {
      footer.append(h("button", { class: "button button-secondary", attrs: { type: "button" }, text: "Show more services", on: { click: () => void load(true) } }));
      footer.append(h("span", { class: "muted-text", text: ` ${serviceSummaryPageSize} at a time` }));
    }
  }

  // ---- controls ------------------------------------------------------------------------------------------------------

  const change = (patch: Partial<CatalogView>, kind: "push" | "replace" = "push"): void => {
    view = { ...view, ...patch };
    commit(kind);
    void load(false);
  };

  const options = (list: readonly FilterOption[], current: string): FilterOption[] => (current && !list.some((o) => o.value === current) ? [...list, { value: current, label: `${current} (from the address)` }] : [...list]);
  const select = (id: string, label: string, list: readonly FilterOption[], current: string, all: string, apply: (value: string) => void): HTMLElement => {
    const control = h("select", { attrs: { id, name: id } }, h("option", { attrs: { value: "" }, text: all }), ...options(list, current).map((o) => h("option", { attrs: { value: o.value }, text: o.label })));
    control.value = current;
    control.addEventListener("change", () => apply(control.value));
    return h("div", { class: "field" }, h("label", { attrs: { for: id }, text: label }), control);
  };

  const search = h("input", { attrs: { id: "services-page-search", type: "search", name: "q", autocomplete: "off", maxlength: "80", placeholder: "Name or slug" } });
  search.value = view.q;
  let timer: ReturnType<typeof setTimeout> | null = null;
  search.addEventListener("input", () => {
    if (timer) clearTimeout(timer);
    // One request after the person stops typing, not one per letter; each search replaces the previous address entry.
    timer = setTimeout(() => change({ q: search.value.trim() }, "replace"), 300);
  });
  search.addEventListener("keydown", (event) => {
    if (event.key === "Enter") {
      if (timer) clearTimeout(timer);
      change({ q: search.value.trim() }, "replace");
    }
  });

  const teams: FilterOption[] = directory.teamList().map((t) => ({ value: t.id, label: t.name }));
  const projects: FilterOption[] = [...directory.projectList().map((p) => ({ value: p.id, label: p.name })), { value: "none", label: "No project" }];
  const environments: FilterOption[] = directory.environmentList().map((e) => ({ value: e.id, label: e.name }));
  if (environments.length === 0) for (const id of directory.visibleEnvironmentIds()) environments.push({ value: id, label: id });

  const clear = h("button", { class: "button button-secondary", attrs: { type: "button" }, text: "Clear filters" });
  clear.addEventListener("click", () => {
    search.value = "";
    view = { ...defaultView, sort: view.sort, dir: view.dir };
    for (const el of toolbar.querySelectorAll("select")) el.value = "";
    commit("push");
    void load(false);
  });

  const toolbar = h(
    "div",
    { class: "catalog-toolbar" },
    h("div", { class: "field field-search" }, h("label", { text: "Find a service", attrs: { for: "services-page-search" } }), search),
    select("services-filter-team", "Team", teams, view.team, "All teams", (v) => change({ team: v })),
    select("services-filter-project", "Project", projects, view.project, "All projects", (v) => change({ project: v })),
    select("services-filter-environment", "Environment", environments, view.environment, "All environments", (v) => change({ environment: v })),
    select("services-filter-reporting", "Reporting", [{ value: "ever", label: "Has reported" }, { value: "never", label: "Never reported" }], view.reporting === "all" ? "" : view.reporting, "All services", (v) => change({ reporting: v === "ever" || v === "never" ? v : "all" })),
    clear,
    rangeTabs(range, (r) => buildHash(["services"], { ...queryFromView(view, r) }), (r: SummaryRange) => {
      range = r;
      for (const tab of toolbar.querySelectorAll(".range-tab")) tab.classList.toggle("is-current", tab.textContent === (r === "24h" ? "Last 24 hours" : r === "7d" ? "Last 7 days" : "Last 30 days"));
      commit("push");
      void load(false);
    }),
  );

  const sortable = (key: SortKey, label: string): HTMLElement => {
    const button = h("button", { class: "sort-button", attrs: { type: "button", "aria-pressed": "false" }, text: label });
    button.addEventListener("click", () => change(view.sort === key ? { dir: view.dir === "asc" ? "desc" : "asc" } : { sort: key, dir: firstDirection(key) }));
    headers.set(key, button);
    return h("th", { attrs: { scope: "col", "aria-sort": "none" } }, button);
  };
  const plain = (label: string): HTMLElement => h("th", { text: label, attrs: { scope: "col" } });
  const table = h(
    "table",
    { class: "data-table services-table" },
    h("caption", { class: "visually-hidden", text: "Services you can view" }),
    h("thead", null, h("tr", null, sortable("name", "Service"), sortable("owner", "Owner"), plain("Environments"), plain("Latest release"), sortable("last_received", "Latest report"), sortable("failed", "Reports in the range"))),
    tbody,
  );
  host.append(table);
  mount(
    body,
    toolbar,
    count,
    errorHost,
    emptyHost,
    host,
    footer,
    h("p", { class: "field-hint" }, evidenceChip("registered"), " is what an administrator or a pipeline recorded. ", evidenceChip("reported"), " is what a CI/CD system said happened: Launchpad did not run it and has not verified it. Neither says what is running now."),
    context.role === "member" ? h("p", { class: "field-hint", text: "Project names are visible to administrators, and team names to the teams you belong to; this view shows IDs where a name is not available to you." }) : null,
  );

  mount(root, registerAction(context), body);
  void load(false);

  return () => {
    disposed = true;
    if (timer) clearTimeout(timer);
    abort.abort();
    controller.abort();
  };
}

/** The one administrator action on the catalog. Members never see it, and the server refuses it for them anyway. */
function registerAction(context: ServicesContext): HTMLElement | null {
  return context.role === "admin" ? h("p", { class: "page-actions" }, h("a", { class: "button button-primary", attrs: { href: "#/services/new" }, text: "Register a service" }), h("a", { class: "button button-secondary", attrs: { href: "#/onboarding" }, text: "Onboard a service into observed mode" })) : null;
}

export function emptyServices(context: ServicesContext): HTMLElement {
  if (context.role === "admin") return emptyBlock("No services are registered yet", "Register a service with the button above. Services appear here once they exist.");
  return emptyBlock("No services are visible to you", "You can see services that belong to your teams. Ask a team owner or an organization administrator if you expect to see one.");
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

  const environments =
    item.environments.length === 0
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
  const counts =
    o.total === 0
      ? h("span", { class: "muted-text", text: item.neverReported ? "—" : "None in this range" })
      : h("span", { class: "summary-cell" }, h("span", { text: `${o.total} report${o.total === 1 ? "" : "s"}` }), h("span", { class: "mini-counts muted-text", text: [o.failed ? `${o.failed} failed` : "", o.rolledBack ? `${o.rolledBack} rolled back` : "", o.disputed ? `${o.disputed} disputed` : "", o.stale ? `${o.stale} stale` : ""].filter(Boolean).join(" · ") || `${o.succeeded} reported succeeded` }));

  return h(
    "tr",
    { class: "service-row", attrs: { "data-service-id": service.id } },
    h("th", { attrs: { scope: "row" } }, h("a", { class: "row-link", attrs: { href: serviceHash(service.id) }, text: service.name }), h("div", { class: "muted-text", text: service.slug })),
    cell("Owner", h("span", { text: directory.teamName(service.owningTeamId), attrs: { title: teamKnown ? service.owningTeamId : "Team names are shown for teams you belong to; showing the ID" } }), h("div", { class: "muted-text", text: service.projectId ? directory.projectName(service.projectId) : "No project" })),
    cell("Environments", environments),
    cell("Latest release", release),
    cell("Latest report", reported),
    cell("Reports", counts),
  );
}
