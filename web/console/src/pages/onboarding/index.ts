import { h, mount } from "../../lib/dom";
import { buildHash, type Route } from "../../lib/router";
import { formBlock, selectField } from "../../ui/forms";
import { stepper } from "../../ui/steps";
import { emptyBlock } from "../../ui/states";
import type { PlatformContext } from "../platform/shared";
import { renderWorkflow } from "./workflow";

const plan = [
  { id: "service", label: "Choose or register the service" },
  { id: "environment", label: "Choose one of its environments" },
  { id: "destination", label: "Register where it deploys (or reuse the destination that exists)" },
  { id: "identity", label: "Choose or create a machine identity" },
  { id: "grants", label: "Grant it reporting for exactly that environment" },
  { id: "credential", label: "Issue a reporting credential (shown once)" },
  { id: "reporting", label: "Copy the reporter configuration into your pipeline" },
  { id: "observation", label: "Confirm the first reported deployment" },
] as const;

/**
 * #/onboarding               choose a service
 * #/onboarding/{serviceId}   the guided workflow; ?environment_id= and ?machine_id= record the choices made
 *
 * Administrators only: every write behind it is administrator-only on the server,
 * so a member gets an explanation and no requests are made.
 */
export function renderOnboarding(root: HTMLElement, context: PlatformContext, route: Route): () => void {
  const [, serviceId] = route.segments;
  if (context.role !== "admin") {
    mount(root, emptyBlock("Onboarding is for administrators", "It creates machine identities, grants and credentials, which only an organization administrator may do. Ask an administrator to onboard the service."));
    return () => undefined;
  }
  if (serviceId) return renderWorkflow(root, context, serviceId, route.query);

  const services = context.directory.serviceList();
  const service = selectField({ name: "onboarding_service", label: "Service", required: true, options: [["", "Choose a service"], ...services.map((s): [string, string] => [s.id, s.name])], check: (value) => (value === "" ? "Choose a service." : null) });
  const handle = formBlock({
    children: [service.root],
    fields: [service],
    submitLabel: "Continue",
    onSubmit: async () => {
      context.navigate(buildHash(["onboarding", service.control.value]));
    },
  });
  mount(
    root,
    h("div", { class: "detail-header" }, h("div", null, h("p", { class: "eyebrow", text: "Guided onboarding" }), h("h2", { text: "Onboard a service into observed mode" }))),
    h("div", { class: "registered-banner", attrs: { role: "note" } }, h("p", null, h("strong", { text: "Observed mode means Launchpad records what your pipeline reports." }), " Your existing deployment keeps doing the deploying. Launchpad does not run, approve or verify it.")),
    h("p", { class: "page-intro" }, "This walks one environment of an existing service through the eight steps below. Each step shows what already exists and only offers what is missing, so you can stop and resume without creating anything twice."),
    stepper(plan.map((step) => ({ ...step, state: "todo" as const })), "The steps of onboarding"),
    services.length === 0
      ? emptyBlock("No services exist yet", h("span", null, "Register one first. ", h("a", { attrs: { href: "#/services/new" }, text: "Register a service" })))
      : h("div", { class: "form-panel" }, h("h3", { text: "Which service?" }), handle.form, h("p", { class: "field-hint" }, "Not listed? ", h("a", { attrs: { href: "#/services/new" }, text: "Register a new service" }), ". A service's environments are chosen when it is registered; an existing service without one cannot be onboarded yet.")),
  );
  return () => undefined;
}
