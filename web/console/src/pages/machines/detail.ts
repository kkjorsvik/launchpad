import type { MachineCredential, MachineGrant, MachineIdentity } from "../../api/contract";
import { bestEffort, getReportingDiagnostics, listMachineCredentials, listMachineGrants, listMachineIdentities } from "../../api/data";
import { h, mount } from "../../lib/dom";
import { buildHash, replaceHash } from "../../lib/router";
import { humanize } from "../../lib/format";
import { identifier, time } from "../../ui/components";
import { diagnosticsPanel, expiryText, shortId } from "../../ui/diagnostics";
import { selectField } from "../../ui/forms";
import { integrationGuideBlock } from "../onboarding/troubleshooting";
import { facts } from "../../ui/evidence";
import { flashBanner, setFlash } from "../../ui/flash";
import { statusLine } from "../../ui/forms";
import type { SecretPanel } from "../../ui/secret";
import { emptyBlock, errorBlock, loadingBlock } from "../../ui/states";
import { asyncSection, isAbort, section } from "../services/shared";
import { environmentLabel, machinesHash, registeredBanner, serviceLink, type PlatformContext } from "../platform/shared";
import { addGrantForm, credentialActions, disableIdentityButton, issueCredentialForm, renameForm, revokeGrantButton, sourceForm, type MachineActionDeps } from "./actions";
import { credentialState, reportingStatus } from "./status";

/**
 * One machine identity: when it last reported, what it is allowed to report
 * for, and the metadata of its credentials. There is no single-identity
 * endpoint, so the identity is found in the list. Administrators can also
 * manage it here. A credential's secret exists only in the response that issues
 * or rotates it and is shown once, in a panel that erases itself.
 */
export function renderMachineDetail(root: HTMLElement, context: PlatformContext, machineId: string, query: URLSearchParams = new URLSearchParams()): () => void {
  const controller = new AbortController();
  let disposed = false;
  let panel: SecretPanel | null = null;
  let stopDiagnostics: () => void = () => undefined;
  const back = h("a", { class: "back-link", attrs: { href: machinesHash() }, text: "← All machine identities" });

  async function load(): Promise<void> {
    mount(root, back, loadingBlock("Loading machine identity…"));
    try {
      const identity = (await listMachineIdentities(controller.signal)).find((item) => item.id === machineId);
      if (disposed) return;
      if (!identity) {
        mount(root, back, emptyBlock("Machine identity not found", "It does not exist in this organization."));
        return;
      }
      render(identity);
    } catch (error) {
      if (disposed || isAbort(error)) return;
      mount(root, back, errorBlock(error, () => void load()));
    }
  }

  function render(identity: MachineIdentity): void {
    const admin = context.role === "admin";
    const active = identity.status === "active";
    const grantsHost = h("div", { class: "section-host" });
    const secretHost = h("div", { class: "secret-host" });
    const credentialsHost = h("div", { class: "section-host" });
    const status = statusLine();
    const reload = (): void => {
      // The page re-renders from the server; the outcome message survives that one navigation.
      setFlash(status.element.textContent || "Saved.");
      context.navigate(buildHash(["machines", identity.id]));
    };
    const deps: MachineActionDeps = {
      context,
      identity,
      signal: controller.signal,
      reload,
      refreshGrants: () => loadGrants(),
      refreshCredentials: () => loadCredentials(),
      secretHost,
      status: {
        success: (message) => {
          status.success(message);
        },
      },
    };
    const onPanel = (next: SecretPanel): void => {
      panel?.dispose();
      panel = next;
    };

    mount(
      root,
      back,
      flashBanner(),
      status.element,
      h("div", { class: "detail-header" }, h("div", null, h("p", { class: "eyebrow", text: "Machine identity" }), h("h2", { text: identity.name })), admin && active ? disableIdentityButton(deps) : null),
      registeredBanner("machine"),
      !active ? h("p", { class: "muted-text", text: "This identity is disabled. That cannot be undone, and none of its credentials work." }) : null,
      section("Reporting", "reporting", null, identityFacts(identity)),
      admin && active && identity.source === null ? section("Register a source", "source", "An identity needs a source before it can be issued a credential. The source says which CI/CD system its reports come from, and it can never be changed.", sourceForm(deps)) : null,
      admin ? section("Reporting diagnostics", "diagnostics", "Pick a service and an environment to see what Launchpad's records say about this identity reporting there: current configuration, and what it has reported before. Read-only; it does not test a credential or your pipeline.", diagnosticsBlock(identity, context, controller.signal, query, (stop) => { stopDiagnostics(); stopDiagnostics = stop; })) : null,
      section("Allowed to report for", "grants", "Grants say what this identity may do. A grant is permission, not a record that anything happened.", grantsHost),
      section("Credentials", "credentials", "Metadata only. A credential’s secret is shown once, when it is issued, and cannot be retrieved afterwards.", h("div", null, secretHost, credentialsHost)),
      admin && active ? section("Rename", "rename", null, renameForm(deps)) : null,
    );

    function loadGrants(): void {
      asyncSection(
        grantsHost,
        "Loading grants…",
        () => listMachineGrants(identity.id, controller.signal),
        (grants) => h("div", null, grants.length === 0 ? emptyBlock("No grants", "This identity is not allowed to register releases or report deployments.") : grantsTable(grants, context, admin && active ? deps : null), admin && active ? addGrantBlock(deps) : null),
        controller.signal,
      );
    }
    function loadCredentials(): void {
      asyncSection(
        credentialsHost,
        "Loading credentials…",
        // Only the issue form needs the grants (a credential can carry only grants that exist), so a failure
        // to read them must not hide the credential list. It is read only for an administrator who can issue.
        () => Promise.all([listMachineCredentials(identity.id, controller.signal), admin && active ? bestEffort(() => listMachineGrants(identity.id, controller.signal)) : Promise.resolve(null)]),
        ([credentials, grants]) => h("div", null, credentials.length === 0 ? emptyBlock("No credentials issued", "Nothing can authenticate as this identity yet.") : credentialsTable(credentials, grants, admin && active ? deps : null, onPanel), admin && active ? issueBlock(deps, grants, onPanel) : null),
        controller.signal,
      );
    }
    loadGrants();
    loadCredentials();
  }

  void load();
  return () => {
    disposed = true;
    // Leaving the page erases an unhidden secret along with everything else.
    panel?.dispose();
    stopDiagnostics();
    controller.abort();
  };
}

