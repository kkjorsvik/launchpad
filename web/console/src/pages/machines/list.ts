import type { MachineIdentity } from "../../api/contract";
import { listMachineIdentities } from "../../api/data";
import { h, mount } from "../../lib/dom";
import { shortRunId } from "../../lib/format";
import { time } from "../../ui/components";
import { emptyBlock, errorBlock, loadingBlock } from "../../ui/states";
import { isAbort } from "../services/shared";
import { flashBanner } from "../../ui/flash";
import { machineHash, pageIntro, registeredBanner, type PlatformContext } from "../platform/shared";
import { reportingStatus } from "./status";

/** Machine identity inventory (administrators): who may report deployments, and whether they have. */
export function renderMachineList(root: HTMLElement, context: PlatformContext): () => void {
  const controller = new AbortController();
  let disposed = false;

  async function load(): Promise<void> {
    mount(root, loadingBlock("Loading machine identities…"));
    try {
      const identities = await listMachineIdentities(controller.signal);
      if (disposed) return;
      mount(root, flashBanner(), pageIntro("Identities your CI/CD systems use to report deployments and register releases. Open one to manage its source, grants and credentials."), registeredBanner("machine"), context.role === "admin" ? h("p", { class: "page-actions" }, h("a", { class: "button button-primary", attrs: { href: "#/machines/new" }, text: "Create a machine identity" })) : null, identities.length === 0 ? empty() : table(identities));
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
  return emptyBlock("No machine identities are registered", "Create one and issue it a credential so a pipeline can report deployments. Deployment reports are rejected without one.");
}

function table(identities: MachineIdentity[]): HTMLElement {
  const columns = ["Identity", "Source", "Reporting status", "Last authenticated"];
  return h(
    "div",
    { class: "table-wrap" },
    h(
      "table",
      { class: "data-table machines-table" },
      h("caption", { class: "visually-hidden", text: "Machine identities" }),
      h("thead", null, h("tr", null, ...columns.map((column) => h("th", { text: column, attrs: { scope: "col" } })))),
      h(
        "tbody",
        null,
        ...[...identities].sort((a, b) => a.name.localeCompare(b.name)).map((identity) =>
          h(
            "tr",
            { class: "machine-row", attrs: { "data-machine-id": identity.id } },
            h("th", { attrs: { scope: "row" } }, h("a", { class: "row-link", attrs: { href: machineHash(identity.id) }, text: identity.name }), h("div", { class: "muted-text", attrs: { title: identity.id }, text: shortRunId(identity.id) })),
            h("td", null, identity.source ? h("span", null, identity.source.system, h("span", { class: "muted-text", text: ` · ${identity.source.instance}` })) : h("span", { class: "muted-text", text: "Not registered" })),
            h("td", null, reportingStatus(identity)),
            h("td", null, time(identity.lastUsedAt, { relative: true })),
          ),
        ),
      ),
    ),
  );
}
