import { listObservations, type ObservationFilters } from "../../api/data";
import type { ObservationRun, Page } from "../../api/contract";
import type { Directory } from "../../api/directory";
import { describeError } from "../../api/errors";
import { h, mount } from "../../lib/dom";
import { localInputToUtc } from "../../lib/format";
import { buildHash } from "../../lib/router";
import { releaseHash, serviceHash } from "../services/shared";
import { destinationSummary, flagPills, observationStates, releaseClaimSummary, stateLabel, statePill, time } from "../../ui/components";
import { emptyBlock, errorBlock, loadingBlock } from "../../ui/states";
import { filtersFromQuery, hasFilters, queryFromFilters, utcToLocalInput } from "./filters";
import { matchLabel } from "./labels";

export interface ListContext {
  directory: Directory;
  role: "admin" | "member";
  /** Called to change the address; the router re-renders. */
  navigate: (hash: string) => void;
}

const reporterGuide = "docs/first-installation.md";

/**
 * Deployment history: what external pipelines reported. It states plainly that
 * Launchpad neither ran nor approved these deployments.
 */
export function renderDeploymentList(root: HTMLElement, context: ListContext, query: URLSearchParams): () => void {
  const filters = filtersFromQuery(query);
  let controller = new AbortController();
  let disposed = false;

  const resultsHost = h("div", { class: "results-host" });
  mount(
    root,
    h(
      "div",
      { class: "observed-banner", attrs: { role: "note" } },
      h("strong", { text: "Observed, not executed." }),
      h("span", { text: " These deployments were run by your CI/CD systems and reported to Launchpad. Launchpad did not execute or approve them, and the outcomes below are claims it has not independently verified." }),
    ),
    filterForm(context, filters),
    resultsHost,
  );

  const rows: ObservationRun[] = [];
  let tbody: HTMLTableSectionElement | null = null;
  let footer: HTMLElement | null = null;

  function appendRows(items: readonly ObservationRun[]): void {
    for (const run of items) {
      rows.push(run);
      tbody?.append(rowFor(run, context));
    }
  }

  function renderFooter(page: Page<ObservationRun>): void {
    footer?.replaceChildren();
    if (!footer) return;
    footer.append(h("span", { class: "muted-text", text: `${rows.length} deployment${rows.length === 1 ? "" : "s"} shown${page.nextAfter ? ", newest first" : ""}` }));
    if (page.nextAfter) {
      const cursor = page.nextAfter;
      const button = h("button", { class: "button button-secondary", attrs: { type: "button" }, text: "Load more" });
      button.addEventListener("click", () => void loadMore(cursor, button));
      footer.append(button);
    }
  }

  async function loadMore(cursor: string, button: HTMLButtonElement): Promise<void> {
    button.disabled = true;
    button.textContent = "Loading…";
    try {
      const page = await listObservations(filters, cursor, controller.signal);
      if (disposed) return;
      appendRows(page.items);
      renderFooter(page);
    } catch (error) {
      if (disposed || isAbort(error)) return;
      button.disabled = false;
      button.textContent = "Load more";
      footer?.append(h("span", { class: "inline-error", text: describeError(error).title, attrs: { role: "alert" } }));
    }
  }

  async function loadFirst(): Promise<void> {
    controller.abort();
    controller = new AbortController();
    rows.length = 0;
    mount(resultsHost, loadingBlock("Loading deployments…"));
    try {
      const page = await listObservations(filters, null, controller.signal);
      if (disposed) return;
      if (page.items.length === 0) {
        mount(resultsHost, hasFilters(filters) ? emptyBlock("No deployments match these filters", "Widen or clear the filters to see more.") : emptyBlockNoReports());
        return;
      }
      tbody = h("tbody");
      footer = h("div", { class: "list-footer" });
      mount(resultsHost, h("div", { class: "table-wrap" }, resultsTable(tbody)), footer);
      appendRows(page.items);
      renderFooter(page);
    } catch (error) {
      if (disposed || isAbort(error)) return;
      mount(resultsHost, errorBlock(error, () => void loadFirst()));
    }
  }

  void loadFirst();
  return () => {
    disposed = true;
    controller.abort();
  };
}

