import type { DestinationBinding, DestinationSettings, ProviderConnection } from "../../api/contract";
import { bestEffort, getDestinationBinding, listDestinationBindings, listProviderConnections } from "../../api/data";
import { createDestinationBinding, reviseDestinationBinding } from "../../api/writes";
import { h, mount } from "../../lib/dom";
import { checkAccountId, checkResourceName } from "../../lib/validation";
import { checkboxField, formBlock, selectField, textField, type Field } from "../../ui/forms";
import { setFlash } from "../../ui/flash";
import { emptyBlock, errorBlock, loadingBlock } from "../../ui/states";
import { isAbort } from "../services/shared";
import { destinationHash, destinationsHash, registeredBanner, type PlatformContext } from "../platform/shared";

const executionCapability = "deployment-execution";

function locatorFields(initial: Record<string, string>): { fields: Field[]; read: () => Record<string, string> } {
  const accountId = textField({ name: "account_id", label: "AWS account ID", required: true, maxlength: 12, monospace: true, value: initial.account_id ?? "", hint: "Exactly 12 digits.", check: checkAccountId });
  const region = textField({ name: "region", label: "Region", required: true, monospace: true, value: initial.region ?? "", hint: "For example us-east-1.", check: (value) => checkResourceName(value, "Region") });
  const cluster = textField({ name: "cluster", label: "ECS cluster name", required: true, monospace: true, value: initial.cluster ?? "", hint: "The name, not an ARN or URL.", check: (value) => checkResourceName(value, "Cluster") });
  const service = textField({ name: "ecs_service", label: "ECS service name", required: true, monospace: true, value: initial.service ?? "", hint: "The name, not an ARN or URL.", check: (value) => checkResourceName(value, "Service name") });
  return {
    fields: [accountId, region, cluster, service],
    read: () => ({ account_id: accountId.control.value.trim(), region: region.control.value.trim(), cluster: cluster.control.value.trim(), service: service.control.value.trim() }),
  };
}

function executionOptions(connections: readonly ProviderConnection[] | null): { options: [string, string][]; available: boolean } {
  const usable = (connections ?? []).filter((connection) => connection.enabled && connection.capabilities.includes(executionCapability));
  return { options: [["", "None"], ...usable.map((connection): [string, string] => [connection.id, connection.name])], available: usable.length > 0 };
}

const explanation = h("div", { class: "section-intro" }, "A destination records where a deployment for this service and environment is expected to go. ", h("strong", { text: "Saving it checks the form of the values only." }), " Launchpad does not look at the account, cluster or service, and nothing is deployed.");

/**
 * Register a destination (administrators). One destination exists per service and
 * environment pair, and only for an environment the service is associated with.
 * The server enforces both and answers 404 or 409; the form narrows the choices
 * so those answers are rare.
 */
