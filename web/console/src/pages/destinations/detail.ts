import type { BindingRevision, DestinationBinding } from "../../api/contract";
import { bestEffort, getDestinationBinding, listBindingRevisions, listObservations, listProviderConnections } from "../../api/data";
import { h, mount } from "../../lib/dom";
import { buildHash } from "../../lib/router";
import { identifier, time } from "../../ui/components";
import { confirmAction } from "../../ui/dialog";
import { flashBanner } from "../../ui/flash";
import { disableDestinationBinding } from "../../api/writes";
import { facts } from "../../ui/evidence";
import { describeError, describeWriteError } from "../../api/errors";
import { setFlash } from "../../ui/flash";
import { describedErrorBlock, emptyBlock, errorBlock, loadingBlock } from "../../ui/states";
import { asyncSection, deploymentsTable, isAbort, observedNote, section } from "../services/shared";
import { destinationHash, destinationsHash, environmentLabel, locatorText, providersHash, registeredBanner, serviceLink, statePill, type PlatformContext } from "../platform/shared";
import { changedFields } from "./history";

const revisionPage = 50;
const recentDeployments = 5;

/**
 * One registered destination: its current settings, the immutable history of
 * every revision, and the deployments reported for the same service and
 * environment. Registered configuration is kept visibly apart from what
 * pipelines reported, and neither is evidence about the real infrastructure.
 */
export function renderDestinationDetail(root: HTMLElement, context: PlatformContext, bindingId: string): () => void {
  const controller = new AbortController();
  let disposed = false;
  const back = h("a", { class: "back-link", attrs: { href: destinationsHash() }, text: "← All destinations" });

  async function load(): Promise<void> {
    mount(root, back, loadingBlock("Loading destination…"));
    try {
      const binding = await getDestinationBinding(bindingId, controller.signal);
      if (disposed) return;
      const connections = binding.executionConnectionId ? await bestEffort(() => listProviderConnections(controller.signal)) : null;
      if (disposed) return;
      render(binding, connections?.find((connection) => connection.id === binding.executionConnectionId)?.name);
    } catch (error) {
      if (disposed || isAbort(error)) return;
      mount(root, back, errorBlock(error, () => void load()));
    }
  }

  function render(binding: DestinationBinding, connectionName: string | undefined): void {
    const { directory } = context;
    const historyHost = h("div", { class: "section-host" });
    const deploymentsHost = h("div", { class: "section-host" });
    const serviceName = directory.serviceName(binding.serviceId);

    mount(
      root,
      back,
      flashBanner(),
      h("div", { class: "detail-header" }, h("div", null, h("p", { class: "eyebrow", text: "Registered destination" }), h("h2", { text: `${serviceName} · ${directory.environmentName(binding.environmentId)}` })), adminActions(binding, context)),
      registeredBanner("destination"),
      section("Registered settings", "settings", null, settingsFacts(binding, connectionName, context)),
      section("Revision history", "history", "Every change appends a revision. Revisions are immutable and are never edited or deleted, so this is the full record of what was registered and when. The “changes” column is computed here from consecutive revisions.", historyHost),
      section("Reported deployments for this service and environment", "deployments", observedNote(), deploymentsHost),
    );

    revisionHistory(historyHost, binding, controller.signal);
    asyncSection(
      deploymentsHost,
      "Loading deployments…",
      () => listObservations({ service_id: binding.serviceId, environment_id: binding.environmentId }, null, controller.signal, recentDeployments),
      (page) =>
        page.items.length === 0
          ? emptyBlock("No deployments have been reported here", "Nothing has been reported for this service and environment yet.")
          : h("div", null, deploymentsTable(page.items, directory), h("p", { class: "section-link" }, h("a", { attrs: { href: buildHash(["deployments"], { service_id: binding.serviceId, environment_id: binding.environmentId }) }, text: page.nextAfter ? "View all reported deployments →" : "Open in Deployments →" }))),
      controller.signal,
    );
  }

  void load();
  return () => {
    disposed = true;
    controller.abort();
  };
}

function settingsFacts(binding: DestinationBinding, connectionName: string | undefined, context: PlatformContext): HTMLElement {
  const { directory } = context;
  const connection = binding.executionConnectionId
    ? h("span", null, h("a", { attrs: { href: providersHash() }, text: connectionName ?? binding.executionConnectionId }), connectionName ? h("span", { class: "muted-text", text: ` · ${binding.executionConnectionId}` }) : null)
    : h("span", { class: "muted-text", text: "None. No provider connection is attached to this destination." });
  return facts([
    ["Service", h("span", null, serviceLink(directory, binding.serviceId), h("span", { class: "muted-text", text: ` · ${binding.serviceId}` }))],
    ["Environment", h("span", null, h("a", { attrs: { href: buildHash(["deployments"], { service_id: binding.serviceId, environment_id: binding.environmentId }), title: "Reported deployments to this environment" } }, environmentLabel(directory, binding.environmentId)), h("span", { class: "muted-text", text: ` · ${binding.environmentId}` }))],
    ["Destination type", h("code", { text: binding.destinationType })],
    ["Locator", locatorText(binding.locator)],
    ["State", h("span", null, statePill(binding.enabled, "Enabled", "Disabled"), h("span", { class: "muted-text", text: binding.enabled ? " Acceptable for new work. Not checked against the real destination." : " Kept for history. Not acceptable for new work." }))],
    ["Execution connection", connection],
    ["Binding ID", identifier(binding.id)],
    ["Current revision", `${binding.revision}`],
    ["Created", h("span", null, time(binding.createdAt, { relative: true }), h("span", { class: "muted-text", text: ` by ${binding.createdBy || "unknown"}` }))],
    ["Last changed", h("span", null, time(binding.updatedAt, { relative: true }), h("span", { class: "muted-text", text: ` by ${binding.updatedBy || "unknown"}` }))],
  ]);
}

