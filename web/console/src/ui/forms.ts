// Accessible form building blocks for the administrative pages. Every control
// has a visible label, a hint wired up with aria-describedby, and an error
// region that is announced when a check fails. Checks here are conveniences:
// the server validates everything again.
import { describeWriteError, type WriteContext } from "../api/errors";
import { h, type Child } from "../lib/dom";
import type { Check } from "../lib/validation";

let counter = 0;
const nextId = (prefix: string): string => `${prefix}-${(counter += 1)}`;

export interface Field<E extends HTMLElement = HTMLInputElement> {
  root: HTMLElement;
  control: E;
  /** Shows (or clears, with null) an error under the control and marks it invalid. */
  setError(message: string | null): void;
  /** The check that decides whether the field is acceptable. */
  check: () => Check;
}

interface CommonOptions {
  label: string;
  hint?: Child;
  /** Marks the field as required for assistive technology and in the label. */
  required?: boolean;
  check?: (value: string) => Check;
}

function wire<E extends HTMLInputElement | HTMLSelectElement>(root: HTMLElement, control: E, hint: Child, check: (value: string) => Check, required: boolean): Field<E> {
  const hintId = nextId("hint");
  const errorId = nextId("error");
  const hintElement = hint ? h("div", { class: "field-hint", attrs: { id: hintId } }, hint) : null;
  const errorElement = h("div", { class: "field-error", attrs: { id: errorId, role: "alert" } });
  errorElement.hidden = true;
  const describedBy = [hintElement ? hintId : null, errorId].filter(Boolean).join(" ");
  control.setAttribute("aria-describedby", describedBy);
  if (required) control.setAttribute("aria-required", "true");
  if (hintElement) root.append(hintElement);
  root.append(errorElement);
  const setError = (message: string | null): void => {
    errorElement.textContent = message ?? "";
    errorElement.hidden = message === null;
    if (message === null) control.removeAttribute("aria-invalid");
    else control.setAttribute("aria-invalid", "true");
  };
  // A stale error is cleared as soon as the person edits the value.
  control.addEventListener("input", () => {
    if (!errorElement.hidden) setError(null);
  });
  return { root, control, setError, check: () => check(control.value) };
}

export function textField(options: CommonOptions & { name: string; value?: string; type?: "text" | "search" | "number"; maxlength?: number; placeholder?: string; autocomplete?: string; readOnly?: boolean; min?: number; max?: number; monospace?: boolean }): Field {
  const id = nextId(`field-${options.name}`);
  const attrs: Record<string, string> = { id, name: options.name, type: options.type ?? "text", autocomplete: options.autocomplete ?? "off", spellcheck: "false" };
  if (options.maxlength) attrs.maxlength = String(options.maxlength);
  if (options.placeholder) attrs.placeholder = options.placeholder;
  if (options.required) attrs.required = "";
  if (options.min !== undefined) attrs.min = String(options.min);
  if (options.max !== undefined) attrs.max = String(options.max);
  if (options.readOnly) attrs.readonly = "";
  const control = h("input", { attrs, class: options.monospace ? "mono-input" : "" });
  control.value = options.value ?? "";
  const root = h("div", { class: "field" }, h("label", { attrs: { for: id }, text: options.required ? `${options.label} (required)` : options.label }), control);
  return wire(root, control, options.hint, (value) => options.check?.(value.trim()) ?? null, options.required === true);
}

export function selectField(options: CommonOptions & { name: string; options: readonly (readonly [string, string])[]; value?: string; disabled?: boolean }): Field<HTMLSelectElement> {
  const id = nextId(`field-${options.name}`);
  const attrs: Record<string, string> = { id, name: options.name };
  if (options.required) attrs.required = "";
  if (options.disabled) attrs.disabled = "";
  const control = h("select", { attrs });
  for (const [value, label] of options.options) control.append(h("option", { attrs: { value }, text: label }));
  control.value = options.value ?? options.options[0]?.[0] ?? "";
  const root = h("div", { class: "field" }, h("label", { attrs: { for: id }, text: options.required ? `${options.label} (required)` : options.label }), control);
  return wire(root, control, options.hint, (value) => options.check?.(value) ?? null, options.required === true);
}

export function checkboxField(options: { name: string; label: string; hint?: Child; checked?: boolean; disabled?: boolean }): { root: HTMLElement; control: HTMLInputElement } {
  const id = nextId(`field-${options.name}`);
  const attrs: Record<string, string> = { id, name: options.name, type: "checkbox" };
  if (options.disabled) attrs.disabled = "";
  const control = h("input", { attrs });
  control.checked = options.checked === true;
  const hintId = nextId("hint");
  if (options.hint) control.setAttribute("aria-describedby", hintId);
  const root = h("div", { class: "field field-check" }, h("label", { class: "check-label", attrs: { for: id } }, control, h("span", { text: options.label })), options.hint ? h("div", { class: "field-hint", attrs: { id: hintId } }, options.hint) : null);
  return { root, control };
}

