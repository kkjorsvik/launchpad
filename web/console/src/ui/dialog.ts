import { h, type Child } from "../lib/dom";

export interface ConfirmOptions {
  title: string;
  /** What is about to happen, in a sentence. */
  summary: Child;
  /** What changes for people and systems if the person confirms. Shown as a list. */
  consequences: readonly string[];
  /** What does not change or cannot be undone, if that is worth saying. */
  note?: Child;
  confirmLabel: string;
  /** Styles the confirm button as destructive. */
  danger?: boolean;
  /** When set, the confirm button stays disabled until this exact text is typed (for terminal actions). */
  requireText?: { label: string; value: string };
  /** Extra content inside the dialog, such as a field the action needs. */
  extra?: Child;
  /** Called when the person presses confirm. Return false (after showing why) to keep the dialog open. */
  beforeConfirm?: () => boolean;
}

let counter = 0;

/**
 * An accessible modal confirmation. Focus starts on Cancel (the safe choice),
 * Tab stays inside the dialog, Escape cancels, and focus returns to whatever
 * opened it. Resolves true only when the person confirms.
 */
export function confirmAction(options: ConfirmOptions): Promise<boolean> {
  const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  const id = `confirm-${(counter += 1)}`;
  return new Promise<boolean>((resolve) => {
    const cancel = h("button", { class: "button button-secondary", attrs: { type: "button" }, text: "Cancel" });
    const confirm = h("button", { class: `button ${options.danger ? "button-danger" : "button-primary"}`, attrs: { type: "button" }, text: options.confirmLabel });
    let typed: HTMLInputElement | null = null;
    let typedBlock: HTMLElement | null = null;
    if (options.requireText) {
      const typedId = `${id}-typed`;
      typed = h("input", { attrs: { id: typedId, type: "text", autocomplete: "off", spellcheck: "false" } });
      typedBlock = h("div", { class: "field" }, h("label", { attrs: { for: typedId } }, "Type ", h("strong", { text: options.requireText.value }), ` to confirm (${options.requireText.label})`), typed);
      confirm.disabled = true;
      const expected = options.requireText.value;
      typed.addEventListener("input", () => {
        confirm.disabled = typed!.value.trim() !== expected;
      });
    }
    const panel = h(
      "div",
      { class: "dialog", attrs: { role: "dialog", "aria-modal": "true", "aria-labelledby": `${id}-title`, "aria-describedby": `${id}-body` } },
      h("h2", { class: "dialog-title", text: options.title, attrs: { id: `${id}-title` } }),
      h(
        "div",
        { class: "dialog-body", attrs: { id: `${id}-body` } },
        h("p", null, options.summary),
        h("p", { class: "dialog-lead", text: "If you continue:" }),
        h("ul", { class: "plain-list" }, ...options.consequences.map((consequence) => h("li", { text: consequence }))),
        options.note ? h("p", { class: "muted-text" }, options.note) : null,
        typedBlock,
        options.extra ?? null,
      ),
      h("div", { class: "form-actions" }, confirm, cancel),
    );
    const backdrop = h("div", { class: "dialog-backdrop" }, panel);

    const close = (answer: boolean): void => {
      document.removeEventListener("keydown", onKey, true);
      backdrop.remove();
      opener?.focus();
      resolve(answer);
    };
    const focusable = (): HTMLElement[] => [...panel.querySelectorAll<HTMLElement>("button, input")].filter((element) => !(element as HTMLButtonElement).disabled);
    const onKey = (event: KeyboardEvent): void => {
      if (event.key === "Escape") {
        event.preventDefault();
        event.stopPropagation();
        close(false);
      } else if (event.key === "Tab") {
        const items = focusable();
        if (items.length === 0) return;
        const first = items[0]!;
        const last = items[items.length - 1]!;
        const active = document.activeElement;
        if (!panel.contains(active)) {
          event.preventDefault();
          first.focus();
        } else if (event.shiftKey && active === first) {
          event.preventDefault();
          last.focus();
        } else if (!event.shiftKey && active === last) {
          event.preventDefault();
          first.focus();
        }
      }
    };
    cancel.addEventListener("click", () => close(false));
    confirm.addEventListener("click", () => {
      if (options.beforeConfirm && !options.beforeConfirm()) return;
      close(true);
    });
    backdrop.addEventListener("click", (event) => {
      if (event.target === backdrop) close(false);
    });
    document.addEventListener("keydown", onKey, true);
    document.body.append(backdrop);
    cancel.focus();
  });
}
