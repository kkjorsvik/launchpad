import type { MachineCredential, MachineGrant, MachineIdentity } from "../../api/contract";
import { listMachineCredentials, listMachineGrants, listMachineIdentities } from "../../api/data";
import { h, mount } from "../../lib/dom";
import { buildHash } from "../../lib/router";
import { humanize } from "../../lib/format";
import { identifier, time } from "../../ui/components";
import { facts } from "../../ui/evidence";
import { emptyBlock, errorBlock, loadingBlock } from "../../ui/states";
import { asyncSection, isAbort, section } from "../services/shared";
import { environmentLabel, machinesHash, registeredBanner, serviceLink, type PlatformContext } from "../platform/shared";
import { credentialState, reportingStatus } from "./status";

/**
 * One machine identity: when it last reported, what it is allowed to report
 * for, and the metadata of its credentials. There is no single-identity
 * endpoint, so the identity is found in the list. The console never calls the
 * issue or rotate routes, so no secret can appear here.
 */
export function renderMachineDetail(root: HTMLElement, context: PlatformContext, machineId: string): () => void {
  const controller = new AbortController();
  let disposed = false;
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
    const grantsHost = h("div", { class: "section-host" });
    const credentialsHost = h("div", { class: "section-host" });
    mount(
      root,
      back,
      h("div", { class: "detail-header" }, h("div", null, h("p", { class: "eyebrow", text: "Machine identity" }), h("h2", { text: identity.name }))),
      registeredBanner("machine"),
      section("Reporting", "reporting", null, identityFacts(identity)),
      section("Allowed to report for", "grants", "Grants say what this identity may do. A grant is permission, not a record that anything happened.", grantsHost),
      section("Credentials", "credentials", "Metadata only. A credential’s secret is shown once, when it is issued, and cannot be retrieved afterwards.", credentialsHost),
    );
    asyncSection(
      grantsHost,
      "Loading grants…",
      () => listMachineGrants(identity.id, controller.signal),
      (grants) => (grants.length === 0 ? emptyBlock("No grants", "This identity is not allowed to register releases or report deployments.") : grantsTable(grants, context)),
      controller.signal,
    );
    asyncSection(
      credentialsHost,
      "Loading credentials…",
      () => listMachineCredentials(identity.id, controller.signal),
      (credentials) => (credentials.length === 0 ? emptyBlock("No credentials issued", "Nothing can authenticate as this identity yet.") : credentialsTable(credentials)),
      controller.signal,
    );
  }

  void load();
  return () => {
    disposed = true;
    controller.abort();
  };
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

function grantsTable(grants: MachineGrant[], context: PlatformContext): HTMLElement {
  const { directory } = context;
  const columns = ["Capability", "Service", "Environment", "Granted", "State"];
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
          ),
        ),
      ),
    ),
  );
}

function credentialsTable(credentials: MachineCredential[]): HTMLElement {
  const columns = ["Credential", "State", "Issued", "Expires", "Last used"];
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
          );
        }),
      ),
    ),
  );
}
