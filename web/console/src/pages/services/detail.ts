import type { ServiceOperationalSummary, ServiceSummary } from "../../api/contract";
import { getService, getServiceOperationalSummary, listObservations, listServiceDestinations } from "../../api/data";
import { ApiError } from "../../api/errors";
import { h, mount } from "../../lib/dom";
import { buildHash } from "../../lib/router";
import { identifier } from "../../ui/components";
import { flashBanner, setFlash } from "../../ui/flash";
import { facts } from "../../ui/evidence";
import { emptyBlock, errorBlock, loadingBlock } from "../../ui/states";
import { environmentCards, glanceFootnote, serviceGlance } from "./glance";
import { serviceDestinations } from "../destinations/service-section";
import { associateEnvironmentForm, renameServiceForm, type LifecycleCallbacks } from "./lifecycle";
import { asyncSection, deploymentsTable, isAbort, observedNote, releaseHistory, section, servicesHash, type ServicesContext } from "./shared";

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
      const service = await getService(serviceId, controller.signal);
      if (disposed) return;
      render(service);
    } catch (error) {
      if (disposed || isAbort(error)) return;
      // The same answer for a missing and a hidden service; there is no broader route to try.
      if (error instanceof ApiError && error.status === 404) {
        mount(root, back, emptyBlock("Service not found", "It does not exist, or you do not have access to it."));
        return;
      }
      mount(root, back, errorBlock(error, () => void load()));
    }
  }

  /** What to show after a refused edit: the message, the text the person had typed, and which form to reopen. */
  interface View {
    notice?: string;
    draft?: string;
    open?: "rename" | "associate";
  }

  function render(service: ServiceSummary, view: View = {}): void {
    const { directory, role } = context;
    const callbacks: LifecycleCallbacks = {
      onApplied: async (updated, message) => {
        // The directory holds names and environments for every page: refresh it, then show the saved state.
        await context.refreshDirectory().catch(() => undefined);
        setFlash(message);
        render(updated);
      },
      onConflict: (fresh, message, draft, form) => {
        render(fresh, { notice: message, draft, open: form });
      },
    };
    const releasesHost = h("div", { class: "section-host" });
    const deploymentsHost = h("div", { class: "section-host" });
    const destinationsHost = h("div", { class: "section-host" });
    const glanceHost = h("div", { class: "section-host" });
    const environmentsHost = h("div", { class: "section-host" });

    mount(
      root,
      back,
      flashBanner(),
      h("div", { class: "detail-header" }, h("div", null, h("p", { class: "eyebrow", text: "Service" }), h("h2", { text: service.name })), role === "admin" ? h("div", { class: "detail-admin" }, h("a", { class: "button button-secondary", attrs: { href: buildHash(["onboarding", service.id]) }, text: "Onboard into observed mode" }), ...adminPanelButtons(service, context)) : null),
      section("At a glance", "glance", null, glanceHost),
      section("Environments", "environments", "Per environment: where deployments are expected to go, and what was last reported there.", environmentsHost),
      section("Details", "details", null, serviceFacts(service, context)),
      section("Manage this service", "manage", null, manageBlock(service, context, controller.signal, callbacks, view)),
      section(
        "Registered releases",
        "releases",
        h("span", null, h("strong", { text: "Registered, not deployed." }), " A release is Launchpad's immutable record of a source snapshot and its artifacts. Registering one does not build, upload, check or deploy anything."),
        releasesHost,
      ),
      section("Recent reported deployments", "deployments", observedNote(), deploymentsHost),
      section("Registered destinations", "destinations", h("span", null, h("strong", { text: "Registered, not verified." }), " Where an administrator registered that this service's deployments to each environment are expected to go. Launchpad has not inspected the infrastructure it names."), destinationsHost),
      role === "admin" ? adminNote() : null,
    );

    // One request feeds both blocks. A failure shows an error with a retry in place and never hides the rest of the page.
    let summary: Promise<ServiceOperationalSummary | null> | null = null;
    const loadSummary = (): Promise<ServiceOperationalSummary | null> => {
      summary ??= getServiceOperationalSummary(service.id, "7d", controller.signal).catch((error: unknown) => {
        summary = null;
        throw error;
      });
      return summary;
    };
    asyncSection(glanceHost, "Loading the service summary…", loadSummary, (item) => (item ? h("div", null, serviceGlance(item, directory, role, "7d"), glanceFootnote()) : emptyBlock("No summary is available", "The summary service did not return this service.")), controller.signal);
    asyncSection(environmentsHost, "Loading environments…", loadSummary, (item) => (item ? environmentCards(item, role) : null), controller.signal);
    releasesHost.append(releaseHistory(service.id, controller.signal));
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
    asyncSection(destinationsHost, "Loading destinations…", () => listServiceDestinations(service.id, controller.signal), (destinations) => serviceDestinations(service, destinations, directory, role), controller.signal);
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

/** Record-a-release and source-repository panels: existing administrative forms that open below this page. */
function adminPanelButtons(service: { id: string; name: string }, context: ServicesContext): HTMLElement[] {
  const open = context.openAdminPanel;
  if (!open) return [];
  const button = (label: string, panel: "releases" | "repositories"): HTMLElement =>
    h("button", { class: "button button-secondary", attrs: { type: "button" }, text: label, on: { click: () => open(panel, service) } });
  return [button("Record a release", "releases"), button("Source repositories", "repositories")];
}

function adminNote(): HTMLElement {
  return h(
    "p",
    { class: "admin-note" },
    "Administrators register services here, record releases and link repositories with the buttons above, and manage environments and projects under Administration.",
  );
}

/**
 * Rename (anyone who may be allowed to) and associate an environment (administrators).
 * The console cannot tell a team developer from a viewer, so a member is offered the
 * rename and the server decides; an administrator-only control is never shown to a member.
 */
function manageBlock(service: ServiceSummary, context: ServicesContext, signal: AbortSignal, callbacks: LifecycleCallbacks, view: { notice?: string; draft?: string; open?: "rename" | "associate" }): HTMLElement {
  const admin = context.role === "admin";
  const rename = h(
    "details",
    { class: "step-disclosure manage-rename", attrs: view.open === "rename" ? { open: "" } : {} },
    h("summary", { text: "Rename" }),
    admin ? null : h("p", { class: "field-hint", text: "Allowed for administrators and for owners and developers of the owning team. If you are not one of them, Launchpad will refuse it and nothing changes." }),
    renameServiceForm(service, signal, callbacks, view.open === "rename" ? view.draft : ""),
  );
  return h(
    "div",
    { class: "manage-service" },
    view.notice ? h("div", { class: "status-line status-error", attrs: { role: "alert" }, text: view.notice }) : null,
    h("p", { class: "field-hint", text: `Revision ${service.revision}. It covers the name and the environments, and every change is checked against it, so two people cannot overwrite each other.` }),
    rename,
    admin
      ? h(
          "details",
          { class: "step-disclosure manage-associate", attrs: view.open === "associate" ? { open: "" } : {} },
          h("summary", { text: "Associate an environment" }),
          h("p", { class: "field-hint", text: "Associations cannot be removed. Launchpad has no way to take an environment off a service, so there is no control for it." }),
          associateEnvironmentForm(service, context.directory, signal, callbacks, view.open === "associate" && view.draft ? { preselect: view.draft } : {}),
        )
      : null,
  );
}