/**
 * Service and environment pickers for the diagnostic, filled from data the administrator may already read: the
 * visible services and their associated environments. With nothing chosen in the address it suggests the first
 * environment this identity holds an active reporting grant for, because that is the pair it is most likely about.
 */
function diagnosticsBlock(identity: MachineIdentity, context: PlatformContext, signal: AbortSignal, query: URLSearchParams, setStop: (stop: () => void) => void): HTMLElement {
  const { directory } = context;
  const services = directory.serviceList();
  const host = h("div", { class: "section-host diag-host" });
  const prompt = (text: string): HTMLElement => h("p", { class: "muted-text", text });
  let serviceId = query.get("service_id") ?? "";
  let environmentId = query.get("environment_id") ?? "";

  const serviceSelect = selectField({ name: "diag_service", label: "Service", options: [["", "Choose a service"], ...services.map((service): [string, string] => [service.id, service.name])], value: services.some((service) => service.id === serviceId) ? serviceId : "" });
  const environmentSelect = selectField({ name: "diag_environment", label: "Environment", options: [["", "Choose an environment"]], value: "" });

  const fillEnvironments = (): void => {
    const service = directory.service(serviceId);
    const ids = service?.environmentIds ?? [];
    // An environment from the address that the service is not associated with is still a valid question: keep it.
    const all = environmentId && !ids.includes(environmentId) ? [...ids, environmentId] : ids;
    environmentSelect.control.replaceChildren(h("option", { attrs: { value: "" }, text: serviceId ? (all.length ? "Choose an environment" : "This service has no environment") : "Choose a service first" }), ...all.map((id) => h("option", { attrs: { value: id }, text: directory.environmentName(id) })));
    environmentSelect.control.value = all.includes(environmentId) ? environmentId : "";
  };

  const run = (): void => {
    setStop(() => undefined);
    if (!serviceId || !environmentId) {
      mount(host, prompt("Choose a service and an environment."));
      return;
    }
    replaceHash(buildHash(["machines", identity.id], { service_id: serviceId, environment_id: environmentId }));
    const ctx = { machineId: identity.id, serviceId, environmentId, serviceName: directory.serviceName(serviceId), environmentName: directory.environmentName(environmentId) };
    setStop(diagnosticsPanel(host, ctx, (abort) => getReportingDiagnostics(identity.id, serviceId, environmentId, abort)));
  };

  serviceSelect.control.addEventListener("change", () => {
    serviceId = serviceSelect.control.value;
    environmentId = "";
    fillEnvironments();
    run();
  });
  environmentSelect.control.addEventListener("change", () => {
    environmentId = environmentSelect.control.value;
    run();
  });
  fillEnvironments();

  if (services.length === 0) mount(host, prompt("No services are visible, so there is nothing to diagnose."));
  else if (serviceId && environmentId) run();
  else {
    mount(host, loadingBlock("Looking for the environment this identity reports for…"));
    void bestEffort(() => listMachineGrants(identity.id, signal)).then((grants) => {
      if (signal.aborted || serviceId || environmentId) return;
      const grant = grants?.find((g) => g.revokedAt === null && g.capability === "deployment.observation.report" && g.environmentId !== null && directory.service(g.serviceId));
      if (grant) {
        serviceId = grant.serviceId;
        environmentId = grant.environmentId!;
        serviceSelect.control.value = serviceId;
        fillEnvironments();
        run();
      } else mount(host, prompt("Choose a service and an environment. This identity holds no active reporting grant to suggest one."));
    });
  }

  return h("div", { class: "diag-block" }, h("div", { class: "diag-pickers" }, serviceSelect.root, environmentSelect.root), host, identity.source ? integrationGuideBlock(identity.source.system) : null);
}

