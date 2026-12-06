import type { DestinationBinding } from "../../api/contract";
import { listDestinationBindings } from "../../api/data";
import { h, mount } from "../../lib/dom";
import { buildHash, replaceHash } from "../../lib/router";
import { time } from "../../ui/components";
import { emptyBlock, errorBlock, loadingBlock } from "../../ui/states";
import { isAbort, section } from "../services/shared";
import { destinationHash, destinationsHash, environmentLabel, locatorText, pageIntro, registeredBanner, serviceLink, statePill, type PlatformContext } from "../platform/shared";

/**
 * Registered destination inventory (administrators). The server returns every
 * binding, disabled ones included. Services' associated environments that have
 * no binding are listed too, because "nothing registered" is a fact an
 * administrator needs, and Launchpad can compare reports only against what is registered.
 */
export function renderDestinationList(root: HTMLElement, context: PlatformContext, query: URLSearchParams): () => void {
  const controller = new AbortController();
  let disposed = false;

  async function load(): Promise<void> {
    mount(root, loadingBlock("Loading destinations…"));
    try {
      const bindings = await listDestinationBindings({}, controller.signal);
      if (disposed) return;
      mount(root, pageIntro("Where an administrator has registered that a service's deployments to an environment are expected to go."), registeredBanner("destination"), h("p", { class: "page-actions" }, h("a", { class: "button button-primary", attrs: { href: "#/destinations/new" }, text: "Register a destination" })), body(bindings, context, query));
    } catch (error) {
      if (disposed || isAbort(error)) return;
      mount(root, errorBlock(error, () => void load()));
    }
  }

  void load();
  return () => {
    disposed = true;
    controller.abort();
  };
}

function body(bindings: DestinationBinding[], context: PlatformContext, query: URLSearchParams): HTMLElement {
  const { directory } = context;
  const wrap = h("div", { class: "platform-body" });
  if (bindings.length === 0) {
    wrap.append(emptyBlock("No destinations are registered", "Until one is registered, deployment reports for a service and environment cannot be compared with a registered destination."));
  } else {
    wrap.append(section("Registered destinations", "bindings", null, bindingsTable(bindings, context, query.get("q")?.trim() ?? "")));
  }
  const bound = new Set(bindings.map((binding) => `${binding.serviceId}\u0000${binding.environmentId}`));
  const unbound = directory.serviceList().flatMap((service) => service.environmentIds.filter((environmentId) => !bound.has(`${service.id}\u0000${environmentId}`)).map((environmentId) => ({ serviceId: service.id, environmentId })));
  wrap.append(
    section(
      "Associated environments without a destination",
      "unbound",
      "A service is associated with these environments, but no destination is registered for the pair. Associating an environment does not register where it deploys.",
      unbound.length === 0
        ? emptyBlock("Every associated environment has a destination", "Each service and environment pair that is associated has a registered destination, enabled or not.")
        : h(
            "div",
            { class: "table-wrap" },
            h(
              "table",
              { class: "data-table unbound-table" },
              h("caption", { class: "visually-hidden", text: "Service and environment pairs with no registered destination" }),
              h("thead", null, h("tr", null, h("th", { text: "Service", attrs: { scope: "col" } }), h("th", { text: "Environment", attrs: { scope: "col" } }), h("th", { text: "Action", attrs: { scope: "col" } }))),
              h("tbody", null, ...unbound.map((pair) => h("tr", null, h("td", null, serviceLink(directory, pair.serviceId)), h("td", null, environmentLabel(directory, pair.environmentId)), h("td", null, h("a", { attrs: { href: buildHash(["destinations", "new"], { service_id: pair.serviceId, environment_id: pair.environmentId }), "aria-label": `Register a destination for ${directory.serviceName(pair.serviceId)} in ${directory.environmentName(pair.environmentId)}` }, text: "Register destination" }))))),
            ),
          ),
    ),
  );
  return wrap;
}

function searchText(binding: DestinationBinding, context: PlatformContext): string {
  const { directory } = context;
  return [directory.serviceName(binding.serviceId), directory.environmentName(binding.environmentId), binding.destinationType, ...Object.values(binding.locator)].join(" ").toLowerCase();
}

function bindingsTable(bindings: DestinationBinding[], context: PlatformContext, initial: string): HTMLElement {
  const { directory } = context;
  const sorted = [...bindings].sort((a, b) => directory.serviceName(a.serviceId).localeCompare(directory.serviceName(b.serviceId)) || directory.environmentName(a.environmentId).localeCompare(directory.environmentName(b.environmentId)));
  const input = h("input", { attrs: { id: "destination-search", type: "search", name: "q", autocomplete: "off", maxlength: "80", placeholder: "Service, environment or locator" } });
  input.value = initial;
  const tbody = h("tbody");
  const count = h("p", { class: "list-count muted-text", attrs: { role: "status", "aria-live": "polite" } });

  const draw = (): void => {
    const needle = input.value.trim().toLowerCase();
    const rows = sorted.filter((binding) => needle === "" || searchText(binding, context).includes(needle));
    tbody.replaceChildren(
      ...rows.map((binding) =>
        h(
          "tr",
          { class: "destination-row", attrs: { "data-binding-id": binding.id } },
          h("th", { attrs: { scope: "row" } }, h("a", { class: "row-link", attrs: { href: destinationHash(binding.id), "aria-label": `Open destination for ${directory.serviceName(binding.serviceId)} in ${directory.environmentName(binding.environmentId)}` }, text: directory.serviceName(binding.serviceId) })),
          h("td", null, environmentLabel(directory, binding.environmentId)),
          h("td", null, h("span", { class: "destination-type", text: binding.destinationType }), locatorText(binding.locator)),
          h("td", null, statePill(binding.enabled, "Enabled", "Disabled")),
          h("td", null, `${binding.revision}`),
          h("td", null, time(binding.updatedAt, { relative: true })),
        ),
      ),
    );
    count.textContent = rows.length === sorted.length ? `${sorted.length} destination${sorted.length === 1 ? "" : "s"}` : `${rows.length} of ${sorted.length} destinations match`;
    if (rows.length === 0) tbody.append(h("tr", null, h("td", { attrs: { colspan: "6" }, class: "muted-text", text: "No destination matches your search." })));
  };
  input.addEventListener("input", () => {
    replaceHash(destinationsHash(input.value.trim() ? { q: input.value.trim() } : undefined));
    draw();
  });
  draw();

  const columns = ["Service", "Environment", "Registered destination", "State", "Revision", "Updated"];
  return h(
    "div",
    null,
    h("label", { class: "field-label", attrs: { for: "destination-search" }, text: "Search destinations" }),
    h("div", { class: "service-search" }, input),
    count,
    h(
      "div",
      { class: "table-wrap" },
      h("table", { class: "data-table destinations-table" }, h("caption", { class: "visually-hidden", text: "Registered destinations" }), h("thead", null, h("tr", null, ...columns.map((column) => h("th", { text: column, attrs: { scope: "col" } })))), tbody),
    ),
    h("p", { class: "field-hint", text: "“Enabled” means the registration is acceptable for new work. It does not mean the destination was checked." }),
  );
}
