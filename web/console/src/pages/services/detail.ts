import type { ServiceSummary } from "../../api/contract";
import { listDestinationBindings, listObservations, listReleases, listServices } from "../../api/data";
import { h, mount } from "../../lib/dom";
import { buildHash } from "../../lib/router";
import { identifier } from "../../ui/components";
import { facts } from "../../ui/evidence";
import { emptyBlock, errorBlock, loadingBlock } from "../../ui/states";
import { serviceDestinations } from "../destinations/service-section";
import { asyncSection, deploymentsTable, isAbort, observedNote, releaseTable, section, servicesHash, type ServicesContext } from "./shared";

const recentDeployments = 5;

/**
 * One service: ownership and metadata, the releases registered for it, and the
 * deployments external systems have reported for it. Releases and deployments
 * are separate sections with separate meaning: registering a release records
 * what exists; it does not say anything was deployed.
 *
 * There is no single-service endpoint, so the service is found in the list the
 * server already filtered for this user. A service that is not in it is either
 * absent or not visible, and the page says exactly that, not which.
 */
export function renderServiceDetail(root: HTMLElement, context: ServicesContext, serviceId: string): () => void {
  const controller = new AbortController();
  let disposed = false;
  const back = h("a", { class: "back-link", attrs: { href: servicesHash() }, text: "← All services" });

  async function load(): Promise<void> {
    mount(root, back, loadingBlock("Loading service…"));
    try {
      const service = (await listServices(controller.signal)).find((item) => item.id === serviceId);
      if (disposed) return;
      if (!service) {
        mount(root, back, emptyBlock("Service not found", "It does not exist, or you do not have access to it."));
        return;
      }
      render(service);
    } catch (error) {
      if (disposed || isAbort(error)) return;
      mount(root, back, errorBlock(error, () => void load()));
    }
  }

  function render(service: ServiceSummary): void {
    const { directory, role } = context;
    const releasesHost = h("div", { class: "section-host" });
    const deploymentsHost = h("div", { class: "section-host" });
    const destinationsHost = h("div", { class: "section-host" });

    mount(
      root,
      back,
      h("div", { class: "detail-header" }, h("div", null, h("p", { class: "eyebrow", text: "Service" }), h("h2", { text: service.name }))),
      section("Details", "details", null, serviceFacts(service, context)),
      section(
        "Registered releases",
        "releases",
        h("span", null, h("strong", { text: "Registered, not deployed." }), " A release is Launchpad's immutable record of a source snapshot and its artifacts. Registering one does not build, upload, check or deploy anything."),
        releasesHost,
      ),
      section("Recent reported deployments", "deployments", observedNote(), deploymentsHost),
      role === "admin"
        ? section("Registered destinations", "destinations", "Where an administrator registered that this service's deployments to each environment are expected to go. This is registered configuration: Launchpad has not inspected the infrastructure it names.", destinationsHost)
        : null,
      role === "admin" ? adminNote() : null,
    );

    asyncSection(
      releasesHost,
      "Loading releases…",
      () => listReleases(service.id, controller.signal),
      (releases) => (releases.length === 0 ? emptyBlock("No releases registered for this service", "Releases are registered by your CI/CD systems using a machine credential, or by an administrator in Delivery.") : releaseTable(releases, service.id)),
      controller.signal,
    );
    asyncSection(
      deploymentsHost,
      "Loading deployments…",
      () => listObservations({ service_id: service.id }, null, controller.signal, recentDeployments),
      (page) =>
        page.items.length === 0
          ? emptyBlock("No deployments have been reported for this service", "Nothing has been reported by a CI/CD system for it yet.")
          : h("div", null, deploymentsTable(page.items, directory), h("p", { class: "section-link" }, h("a", { attrs: { href: buildHash(["deployments"], { service_id: service.id }) }, text: page.nextAfter ? "View all reported deployments for this service →" : "Open in Deployments →" }))),
      controller.signal,
    );
    if (role === "admin") {
      asyncSection(destinationsHost, "Loading destinations…", () => listDestinationBindings({ service_id: service.id }, controller.signal), (bindings) => serviceDestinations(service, bindings, directory), controller.signal);
    }
  }

  void load();
  return () => {
    disposed = true;
    controller.abort();
  };
}

function serviceFacts(service: ServiceSummary, context: ServicesContext): HTMLElement {
  const { directory } = context;
  const team = directory.hasTeamName(service.owningTeamId)
    ? h("span", null, directory.teamName(service.owningTeamId), h("span", { class: "muted-text", text: ` · ${service.owningTeamId}` }))
    : h("span", null, h("code", { text: service.owningTeamId }), h("span", { class: "muted-text", text: " Team names are shown for teams you belong to." }));
  const project = service.projectId
    ? directory.hasProjectName(service.projectId)
      ? h("span", null, directory.projectName(service.projectId), h("span", { class: "muted-text", text: ` · ${service.projectId}` }))
      : h("span", null, h("code", { text: service.projectId }), h("span", { class: "muted-text", text: " Project names are visible to administrators." }))
    : h("span", { class: "muted-text", text: "Not part of a project" });
  return facts([
    ["Name", service.name],
    ["Slug", h("code", { text: service.slug })],
    ["Service ID", identifier(service.id)],
    ["Owning team", team],
    ["Project", project],
    ["Environments", environmentList(service, context)],
  ]);
}

function environmentList(service: ServiceSummary, context: ServicesContext): HTMLElement {
  const { directory } = context;
  if (service.environmentIds.length === 0) return h("span", { class: "muted-text", text: "None attached" });
  const list = h("ul", { class: "plain-list environment-list" });
  for (const id of service.environmentIds) {
    const known = directory.hasEnvironmentName(id);
    list.append(h("li", null, h("a", { attrs: { href: buildHash(["deployments"], { service_id: service.id, environment_id: id }), title: "Reported deployments to this environment" }, text: known ? directory.environmentName(id) : id }), known ? h("span", { class: "muted-text", text: ` · ${id}` }) : null));
  }
  return h("div", null, list, directory.environmentNamesAvailable ? null : h("p", { class: "field-hint", text: "Environment names could not be loaded; IDs are shown." }));
}

function adminNote(): HTMLElement {
  return h(
    "p",
    { class: "admin-note" },
    "Administrators register services, link repositories and register releases in ",
    h("a", { attrs: { href: "#/catalog" }, text: "Catalog" }),
    " and ",
    h("a", { attrs: { href: "#/delivery" }, text: "Delivery" }),
    ".",
  );
}
