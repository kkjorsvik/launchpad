import { h, type Child } from "../lib/dom";

export type StepState = "done" | "current" | "todo" | "blocked";

export interface Step {
  id: string;
  label: string;
  state: StepState;
  /** One line saying what is needed, or what was found. */
  detail?: Child;
}

const stateText: Record<StepState, string> = { done: "Done", current: "Next", todo: "Not started", blocked: "Blocked" };

/**
 * A numbered, read-only list of steps for guided workflows. It is a plain
 * ordered list, so it reads correctly without styles, and each step states its
 * state in text as well as colour. The step that is next is marked
 * aria-current="step".
 */
export function stepper(steps: readonly Step[], label: string): HTMLElement {
  const list = h("ol", { class: "stepper", attrs: { "aria-label": label } });
  for (const step of steps) {
    const item = h(
      "li",
      { class: `step step-${step.state}`, attrs: { "data-step": step.id } },
      h("span", { class: "step-state", text: stateText[step.state] }),
      h("span", { class: "step-label", text: step.label }),
      step.detail ? h("span", { class: "step-detail" }, step.detail) : null,
    );
    if (step.state === "current") item.setAttribute("aria-current", "step");
    list.append(item);
  }
  return list;
}
