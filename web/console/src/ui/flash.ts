import { h } from "../lib/dom";

// A one-shot message that survives a single navigation, for "created" and "saved"
// confirmations. It is a plain in-memory string: it holds a sentence the page
// itself wrote, never data from the server and never a secret.
let pending: string | null = null;

export function setFlash(message: string): void {
  pending = message;
}

/** Returns the message once, then forgets it. */
export function takeFlash(): string | null {
  const message = pending;
  pending = null;
  return message;
}

/** A polite, dismissible-by-navigation success line for the top of a page, or null if nothing is pending. */
export function flashBanner(): HTMLElement | null {
  const message = takeFlash();
  return message === null ? null : h("div", { class: "status-line status-success", attrs: { role: "status", "aria-live": "polite" }, text: message });
}
