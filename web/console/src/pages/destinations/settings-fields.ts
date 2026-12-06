// The settings of a destination: its type, its locator fields (which differ per
// type) and its execution connection. Shared by the destination pages and the
// onboarding workflow so the three supported types are described in one place.
// Every check mirrors platform/destinations/validate.go; the server decides.
import type { DestinationSettings, ProviderConnection } from "../../api/contract";
import { h } from "../../lib/dom";
import { checkAccountId, checkBucket, checkClusterId, checkEcsName, checkNamespace, checkRegion, checkS3Prefix, checkWorkloadKind, checkWorkloadName, workloadKinds, type Check } from "../../lib/validation";
import { checkboxField, selectField, textField, type Field } from "../../ui/forms";

interface LocatorFieldSpec {
  key: string;
  /** The form control's name. Kept stable because tests and password managers key on it. */
  inputName: string;
  label: string;
  hint: string;
  required: boolean;
  options?: readonly string[];
  check: (value: string) => Check;
}

export interface DestinationTypeSpec {
  type: string;
  label: string;
  /** What kind of workload the type names, for explanations and reporter examples. */
  workload: "ecs" | "kubernetes" | "s3";
  fields: readonly LocatorFieldSpec[];
}

export const destinationTypes: readonly DestinationTypeSpec[] = [
  {
    type: "aws-ecs",
    label: "AWS ECS service",
    workload: "ecs",
    fields: [
      { key: "account_id", inputName: "account_id", label: "AWS account ID", hint: "Exactly 12 digits.", required: true, check: checkAccountId },
      { key: "region", inputName: "region", label: "Region", hint: "For example us-east-1.", required: true, check: checkRegion },
      { key: "cluster", inputName: "cluster", label: "ECS cluster name", hint: "The name, not an ARN or URL.", required: true, check: (value) => checkEcsName(value, "Cluster") },
      { key: "service", inputName: "ecs_service", label: "ECS service name", hint: "The name, not an ARN or URL.", required: true, check: (value) => checkEcsName(value, "Service name") },
    ],
  },
  {
    type: "kubernetes",
    label: "Kubernetes workload",
    workload: "kubernetes",
    fields: [
      { key: "cluster_id", inputName: "cluster_id", label: "Cluster ID", hint: "A stable name you assign to the cluster, in lowercase DNS form such as homelab-k3s. Never resolved as a host; no URL, kubeconfig or token belongs here.", required: true, check: checkClusterId },
      { key: "namespace", inputName: "namespace", label: "Namespace", hint: "A lowercase DNS label, for example sites.", required: true, check: checkNamespace },
      { key: "workload_kind", inputName: "workload_kind", label: "Workload kind", hint: "The controller the deployment updates, not a pod.", required: true, options: workloadKinds, check: checkWorkloadKind },
      { key: "workload_name", inputName: "workload_name", label: "Workload name", hint: "The name of that controller.", required: true, check: checkWorkloadName },
    ],
  },
  {
    type: "aws-s3",
    label: "Static website in S3",
    workload: "s3",
    fields: [
      { key: "account_id", inputName: "account_id", label: "AWS account ID", hint: "The account expected to own the bucket. Exactly 12 digits.", required: true, check: checkAccountId },
      { key: "region", inputName: "region", label: "Region", hint: "For example us-east-1.", required: true, check: checkRegion },
      { key: "bucket", inputName: "bucket", label: "Bucket", hint: "The website bucket's name, not a URL. This is distinct from the bucket that holds build artifacts.", required: true, check: checkBucket },
      { key: "prefix", inputName: "prefix", label: "Prefix", hint: "The directory the site is published under, such as www or sites/production. Leave empty for the bucket root, which is a broader target.", required: false, check: checkS3Prefix },
    ],
  },
];

export function destinationTypeSpec(type: string): DestinationTypeSpec | undefined {
  return destinationTypes.find((spec) => spec.type === type);
}

const executionCapability = "deployment-execution";

export function executionOptions(connections: readonly ProviderConnection[] | null): { options: [string, string][]; available: boolean } {
  const usable = (connections ?? []).filter((connection) => connection.enabled && connection.capabilities.includes(executionCapability));
  return { options: [["", "None"], ...usable.map((connection): [string, string] => [connection.id, connection.name])], available: usable.length > 0 };
}

export interface SettingsFields {
  /** The controls to place in a form, in order. The locator part swaps when the type changes. */
  children: HTMLElement[];
  /** The fields to validate right now (they depend on the chosen type). */
  fields: () => Field<HTMLElement>[];
  read: () => DestinationSettings;
  typeControl: HTMLSelectElement;
  enabledControl: HTMLInputElement;
}

