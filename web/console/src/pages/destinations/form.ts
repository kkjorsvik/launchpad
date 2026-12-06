import type { DestinationBinding, DestinationSettings, ProviderConnection } from "../../api/contract";
import { bestEffort, getDestinationBinding, listProviderConnections, listServiceDestinations } from "../../api/data";
import { createDestinationBinding, reviseDestinationBinding } from "../../api/writes";
import { h, mount } from "../../lib/dom";
import { formBlock, selectField, type FormHandle } from "../../ui/forms";
import { setFlash } from "../../ui/flash";
import { emptyBlock, errorBlock, loadingBlock } from "../../ui/states";
import { isAbort } from "../services/shared";
import { destinationHash, destinationsHash, registeredBanner, type PlatformContext } from "../platform/shared";
import { destinationSettingsFields, destinationTypeSpec } from "./settings-fields";

export const destinationExplanation = h("div", { class: "section-intro" }, "A destination records where a deployment for this service and environment is expected to go. ", h("strong", { text: "Saving it checks the form of the values only." }), " Launchpad does not look at the account, cluster, bucket or service, and nothing is deployed.");

export const createConflict = "This service and environment already have a destination, or the chosen connection is disabled. Reload to see what exists.";
const createCodes = { invalid_destination_binding: "A value was not accepted. Check each locator field." };

/**
 * The form to register a destination for one service and environment, without
 * the choice of pair, so the full page and the onboarding workflow share it.
 * The caller decides what happens after it is saved.
 */
