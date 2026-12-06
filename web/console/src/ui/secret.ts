import { h } from "../lib/dom";

/**
 * Shows a credential secret exactly once, in the response to the request that
 * issued it. The value lives only as text in this panel's DOM: it is never
 * written to storage, the address, history state, the document title, or the
 * console. It is erased when the person dismisses the panel, when the address
 * changes, and when the page is hidden, and nothing that re-renders afterwards
 * has it. If the panel is lost before the secret is stored, the only recovery is
 * to revoke the credential and issue a new one.
 */
export interface SecretPanel {
  element: HTMLElement;
  /** Erases the secret and removes the panel. Safe to call more than once. */
  dispose(): void;
}

export function secretPanel(options: { heading: string; secret: string; onDismiss?: () => void }): SecretPanel {
  let secret: string | null = options.secret;
  const code = h("code", { class: "secret-value", attrs: { id: "issued-secret", tabindex: "-1" } });
  code.textContent = secret;
  const copyStatus = h("span", { class: "muted-text", attrs: { role: "status", "aria-live": "polite" } });
  const copy = h("button", {
    class: "button button-secondary",
    attrs: { type: "button" },
    text: "Copy secret",
    on: {
      click: () => {
        if (secret === null || !navigator.clipboard) {
          copyStatus.textContent = "Copying is not available here. Select the secret and copy it.";
          return;
        }
        navigator.clipboard.writeText(secret).then(
          () => {
            copyStatus.textContent = "Copied to the clipboard.";
          },
          () => {
            copyStatus.textContent = "Could not copy. Select the secret and copy it.";
          },
        );
      },
    },
  });
  const dismiss = h("button", { class: "button button-primary", attrs: { type: "button" }, text: "I have stored it. Hide the secret" });
  const element = h(
    "section",
    { class: "secret-panel", attrs: { role: "alert", "aria-labelledby": "secret-heading", "data-secret-panel": "" } },
    h("h3", { text: options.heading, attrs: { id: "secret-heading" } }),
    h("p", null, h("strong", { text: "This is the only time the secret is shown." }), " Launchpad stores only a verifier, so it cannot show it again. Copy it into your secret store now."),
    code,
    h("div", { class: "form-actions" }, copy, dismiss, copyStatus),
    h("p", { class: "muted-text", text: "If you lose it, revoke this credential and issue a new one. Do not paste it into tickets, chat or source control." }),
  );

  const dispose = (): void => {
    secret = null;
    code.textContent = "";
    element.remove();
    window.removeEventListener("hashchange", dispose);
    window.removeEventListener("pagehide", dispose);
  };
  dismiss.addEventListener("click", () => {
    dispose();
    options.onDismiss?.();
  });
  // Leaving the page for any reason erases it. Nothing keeps a copy to restore.
  window.addEventListener("hashchange", dispose);
  window.addEventListener("pagehide", dispose);
  return { element, dispose };
}