export function renderDestinationCreate(root: HTMLElement, context: PlatformContext, query: URLSearchParams): () => void {
  const controller = new AbortController();
  let disposed = false;
  const back = h("a", { class: "back-link", attrs: { href: destinationsHash() }, text: "← All destinations" });

  async function load(): Promise<void> {
    mount(root, back, loadingBlock("Loading…"));
    try {
      const [bindings, connections] = await Promise.all([listDestinationBindings({}, controller.signal), bestEffort(() => listProviderConnections(controller.signal))]);
      if (disposed) return;
      render(bindings, connections);
    } catch (error) {
      if (disposed || isAbort(error)) return;
      mount(root, back, errorBlock(error, () => void load()));
    }
  }

  function render(bindings: DestinationBinding[], connections: ProviderConnection[] | null): void {
    const { directory } = context;
    const services = directory.serviceList();
    if (services.length === 0) {
      mount(root, back, h("h2", { class: "form-heading", text: "Register a destination" }), emptyBlock("No services exist yet", h("span", null, "Register a service first. Destinations belong to a service and one of its environments. ", h("a", { attrs: { href: "#/services/new" }, text: "Register a service" }))));
      return;
    }
    const bound = new Set(bindings.map((binding) => `${binding.serviceId}\u0000${binding.environmentId}`));
    const freeEnvironments = (serviceId: string): [string, string][] => {
      const service = directory.service(serviceId);
      return (service?.environmentIds ?? []).filter((id) => !bound.has(`${serviceId}\u0000${id}`)).map((id): [string, string] => [id, directory.environmentName(id)]);
    };

    const initialService = directory.service(query.get("service_id") ?? "") ? query.get("service_id")! : "";
    const service = selectField({ name: "service_id", label: "Service", required: true, value: initialService, options: [["", "Choose a service"], ...services.map((s): [string, string] => [s.id, s.name])], check: (value) => (value === "" ? "Choose a service." : null) });
    const environment = selectField({ name: "environment_id", label: "Environment", required: true, options: [["", "Choose a service first"]], hint: "Only environments the service is associated with, and that have no destination yet.", check: (value) => (value === "" ? "Choose an environment." : null) });
    const environmentHint = h("p", { class: "field-hint" });
    const fillEnvironments = (preferred?: string): void => {
      const options = freeEnvironments(service.control.value);
      environment.control.replaceChildren(h("option", { attrs: { value: "" }, text: service.control.value === "" ? "Choose a service first" : options.length === 0 ? "No environment available" : "Choose an environment" }), ...options.map(([value, label]) => h("option", { attrs: { value }, text: label })));
      environment.control.value = preferred && options.some(([value]) => value === preferred) ? preferred : "";
      environmentHint.textContent = service.control.value !== "" && options.length === 0 ? "Every environment of this service already has a destination, or the service has none. An environment cannot be added to a service after it is registered." : "";
      environmentHint.hidden = environmentHint.textContent === "";
    };
    service.control.addEventListener("change", () => fillEnvironments());
    fillEnvironments(query.get("environment_id") ?? undefined);

    const type = selectField({ name: "destination_type", label: "Destination type", required: true, options: [["aws-ecs", "AWS ECS service"]], hint: "The only type Launchpad supports today." });
    const locator = locatorFields({});
    const execution = executionOptions(connections);
    const connection = selectField({
      name: "execution_connection_id",
      label: "Execution connection",
      options: execution.options,
      disabled: !execution.available,
      hint: execution.available ? "A provider connection that could run deployments to this destination." : "No provider connection can run deployments yet, so this stays None. Launchpad does not execute deployments today.",
    });
    const enabled = checkboxField({ name: "enabled", label: "Enabled", checked: true, hint: "Enabled means acceptable for new work. A disabled destination stays on record." });

    const handle = formBlock({
      children: [service.root, environment.root, environmentHint, type.root, h("fieldset", { class: "field field-group" }, h("legend", { text: "Locator" }), ...locator.fields.map((field) => field.root)), connection.root, enabled.root],
      fields: [service, environment, ...locator.fields],
      submitLabel: "Register destination",
      busyLabel: "Registering…",
      cancel: { label: "Cancel", onClick: () => context.navigate(destinationsHash()) },
      context: { conflict: "This service and environment already have a destination, or the chosen connection is disabled. Reload to see what exists.", notFound: "The service or environment is not associated, or no longer exists. Reload and choose again.", codes: { invalid_destination_binding: "A value was not accepted. Check the account ID and names." } },
      onSubmit: async () => {
        const settings: DestinationSettings = { destinationType: type.control.value, locator: locator.read(), executionConnectionId: connection.control.value || null, enabled: enabled.control.checked };
        const created = await createDestinationBinding(service.control.value, environment.control.value, settings, controller.signal);
        setFlash("Destination registered as revision 1. Nothing was deployed or checked.");
        context.navigate(destinationHash(created.id));
      },
    });
    mount(root, back, h("div", { class: "detail-header" }, h("div", null, h("p", { class: "eyebrow", text: "Administration" }), h("h2", { text: "Register a destination" }))), registeredBanner("destination"), explanation, handle.form);
    (initialService ? environment.control : service.control).focus();
  }

  void load();
  return () => {
    disposed = true;
    controller.abort();
  };
}

/**
 * Revise a destination (administrators). Saving appends a new immutable revision
 * and records who made it. The form sends the revision it was opened at, so a
 * concurrent change is refused instead of silently overwritten.
 */
