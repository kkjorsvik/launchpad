import type { NamedRecord } from "../../api/contract";
import { listProjects, listTeams } from "../../api/data";
import { createService } from "../../api/writes";
import { h, mount } from "../../lib/dom";
import { checkRequired, checkSlug, suggestSlug } from "../../lib/validation";
import { checkboxGroup, formBlock, selectField, textField } from "../../ui/forms";
import { setFlash } from "../../ui/flash";
import { emptyBlock, errorBlock, loadingBlock } from "../../ui/states";
import { isAbort, serviceHash, servicesHash, type ServicesContext } from "./shared";

/**
 * Register a service (administrators). Environments are associated at
 * registration because that is the only time the API accepts them: there is no
 * endpoint that changes a service or its environments afterwards, so the form
 * says so before it is submitted. Registering records the service in Launchpad's
 * catalog. It deploys nothing.
 */
export function renderServiceCreate(root: HTMLElement, context: ServicesContext): () => void {
  const controller = new AbortController();
  let disposed = false;
  const back = h("a", { class: "back-link", attrs: { href: servicesHash() }, text: "← All services" });

  if (context.role !== "admin") {
    mount(root, back, emptyBlock("Only administrators can register services", "Ask an organization administrator to register the service, or to make you one."));
    return () => undefined;
  }

  async function load(): Promise<void> {
    mount(root, back, loadingBlock("Loading teams and projects…"));
    try {
      // The administrator directories, not the scoped display names: the form needs every choice.
      const [teams, projects] = await Promise.all([listTeams(controller.signal), listProjects(controller.signal)]);
      if (disposed) return;
      render(teams, projects);
    } catch (error) {
      if (disposed || isAbort(error)) return;
      mount(root, back, errorBlock(error, () => void load()));
    }
  }

  function render(teams: NamedRecord[], projects: NamedRecord[]): void {
    const { directory } = context;
    if (teams.length === 0) {
      mount(root, back, h("h2", { class: "form-heading", text: "Register a service" }), emptyBlock("No teams exist yet", h("span", null, "A service belongs to a team. Create one in ", h("a", { attrs: { href: "#/organization" }, text: "Organization & access" }), " first.")));
      return;
    }
    const name = textField({ name: "name", label: "Name", required: true, maxlength: 120, hint: "What people call it, for example “Checkout API”.", check: (value) => checkRequired(value, "Name") });
    const slug = textField({ name: "slug", label: "Slug", required: true, maxlength: 63, monospace: true, hint: "A short, permanent identifier: lowercase letters, digits and hyphens. CI systems refer to the service by this.", check: (value) => checkSlug(value) });
    let slugEdited = false;
    slug.control.addEventListener("input", () => {
      slugEdited = true;
    });
    name.control.addEventListener("input", () => {
      if (!slugEdited) slug.control.value = suggestSlug(name.control.value);
    });
    const team = selectField({ name: "owning_team_id", label: "Owning team", required: true, options: [["", "Choose a team"], ...teams.map((t): [string, string] => [t.id, t.name])], check: (value) => (value === "" ? "Choose the team that owns this service." : null) });
    const project = selectField({ name: "project_id", label: "Project", options: [["", "No project"], ...projects.map((p): [string, string] => [p.id, p.name])], hint: "Optional. Projects only group related services." });
    const environments = checkboxGroup({
      legend: "Environments",
      hint: h("span", null, h("strong", { text: "Choose them now." }), " Launchpad has no way to change a service's environments after it is registered. Associating an environment does not say where anything deploys: that is a destination, registered separately."),
      options: directory.environmentList().map((environment): [string, string] => [environment.id, environment.name]),
      empty: h("span", null, "No environments exist yet. Create them in ", h("a", { attrs: { href: "#/delivery" }, text: "Delivery" }), ". You can still register the service without any."),
    });

    const handle = formBlock({
      children: [name.root, slug.root, team.root, project.root, environments.root],
      fields: [name, slug, team],
      submitLabel: "Register service",
      busyLabel: "Registering…",
      cancel: { label: "Cancel", onClick: () => context.navigate(servicesHash()) },
      context: { conflict: "A service with this slug already exists, or one of the chosen environments is no longer available. Change the slug or reload and try again.", codes: { invalid_service: "The name, slug or team was not accepted.", invalid_service_environments: "One of the chosen environments is not valid. Reload and choose again." } },
      onSubmit: async () => {
        const created = await createService({ slug: slug.control.value.trim(), name: name.control.value.trim(), owningTeamId: team.control.value, projectId: project.control.value || undefined, environmentIds: environments.values() }, controller.signal);
        await context.refreshDirectory().catch(() => undefined);
        setFlash(`Service “${created.name}” registered. Nothing was deployed.`);
        context.navigate(serviceHash(created.id));
      },
    });

    mount(root, back, h("div", { class: "detail-header" }, h("div", null, h("p", { class: "eyebrow", text: "Administration" }), h("h2", { text: "Register a service" }))), h("p", { class: "page-intro", text: "Add a service to Launchpad's catalog so releases and deployment reports can be attached to it. This records the service. It does not build, release or deploy anything." }), handle.form);
    name.control.focus();
  }

  void load();
  return () => {
    disposed = true;
    controller.abort();
  };
}
