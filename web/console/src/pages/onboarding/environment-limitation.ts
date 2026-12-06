import type { ServiceSummary } from "../../api/contract";
import { h } from "../../lib/dom";

/**
 * What to show when a service has no environment to onboard. This is the one thing
 * the workflow cannot fix today: the API has no endpoint that adds an environment
 * to an existing service. Environments are chosen only when a service is
 * registered, and the console invents no way around that.
 *
 * It is a single, self-contained component on purpose. When the backend gains an
 * association contract, this is the only place that is replaced: the checklist
 * model already treats "no environments" as its own blocked state, and the step
 * that follows reads the chosen environment from the service's record.
 */
export function environmentLimitation(service: ServiceSummary): HTMLElement {
  return h(
    "div",
    { class: "limitation", attrs: { role: "note" } },
    h("p", null, h("strong", { text: `“${service.name}” has no environments, so there is nothing to onboard yet.` })),
    h("p", { text: "A service's environments can only be chosen when it is registered. Launchpad has no way to add one to a service that already exists, and this console does not work around that." }),
    h("p", { class: "limitation-options-lead", text: "What you can do today:" }),
    h(
      "ul",
      { class: "plain-list" },
      h("li", null, h("a", { attrs: { href: "#/services/new" }, text: "Register a new service" }), " with its environments selected, and onboard that one. (Registration does not deploy anything. The old service stays as it is.)"),
      h("li", { text: "Or wait for Launchpad to support associating an environment with an existing service. This step will then offer it." }),
    ),
  );
}
