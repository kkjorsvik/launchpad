import { createMachineIdentity } from "../../api/writes";
import { h, mount } from "../../lib/dom";
import { checkMachineName } from "../../lib/validation";
import { setFlash } from "../../ui/flash";
import { formBlock, textField } from "../../ui/forms";
import { emptyBlock } from "../../ui/states";
import { machineHash, machinesHash, registeredBanner, type PlatformContext } from "../platform/shared";

/**
 * Create a machine identity (administrators). An identity can do nothing yet:
 * it still needs a source, grants and a credential, in that order, which its page
 * walks through. Creating it issues no secret.
 */
export function renderMachineCreate(root: HTMLElement, context: PlatformContext): () => void {
  const controller = new AbortController();
  const back = h("a", { class: "back-link", attrs: { href: machinesHash() }, text: "← All machine identities" });
  if (context.role !== "admin") {
    mount(root, back, emptyBlock("Only administrators can create machine identities", "Ask an organization administrator."));
    return () => undefined;
  }
  const name = textField({ name: "name", label: "Name", required: true, maxlength: 120, hint: "What this automation is, for example “GitHub Actions: checkout deploys”. Names are for people and can be changed later.", check: checkMachineName });
  const handle = formBlock({
    children: [name.root],
    fields: [name],
    submitLabel: "Create machine identity",
    busyLabel: "Creating…",
    cancel: { label: "Cancel", onClick: () => context.navigate(machinesHash()) },
    context: { codes: { invalid_machine_identity: "That name was not accepted. Use 1 to 120 characters without leading or trailing spaces." } },
    onSubmit: async () => {
      const created = await createMachineIdentity(name.control.value.trim(), controller.signal);
      setFlash("Machine identity created. It cannot do anything yet: register its source, add grants, then issue a credential.");
      context.navigate(machineHash(created.id));
    },
  });
  mount(
    root,
    back,
    h("div", { class: "detail-header" }, h("div", null, h("p", { class: "eyebrow", text: "Administration" }), h("h2", { text: "Create a machine identity" }))),
    registeredBanner("machine"),
    h("p", { class: "page-intro", text: "A machine identity is what a CI/CD pipeline authenticates as to register releases and report deployments. Creating one does not give it a credential." }),
    handle.form,
  );
  name.control.focus();
  return () => controller.abort();
}
