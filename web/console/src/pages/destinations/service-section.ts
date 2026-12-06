import type { DestinationBinding, ServiceSummary } from "../../api/contract";
import type { Directory } from "../../api/directory";
import { h } from "../../lib/dom";
import { emptyBlock } from "../../ui/states";
import { destinationHash, environmentLabel, locatorText, statePill } from "../platform/shared";

/**
 * A service's environments beside the destination registered for each, for the
 * administrator's service page. One row per associated environment, so an
 * environment with no destination is visible as such rather than missing.
 */
export function serviceDestinations(service: ServiceSummary, bindings: readonly DestinationBinding[], directory: Directory): HTMLElement {
  const byEnvironment = new Map(bindings.filter((binding) => binding.serviceId === service.id).map((binding) => [binding.environmentId, binding]));
  // A binding for an environment that is no longer associated is still registered configuration: show it.
  const environmentIds = [...new Set([...service.environmentIds, ...byEnvironment.keys()])];
  if (environmentIds.length === 0) return emptyBlock("No environments are associated with this service", "Associate an environment in Delivery before registering a destination for it.");
  const columns = ["Environment", "Registered destination", "State"];
  return h(
    "div",
    { class: "table-wrap" },
    h(
      "table",
      { class: "data-table service-destinations-table" },
      h("caption", { class: "visually-hidden", text: "Associated environments and their registered destinations" }),
      h("thead", null, h("tr", null, ...columns.map((column) => h("th", { text: column, attrs: { scope: "col" } })))),
      h(
        "tbody",
        null,
        ...environmentIds.map((environmentId) => {
          const binding = byEnvironment.get(environmentId);
          return h(
            "tr",
            { class: "service-destination-row", attrs: { "data-environment-id": environmentId } },
            h("th", { attrs: { scope: "row" } }, environmentLabel(directory, environmentId), service.environmentIds.includes(environmentId) ? null : h("div", { class: "muted-text", text: "No longer associated" })),
            h(
              "td",
              null,
              binding
                ? h("span", null, h("a", { class: "row-link", attrs: { href: destinationHash(binding.id) }, text: binding.destinationType }), " ", locatorText(binding.locator))
                : h("span", null, h("span", { class: "muted-text", text: "No destination registered. " }), h("a", { attrs: { href: `#/destinations/new?service_id=${encodeURIComponent(service.id)}&environment_id=${encodeURIComponent(environmentId)}`, "aria-label": `Register a destination for ${directory.environmentName(environmentId)}` }, text: "Register one" })),
            ),
            h("td", null, binding ? statePill(binding.enabled, "Enabled", "Disabled") : h("span", { class: "muted-text", text: "—" })),
          );
        }),
      ),
    ),
  );
}