export interface SettingsOptions {
  /** Present when revising: the type is then fixed. */
  existing?: DestinationSettings;
  connections: readonly ProviderConnection[] | null;
  enabledHint?: string;
  /** Limits the types offered, for callers that already know the workload. */
  allowedTypes?: readonly string[];
}

function locatorControls(spec: DestinationTypeSpec, initial: Record<string, string>): { roots: HTMLElement[]; fields: Field<HTMLElement>[]; read: () => Record<string, string> } {
  const built = spec.fields.map((field) => {
    if (field.options) {
      const control = selectField({ name: field.inputName, label: field.label, required: field.required, hint: field.hint, options: [["", `Choose ${field.label.toLowerCase()}`], ...field.options.map((option): [string, string] => [option, option])], value: initial[field.key] ?? "", check: field.check });
      return { key: field.key, field: control as Field<HTMLElement> };
    }
    const control = textField({ name: field.inputName, label: field.label, required: field.required, monospace: true, hint: field.hint, value: initial[field.key] ?? "", check: field.check });
    return { key: field.key, field: control as Field<HTMLElement> };
  });
  return {
    roots: built.map((entry) => entry.field.root),
    fields: built.map((entry) => entry.field),
    read: () => Object.fromEntries(built.map((entry) => [entry.key, (entry.field.control as HTMLInputElement | HTMLSelectElement).value.trim()])),
  };
}

/**
 * Builds the type, locator, execution-connection and enabled controls for a
 * destination. The locator controls are replaced when the type changes, so the
 * form never offers a field the chosen type does not have.
 */
export function destinationSettingsFields(options: SettingsOptions): SettingsFields {
  const allowed = destinationTypes.filter((spec) => !options.allowedTypes || options.allowedTypes.includes(spec.type));
  const known = options.existing ? destinationTypeSpec(options.existing.destinationType) : undefined;
  const typeField = selectField({
    name: "destination_type",
    label: "Destination type",
    required: true,
    options: options.existing && !known ? [[options.existing.destinationType, options.existing.destinationType]] : allowed.map((spec): [string, string] => [spec.type, spec.label]),
    value: options.existing?.destinationType ?? allowed[0]?.type ?? "",
    disabled: options.existing !== undefined,
    hint: options.existing ? "The type cannot be changed. Register a different destination to change it." : "Where the deployment will go. The locator below depends on it.",
  });
  const locatorHost = h("fieldset", { class: "field field-group" }, h("legend", { text: "Locator" }));
  let current = known ? locatorControls(known, options.existing?.locator ?? {}) : null;
  const paint = (): void => {
    locatorHost.replaceChildren(h("legend", { text: "Locator" }), ...(current ? current.roots : [h("p", { class: "muted-text", text: "This console cannot edit the locator of this destination type." })]));
  };
  if (!options.existing) {
    const spec = destinationTypeSpec(typeField.control.value);
    current = spec ? locatorControls(spec, {}) : null;
  }
  paint();
  typeField.control.addEventListener("change", () => {
    const spec = destinationTypeSpec(typeField.control.value);
    current = spec ? locatorControls(spec, {}) : null;
    paint();
  });

  const execution = executionOptions(options.connections);
  const attached = options.existing?.executionConnectionId ?? null;
  const connectionOptions = attached === null || execution.options.some(([value]) => value === attached) ? execution.options : [...execution.options, [attached, attached] as [string, string]];
  const connection = selectField({
    name: "execution_connection_id",
    label: "Execution connection",
    options: connectionOptions,
    value: attached ?? "",
    disabled: connectionOptions.length === 1,
    hint: execution.available || attached ? "A provider connection that could run deployments to this destination." : "No provider connection can run deployments yet, so this stays None. Launchpad does not execute deployments today.",
  });
  const enabled = checkboxField({ name: "enabled", label: "Enabled", checked: options.existing?.enabled ?? true, hint: options.enabledHint ?? "Enabled means acceptable for new work. A disabled destination stays on record." });

  return {
    children: [typeField.root, locatorHost, connection.root, enabled.root],
    fields: () => current?.fields ?? [],
    read: () => ({ destinationType: typeField.control.value, locator: current?.read() ?? options.existing?.locator ?? {}, executionConnectionId: connection.control.value || null, enabled: enabled.control.checked }),
    typeControl: typeField.control,
    enabledControl: enabled.control,
  };
}
