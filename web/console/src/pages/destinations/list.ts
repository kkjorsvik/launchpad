import type { DestinationBinding } from "../../api/contract";
import { listDestinationBindingsPage, type BindingFilters } from "../../api/data";
import { h, mount } from "../../lib/dom";
import { buildHash, replaceHash } from "../../lib/router";
import { time } from "../../ui/components";
import { flashBanner } from "../../ui/flash";
import { selectField } from "../../ui/forms";
import { emptyBlock, errorBlock, loadingBlock } from "../../ui/states";
import { isAbort, section } from "../services/shared";
import { destinationHash, environmentLabel, locatorText, pageIntro, registeredBanner, statePill, type PlatformContext } from "../platform/shared";

/**
 * Registered destination inventory (administrators), a page at a time from the
 * server. Filters (service, environment, state) are applied by the server, so
 * they cover every destination, not just the ones loaded so far. The server
 * returns disabled destinations too. "Environments without a destination" is not
 * computed here: with pages, that would be a guess. Each service's own page, and
 * the onboarding workflow, show it from the service-scoped read.
 */
export function renderDestinationList(root: HTMLElement, context: PlatformContext, query: URLSearchParams): () => void {
  const { directory } = context;
  const initial: Record<string, string | undefined> = {};
  for (const key of ["service_id", "environment_id"] as const) initial[key] = query.get(key) || undefined;
  const enabledParam = query.get("enabled");
  if (enabledParam === "true" || enabledParam === "false") initial.enabled = enabledParam;

  const service = selectField({ name: "service_id", label: "Service", options: [["", "All services"], ...directory.serviceList().map((s): [string, string] => [s.id, s.name])], value: initial.service_id ?? "" });
  const environment = selectField({ name: "environment_id", label: "Environment", options: [["", "All environments"], ...directory.environmentList().map((e): [string, string] => [e.id, e.name])], value: initial.environment_id ?? "" });
  const state = selectField({ name: "enabled", label: "State", options: [["", "Enabled and disabled"], ["true", "Enabled"], ["false", "Disabled"]], value: initial.enabled ?? "" });
  const listHost = h("div", { class: "section-host" });
  let current = new AbortController();

  const show = (active: Record<string, string | undefined>): void => {
    // A cursor belongs to one filter, so any change starts again from the first page.
    current.abort();
    current = new AbortController();
    const filters: BindingFilters = {};
    if (active.service_id) filters.service_id = active.service_id;
    if (active.environment_id) filters.environment_id = active.environment_id;
    if (active.enabled === "true" || active.enabled === "false") filters.enabled = active.enabled;
    listHost.replaceChildren(destinationPages(filters, context, current.signal));
  };
  const apply = (): void => {
    const next: Record<string, string | undefined> = {};
    if (service.control.value) next.service_id = service.control.value;
    if (environment.control.value) next.environment_id = environment.control.value;
    if (state.control.value) next.enabled = state.control.value;
    replaceHash(buildHash(["destinations"], next));
    show(next);
  };
  for (const field of [service, environment, state]) field.control.addEventListener("change", apply);

  mount(
    root,
    flashBanner(),
    pageIntro("Where an administrator has registered that a service's deployments to an environment are expected to go."),
    registeredBanner("destination"),
    h("p", { class: "page-actions" }, h("a", { class: "button button-primary", attrs: { href: "#/destinations/new" }, text: "Register a destination" })),
    section("Registered destinations", "bindings", null, h("div", null, h("div", { class: "filter-row" }, service.root, environment.root, state.root), listHost), "h2"),
  );
  show(initial);
  return () => current.abort();
}

/** One filter's destinations, fetched page by page. The first page loads immediately. */
function destinationPages(filters: BindingFilters, context: PlatformContext, signal: AbortSignal): HTMLElement {
  const { directory } = context;
  const tbody = h("tbody");
  const footer = h("div", { class: "list-footer" });
  const tableWrap = h(
    "div",
    { class: "table-wrap" },
    h(
      "table",
      { class: "data-table destinations-table" },
      h("caption", { class: "visually-hidden", text: "Registered destinations" }),
      h("thead", null, h("tr", null, ...["Service", "Environment", "Registered destination", "State", "Revision", "Updated"].map((column) => h("th", { text: column, attrs: { scope: "col" } })))),
      tbody,
    ),
  );
  tableWrap.hidden = true;
  const wrap = h("div", { class: "destination-pages" }, tableWrap, footer, h("p", { class: "field-hint", text: "“Enabled” means the registration is acceptable for new work. It does not mean the destination was checked." }));
  let shown = 0;

  const row = (binding: DestinationBinding): HTMLElement =>
    h(
      "tr",
      { class: "destination-row", attrs: { "data-binding-id": binding.id } },
      h("th", { attrs: { scope: "row" } }, h("a", { class: "row-link", attrs: { href: destinationHash(binding.id), "aria-label": `Open destination for ${directory.serviceName(binding.serviceId)} in ${directory.environmentName(binding.environmentId)}` }, text: directory.serviceName(binding.serviceId) })),
      h("td", null, environmentLabel(directory, binding.environmentId)),
      h("td", null, h("span", { class: "destination-type", text: binding.destinationType }), locatorText(binding.locator)),
      h("td", null, statePill(binding.enabled, "Enabled", "Disabled")),
      h("td", null, `${binding.revision}`),
      h("td", null, time(binding.updatedAt, { relative: true })),
    );

  const fetchPage = async (after: string | null): Promise<void> => {
    footer.replaceChildren(loadingBlock(after ? "Loading more destinations…" : "Loading destinations…"));
    try {
      const page = await listDestinationBindingsPage(filters, after, signal);
      if (signal.aborted) return;
      if (shown === 0 && page.items.length === 0) {
        footer.replaceChildren(emptyBlock(Object.keys(filters).length > 0 ? "No destination matches these filters" : "No destinations are registered", Object.keys(filters).length > 0 ? "Change or clear a filter." : "Until one is registered, deployment reports for a service and environment cannot be compared with a registered destination."));
        return;
      }
      for (const binding of page.items) tbody.append(row(binding));
      shown += page.items.length;
      tableWrap.hidden = false;
      footer.replaceChildren(h("span", { class: "muted-text", text: `${shown} destination${shown === 1 ? "" : "s"} shown${page.nextAfter ? "" : ". That is all of them."}`, attrs: { role: "status" } }));
      if (page.nextAfter) {
        const cursor = page.nextAfter;
        footer.append(h("button", { class: "button button-secondary", attrs: { type: "button" }, text: "Show more", on: { click: () => void fetchPage(cursor) } }));
      }
    } catch (error) {
      if (signal.aborted || isAbort(error)) return;
      footer.replaceChildren(errorBlock(error, () => void fetchPage(after)));
    }
  };
  void fetchPage(null);
  return wrap;
}