function isAbort(error: unknown): boolean {
  return error instanceof DOMException && error.name === "AbortError";
}

function emptyBlockNoReports(): HTMLElement {
  return emptyBlock(
    "No deployments have been reported yet",
    h("span", null, "Launchpad records what your CI/CD systems report. Create a machine identity, grant it the ", h("code", { text: "deployment.observation.report" }), " capability for a service and environment, and add the reporting step to your pipeline. See ", h("code", { text: reporterGuide }), "."),
  );
}

function resultsTable(tbody: HTMLTableSectionElement): HTMLElement {
  const columns = ["Reported outcome", "Service", "Environment", "Release (as reported)", "Destination (as reported)", "Reported by", "Flags", "First received"];
  return h(
    "table",
    { class: "data-table observations-table" },
    h("caption", { class: "visually-hidden", text: "Deployments reported by external systems, newest first" }),
    h("thead", null, h("tr", null, ...columns.map((column) => h("th", { text: column, attrs: { scope: "col" } })))),
    tbody,
  );
}

function rowFor(run: ObservationRun, context: ListContext): HTMLElement {
  const { directory } = context;
  const environmentId = run.derived.environmentId;
  const environmentCell = h("td", null, h("span", { text: directory.environmentName(environmentId), attrs: { title: directory.hasEnvironmentName(environmentId) ? environmentId : "Environment names are visible to administrators; showing the ID" } }));
  const attempt = run.reported.run.attempt && run.reported.run.attempt > 1 ? ` · attempt ${run.reported.run.attempt}` : "";
  return h(
    "tr",
    { class: "observation-row" },
    h("td", null, h("a", { class: "row-link", attrs: { href: buildHash(["deployments", run.id]), "aria-label": `Open deployment ${run.id}` } }, statePill(run.derived.state, run.derived.stale)), run.reported.kind === "rollback" ? h("span", { class: "kind-tag", text: "rollback" }) : null),
    h("td", null, directory.service(run.derived.serviceId) ? h("a", { attrs: { href: serviceHash(run.derived.serviceId) }, text: directory.serviceName(run.derived.serviceId) }) : directory.serviceName(run.derived.serviceId)),
    environmentCell,
    h("td", null, releaseClaimSummary(run.reported.release), h("span", { class: `match match-${safeToken(run.derived.release.match)}`, text: matchLabel(run.derived.release.match) })),
    h("td", null, destinationSummary(run.reported.destination)),
    h("td", null, h("span", { text: `${run.identity.source.system}` }), h("span", { class: "muted-text", text: ` · run ${run.reported.run.id}${attempt}` })),
    h("td", null, run.derived.flags.length ? flagPills(run.derived.flags, 2) : h("span", { class: "muted-text", text: "None" })),
    h("td", null, time(run.derived.firstReceivedAt, { relative: true })),
  );
}

function safeToken(value: string): string {
  return /^[a-z_]{1,32}$/.test(value) ? value : "unknown";
}