function addGrantBlock(deps: MachineActionDeps): HTMLElement {
  return h("div", { class: "form-panel" }, h("h4", { text: "Add a grant" }), h("p", { class: "section-intro", text: "Grants are exact: one capability, one service, and for reporting one environment. Existing credentials do not gain a new grant." }), addGrantForm(deps));
}

function issueBlock(deps: MachineActionDeps, grants: readonly MachineGrant[] | null, onPanel: (panel: SecretPanel) => void): HTMLElement {
  return h("div", { class: "form-panel" }, h("h4", { text: "Issue a credential" }), h("p", { class: "section-intro", text: "Issuing creates a secret that a pipeline uses to authenticate as this identity. You will see it once." }), grants === null ? h("p", { class: "muted-text", text: "The grants could not be loaded, so a credential cannot be issued right now. Reload the page to try again." }) : issueCredentialForm(deps, grants, onPanel));
}

function identityFacts(identity: MachineIdentity): HTMLElement {
  return facts([
    ["Reporting status", reportingStatus(identity)],
    ["Last reported", h("span", null, time(identity.lastReportedAt, { relative: true }), h("span", { class: "muted-text", text: " Receipt time of the last accepted deployment event." }))],
    ["Last authenticated", h("span", null, time(identity.lastUsedAt, { relative: true }), h("span", { class: "muted-text", text: " Any successful use of a credential. Not a report." }))],
    ["State", h("span", { class: `pill ${identity.status === "active" ? "pill-active" : "pill-muted"}`, text: identity.status })],
    [
      "Source",
      identity.source
        ? h("span", null, identity.source.system, h("span", { class: "muted-text", text: ` · ${identity.source.instance} ` }), h("a", { attrs: { href: buildHash(["deployments"], { source_system: identity.source.system }) }, text: "Deployments from this system →" }))
        : h("span", { class: "muted-text", text: "Not registered. It cannot report until a source is registered." }),
    ],
    ["Identity ID", identifier(identity.id)],
    ["Created", h("span", null, time(identity.createdAt, { relative: true }), h("span", { class: "muted-text", text: ` by ${identity.createdBy || "unknown"}` }))],
  ]);
}