/** Oldest first, as the API serves it; later pages are fetched on request. */
function revisionHistory(host: HTMLElement, binding: DestinationBinding, signal: AbortSignal): void {
  const tbody = h("tbody");
  const footer = h("div", { class: "list-footer" });
  let previous: BindingRevision | null = null;
  let shown = 0;
  const columns = ["Revision", "Written", "By", "Settings", "State", "Changes"];

  const fetchPage = async (after: number | null): Promise<void> => {
    footer.replaceChildren(loadingBlock("Loading revisions…"));
    try {
      const page = await listBindingRevisions(binding.id, after, signal, revisionPage);
      if (signal.aborted) return;
      for (const revision of page.revisions) {
        const changes = previous === null ? ["created"] : changedFields(previous, revision);
        tbody.append(
          h(
            "tr",
            { class: "revision-row", attrs: { "data-revision": `${revision.revision}` } },
            h("th", { attrs: { scope: "row" } }, `${revision.revision}`, revision.revision === binding.revision ? h("span", { class: "kind-tag", text: "current" }) : null),
            h("td", null, time(revision.createdAt, { relative: true })),
            h("td", null, revision.createdBy || "—"),
            h("td", null, h("span", { class: "destination-type", text: revision.destinationType }), locatorText(revision.locator)),
            h("td", null, statePill(revision.enabled, "Enabled", "Disabled")),
            h("td", null, changes.length === 0 ? h("span", { class: "muted-text", text: "No setting changed" }) : h("ul", { class: "plain-list change-list" }, ...changes.map((change) => h("li", { text: change })))),
          ),
        );
        previous = revision;
      }
      shown += page.revisions.length;
      footer.replaceChildren(h("span", { class: "muted-text", text: `${shown} revision${shown === 1 ? "" : "s"} shown, oldest first` }));
      if (page.nextAfterRevision !== null) {
        const next = page.nextAfterRevision;
        footer.append(h("button", { class: "button button-secondary", attrs: { type: "button" }, text: "Show more", on: { click: () => void fetchPage(next) } }));
      }
    } catch (error) {
      if (signal.aborted || isAbort(error)) return;
      footer.replaceChildren(describedErrorBlock(describeError(error), () => void fetchPage(after)));
    }
  };

  mount(
    host,
    h(
      "div",
      { class: "table-wrap" },
      h("table", { class: "data-table revisions-table" }, h("caption", { class: "visually-hidden", text: "Immutable revisions of this destination, oldest first" }), h("thead", null, h("tr", null, ...columns.map((column) => h("th", { text: column, attrs: { scope: "col" } })))), tbody),
    ),
    footer,
  );
  void fetchPage(null);
}


/** Revise and disable. Both write to the server, which enforces who may do it. */
function adminActions(binding: DestinationBinding, context: PlatformContext): HTMLElement | null {
  if (context.role !== "admin") return null;
  const problem = h("div", { class: "form-error", attrs: { tabindex: "-1" } });
  problem.hidden = true;
  const actions = h("div", { class: "detail-actions" }, h("a", { class: "button button-secondary", attrs: { href: `#/destinations/${encodeURIComponent(binding.id)}/edit` }, text: "Revise settings" }));
  if (binding.enabled) {
    const disable = h("button", {
      class: "button button-danger-quiet",
      attrs: { type: "button" },
      text: "Disable",
      on: {
        click: () => {
          void (async () => {
            const confirmed = await confirmAction({
              title: "Disable this destination?",
              summary: `The destination for ${context.directory.serviceName(binding.serviceId)} in ${context.directory.environmentName(binding.environmentId)} will be recorded as disabled.`,
              consequences: [
                "It stops being acceptable for new work. A disabled destination is flagged as such when a deployment report refers to it.",
                "A new revision is added to its history, with your name and the time. Nothing is deleted.",
                "Nothing running anywhere changes: Launchpad does not deploy to or manage the infrastructure it names.",
              ],
              note: "You can enable it again later by revising its settings.",
              confirmLabel: "Disable destination",
              danger: true,
            });
            if (!confirmed) return;
            disable.disabled = true;
            try {
              await disableDestinationBinding(binding.id, binding.revision);
              setFlash(`Destination disabled. It is now revision ${binding.revision + 1}.`);
              context.navigate(destinationHash(binding.id));
            } catch (error) {
              disable.disabled = false;
              problem.hidden = false;
              problem.replaceChildren(describedErrorBlock(describeWriteError(error, { conflict: `This destination changed after you opened it, so nothing was disabled. Reload to see revision ${binding.revision}'s successor, then try again.` })));
              problem.focus();
            }
          })();
        },
      },
    });
    actions.append(disable);
  }
  return h("div", { class: "detail-admin" }, actions, problem);
}
