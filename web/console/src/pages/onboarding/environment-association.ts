import type { ServiceSummary } from "../../api/contract";
import { h } from "../../lib/dom";
import { associateEnvironmentForm, unassociatedEnvironments } from "../services/lifecycle";
import type { StepContext } from "./steps";

/**
 * What step 2 offers beyond choosing from the service's own environments: associating
 * an existing environment with the service. It uses the same form, confirmation and
 * revision check as the service page, so there is one place where that rule lives.
 *
 * When it succeeds, the directory and the onboarding records are re-read and the newly
 * associated environment is selected, so the person lands on the next step, not back on
 * a list. When the revision is stale nothing was saved: the current service is read
 * again and the message says so. Associations cannot be removed, and there is no control for it.
 */
export function environmentAssociation(sc: StepContext, service: ServiceSummary): HTMLElement {
  const { directory } = sc.context;
  const associable = unassociatedEnvironments(service, directory);
  const form = associateEnvironmentForm(
    service,
    directory,
    sc.signal,
    {
      onApplied: async (updated, message) => {
        await sc.context.refreshDirectory().catch(() => undefined);
        const added = updated.environmentIds.find((id) => !service.environmentIds.includes(id)) ?? null;
        sc.notify("success", message);
        // The service's own record changed (its revision, its environments): read it back before drawing the next step.
        if (added) sc.choose({ environmentId: added });
        await sc.refresh();
      },
      onConflict: async (_fresh, message) => {
        sc.notify("error", message);
        await sc.context.refreshDirectory().catch(() => undefined);
        await sc.refresh();
      },
    },
    {},
  );
  if (service.environmentIds.length === 0) {
    return h(
      "div",
      { class: "step-body" },
      h("p", null, h("strong", { text: `“${service.name}” has no environments yet.` }), " Onboarding is done one environment at a time, so associate one first."),
      form,
      associable.length > 0 ? h("p", { class: "field-hint", text: "Associating is permanent: Launchpad cannot remove an environment from a service." }) : null,
    );
  }
  if (associable.length === 0) return h("p", { class: "field-hint", text: "Every environment that exists is already associated with this service." });
  return h("details", { class: "step-disclosure" }, h("summary", { text: "Associate another environment" }), form);
}
