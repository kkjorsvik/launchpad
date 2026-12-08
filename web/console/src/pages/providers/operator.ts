// What a Forgejo or Gitea connection needs OUTSIDE Launchpad's console before it can verify anything. Registering a
// connection saves its settings and nothing else: the token, the credential allowlist entry and the certificate trust
// belong to whoever operates Launchpad, and Launchpad cannot show whether they are in place. See
// platform/providers/SELF_HOSTED_SCM.md and platform/providers/RUNTIME_ROUTING.md.
import { h } from "../../lib/dom";
import { copyButton } from "../../ui/components";
import { providerLabel } from "../../lib/scm";

/**
 * The credential-allowlist entry the operator adds for one connection. It contains no secret: the reference names an
 * environment variable, and the values here are identifiers. `reference` is a placeholder because Launchpad never
 * returns the reference a connection was saved with.
 */
export function allowlistExample(input: { providerType: string; baseUrl: string; connectionId?: string; organizationId?: string; reference?: string }): string {
  return JSON.stringify(
    [{ organization_id: input.organizationId ?? "<your organization ID>", connection_id: input.connectionId ?? "<this connection's ID, shown once it is registered>", provider_type: input.providerType, slot: "access_token", reference: input.reference ?? "env:<the variable you registered>", base_url: input.baseUrl || "<the installation base URL>" }],
    null,
    2,
  );
}

export function operatorChecklist(input: { providerType: string; baseUrl: string; connectionId?: string; organizationId?: string; open?: boolean }): HTMLElement {
  const label = providerLabel(input.providerType);
  const example = allowlistExample(input);
  return h(
    "details",
    { class: "step-disclosure operator-checklist", attrs: input.open ? { open: "" } : {} },
    h("summary", { text: `What the operator must set up for ${label}` }),
    h("p", { class: "field-hint", text: "None of this is visible to, or done by, this console. Saving a connection checks the form of its settings only. A repository link verifies only once all of it is in place." }),
    h(
      "ol",
      { class: "plain-list config-steps" },
      h("li", null, h("strong", { text: "A dedicated read-only account and token. " }), `In ${label}, create an account that can read only the repositories Launchpad needs, and a personal access token with the read:repository scope (limit it to those repositories where ${label} allows). Basic authentication, passwords, OAuth and SSH keys are not supported.`),
      h("li", null, h("strong", { text: "Put the token in Launchpad's environment. " }), "Set it as an environment variable of the Launchpad process, and register only its name here as env:NAME. The token itself is never entered in this console, and this console never shows a saved reference back."),
      h("li", null, h("strong", { text: "Pin this exact base URL in the credential allowlist. " }), "The operator's allowlist must bind the token to the installation's exact base URL. Editing a connection here does not authorize the token for a new URL. An entry looks like this:"),
      h("li", null, h("strong", { text: "A private certificate authority. " }), "Certificate verification is mandatory and cannot be turned off. If the installation uses a private CA, the operator adds it to the process's trust store (on Unix, SSL_CERT_FILE or SSL_CERT_DIR). Administrators cannot change that from here."),
      h("li", null, h("strong", { text: "Restart Launchpad. " }), "Changes to the environment, the allowlist or the trust store take effect when the process restarts."),
      h("li", null, h("strong", { text: "One connection per installation. " }), "Register each Forgejo or Gitea installation separately, with its own token and allowlist entry. A link never falls back to another connection."),
      h("li", null, h("strong", { text: "Then assign and verify. " }), "On a service's page, route each repository link through its connection, then verify it. Verification checks that the repository, its default branch and the source directory exist. It says nothing about builds or deployments."),
    ),
    h("div", { class: "config-block" }, h("div", { class: "config-heading" }, h("h4", { text: "Allowlist entry (no secret in it)" }), copyButton(example, "Copy")), h("pre", { class: "config-text", attrs: { tabindex: "0", "aria-label": "Credential allowlist entry" } }, h("code", { text: example }))),
  );
}
