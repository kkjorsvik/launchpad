import type { ServiceCapabilities, ServiceOperationalSummary, ServiceSummary } from "../../api/contract";
import { bestEffort, getObservation, getService, getServiceOperationalSummary, listObservations, listServiceDestinations } from "../../api/data";
import { ApiError } from "../../api/errors";
import { h, mount } from "../../lib/dom";
import { buildHash } from "../../lib/router";
import { identifier } from "../../ui/components";
import { flashBanner, setFlash } from "../../ui/flash";
import { facts } from "../../ui/evidence";
import { emptyBlock, errorBlock, loadingBlock } from "../../ui/states";
import { environmentCards, glanceFootnote, serviceGlance } from "./glance";
import { repositorySection } from "./repositories";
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
    const actionsHost = h("div", { class: "detail-admin" });
    const manageHost = h("div", { class: "section-host" });
    const reposHost = h("div", { class: "section-host" });
    mount(manageHost, loadingBlock("Checking what you may change…"));
    const environmentsHost = h("div", { class: "section-host" });

    mount(
      root,
      back,
      flashBanner(),
      h("div", { class: "detail-header" }, h("div", null, h("p", { class: "eyebrow", text: "Service" }), h("h2", { text: service.name })), actionsHost),
      jumpNav(),
      section("At a glance", "glance", null, glanceHost),
      section("Environments", "environments", "Per environment: where deployments are expected to go, and what was last reported there.", environmentsHost),
      section("Recent reported deployments", "deployments", observedNote(), deploymentsHost),
      section(
        "Registered releases",
        "releases",
        h("span", null, h("strong", { text: "Registered, not deployed." }), " A release is Launchpad's immutable record of a source snapshot and its artifacts. Registering one does not build, upload, check or deploy anything."),
        releasesHost,
      ),
      section("Source repositories", "repositories", "Repositories this service's releases come from. A link is checked only when someone verifies it. Once a repository is linked, a release must name it as a source (the reporter's service_repository_id): a release that sends only a commit is refused.", reposHost),
      section("Registered destinations", "destinations", h("span", null, h("strong", { text: "Registered, not verified." }), " Where an administrator registered that this service's deployments to each environment are expected to go. Launchpad has not inspected the infrastructure it names."), destinationsHost),
      section("Details", "details", null, serviceFacts(service, context)),
      section("Manage this service", "manage", null, manageHost),
      adminNote(),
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
    asyncSection(glanceHost, "Loading the service summary…", loadSummary, (item) => (item ? h("div", null, serviceGlance(item, directory, "7d"), glanceFootnote()) : emptyBlock("No summary is available", "The summary service did not return this service.")), controller.signal);
    // The cards show the pipeline each latest report named. The summary does not carry it, so each latest run is read (one per
    // environment at most); a run that cannot be read just shows without a pipeline.
    asyncSection(
      environmentsHost,
      "Loading environments…",
      async () => {
        const item = await loadSummary();
        const ids = [...new Set((item?.environments ?? []).map((e) => e.latestReportedDeployment?.id).filter((id): id is string => id !== undefined))];
        const runs = await Promise.all(ids.map((id) => bestEffort(() => getObservation(id, controller.signal))));
        return { item, runs: new Map(runs.filter((r): r is NonNullable<typeof r> => r !== null).map((r) => [r.id, r])) };
      },
      ({ item, runs }) => (item ? environmentCards(item, runs) : null),
      controller.signal,
    );
    // What this account may do with THIS service comes from the server's capability projection, not from a role. If it
    // cannot be read, no management control is offered and the page says so.
    const applyCapabilities = (caps: ServiceCapabilities | null): void => {
      if (controller.signal.aborted) return;
      actionsHost.replaceChildren(...serviceActions(service, context, caps));
      mount(manageHost, manageBlock(service, context, controller.signal, callbacks, view, caps));
      mount(reposHost, repositorySection({ service, capabilities: caps, signal: controller.signal }));
    };
    loadSummary().then((item) => applyCapabilities(item?.capabilities ?? null), () => applyCapabilities(null));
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

/**
 * Day-to-day order on this page: what is deployed where, then the history, then configuration. These buttons move the reader
 * (and keyboard focus) to a section. They are buttons, not links, because the address is the router's: a `#` link would
 * change the page.
 */
const jumpTargets: readonly (readonly [string, string])[] = [["glance", "At a glance"], ["environments", "Environments"], ["deployments", "Deployments"], ["releases", "Releases"], ["repositories", "Repositories"], ["destinations", "Destinations"], ["details", "Details"], ["manage", "Manage"]];

function jumpNav(): HTMLElement {
  const list = h("ul", { class: "jump-list" });
  for (const [id, label] of jumpTargets) {
    list.append(
      h(
        "li",
        null,
        h("button", {
          class: "jump-button",
          attrs: { type: "button" },
          text: label,
          on: {
            click: () => {
              const heading = document.getElementById(`section-${id}`);
              heading?.scrollIntoView?.({ block: "start" });
              heading?.focus();
            },
          },
        }),
      ),
    );
  }
  return h("nav", { class: "jump-nav", attrs: { "aria-label": "On this page" } }, list);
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

/**
 * Header actions, each offered only when the server's capability projection allows it for this service. Onboarding
 * configures destinations, identities and grants, so it follows the destination capability. A visible action can still be
 * refused: the server decides again on every request.
 */
function serviceActions(service: { id: string; name: string }, context: ServicesContext, caps: ServiceCapabilities | null): HTMLElement[] {
  const actions: HTMLElement[] = [];
  if (caps?.manageTrustedDestinations) actions.push(h("a", { class: "button button-secondary", attrs: { href: buildHash(["onboarding", service.id]) }, text: "Onboard into observed mode" }));
  const open = context.openAdminPanel;
  if (caps?.registerRelease && open) actions.push(h("button", { class: "button button-secondary", attrs: { type: "button" }, text: "Record a release", on: { click: () => open("releases", service) } }));
  return actions;
}

function adminNote(): HTMLElement {
  return h(
    "p",
    { class: "admin-note" },
    "Administrators register services here, record releases and link repositories with the buttons above, and manage environments and projects under Administration.",
  );
}

/**
 * Rename and associate-an-environment, each shown only when the server says this account may do it for this service.
 * With neither, the section says the service is read-only for this account. Without the projection, it offers nothing.
 */
function manageBlock(service: ServiceSummary, context: ServicesContext, signal: AbortSignal, callbacks: LifecycleCallbacks, view: { notice?: string; draft?: string; open?: "rename" | "associate" }, caps: ServiceCapabilities | null): HTMLElement {
  if (caps === null) return h("p", { class: "muted-text", text: "What you may change here could not be determined, so no management control is offered. Reload the page to try again." });
  const rename = caps.rename
    ? h("details", { class: "step-disclosure manage-rename", attrs: view.open === "rename" ? { open: "" } : {} }, h("summary", { text: "Rename" }), renameServiceForm(service, signal, callbacks, view.open === "rename" ? view.draft : ""))
    : null;
  const associate = caps.associateEnvironment
    ? h(
        "details",
        { class: "step-disclosure manage-associate", attrs: view.open === "associate" ? { open: "" } : {} },
        h("summary", { text: "Associate an environment" }),
        h("p", { class: "field-hint", text: "Associations cannot be removed. Launchpad has no way to take an environment off a service, so there is no control for it." }),
        associateEnvironmentForm(service, context.directory, signal, callbacks, view.open === "associate" && view.draft ? { preselect: view.draft } : {}),
      )
    : null;
  if (!rename && !associate) return h("p", { class: "muted-text", text: "You can view this service but not change it. Owners and developers of the owning team, and administrators, can rename it; only administrators can associate environments." });
  return h(
    "div",
    { class: "manage-service" },
    view.notice ? h("div", { class: "status-line status-error", attrs: { role: "alert" }, text: view.notice }) : null,
    h("p", { class: "field-hint", text: `Revision ${service.revision}. It covers the name and the environments, and every change is checked against it, so two people cannot overwrite each other.` }),
    rename,
    associate,
  );
}
