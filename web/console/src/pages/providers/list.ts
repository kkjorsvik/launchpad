import type { DestinationBinding, ProviderConnection } from "../../api/contract";
import { bestEffort, listAllDestinationBindings, listProviderConnections } from "../../api/data";
import { h, mount } from "../../lib/dom";
import { humanize } from "../../lib/format";
import { identifier, time } from "../../ui/components";
import { confirmAction } from "../../ui/dialog";
import { flashBanner, setFlash } from "../../ui/flash";
import { describedErrorBlock } from "../../ui/states";
import { describeWriteError } from "../../api/errors";
import { disableProviderConnection } from "../../api/writes";
import { emptyBlock, errorBlock, loadingBlock } from "../../ui/states";
import { isAbort } from "../services/shared";
import { destinationHash, pageIntro, registeredBanner, statePill, type PlatformContext } from "../platform/shared";
import { isSelfHosted, providerLabel } from "../../lib/scm";
import { operatorChecklist } from "./operator";

/**
 * Provider connection inventory (administrators). Shows what is registered and
 * how complete the registration is. Credential references are summarized by
 * slot and kind only: the reference text (a file path or variable name) is not
 * displayed, and the API never returns secret material.
 */
export function renderProviderList(root: HTMLElement, context: PlatformContext): () => void {
  const controller = new AbortController();
  let disposed = false;

  async function load(): Promise<void> {
    mount(root, loadingBlock("Loading provider connections…"));
    try {
      const connections = await listProviderConnections(controller.signal);
      if (disposed) return;
      // Which destinations use a connection is a nicety: failing to load it must not hide the inventory.
      const loaded = connections.length > 0 ? await bestEffort(() => listAllDestinationBindings({}, controller.signal)) : null;
      const bindings = loaded?.items ?? null;
      const partial = loaded !== null && !loaded.complete;
      if (disposed) return;
      mount(root, flashBanner(), pageIntro("Source-control providers an administrator has registered with Launchpad, used to verify release commits and linked repositories. GitHub, Forgejo and Gitea are supported; register one connection per installation."), registeredBanner("provider"), h("p", { class: "page-actions" }, h("a", { class: "button button-primary", attrs: { href: "#/providers/new" }, text: "Register a provider connection" })), connections.length === 0 ? empty() : list(connections, bindings, context, partial));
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

function empty(): HTMLElement {
  return emptyBlock("No provider connections are registered", "Without one, features that need a provider (for example verifying linked repositories and release commits) are not available. A connection is also useless until the operator sets up its credential.");
}

function list(connections: ProviderConnection[], bindings: DestinationBinding[] | null, context: PlatformContext, partial: boolean): HTMLElement {
  return h("ul", { class: "provider-list plain-list" }, ...[...connections].sort((a, b) => a.providerType.localeCompare(b.providerType) || a.name.localeCompare(b.name)).map((connection) => h("li", null, card(connection, bindings, context, partial))));
}

function configurationStatus(connection: ProviderConnection): HTMLElement {
  const slots = connection.credentialSlots.length;
  return h(
    "ul",
    { class: "plain-list status-list" },
    h("li", { text: connection.enabled ? "Enabled: Launchpad may use it for the capabilities below." : "Disabled: kept for reference and not used." }),
    h("li", { text: slots === 0 ? "No credential references are registered." : `${slots} credential reference${slots === 1 ? "" : "s"} registered. Launchpad has not read or tested ${slots === 1 ? "it" : "them"} here.` }),
    h("li", { text: "Settings passed validation when they were saved. That is a check of form, not of connectivity or permissions." }),
    isSelfHosted(connection.providerType) ? h("li", { text: "Whether the operator set the token, pinned this base URL in the credential allowlist and trusted its certificate authority is not visible here. A repository link routed through this connection shows the result when it is verified." }) : null,
  );
}

function card(connection: ProviderConnection, bindings: DestinationBinding[] | null, context: PlatformContext, partial: boolean): HTMLElement {
  const configuration = Object.entries(connection.configuration).sort(([a], [b]) => a.localeCompare(b));
  const used = bindings?.filter((binding) => binding.executionConnectionId === connection.id) ?? [];
  return h(
    "article",
    { class: "artifact-card provider-card", attrs: { "aria-labelledby": `provider-${connection.id}`, "data-provider-id": connection.id } },
    h("div", { class: "artifact-card-header" }, h("h2", { class: "artifact-card-title", text: connection.name, attrs: { id: `provider-${connection.id}` } }), statePill(connection.enabled, "Enabled", "Disabled")),
    h(
      "dl",
      { class: "facts" },
      h("dt", { text: "Provider type" }),
      h("dd", null, providerLabel(connection.providerType), " ", h("code", { text: connection.providerType })),
      h("dt", { text: "Connection ID" }),
      h("dd", null, identifier(connection.id)),
      h("dt", { text: "Configuration status" }),
      h("dd", null, configurationStatus(connection)),
      h("dt", { text: "Capabilities" }),
      h("dd", null, connection.capabilities.length === 0 ? h("span", { class: "muted-text", text: "None" }) : h("span", { class: "tag-row" }, ...connection.capabilities.map((capability) => h("span", { class: "artifact-type-tag", text: humanize(capability), attrs: { title: capability } }))), h("p", { class: "field-hint", text: "What this kind of provider can do. It is not a statement that it is working." })),
      h("dt", { text: "Settings" }),
      h("dd", null, configuration.length === 0 ? h("span", { class: "muted-text", text: "None" }) : h("ul", { class: "plain-list" }, ...configuration.map(([key, value]) => h("li", null, h("span", { class: "muted-text", text: `${key} ` }), h("code", { class: "locator-value", text: value }))))),
      h("dt", { text: "Credential references" }),
      h("dd", null, connection.credentialSlots.length === 0 ? h("span", { class: "muted-text", text: "None" }) : h("ul", { class: "plain-list" }, ...connection.credentialSlots.map((slot) => h("li", null, h("code", { text: slot.slot }), h("span", { class: "muted-text", text: ` ${slot.referenceKind} reference configured (not shown)` })))), h("p", { class: "field-hint", text: "Only the slot and kind are shown. Launchpad never returns secret values, and does not display where they are read from." })),
      h("dt", { text: "Used by destinations" }),
      h("dd", null, usedBy(used, bindings === null, context, partial)),
      h("dt", { text: "Last changed" }),
      h("dd", null, time(connection.updatedAt, { relative: true }), h("span", { class: "muted-text", text: ` by ${connection.updatedBy || "unknown"}` })),
    ),
    isSelfHosted(connection.providerType) ? operatorChecklist({ providerType: connection.providerType, baseUrl: connection.configuration.base_url ?? "", connectionId: connection.id, organizationId: connection.organizationId }) : null,
    actions(connection, used, context),
  );
}

function actions(connection: ProviderConnection, used: DestinationBinding[], context: PlatformContext): HTMLElement {
  const problem = h("div", { class: "form-error", attrs: { tabindex: "-1" } });
  problem.hidden = true;
  const bar = h("div", { class: "detail-actions" }, h("a", { class: "button button-secondary", attrs: { href: `#/providers/${encodeURIComponent(connection.id)}/edit`, "aria-label": `Edit ${connection.name}` }, text: "Edit" }));
  if (connection.enabled) {
    const disable = h("button", {
      class: "button button-danger-quiet",
      attrs: { type: "button", "aria-label": `Disable ${connection.name}` },
      text: "Disable",
      on: {
        click: () => {
          void (async () => {
            const confirmed = await confirmAction({
              title: `Disable “${connection.name}”?`,
              summary: "The connection stays on record but is no longer used.",
              consequences: [
                `Anything that relies on this connection's capabilities (${connection.capabilities.join(", ") || "none listed"}) stops working until it is enabled again. For source verification, that means new releases cannot have their commits checked.`,
                used.length > 0 ? `${used.length} destination${used.length === 1 ? " names" : "s name"} this connection for execution, and the server will refuse changes that depend on a disabled connection.` : "No registered destination names this connection.",
                "The saved settings are kept. To enable it again, edit it and tick Enabled (you will re-enter the credential reference).",
              ],
              confirmLabel: "Disable connection",
              danger: true,
            });
            if (!confirmed) return;
            disable.disabled = true;
            try {
              await disableProviderConnection(connection.id);
              setFlash(`“${connection.name}” disabled.`);
              context.navigate("#/providers");
            } catch (error) {
              disable.disabled = false;
              problem.hidden = false;
              problem.replaceChildren(describedErrorBlock(describeWriteError(error)));
              problem.focus();
            }
          })();
        },
      },
    });
    bar.append(disable);
  }
  return h("div", { class: "detail-admin" }, bar, problem);
}

function usedBy(used: DestinationBinding[], unknown: boolean, context: PlatformContext, partial: boolean): HTMLElement {
  if (unknown) return h("span", { class: "muted-text", text: "Could not be loaded." });
  const caveat = partial ? h("p", { class: "field-hint", text: "Only the first destinations were checked; there are more." }) : null;
  if (used.length === 0) return h("span", null, h("span", { class: "muted-text", text: partial ? "None of the destinations checked reference this connection." : "No destination references this connection." }), caveat);
  return h("div", null, h("ul", { class: "plain-list" }, ...used.map((binding) => h("li", null, h("a", { attrs: { href: destinationHash(binding.id) }, text: `${context.directory.serviceName(binding.serviceId)} · ${context.directory.environmentName(binding.environmentId)}` })))), caveat);
}
