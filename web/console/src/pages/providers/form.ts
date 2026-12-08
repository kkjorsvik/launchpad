import type { ProviderConnection } from "../../api/contract";
import { bestEffort, getProviderConnection, listProviderConnections } from "../../api/data";
import { createProviderConnection, updateProviderConnection, type ProviderSettings } from "../../api/writes";
import { h, mount } from "../../lib/dom";
import { checkBaseUrl, checkEnvTokenReference, isSelfHosted, providerLabel, providerTypes } from "../../lib/scm";
import { checkCredentialReference, checkGithubAppId, checkRequired } from "../../lib/validation";
import { checkboxField, formBlock, selectField, textField } from "../../ui/forms";
import { setFlash } from "../../ui/flash";
import { errorBlock, loadingBlock } from "../../ui/states";
import { isAbort } from "../services/shared";
import { providersHash, registeredBanner, type PlatformContext } from "../platform/shared";
import { operatorChecklist } from "./operator";

/** GitHub's settings are fixed apart from the App ID; the server rejects anything else. */
const github = { type: "github", endpoint: "https://api.github.com", slot: "private_key" } as const;
const selfHostedSlot = "access_token";

const intro = h(
  "div",
  { class: "section-intro" },
  "A provider connection is settings Launchpad uses to talk to an outside source-control system, to check release commits and repositories. ",
  h("strong", { text: "Saving checks the form of the values only." }),
  " Launchpad does not contact the provider, read the credential, or test the connection, and the operator still has to set up the credential itself.",
);