function grantsTable(grants: MachineGrant[], context: PlatformContext, deps: MachineActionDeps | null): HTMLElement {
  const { directory } = context;
  const columns = ["Capability", "Service", "Environment", "Granted", "State", ...(deps ? ["Action"] : [])];
  return h(
    "div",
    { class: "table-wrap" },
    h(
      "table",
      { class: "data-table grants-table" },
      h("caption", { class: "visually-hidden", text: "Grants, including revoked ones" }),
      h("thead", null, h("tr", null, ...columns.map((column) => h("th", { text: column, attrs: { scope: "col" } })))),
      h(
        "tbody",
        null,
        ...grants.map((grant) =>
          h(
            "tr",
            { class: "grant-row" },
            h("td", null, h("span", { text: humanize(grant.capability), attrs: { title: grant.capability } })),
            h("td", null, serviceLink(directory, grant.serviceId)),
            h("td", null, grant.environmentId ? environmentLabel(directory, grant.environmentId) : h("span", { class: "muted-text", text: "Not environment-specific" })),
            h("td", null, time(grant.grantedAt, { relative: true })),
            h("td", null, grant.revokedAt ? h("span", null, h("span", { class: "pill pill-revoked", text: "Revoked" }), h("span", { class: "muted-text" }, " ", time(grant.revokedAt))) : h("span", { class: "pill pill-active", text: "Active" })),
            deps ? h("td", null, grant.revokedAt ? h("span", { class: "muted-text", text: "—" }) : revokeGrantButton(deps, grant)) : null,
          ),
        ),
      ),
    ),
  );
}

function credentialsTable(credentials: MachineCredential[], grants: readonly MachineGrant[] | null, deps: MachineActionDeps | null, onPanel: (panel: SecretPanel) => void): HTMLElement {
  const columns = ["Credential", "State", "Grants carried", "Issued", "Expires", "Last used", ...(deps ? ["Action"] : [])];
  return h(
    "div",
    { class: "table-wrap" },
    h(
      "table",
      { class: "data-table credentials-table" },
      h("caption", { class: "visually-hidden", text: "Credential metadata. Secrets are never shown." }),
      h("thead", null, h("tr", null, ...columns.map((column) => h("th", { text: column, attrs: { scope: "col" } })))),
      h(
        "tbody",
        null,
        ...credentials.map((credential) => {
          const state = credentialState(credential);
          return h(
            "tr",
            { class: "credential-row", attrs: { "data-credential-id": credential.id } },
            h("th", { attrs: { scope: "row" } }, shortId(credential.id), credential.rotatedFrom ? h("div", { class: "muted-text", attrs: { title: credential.rotatedFrom }, text: `Replaced ${credential.rotatedFrom.length > 18 ? `${credential.rotatedFrom.slice(0, 16)}…` : credential.rotatedFrom}` }) : null),
            h("td", null, h("span", { class: `pill ${state === "active" ? "pill-active" : "pill-revoked"}`, text: state })),
            h("td", null, grantsCarried(credential, grants)),
            h("td", null, time(credential.createdAt, { relative: true })),
            h("td", null, expiryCell(credential)),
            h("td", null, time(credential.lastUsedAt, { relative: true })),
            deps ? h("td", null, credentialActions(deps, credential, state, onPanel)) : null,
          );
        }),
      ),
    ),
  );
}


/** How many grants a credential was issued with, and whether any has since been revoked. Names the capabilities; the IDs stay in the detail. */
function grantsCarried(credential: MachineCredential, grants: readonly MachineGrant[] | null): HTMLElement {
  if (grants === null) return h("span", { class: "muted-text", text: `${credential.grantIds.length} grant${credential.grantIds.length === 1 ? "" : "s"}` });
  const carried = credential.grantIds.map((id) => grants.find((grant) => grant.id === id)).filter((grant): grant is MachineGrant => grant !== undefined);
  const revoked = carried.filter((grant) => grant.revokedAt !== null).length;
  const names = [...new Set(carried.map((grant) => (grant.capability === "release.register" ? "release" : grant.capability === "deployment.observation.report" ? "report" : grant.capability)))];
  return h("span", { attrs: { title: carried.map((grant) => `${grant.capability}${grant.environmentId ? ` (${grant.environmentId})` : ""}${grant.revokedAt ? " revoked" : ""}`).join("\n") } }, `${credential.grantIds.length} · ${names.join(", ") || "none read"}`, revoked > 0 ? h("div", { class: "muted-text", text: `${revoked} revoked` }) : null);
}

function expiryCell(credential: MachineCredential): HTMLElement {
  const expiry = expiryText(credential);
  return h("span", null, h("span", { class: `expiry expiry-${expiry.tone}`, text: expiry.text }), h("div", { class: "muted-text" }, time(credential.expiresAt)));
}