export function renderDestinationRevise(root: HTMLElement, context: PlatformContext, bindingId: string): () => void {
  const controller = new AbortController();
  let disposed = false;
  const back = h("a", { class: "back-link", attrs: { href: destinationHash(bindingId) }, text: "← Back to destination" });

  async function load(): Promise<void> {
    mount(root, back, loadingBlock("Loading destination…"));
    try {
      const [binding, connections] = await Promise.all([getDestinationBinding(bindingId, controller.signal), bestEffort(() => listProviderConnections(controller.signal))]);
      if (disposed) return;
      render(binding, connections);
    } catch (error) {
      if (disposed || isAbort(error)) return;
      mount(root, back, errorBlock(error, () => void load()));
    }
  }

  function render(binding: DestinationBinding, connections: ProviderConnection[] | null): void {
    const { directory } = context;
    const locator = locatorFields(binding.locator);
    const execution = executionOptions(connections);
    // A connection already attached stays selectable so saving does not detach it by accident.
    const options = execution.options.some(([value]) => value === binding.executionConnectionId) || binding.executionConnectionId === null ? execution.options : [...execution.options, [binding.executionConnectionId!, binding.executionConnectionId!] as [string, string]];
    const connection = selectField({ name: "execution_connection_id", label: "Execution connection", options, value: binding.executionConnectionId ?? "", disabled: options.length === 1, hint: "Changing this appends a revision." });
    const enabled = checkboxField({ name: "enabled", label: "Enabled", checked: binding.enabled, hint: binding.enabled ? "Untick to disable. You can also use Disable on the destination page." : "This destination is disabled. Tick Enabled and save to make it acceptable for new work again." });

    const handle = formBlock({
      children: [
        h("dl", { class: "facts" }, h("dt", { text: "Service" }), h("dd", { text: directory.serviceName(binding.serviceId) }), h("dt", { text: "Environment" }), h("dd", { text: directory.environmentName(binding.environmentId) }), h("dt", { text: "Destination type" }), h("dd", null, h("code", { text: binding.destinationType }))),
        h("p", { class: "field-hint", text: "The service, environment and type cannot be changed. To point a service at a different environment, register a different destination." }),
        h("fieldset", { class: "field field-group" }, h("legend", { text: "Locator" }), ...locator.fields.map((field) => field.root)),
        connection.root,
        enabled.root,
      ],
      fields: locator.fields,
      submitLabel: `Save as revision ${binding.revision + 1}`,
      busyLabel: "Saving…",
      cancel: { label: "Cancel", onClick: () => context.navigate(destinationHash(binding.id)) },
      context: { conflict: `This destination changed after you opened it (it was revision ${binding.revision}), or its connection was disabled. Reload to see the current revision, then apply your change again. Nothing was saved.`, codes: { invalid_destination_binding: "A value was not accepted. Check the account ID and names." } },
      validate: () => {
        const next = { ...locator.read(), destination_type: binding.destinationType };
        const same = Object.entries(binding.locator).every(([key, value]) => next[key as keyof typeof next] === value) && connection.control.value === (binding.executionConnectionId ?? "") && enabled.control.checked === binding.enabled;
        return same ? "Nothing changed. Edit a value, or cancel." : null;
      },
      onSubmit: async () => {
        const settings: DestinationSettings = { destinationType: binding.destinationType, locator: locator.read(), executionConnectionId: connection.control.value || null, enabled: enabled.control.checked };
        const saved = await reviseDestinationBinding(binding.id, binding.revision, settings, controller.signal);
        setFlash(`Saved as revision ${saved.revision}. Earlier revisions are kept. Nothing was deployed or checked.`);
        context.navigate(destinationHash(saved.id));
      },
    });
    mount(root, back, h("div", { class: "detail-header" }, h("div", null, h("p", { class: "eyebrow", text: "Administration" }), h("h2", { text: `Revise destination for ${directory.serviceName(binding.serviceId)} · ${directory.environmentName(binding.environmentId)}` }))), registeredBanner("destination"), explanation, handle.form);
    locator.fields[0]!.control.focus();
  }

  void load();
  return () => {
    disposed = true;
    controller.abort();
  };
}