function render(root: HTMLElement, context: PlatformContext, signal: AbortSignal, existing: ProviderConnection | null, others: readonly ProviderConnection[] | null): void {
  const back = h("a", { class: "back-link", attrs: { href: providersHash() }, text: "← All provider connections" });
  const name = textField({ name: "name", label: "Name", required: true, maxlength: 120, value: existing?.name ?? "", hint: "A label for people, for example “Corporate GitHub” or “Team Forgejo”. Not unique.", check: (value) => checkRequired(value, "Name") });
  const type = selectField({
    name: "provider_type",
    label: "Provider",
    required: true,
    disabled: existing !== null,
    options: providerTypes.map((t): [string, string] => [t, providerLabel(t)]),
    value: existing?.providerType ?? "github",
    hint: existing ? "The provider of a connection cannot be changed. Register another connection instead." : "GitHub uses a GitHub App. Forgejo and Gitea use a personal access token on your own installation.",
  });

  // GitHub
  const appId = textField({ name: "app_id", label: "GitHub App ID", required: true, monospace: true, value: existing?.providerType === "github" ? (existing.configuration.app_id ?? "") : "", hint: "The numeric App ID from the GitHub App's settings page.", check: checkGithubAppId });
  const endpoint = textField({ name: "endpoint", label: "API endpoint", readOnly: true, monospace: true, value: github.endpoint, hint: "Fixed. GitHub.com only." });
  const keyReference = textField({
    name: "private_key_reference",
    label: "Private key reference",
    required: true,
    monospace: true,
    placeholder: "file:/run/secrets/github-app.pem",
    hint: h("span", null, h("strong", { text: "A reference, not the key." }), " Say where the server reads the GitHub App's private key from: ", h("code", { text: "env:NAME" }), " or ", h("code", { text: "file:/absolute/path" }), ". The key itself is never entered here, and this console never shows a saved reference back.", existing ? " Saving replaces every setting, so enter the reference again." : null),
    check: checkCredentialReference,
  });

  // Forgejo and Gitea
  const duplicate = (value: string): boolean => (others ?? []).some((c) => c.id !== existing?.id && c.providerType === type.control.value && c.configuration.base_url === value);
  const baseUrl = textField({
    name: "base_url",
    label: "Installation base URL",
    required: true,
    monospace: true,
    placeholder: "https://scm.example.test:8443/git",
    value: existing && isSelfHosted(existing.providerType) ? (existing.configuration.base_url ?? "") : "",
    hint: h("span", null, "The root of the installation, not its API address: HTTPS, a lowercase host, an optional port, and an optional subpath, with no trailing slash, query or user information. Repositories must be linked with this same origin and path, for example ", h("code", { text: "https://scm.example.test:8443/git/team/repository" }), "."),
    check: (value) => checkBaseUrl(value) ?? (duplicate(value) ? "Another connection of this kind already uses this address. Use one connection per installation." : null),
  });
  const tokenReference = textField({
    name: "token_reference",
    label: "Access token reference",
    required: true,
    monospace: true,
    placeholder: "env:EXAMPLE_SCM_TOKEN",
    hint: h("span", null, h("strong", { text: "A reference, not the token." }), " The name of an environment variable in Launchpad's own process, written ", h("code", { text: "env:NAME" }), ". Never paste the token here: this console does not accept it, and this console never shows a saved reference back.", existing ? " Saving replaces every setting, so enter the reference again." : null),
    check: checkEnvTokenReference,
  });
  const enabled = checkboxField({ name: "enabled", label: "Enabled", checked: existing?.enabled ?? true, hint: "A disabled connection is kept but not used." });

  const githubFields = h("div", { class: "provider-fields" }, appId.root, endpoint.root, keyReference.root);
  const selfHostedFields = h("div", { class: "provider-fields" }, baseUrl.root, tokenReference.root);
  const checklistHost = h("div");
  const handle = formBlock({
    children: [name.root, type.root, githubFields, selfHostedFields, checklistHost, enabled.root],
    fields: () => (isSelfHosted(type.control.value) ? [name, baseUrl, tokenReference] : [name, appId, keyReference]),
    submitLabel: existing ? "Save changes" : "Register connection",
    busyLabel: "Saving…",
    cancel: { label: "Cancel", onClick: () => context.navigate(providersHash()) },
    context: { conflict: "The connection was changed at the same moment. Reload and try again.", notFound: "This connection no longer exists. Go back to the list.", codes: { invalid_provider_connection: "A value was not accepted. Check the address or App ID and the reference format.", unsupported_provider_type: "This installation does not support that provider.", invalid_request_body: "The request was not accepted. Reload and try again." } },
    onSubmit: async () => {
      const selected = type.control.value;
      const settings: ProviderSettings = isSelfHosted(selected)
        ? { name: name.control.value.trim(), providerType: selected, enabled: enabled.control.checked, configuration: { base_url: baseUrl.control.value.trim() }, credentialReferences: { [selfHostedSlot]: tokenReference.control.value.trim() } }
        : { name: name.control.value.trim(), providerType: github.type, enabled: enabled.control.checked, configuration: { app_id: appId.control.value.trim(), endpoint: github.endpoint }, credentialReferences: { [github.slot]: keyReference.control.value.trim() } };
      const saved = existing ? await updateProviderConnection(existing.id, settings, signal) : await createProviderConnection(settings, signal);
      // The reference stays out of the page's state the moment it has been sent.
      keyReference.control.value = "";
      tokenReference.control.value = "";
      setFlash(existing ? `“${saved.name}” saved.` : isSelfHosted(selected) ? `“${saved.name}” registered. Launchpad has not contacted ${providerLabel(selected)} and cannot tell whether the operator's token, allowlist entry and certificate trust are in place.` : `“${saved.name}” registered. Launchpad has not contacted GitHub.`);
      context.navigate(providersHash());
    },
  });

  const sync = (): void => {
    const selfHosted = isSelfHosted(type.control.value);
    githubFields.hidden = selfHosted;
    selfHostedFields.hidden = !selfHosted;
    mount(checklistHost, selfHosted ? operatorChecklist({ providerType: type.control.value, baseUrl: baseUrl.control.value.trim(), ...(existing ? { connectionId: existing.id, organizationId: existing.organizationId } : {}), open: existing === null }) : null);
  };
  type.control.addEventListener("change", sync);
  baseUrl.control.addEventListener("input", () => {
    if (isSelfHosted(type.control.value)) sync();
  });
  sync();

  mount(root, back, h("div", { class: "detail-header" }, h("div", null, h("p", { class: "eyebrow", text: "Administration" }), h("h2", { text: existing ? `Edit ${existing.name}` : "Register a provider connection" }))), registeredBanner("provider"), intro, handle.form);
  name.control.focus();
}

/** #/providers/new */
export function renderProviderCreate(root: HTMLElement, context: PlatformContext): () => void {
  const controller = new AbortController();
  let disposed = false;
  // Other connections are read only to warn about a repeated address; failing to read them must not block registering one.
  void bestEffort(() => listProviderConnections(controller.signal)).then((others) => {
    if (!disposed) render(root, context, controller.signal, null, others);
  });
  mount(root, loadingBlock("Loading…"));
  return () => {
    disposed = true;
    controller.abort();
  };
}

/** #/providers/{id}/edit: a full replacement of the connection's settings. */
export function renderProviderEdit(root: HTMLElement, context: PlatformContext, connectionId: string): () => void {
  const controller = new AbortController();
  let disposed = false;
  const back = h("a", { class: "back-link", attrs: { href: providersHash() }, text: "← All provider connections" });

  async function load(): Promise<void> {
    mount(root, back, loadingBlock("Loading connection…"));
    try {
      const [connection, others] = await Promise.all([getProviderConnection(connectionId, controller.signal), bestEffort(() => listProviderConnections(controller.signal))]);
      if (disposed) return;
      render(root, context, controller.signal, connection, others);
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