function filterForm(context: ListContext, filters: ObservationFilters): HTMLFormElement {
  const { directory } = context;
  const serviceOptions: [string, string][] = [["", "All services"], ...directory.serviceList().map((s): [string, string] => [s.id, s.name])];
  const environmentOptions: [string, string][] = [["", "All environments"]];
  if (directory.environmentNamesAvailable) for (const e of directory.environmentList()) environmentOptions.push([e.id, e.name]);
  else for (const id of directory.visibleEnvironmentIds()) environmentOptions.push([id, id]);

  const fields = {
    service_id: select("Service", "service_id", serviceOptions, filters.service_id),
    environment_id: select("Environment", "environment_id", environmentOptions, filters.environment_id, directory.environmentNamesAvailable ? undefined : "Environment names are visible to administrators; IDs are shown."),
    state: select("Reported outcome", "state", [["", "Any outcome"], ...observationStates.map((s): [string, string] => [s, stateLabel(s)])], filters.state),
    kind: select("Kind", "kind", [["", "Deploy or rollback"], ["deploy", "Deploy"], ["rollback", "Rollback"]], filters.kind),
    stale: select("Staleness", "stale", [["", "Any"], ["true", "Stale only"], ["false", "Not stale"]], filters.stale),
    source_system: textField("Reporting system", "source_system", filters.source_system, "e.g. github-actions"),
    since: dateField("Received since", "since", filters.since),
  };

  const form = h(
    "form",
    { class: "filter-form", attrs: { "aria-label": "Filter deployments" } },
    filters.release_id ? releaseFilterNote(filters) : null,
    h("div", { class: "filter-grid" }, ...Object.values(fields).map((f) => f.wrapper)),
    h("div", { class: "form-actions" }, h("button", { class: "button button-primary", attrs: { type: "submit" }, text: "Apply filters" }), h("button", { class: "button button-quiet", attrs: { type: "button" }, text: "Clear", on: { click: () => context.navigate(buildHash(["deployments"])) } })),
  );
  form.addEventListener("submit", (event) => {
    event.preventDefault();
    // The release filter has no field of its own; it is kept until removed with its own link.
    const next: ObservationFilters = filters.release_id ? { release_id: filters.release_id } : {};
    for (const [key, field] of Object.entries(fields)) {
      const raw = field.control.value.trim();
      const value = key === "since" ? localInputToUtc(raw) : raw;
      if (value) (next as Record<string, string>)[key] = value;
    }
    context.navigate(buildHash(["deployments"], queryFromFilters(next)));
  });
  return form;
}

function releaseFilterNote(filters: ObservationFilters): HTMLElement {
  const releaseId = filters.release_id ?? "";
  const { release_id: _removed, ...rest } = filters;
  const link = filters.service_id ? h("a", { attrs: { href: releaseHash(filters.service_id, releaseId) }, text: releaseId }) : h("code", { text: releaseId });
  return h(
    "p",
    { class: "filter-note", attrs: { role: "note" } },
    "Showing deployments Launchpad matched to registered release ",
    link,
    ". ",
    h("a", { attrs: { href: buildHash(["deployments"], queryFromFilters(rest)) }, text: "Remove this filter" }),
  );
}

interface Field {
  wrapper: HTMLElement;
  control: HTMLSelectElement | HTMLInputElement;
}

let fieldCounter = 0;
function fieldId(name: string): string {
  return `filter-${name}-${(fieldCounter += 1)}`;
}

function select(label: string, name: string, options: readonly (readonly [string, string])[], current: string | undefined, hint?: string): Field {
  const id = fieldId(name);
  const control = h("select", { attrs: { id, name } }, ...options.map(([value, text]) => h("option", { text, attrs: { value } })));
  // A value that is not among the options (a link from elsewhere) is kept visible rather than silently dropped.
  if (current && !options.some(([value]) => value === current)) control.append(h("option", { text: current, attrs: { value: current } }));
  control.value = current ?? "";
  return { wrapper: h("div", { class: "field" }, h("label", { text: label, attrs: { for: id } }), control, hint ? h("small", { class: "field-hint", text: hint }) : null), control };
}

function textField(label: string, name: string, current: string | undefined, placeholder: string): Field {
  const id = fieldId(name);
  const control = h("input", { attrs: { id, name, type: "text", maxlength: "40", autocomplete: "off", placeholder } });
  control.value = current ?? "";
  return { wrapper: h("div", { class: "field" }, h("label", { text: label, attrs: { for: id } }), control), control };
}

function dateField(label: string, name: string, current: string | undefined): Field {
  const id = fieldId(name);
  const control = h("input", { attrs: { id, name, type: "datetime-local" } });
  control.value = utcToLocalInput(current);
  return { wrapper: h("div", { class: "field" }, h("label", { text: label, attrs: { for: id } }), control), control };
}
