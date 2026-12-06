import type { ProviderConnection } from "../../api/contract";
import { getProviderConnection } from "../../api/data";
import { createProviderConnection, updateProviderConnection, type ProviderSettings } from "../../api/writes";
import { h, mount } from "../../lib/dom";
import { checkCredentialReference, checkGithubAppId, checkRequired } from "../../lib/validation";
import { checkboxField, formBlock, textField } from "../../ui/forms";
import { setFlash } from "../../ui/flash";
import { errorBlock, loadingBlock } from "../../ui/states";
import { isAbort } from "../services/shared";
import { providersHash, registeredBanner, type PlatformContext } from "../platform/shared";

/** The only provider type Launchpad ships. Its settings are exactly these; the server rejects anything else. */
const github = { type: "github", endpoint: "https://api.github.com", slot: "private_key" } as const;

const intro = h(
  "div",
  { class: "section-intro" },
  "A provider connection is settings Launchpad uses to talk to an outside system: here, GitHub, to check release commits against source control. ",
  h("strong", { text: "Saving checks the form of the values only." }),
  " Launchpad does not contact GitHub, read the credential, or test the connection.",
);

function render(root: HTMLElement, context: PlatformContext, signal: AbortSignal, existing: ProviderConnection | null): void {
  const back = h("a", { class: "back-link", attrs: { href: providersHash() }, text: "← All provider connections" });
  const name = textField({ name: "name", label: "Name", required: true, maxlength: 120, value: existing?.name ?? "", hint: "A label for people, for example “Corporate GitHub”. Not unique.", check: (value) => checkRequired(value, "Name") });
  const appId = textField({ name: "app_id", label: "GitHub App ID", required: true, monospace: true, value: existing?.configuration.app_id ?? "", hint: "The numeric App ID from the GitHub App's settings page.", check: checkGithubAppId });
  const endpoint = textField({ name: "endpoint", label: "API endpoint", readOnly: true, monospace: true, value: github.endpoint, hint: "Fixed. Launchpad supports only GitHub.com today." });
  const reference = textField({
    name: "private_key_reference",
    label: "Private key reference",
    required: true,
    monospace: true,
    placeholder: "file:/run/secrets/github-app.pem",
    hint: h(
      "span",
      null,
      h("strong", { text: "A reference, not the key." }),
      " Say where the server reads the GitHub App's private key from: ",
      h("code", { text: "env:NAME" }),
      " or ",
      h("code", { text: "file:/absolute/path" }),
      ". The key itself is never entered here, and the server never shows a saved reference back.",
      existing ? " Saving replaces every setting, so enter the reference again." : null,
    ),
    check: checkCredentialReference,
  });
  const enabled = checkboxField({ name: "enabled", label: "Enabled", checked: existing?.enabled ?? true, hint: "A disabled connection is kept but not used." });

  const handle = formBlock({
    children: [name.root, appId.root, endpoint.root, reference.root, enabled.root],
    fields: [name, appId, reference],
    submitLabel: existing ? "Save changes" : "Register connection",
    busyLabel: "Saving…",
    cancel: { label: "Cancel", onClick: () => context.navigate(providersHash()) },
    context: { conflict: "The connection was changed at the same moment. Reload and try again.", notFound: "This connection no longer exists. Go back to the list.", codes: { invalid_provider_connection: "A value was not accepted. Check the App ID and the reference format.", invalid_request_body: "The request was not accepted. Reload and try again." } },
    onSubmit: async () => {
      const settings: ProviderSettings = {
        name: name.control.value.trim(),
        providerType: github.type,
        enabled: enabled.control.checked,
        configuration: { app_id: appId.control.value.trim(), endpoint: github.endpoint },
        credentialReferences: { [github.slot]: reference.control.value.trim() },
      };
      const saved = existing ? await updateProviderConnection(existing.id, settings, signal) : await createProviderConnection(settings, signal);
      // The reference stays out of the page's state the moment it has been sent.
      reference.control.value = "";
      setFlash(existing ? `“${saved.name}” saved.` : `“${saved.name}” registered. Launchpad has not contacted GitHub.`);
      context.navigate(providersHash());
    },
  });
  mount(root, back, h("div", { class: "detail-header" }, h("div", null, h("p", { class: "eyebrow", text: "Administration" }), h("h2", { text: existing ? `Edit ${existing.name}` : "Register a provider connection" }))), registeredBanner("provider"), intro, handle.form);
  name.control.focus();
}

/** #/providers/new */
export function renderProviderCreate(root: HTMLElement, context: PlatformContext): () => void {
  const controller = new AbortController();
  render(root, context, controller.signal, null);
  return () => controller.abort();
}

/** #/providers/{id}/edit: a full replacement of the connection's settings. */
export function renderProviderEdit(root: HTMLElement, context: PlatformContext, connectionId: string): () => void {
  const controller = new AbortController();
  let disposed = false;
  const back = h("a", { class: "back-link", attrs: { href: providersHash() }, text: "← All provider connections" });

  async function load(): Promise<void> {
    mount(root, back, loadingBlock("Loading connection…"));
    try {
      const connection = await getProviderConnection(connectionId, controller.signal);
      if (disposed) return;
      render(root, context, controller.signal, connection);
    } catch (error) {
      if (disposed || isAbort(error)) return;
      mount(root, back, errorBlock(error, () => void load()));
    }
  }

  void load();
  return () => {
    disposed = true;
    controller.abort();
  };
}
