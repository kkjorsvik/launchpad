import { listServices } from "../../api/data";
import type { ServiceSummary } from "../../api/contract";
import { h, mount } from "../../lib/dom";
import { replaceHash } from "../../lib/router";
import { emptyBlock, errorBlock, loadingBlock } from "../../ui/states";
import { isAbort, serviceHash, servicesHash, type ServicesContext } from "./shared";

/**
 * The service catalog: every service the signed-in user may view. The list
 * comes straight from GET /v1/services, which already filters by what the
 * server allows this user to see, so the page never has to decide visibility.
 */
export function renderServiceList(root: HTMLElement, context: ServicesContext, query: URLSearchParams): () => void {
  const controller = new AbortController();
  let disposed = false;

  async function load(): Promise<void> {
    mount(root, loadingBlock("Loading services…"));
    try {
      const services = await listServices(controller.signal);
      if (disposed) return;
      if (services.length === 0) {
        mount(root, registerAction(context), emptyServices(context));
        return;
      }
      mount(root, intro(), registerAction(context), searchAndTable(services, context, query.get("q")?.trim() ?? ""));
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

/** The one administrator action on the catalog. Members never see it, and the server refuses it for them anyway. */
function registerAction(context: ServicesContext): HTMLElement | null {
  return context.role === "admin" ? h("p", { class: "page-actions" }, h("a", { class: "button button-primary", attrs: { href: "#/services/new" }, text: "Register a service" }), h("a", { class: "button button-secondary", attrs: { href: "#/onboarding" }, text: "Onboard a service into observed mode" })) : null;
}

function intro(): HTMLElement {
  return h("p", { class: "page-intro", text: "Services registered in Launchpad. Each service's page shows its ownership, the releases registered for it, and the deployments your CI/CD systems have reported." });
}

function emptyServices(context: ServicesContext): HTMLElement {
  if (context.role === "admin") {
    return emptyBlock("No services are registered yet", h("span", null, "Register a service in ", h("a", { attrs: { href: "#/catalog" }, text: "Catalog" }), ". Services appear here once they exist."));
  }
  return emptyBlock("No services are visible to you", "You can see services that belong to your teams. Ask a team owner or an organization administrator if you expect to see one.");
}

function searchAndTable(services: readonly ServiceSummary[], context: ServicesContext, initial: string): HTMLElement {
  const { directory, role } = context;
  const sorted = [...services].sort((a, b) => a.name.localeCompare(b.name));
  const count = h("p", { class: "muted-text list-count", attrs: { role: "status", "aria-live": "polite" } });
  const input = h("input", { attrs: { id: "services-page-search", type: "search", name: "q", autocomplete: "off", maxlength: "80", placeholder: "Name, slug or team" } });
  input.value = initial;
  const tbody = h("tbody");

  const rowFor = (service: ServiceSummary): HTMLElement => {
    const teamKnown = directory.hasTeamName(service.owningTeamId);
    const environmentCell =
      directory.environmentNamesAvailable
        ? service.environmentIds.map((id) => directory.environmentName(id)).join(", ") || "None"
        : `${service.environmentIds.length} environment${service.environmentIds.length === 1 ? "" : "s"}`;
    return h(
      "tr",
      { class: "service-row", attrs: { "data-service-id": service.id } },
      h("th", { attrs: { scope: "row" } }, h("a", { class: "row-link", attrs: { href: serviceHash(service.id) }, text: service.name }), h("div", { class: "muted-text", text: service.slug })),
      h("td", null, h("span", { text: directory.teamName(service.owningTeamId), attrs: { title: teamKnown ? service.owningTeamId : "Team names are shown for teams you belong to; showing the ID" } })),
      h("td", null, service.projectId ? h("span", { text: directory.projectName(service.projectId), attrs: { title: directory.hasProjectName(service.projectId) ? service.projectId : "Project names are visible to administrators; showing the ID" } }) : h("span", { class: "muted-text", text: "—" })),
      h("td", null, environmentCell),
    );
  };

  const matches = (service: ServiceSummary, needle: string): boolean => {
    if (!needle) return true;
    const haystack = `${service.name} ${service.slug} ${directory.teamName(service.owningTeamId)}`.toLowerCase();
    return haystack.includes(needle.toLowerCase());
  };

  const apply = (): void => {
    const needle = input.value.trim();
    const visible = sorted.filter((service) => matches(service, needle));
    tbody.replaceChildren(...visible.map(rowFor));
    if (visible.length === 0) {
      tbody.append(h("tr", null, h("td", { attrs: { colspan: "4" } }, h("span", { class: "muted-text", text: "No services match this search." }))));
    }
    count.textContent = needle ? `${visible.length} of ${sorted.length} services` : `${sorted.length} service${sorted.length === 1 ? "" : "s"}`;
    replaceHash(servicesHash(needle ? { q: needle } : undefined));
  };
  input.addEventListener("input", apply);
  apply();

  const columns = ["Service", "Owning team", "Project", "Environments"];
  return h(
    "div",
    null,
    h("div", { class: "field service-search" }, h("label", { text: "Find a service", attrs: { for: "services-page-search" } }), input),
    count,
    h(
      "div",
      { class: "table-wrap" },
      h(
        "table",
        { class: "data-table services-table" },
        h("caption", { class: "visually-hidden", text: "Services you can view" }),
        h("thead", null, h("tr", null, ...columns.map((column) => h("th", { text: column, attrs: { scope: "col" } })))),
        tbody,
      ),
    ),
    role === "member" ? h("p", { class: "field-hint", text: "Project names are visible to administrators, and team names to the teams you belong to; this view shows IDs where a name is not available to you." }) : null,
  );
}
