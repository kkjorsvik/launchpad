import type { MachineCredential, MachineGrant, MachineIdentity } from "../../api/contract";
import { bestEffort, listMachineCredentials, listMachineGrants, listMachineIdentities } from "../../api/data";
import { h, mount } from "../../lib/dom";
import { buildHash } from "../../lib/router";
import { humanize } from "../../lib/format";
import { identifier, time } from "../../ui/components";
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
export function renderMachineDetail(root: HTMLElement, context: PlatformContext, machineId: string): () => void {
  const controller = new AbortController();
  let disposed = false;
  let panel: SecretPanel | null = null;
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
        ([credentials, grants]) => h("div", null, credentials.length === 0 ? emptyBlock("No credentials issued", "Nothing can authenticate as this identity yet.") : credentialsTable(credentials, admin && active ? deps : null, onPanel), admin && active ? issueBlock(deps, grants, onPanel) : null),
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
    controller.abort();
  };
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

function credentialsTable(credentials: MachineCredential[], deps: MachineActionDeps | null, onPanel: (panel: SecretPanel) => void): HTMLElement {
  const columns = ["Credential", "State", "Issued", "Expires", "Last used", ...(deps ? ["Action"] : [])];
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
            h("th", { attrs: { scope: "row" } }, identifier(credential.id), credential.rotatedFrom ? h("div", { class: "muted-text", text: `Replaced ${credential.rotatedFrom}` }) : null),
            h("td", null, h("span", { class: `pill ${state === "active" ? "pill-active" : "pill-revoked"}`, text: state })),
            h("td", null, time(credential.createdAt, { relative: true })),
            h("td", null, time(credential.expiresAt)),
            h("td", null, time(credential.lastUsedAt, { relative: true })),
            deps ? h("td", null, credentialActions(deps, credential, state, onPanel)) : null,
          );
        }),
      ),
    ),
  );
}

