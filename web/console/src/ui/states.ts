import { describeError, type DescribedError } from "../api/errors";
import { h, type Child } from "../lib/dom";

export function loadingBlock(label: string): HTMLElement {
  return h("div", { class: "state-block state-loading", attrs: { role: "status", "aria-live": "polite" } }, h("span", { class: "spinner", attrs: { "aria-hidden": "true" } }), h("span", { text: label }));
}

export function emptyBlock(title: string, detail: Child, action?: HTMLElement): HTMLElement {
  return h("div", { class: "state-block state-empty" }, h("p", { class: "state-title", text: title }), h("p", { class: "state-detail" }, detail), action ?? null);
}

export function describedErrorBlock(described: DescribedError, retry?: () => void): HTMLElement {
  const unauthorized = described.kind === "forbidden";
  const signedOut = described.kind === "unauthenticated";
  const block = h(
    "div",
    { class: `state-block state-error${unauthorized ? " state-forbidden" : ""}`, attrs: { role: unauthorized || signedOut ? "status" : "alert" } },
    h("p", { class: "state-title", text: described.title }),
    h("p", { class: "state-detail", text: described.detail }),
  );
  if (signedOut) {
    block.append(h("a", { class: "button button-primary", attrs: { href: "/auth/login?return_to=%2Fconsole%2F" }, text: "Sign in" }));
  } else if (retry && !unauthorized) {
    block.append(h("button", { class: "button button-secondary", attrs: { type: "button" }, text: "Try again", on: { click: retry } }));
  }
  return block;
}

export function errorBlock(error: unknown, retry?: () => void): HTMLElement {
  return describedErrorBlock(describeError(error), retry);
}
