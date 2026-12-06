import type { ServiceDestination, ServiceSummary } from "../../api/contract";
import type { Directory } from "../../api/directory";
import { h } from "../../lib/dom";
import { buildHash } from "../../lib/router";
import { time } from "../../ui/components";
import { emptyBlock } from "../../ui/states";
import { destinationHash, displayLabels, environmentLabel, statePill } from "../platform/shared";

/**
 * A service's environments beside the destination registered for each. It uses
 * the service-scoped read, so administrators and members see exactly the same
 * reduced labels: the account, cluster and bucket are withheld by the server, and
 * nothing here can be mistaken for the exact registered locator or for evidence
 * that the infrastructure exists. One row per associated environment, so an
 * environment with no destination is visible as such rather than missing.
 */
export function serviceDestinations(service: ServiceSummary, destinations: readonly ServiceDestination[], directory: Directory, role: "admin" | "member"): HTMLElement {
  const byEnvironment = new Map(destinations.filter((destination) => destination.serviceId === service.id).map((destination) => [destination.environmentId, destination]));
  // A destination for an environment that is no longer associated is still registered configuration: show it.
  const environmentIds = [...new Set([...service.environmentIds, ...byEnvironment.keys()])];
  if (environmentIds.length === 0) return emptyBlock("No environments are associated with this service", "A destination needs one of the service's environments. Environments are chosen when a service is registered.");
  const columns = ["Environment", "Registered destination", "State", "Revision"];
  return h(
    "div",
    null,
    h(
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
            const destination = byEnvironment.get(environmentId);
            return h(
              "tr",
              { class: "service-destination-row", attrs: { "data-environment-id": environmentId } },
              h("th", { attrs: { scope: "row" } }, environmentLabel(directory, environmentId), service.environmentIds.includes(environmentId) ? null : h("div", { class: "muted-text", text: "No longer associated" })),
              h("td", null, destination ? destinationCell(destination, role) : missingCell(service, environmentId, directory, role)),
              h("td", null, destination ? statePill(destination.enabled, "Enabled", "Disabled") : h("span", { class: "muted-text", text: "—" })),
              h("td", null, destination ? h("span", null, `${destination.revision}`, h("span", { class: "muted-text" }, " · ", time(destination.revisionCreatedAt, { relative: true }))) : h("span", { class: "muted-text", text: "—" })),
            );
          }),
        ),
      ),
    ),
    h("p", { class: "field-hint", text: "These are labels of what was registered. The account, cluster and bucket are not shown, so this cannot tell you the exact target, and Launchpad has not checked that it exists." }),
  );
}

function destinationCell(destination: ServiceDestination, role: "admin" | "member"): HTMLElement {
  const type = h("span", { class: "destination-type", text: destination.destinationType });
  return h("span", { class: "destination" }, role === "admin" ? h("a", { class: "row-link", attrs: { href: destinationHash(destination.id) } }, type) : type, displayLabels(destination.display));
}

function missingCell(service: ServiceSummary, environmentId: string, directory: Directory, role: "admin" | "member"): HTMLElement {
  const note = h("span", { class: "muted-text", text: "No destination registered. " });
  if (role !== "admin") return h("span", null, note);
  return h(
    "span",
    null,
    note,
    h("a", { attrs: { href: buildHash(["destinations", "new"], { service_id: service.id, environment_id: environmentId }), "aria-label": `Register a destination for ${directory.environmentName(environmentId)}` }, text: "Register one" }),
  );
}