/** A set of checkboxes sharing a legend, e.g. the environments to associate with a service. */
export function checkboxGroup(options: { legend: string; hint?: Child; options: readonly (readonly [string, string])[]; selected?: readonly string[]; empty?: Child }): { root: HTMLElement; values: () => string[]; boxes: HTMLInputElement[] } {
  const hintId = nextId("hint");
  const boxes: HTMLInputElement[] = [];
  const list = h("div", { class: "check-group" });
  for (const [value, label] of options.options) {
    const id = nextId("option");
    const box = h("input", { attrs: { id, type: "checkbox", value } });
    box.checked = options.selected?.includes(value) === true;
    boxes.push(box);
    list.append(h("label", { class: "check-label", attrs: { for: id } }, box, h("span", { text: label })));
  }
  if (boxes.length === 0 && options.empty) list.append(h("p", { class: "muted-text" }, options.empty));
  const root = h("fieldset", { class: "field field-group", attrs: options.hint ? { "aria-describedby": hintId } : {} }, h("legend", { text: options.legend }), list, options.hint ? h("div", { class: "field-hint", attrs: { id: hintId } }, options.hint) : null);
  return { root, boxes, values: () => boxes.filter((box) => box.checked).map((box) => box.value) };
}

/**
 * Runs every field's check, shows each error, and moves focus to the first
 * invalid control so a keyboard or screen-reader user lands on the problem.
 */
export function validateFields(fields: readonly Field<HTMLElement>[]): boolean {
  let first: HTMLElement | null = null;
  for (const field of fields) {
    const message = field.check();
    field.setError(message);
    if (message !== null && first === null) first = field.control;
  }
  first?.focus();
  return first === null;
}

export interface FormOptions {
  children: Child[];
  submitLabel: string;
  /** Label while the request is in flight. */
  busyLabel?: string;
  cancel?: { label: string; onClick: () => void };
  /** Called with the form when it is valid. Throw to report a server error under the form. */
  onSubmit: () => Promise<void>;
  /** Fields to validate before submitting. A function, for forms whose fields change (a destination's locator depends on its type). */
  fields?: readonly Field<HTMLElement>[] | (() => readonly Field<HTMLElement>[]);
  /** Extra checks that are not attached to one field; return a message to block submission. */
  validate?: () => string | null;
  context?: WriteContext;
}

export interface FormHandle {
  form: HTMLFormElement;
  /** Shows a server or validation problem above the buttons and moves focus to it. */
  showError(error: unknown): void;
  clearError(): void;
}

/**
 * A form that cannot be submitted twice, validates before sending, and reports
 * a failed request in an alert region with an actionable explanation.
 */
export function formBlock(options: FormOptions): FormHandle {
  const errorHost = h("div", { class: "form-error", attrs: { tabindex: "-1" } });
  errorHost.hidden = true;
  const submit = h("button", { class: "button button-primary", attrs: { type: "submit" }, text: options.submitLabel });
  const actions = h("div", { class: "form-actions" }, submit, options.cancel ? h("button", { class: "button button-secondary", attrs: { type: "button" }, text: options.cancel.label, on: { click: options.cancel.onClick } }) : null);
  const form = h("form", { class: "admin-form", attrs: { novalidate: "" } }, ...options.children, errorHost, actions);

  const clearError = (): void => {
    errorHost.hidden = true;
    errorHost.replaceChildren();
  };
  const showError = (error: unknown): void => {
    const described = typeof error === "string" ? { title: error, detail: "" } : describeWriteError(error, options.context);
    errorHost.hidden = false;
    errorHost.replaceChildren(h("div", { class: "state-block state-error", attrs: { role: "alert" } }, h("p", { class: "state-title", text: described.title }), described.detail ? h("p", { class: "state-detail", text: described.detail }) : null));
    errorHost.focus();
  };

  let busy = false;
  form.addEventListener("submit", (event) => {
    event.preventDefault();
    if (busy) return;
    clearError();
    if (options.fields && !validateFields(typeof options.fields === "function" ? options.fields() : options.fields)) return;
    const blocked = options.validate?.();
    if (blocked) {
      showError(blocked);
      return;
    }
    busy = true;
    submit.disabled = true;
    submit.setAttribute("aria-busy", "true");
    submit.textContent = options.busyLabel ?? "Working…";
    void options
      .onSubmit()
      .catch((error: unknown) => showError(error))
      .finally(() => {
        busy = false;
        submit.disabled = false;
        submit.removeAttribute("aria-busy");
        submit.textContent = options.submitLabel;
      });
  });

  return { form, showError, clearError };
}

/** A titled panel that holds a form, for pages that show the form beside other content. */
export function formPanel(title: string, intro: Child, form: HTMLElement, headingId = nextId("form-title")): HTMLElement {
  return h("section", { class: "form-panel", attrs: { "aria-labelledby": headingId } }, h("h3", { text: title, attrs: { id: headingId } }), intro ? h("div", { class: "section-intro" }, intro) : null, form);
}

/** A polite status line for the outcome of an action. Replaces its own previous message. */
export function statusLine(): { element: HTMLElement; success(message: string): void; clear(): void } {
  const element = h("div", { class: "status-line", attrs: { role: "status", "aria-live": "polite" } });
  element.hidden = true;
  return {
    element,
    success(message) {
      element.hidden = false;
      element.className = "status-line status-success";
      element.textContent = message;
    },
    clear() {
      element.hidden = true;
      element.textContent = "";
    },
  };
}

