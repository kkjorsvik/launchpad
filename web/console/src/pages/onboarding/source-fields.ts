import { checkSourcePart } from "../../lib/validation";
import { selectField, textField, type Field } from "../../ui/forms";

const presets: readonly { value: string; label: string; system: string; instance: string }[] = [
  { value: "github-actions", label: "GitHub Actions", system: "github-actions", instance: "github.com" },
  { value: "woodpecker", label: "Woodpecker CI", system: "woodpecker", instance: "" },
  { value: "jenkins", label: "Jenkins", system: "jenkins", instance: "" },
  { value: "other", label: "Another CI system", system: "", instance: "" },
];

/**
 * The CI system and instance an identity will report from. They become the
 * identity's registered source, which can never be changed, and every report's
 * `source` must match them exactly, so the form says what each part means.
 */
export function sourceFields(): { children: HTMLElement[]; fields: () => Field<HTMLElement>[]; read: () => { system: string; instance: string } } {
  const ci = selectField({ name: "ci_system", label: "CI system", required: true, options: presets.map((preset): [string, string] => [preset.value, preset.label]), hint: "The system whose pipeline will send the reports." });
  const other = textField({ name: "system_other", label: "System name", required: true, monospace: true, maxlength: 128, placeholder: "gitlab-ci", hint: "Lowercase letters, digits, . _ and -.", check: (value) => checkSourcePart(value, "System") });
  const instance = textField({ name: "instance", label: "Instance", required: true, monospace: true, maxlength: 128, value: "github.com", hint: "Which installation of it, for example github.com or your own host name. Reports must name exactly this.", check: (value) => checkSourcePart(value, "Instance") });
  other.root.hidden = true;
  ci.control.addEventListener("change", () => {
    const preset = presets.find((item) => item.value === ci.control.value)!;
    other.root.hidden = preset.value !== "other";
    if (preset.instance) instance.control.value = preset.instance;
    else if (instance.control.value === "github.com") instance.control.value = "";
  });
  return {
    children: [ci.root, other.root, instance.root],
    fields: () => (other.root.hidden ? [instance] : [other, instance]),
    read: () => ({ system: ci.control.value === "other" ? other.control.value.trim() : ci.control.value, instance: instance.control.value.trim() }),
  };
}
