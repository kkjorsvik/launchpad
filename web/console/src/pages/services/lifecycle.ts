// Renaming a service and associating an existing environment with it. Both go
// through the service's revision: the form sends the revision it read, and a stale
// one is refused (409), whether or not the change is already present. On a refusal
// nothing was saved, the current service is read again, and the person reconciles;
// the console never retries with a newer revision on their behalf.
//
// There is deliberately no control that removes an environment: the API has none,
// and the service's history (destinations, grants, reports) refers to the pair.
import type { ServiceSummary } from "../../api/contract";
import type { Directory } from "../../api/directory";
import { getService } from "../../api/data";
import { ApiError } from "../../api/errors";
import { associateServiceEnvironment, renameService } from "../../api/writes";
import { h } from "../../lib/dom";
import { checkRequired } from "../../lib/validation";
import { confirmAction } from "../../ui/dialog";
import { formBlock, selectField, textField } from "../../ui/forms";

export interface LifecycleCallbacks {
  /** A change was saved (or already in place). `unchanged` is true when the server wrote nothing. */
  onApplied: (updated: ServiceSummary, message: string) => void | Promise<void>;
  /** The revision was stale. `fresh` is what the server has now, and nothing was saved. */
  onConflict: (fresh: ServiceSummary, message: string, draft: string, form: "rename" | "associate") => void | Promise<void>;
}

const forbiddenRename = "Only administrators, and owners or developers of the owning team, can rename a service. Your account is not one of those, so nothing was changed.";

function conflictMessage(stale: ServiceSummary, fresh: ServiceSummary): string {
  return `This service changed while you were editing it (revision ${stale.revision}, now ${fresh.revision}). Nothing was saved. What is shown is the current state; check it, then make your change again if it is still needed.`;
}

/** The rename form. Only the display name changes: the slug, ID, owning team and project stay as they are. */
export function renameServiceForm(service: ServiceSummary, signal: AbortSignal, callbacks: LifecycleCallbacks, draft = ""): HTMLFormElement {
  const name = textField({
    name: "service_name",
    label: "Name",
    required: true,
    maxlength: 120,
    value: draft || service.name,
    hint: "The display name only. The slug, ID, owning team and project do not change, so CI systems that refer to the slug are not affected.",
    check: (value) => checkRequired(value, "Name"),
  });
  const handle = formBlock({
    children: [name.root],
    fields: [name],
    submitLabel: "Save name",
    busyLabel: "Saving…",
    context: { codes: { invalid_service_lifecycle: "That name was not accepted. It cannot be empty." } },
    validate: () => (name.control.value.trim() === service.name ? "That is already its name." : null),
    onSubmit: async () => {
      try {
        const updated = await renameService(service.id, service.revision, name.control.value.trim(), signal);
        await callbacks.onApplied(updated, updated.revision === service.revision ? "Nothing changed: it already had that name." : `Renamed to “${updated.name}”. Its ID and slug are unchanged.`);
      } catch (error) {
        if (error instanceof ApiError && error.status === 403) throw forbiddenRename;
        if (error instanceof ApiError && error.status === 409) {
          const fresh = await getService(service.id, signal);
          await callbacks.onConflict(fresh, conflictMessage(service, fresh), name.control.value, "rename");
          return;
        }
        throw error;
      }
    },
  });
  return handle.form;
}

/** The environments an administrator could still associate: every environment the console knows, minus those already associated. */
export function unassociatedEnvironments(service: ServiceSummary, directory: Directory): [string, string][] {
  return directory
    .environmentList()
    .filter((environment) => !service.environmentIds.includes(environment.id))
    .map((environment): [string, string] => [environment.id, environment.name]);
}

/**
 * The association form (administrators). It says what association does and does not
 * do before it is submitted, and asks for confirmation, because it cannot be undone
 * and an environment-wide grant that already exists can start applying to this service.
 */
export function associateEnvironmentForm(service: ServiceSummary, directory: Directory, signal: AbortSignal, callbacks: LifecycleCallbacks, options: { preselect?: string } = {}): HTMLElement {
  const choices = unassociatedEnvironments(service, directory);
  if (choices.length === 0) {
    return h(
      "p",
      { class: "muted-text" },
      directory.environmentList().length === 0
        ? h("span", null, "No environments exist in this organization yet. Create one in ", h("a", { attrs: { href: "#/delivery" }, text: "Delivery" }), ", then return here.")
        : "Every environment that exists is already associated with this service.",
    );
  }
  const environment = selectField({
    name: "associate_environment",
    label: "Environment",
    required: true,
    options: [["", "Choose an environment"], ...choices],
    value: options.preselect && choices.some(([id]) => id === options.preselect) ? options.preselect : "",
    hint: "Only existing environments are listed. This links the service to the environment; it does not create one.",
    check: (value) => (value === "" ? "Choose an environment." : null),
  });
  const handle = formBlock({
    children: [
      h("p", { class: "section-intro", text: "Associating an environment creates no destination, release, grant or deployment. It makes the pair available to them." }),
      environment.root,
    ],
    fields: [environment],
    submitLabel: "Associate environment",
    busyLabel: "Associating…",
    context: { notFound: "That environment no longer exists, or the service was not found. Reload and choose again.", codes: { invalid_service_lifecycle: "That environment was not accepted." } },
    onSubmit: async () => {
      const chosen = environment.control.value;
      const label = directory.environmentName(chosen);
      const confirmed = await confirmAction({
        title: `Associate ${label} with ${service.name}?`,
        summary: `${service.name} will be linked to the ${label} environment.`,
        consequences: [
          "It cannot be undone: Launchpad has no way to remove an environment from a service afterwards.",
          `An environment-wide grant that already exists for ${label} can start applying to this service, for the people and teams it names. Review those grants first if that matters.`,
          "No destination, release, credential or deployment is created. Those are separate steps.",
        ],
        confirmLabel: "Associate environment",
      });
      if (!confirmed) return;
      try {
        const updated = await associateServiceEnvironment(service.id, service.revision, chosen, signal);
        await callbacks.onApplied(updated, updated.revision === service.revision ? `${label} was already associated. Nothing changed.` : `${label} is now associated with ${updated.name}.`);
      } catch (error) {
        if (error instanceof ApiError && error.status === 403) throw "Only organization administrators can associate an environment, and the service must also be one you can manage. Nothing was changed.";
        if (error instanceof ApiError && error.status === 409) {
          const fresh = await getService(service.id, signal);
          await callbacks.onConflict(fresh, conflictMessage(service, fresh), chosen, "associate");
          return;
        }
        throw error;
      }
    },
  });
  return handle.form;
}