export function destinationCreateForm(options: { serviceId: string; environmentId: string; connections: ProviderConnection[] | null; signal: AbortSignal; onCreated: (binding: DestinationBinding) => void | Promise<void>; cancel?: { label: string; onClick: () => void }; allowedTypes?: readonly string[] }): FormHandle & { focus: () => void } {
  const settings = destinationSettingsFields({ connections: options.connections, ...(options.allowedTypes ? { allowedTypes: options.allowedTypes } : {}) });
  const handle = formBlock({
    children: settings.children,
    fields: settings.fields,
    submitLabel: "Register destination",
    busyLabel: "Registering…",
    ...(options.cancel ? { cancel: options.cancel } : {}),
    context: { conflict: createConflict, notFound: "The service or environment is not associated, or no longer exists. Reload and choose again.", codes: createCodes },
    onSubmit: async () => {
      const created = await createDestinationBinding(options.serviceId, options.environmentId, settings.read(), options.signal);
      await options.onCreated(created);
    },
  });
  return { ...handle, focus: () => settings.typeControl.focus() };
}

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
      const connections = await bestEffort(() => listProviderConnections(controller.signal));
      if (disposed) return;
      render(connections);
    } catch (error) {
      if (disposed || isAbort(error)) return;
      mount(root, back, errorBlock(error, () => void load()));
    }
  }

  function render(connections: ProviderConnection[] | null): void {
    const { directory } = context;
    const services = directory.serviceList();
    if (services.length === 0) {
      mount(root, back, h("h2", { class: "form-heading", text: "Register a destination" }), emptyBlock("No services exist yet", h("span", null, "Register a service first. Destinations belong to a service and one of its environments. ", h("a", { attrs: { href: "#/services/new" }, text: "Register a service" }))));
      return;
    }
    const initialService = directory.service(query.get("service_id") ?? "") ? query.get("service_id")! : "";
    const service = selectField({ name: "service_id", label: "Service", required: true, value: initialService, options: [["", "Choose a service"], ...services.map((s): [string, string] => [s.id, s.name])], check: (value) => (value === "" ? "Choose a service." : null) });
    const environment = selectField({ name: "environment_id", label: "Environment", required: true, options: [["", "Choose a service first"]], hint: "Only environments the service is associated with, and that have no destination yet.", check: (value) => (value === "" ? "Choose an environment." : null) });
    const environmentHint = h("p", { class: "field-hint" });
    environmentHint.hidden = true;

    // The pairs already registered for the chosen service come from the service-scoped read: one small request, however many services exist.
    let loadToken = 0;
    const fillEnvironments = async (preferred?: string): Promise<void> => {
      const token = (loadToken += 1);
      const serviceId = service.control.value;
      environment.control.replaceChildren(h("option", { attrs: { value: "" }, text: serviceId === "" ? "Choose a service first" : "Checking…" }));
      environmentHint.hidden = true;
      if (serviceId === "") return;
      let taken = new Set<string>();
      try {
        taken = new Set((await listServiceDestinations(serviceId, controller.signal)).map((binding) => binding.environmentId));
      } catch (error) {
        if (disposed || isAbort(error) || token !== loadToken) return;
        environmentHint.hidden = false;
        environmentHint.textContent = "Could not check which environments already have a destination. All associated environments are listed; the server refuses a duplicate.";
      }
      if (disposed || token !== loadToken) return;
      const options = (directory.service(serviceId)?.environmentIds ?? []).filter((id) => !taken.has(id)).map((id): [string, string] => [id, directory.environmentName(id)]);
      environment.control.replaceChildren(h("option", { attrs: { value: "" }, text: options.length === 0 ? "No environment available" : "Choose an environment" }), ...options.map(([value, label]) => h("option", { attrs: { value }, text: label })));
      environment.control.value = preferred && options.some(([value]) => value === preferred) ? preferred : "";
      if (options.length === 0) {
        environmentHint.hidden = false;
        environmentHint.textContent = "Every environment of this service already has a destination, or the service has none. An environment cannot be added to a service after it is registered.";
      }
    };
    service.control.addEventListener("change", () => void fillEnvironments());
    void fillEnvironments(query.get("environment_id") ?? undefined);

    const settings = destinationSettingsFields({ connections });
    const handle = formBlock({
      children: [service.root, environment.root, environmentHint, ...settings.children],
      fields: () => [service, environment, ...settings.fields()],
      submitLabel: "Register destination",
      busyLabel: "Registering…",
      cancel: { label: "Cancel", onClick: () => context.navigate(destinationsHash()) },
      context: { conflict: createConflict, notFound: "The service or environment is not associated, or no longer exists. Reload and choose again.", codes: createCodes },
      onSubmit: async () => {
        const created = await createDestinationBinding(service.control.value, environment.control.value, settings.read(), controller.signal);
        setFlash("Destination registered as revision 1. Nothing was deployed or checked.");
        context.navigate(destinationHash(created.id));
      },
    });
    mount(root, back, h("div", { class: "detail-header" }, h("div", null, h("p", { class: "eyebrow", text: "Administration" }), h("h2", { text: "Register a destination" }))), registeredBanner("destination"), destinationExplanation, handle.form);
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
    const settings = destinationSettingsFields({ existing: binding, connections, enabledHint: binding.enabled ? "Untick to disable. You can also use Disable on the destination page." : "This destination is disabled. Tick Enabled and save to make it acceptable for new work again." });
    const editable = destinationTypeSpec(binding.destinationType) !== undefined;
    const handle = formBlock({
      children: [
        h("dl", { class: "facts" }, h("dt", { text: "Service" }), h("dd", { text: directory.serviceName(binding.serviceId) }), h("dt", { text: "Environment" }), h("dd", { text: directory.environmentName(binding.environmentId) })),
        h("p", { class: "field-hint", text: "The service and environment cannot be changed. To point a service at a different environment, register a different destination." }),
        ...settings.children,
      ],
      fields: settings.fields,
      submitLabel: `Save as revision ${binding.revision + 1}`,
      busyLabel: "Saving…",
      cancel: { label: "Cancel", onClick: () => context.navigate(destinationHash(binding.id)) },
      context: { conflict: `This destination changed after you opened it (it was revision ${binding.revision}), or its connection was disabled. Reload to see the current revision, then apply your change again. Nothing was saved.`, codes: createCodes },
      validate: () => {
        if (!editable) return "This console cannot edit this destination type.";
        const next = settings.read();
        const same = Object.keys({ ...binding.locator, ...next.locator }).every((key) => binding.locator[key] === next.locator[key]) && next.executionConnectionId === binding.executionConnectionId && next.enabled === binding.enabled;
        return same ? "Nothing changed. Edit a value, or cancel." : null;
      },
      onSubmit: async () => {
        const next: DestinationSettings = { ...settings.read(), destinationType: binding.destinationType };
        const saved = await reviseDestinationBinding(binding.id, binding.revision, next, controller.signal);
        setFlash(`Saved as revision ${saved.revision}. Earlier revisions are kept. Nothing was deployed or checked.`);
        context.navigate(destinationHash(saved.id));
      },
    });
    mount(root, back, h("div", { class: "detail-header" }, h("div", null, h("p", { class: "eyebrow", text: "Administration" }), h("h2", { text: `Revise destination for ${directory.serviceName(binding.serviceId)} · ${directory.environmentName(binding.environmentId)}` }))), registeredBanner("destination"), destinationExplanation, handle.form);
    settings.fields()[0]?.control.focus();
  }

  void load();
  return () => {
    disposed = true;
    controller.abort();
  };
}
