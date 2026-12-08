// The body of each onboarding step. Every step reads what exists from `progress`
// (derived from the server's records), offers only the action that is missing, and
// re-reads the server after it acts. Nothing is created without first checking the
// records for it, which is what makes revisiting or resuming safe.
import type { DestinationBinding, MachineIdentity } from "../../api/contract";
import { listObservationEvents } from "../../api/data";
import { createMachineGrant, createMachineIdentity, issueMachineCredential, registerMachineSource } from "../../api/writes";
import { h } from "../../lib/dom";
import { buildHash } from "../../lib/router";
import { checkLifetimeDays, checkMachineName, expiryFromDays } from "../../lib/validation";
import { copyButton, identifier, time } from "../../ui/components";
import { confirmAction } from "../../ui/dialog";
import { checkboxField, formBlock, selectField, textField } from "../../ui/forms";
import { describeWriteError } from "../../api/errors";
import { locatorText, machineHash, statePill, type PlatformContext } from "../platform/shared";
import { destinationCreateForm } from "../destinations/form";
import { destinationHash } from "../platform/shared";
import { environmentAssociation } from "./environment-association";
import type { LoadedFacts } from "./facts";
import type { OnboardingProgress } from "./model";
import { digestNote, reporterConfig } from "./reporter-config";
import { integrationGuideBlock } from "./troubleshooting";
import { scopeWarnings } from "../../ui/diagnostics";
import { sourceFields } from "./source-fields";

export interface StepContext {
  context: PlatformContext;
  signal: AbortSignal;
  loaded: LoadedFacts;
  progress: OnboardingProgress;
  environmentId: string | null;
  /** Re-reads the server and redraws the steps. Never touches a secret panel that is on screen. */
  refresh: () => Promise<void>;
  /** Changes the chosen environment or identity (kept in the address, so it survives a reload) and redraws. */
  choose: (change: { environmentId?: string | null; machineId?: string | null }) => void;
  /** Tells the person what just happened, above the steps. */
  notify: (kind: "success" | "error", message: string) => void;
  /** Shows a credential secret once, in the panel that erases itself. Resolves when it is hidden. */
  showSecret: (heading: string, secret: string) => void;
}

const link = (href: string, text: string): HTMLElement => h("a", { attrs: { href }, text });

// ---- 1 and 2: service and environment -----------------------------------------------------

export function serviceStep(sc: StepContext): HTMLElement {
  return h("p", null, h("a", { attrs: { href: buildHash(["services", sc.loaded.service.id]) }, text: sc.loaded.service.name }), h("span", { class: "muted-text", text: ` · ${sc.loaded.service.slug}` }));
}

export function environmentStep(sc: StepContext): HTMLElement {
  const { service } = sc.loaded;
  const { directory } = sc.context;
  if (sc.progress.noEnvironments) return environmentAssociation(sc, service);
  const field = selectField({
    name: "onboarding_environment",
    label: "Environment",
    required: true,
    options: [["", "Choose an environment"], ...service.environmentIds.map((id): [string, string] => [id, directory.environmentName(id)])],
    value: sc.environmentId ?? "",
    hint: "Onboarding is done one environment at a time. Only environments the service is associated with are listed.",
    check: (value) => (value === "" ? "Choose an environment." : null),
  });
  field.control.addEventListener("change", () => sc.choose({ environmentId: field.control.value || null }));
  return h("div", { class: "step-body" }, field.root, environmentAssociation(sc, service));
}

// ---- 3: destination ------------------------------------------------------------------------------

export function destinationStep(sc: StepContext): HTMLElement {
  const { progress } = sc;
  const destination = progress.destination;
  if (destination && progress.destinationState === "enabled") return destinationSummary(destination, "A destination is registered and enabled. Nothing is created here.");
  if (destination) {
    return h("div", null, destinationSummary(destination, "A destination is registered for this environment, but it is disabled."), h("p", null, link(`#/destinations/${encodeURIComponent(destination.id)}/edit`, "Revise it to enable it"), " (opens the destination page; come back here afterwards and reload progress)."));
  }
  if (sc.loaded.bindingsPartial) return h("p", { class: "muted-text", text: "Not every destination of this service could be read, so Launchpad will not offer to create one. Reload progress to try again." });
  const handle = destinationCreateForm({
    serviceId: sc.loaded.service.id,
    environmentId: sc.environmentId!,
    connections: null,
    signal: sc.signal,
    onCreated: async () => {
      sc.notify("success", "Destination registered as revision 1. Launchpad did not check that it exists.");
      await sc.refresh();
    },
  });
  return h("div", null, h("p", { class: "section-intro", text: "Nothing is registered for this environment yet. Saving checks the form of the values only: Launchpad does not look at the account, cluster, bucket or service, and nothing is deployed." }), handle.form);
}

function destinationSummary(destination: DestinationBinding, lead: string): HTMLElement {
  return h(
    "div",
    null,
    h("p", null, statePill(destination.enabled, "Enabled", "Disabled"), " ", lead),
    h("div", { class: "destination" }, h("span", { class: "destination-type", text: destination.destinationType }), locatorText(destination.locator)),
    h("p", { class: "field-hint", text: `Revision ${destination.revision}. Registered configuration, not verified infrastructure.` }),
    h("p", null, link(destinationHash(destination.id), "Open the destination")),
  );
}

// ---- 4: machine identity -----------------------------------------------------------------------

function sourceLabel(identity: MachineIdentity): string {
  return identity.source ? `${identity.source.system} · ${identity.source.instance}` : "no source yet";
}

export function identityStep(sc: StepContext): HTMLElement {
  const { loaded, progress } = sc;
  const host = h("div", { class: "step-body" });
  const active = progress.activeIdentity;
  const usable = loaded.identities.filter((entry) => entry.identity.status === "active");

  if (usable.length > 0) {
    const reporterIds = new Set(progress.reporters.map((entry) => entry.identity.id));
    const select = selectField({
      name: "onboarding_identity",
      label: "Use an existing machine identity",
      options: [["", "Choose an identity"], ...usable.map((entry): [string, string] => [entry.identity.id, `${entry.identity.name} (${sourceLabel(entry.identity)})${reporterIds.has(entry.identity.id) ? ", already holds the reporting grant here" : ""}`])],
      value: active?.identity.id ?? "",
      hint: "Reusing an identity avoids creating a second one. A pipeline boundary should have its own, so choose one only if it belongs to this service's pipeline.",
    });
    select.control.addEventListener("change", () => sc.choose({ machineId: select.control.value || null }));
    host.append(select.root);
  }

  if (active && active.identity.status === "active" && active.identity.source === null) {
    host.append(sourceForm(sc, active.identity));
  } else if (active) {
    host.append(h("p", null, h("strong", { text: active.identity.name }), h("span", { class: "muted-text", text: ` · ${sourceLabel(active.identity)} · ` }), link(machineHash(active.identity.id), "Open the identity")));
  }
  if (sc.loaded.unreadable.includes(active?.identity.id ?? "")) host.append(h("p", { class: "muted-text", text: "This identity's grants or credentials could not be read, so nothing will be created for it until a reload succeeds." }));

  host.append(h("details", { class: "step-disclosure", attrs: usable.length === 0 ? { open: "" } : {} }, h("summary", { text: "Create a new machine identity" }), createIdentityForm(sc)));
  return host;
}

function sourceForm(sc: StepContext, identity: MachineIdentity): HTMLElement {
  const source = sourceFields();
  const handle = formBlock({
    children: [h("p", { class: "section-intro", text: `“${identity.name}” has no source yet, so it cannot be issued a credential. The source says which CI system its reports come from, and it can never be changed.` }), ...source.children],
    fields: source.fields,
    submitLabel: "Register source",
    busyLabel: "Registering…",
    context: { conflict: "A source is already registered for this identity. Reload progress to see it.", codes: { invalid_machine_identity: "The system or instance was not accepted." } },
    onSubmit: async () => {
      const { system, instance } = source.read();
      const confirmed = await confirmAction({
        title: "Register this source permanently?",
        summary: `Reports from “${identity.name}” will be recorded as coming from ${system} at ${instance}.`,
        consequences: ["The source can never be changed or removed. If it is wrong, you would have to create a new identity.", "Launchpad shows the source with every deployment this identity reports. It does not verify that a report really came from that system."],
        confirmLabel: "Register source",
      });
      if (!confirmed) return;
      await registerMachineSource(identity.id, system, instance, sc.signal);
      sc.notify("success", "Source registered.");
      await sc.refresh();
    },
  });
  return handle.form;
}

function createIdentityForm(sc: StepContext): HTMLElement {
  const name = textField({ name: "identity_name", label: "Name", required: true, maxlength: 120, value: `${sc.loaded.service.name} reporter`, hint: "What this automation is. Names are for people.", check: checkMachineName });
  const source = sourceFields();
  const handle = formBlock({
    children: [name.root, ...source.children],
    fields: () => [name, ...source.fields()],
    submitLabel: "Create identity and register its source",
    busyLabel: "Creating…",
    validate: () => {
      // Launchpad does not require unique names, so duplicates are prevented here: a second identity for the same pipeline is almost always a retry.
      const clash = sc.loaded.identities.find((entry) => entry.identity.name.trim().toLowerCase() === name.control.value.trim().toLowerCase());
      return clash ? `An identity named “${clash.identity.name}” already exists. Choose it above instead of creating another, or give this one a different name.` : null;
    },
    onSubmit: async () => {
      const { system, instance } = source.read();
      const confirmed = await confirmAction({
        title: "Create this identity with a permanent source?",
        summary: `A new machine identity “${name.control.value.trim()}” will report as ${system} at ${instance}.`,
        consequences: ["The source can never be changed. If it is wrong, you would have to create another identity.", "Creating it issues no credential and grants nothing. Those are the next steps."],
        confirmLabel: "Create identity",
      });
      if (!confirmed) return;
      const created = await createMachineIdentity(name.control.value.trim(), sc.signal);
      try {
        await registerMachineSource(created.id, system, instance, sc.signal);
      } catch (error) {
        // The identity exists now. Continue with it, so the person retries the source rather than creating a second identity.
        sc.choose({ machineId: created.id });
        sc.notify("error", `The identity “${created.name}” was created, but its source could not be registered (${describeWriteError(error).title}). It is selected below: register its source there. Do not create another.`);
        await sc.refresh();
        return;
      }
      sc.notify("success", `Identity “${created.name}” created with its source.`);
      sc.choose({ machineId: created.id });
      await sc.refresh();
    },
  });
  return handle.form;
}

// ---- 5: grants ---------------------------------------------------------------------------------------------

export function grantsStep(sc: StepContext): HTMLElement {
  const { progress, loaded } = sc;
  const identity = progress.activeIdentity;
  if (!identity) return h("p", { class: "muted-text", text: "Choose an identity first." });
  const { directory } = sc.context;
  const environmentName = directory.environmentName(sc.environmentId!);
  const lines = h(
    "ul",
    { class: "plain-list" },
    h("li", null, progress.reportGrant ? "Done: " : "Needed: ", h("strong", { text: "report deployments" }), ` for ${loaded.service.name} in ${environmentName}.`),
    h("li", null, progress.releaseGrant ? "Done: " : "Recommended: ", h("strong", { text: "register releases" }), ` for ${loaded.service.name}. The reviewed wrapper registers a release before it reports. Without this grant that registration is refused and the report is recorded as unmatched.`),
  );
  const revoked = revokedGrantNotes(progress);
  if (progress.reportGrant && (progress.releaseGrant || false)) return h("div", null, lines, h("p", { class: "field-hint", text: "Grants are exact. They do not cover other services or environments." }));
  if (loaded.unreadable.includes(identity.identity.id)) return h("div", null, lines, h("p", { class: "muted-text", text: "This identity's grants could not be read, so none will be created until a reload succeeds." }));

  const release = checkboxField({ name: "also_release", label: "Also allow it to register releases for this service", checked: !progress.releaseGrant, disabled: progress.releaseGrant !== null, hint: "Recommended. A release grant never lets the pipeline deploy anything." });
  const handle = formBlock({
    children: [lines, ...revoked, ...(progress.releaseGrant ? [] : [release.root])],
    submitLabel: progress.reportGrant ? "Add the release grant" : "Add the grants",
    busyLabel: "Adding…",
    context: { conflict: "This identity already has that grant, or it was disabled. Reload progress to see the current state.", codes: { invalid_machine_grant: "That grant was not accepted. The service must be associated with the environment." } },
    validate: () => (progress.reportGrant && !release.control.checked ? "Tick the release grant, or continue with the next step." : null),
    onSubmit: async () => {
      // Only what is missing is created, from the records read just now: revisiting this step cannot add a duplicate.
      let created = 0;
      try {
        if (!progress.reportGrant) {
          await createMachineGrant(identity.identity.id, "deployment.observation.report", loaded.service.id, sc.environmentId!, sc.signal);
          created += 1;
        }
        if (!progress.releaseGrant && release.control.checked) {
          await createMachineGrant(identity.identity.id, "release.register", loaded.service.id, null, sc.signal);
          created += 1;
        }
      } catch (error) {
        if (created > 0) {
          sc.notify("error", `${created} grant was added, but the next one failed (${describeWriteError(error).title}). Progress was reloaded: add the missing grant again.`);
          await sc.refresh();
          return;
        }
        throw error;
      }
      sc.notify("success", created === 1 ? "Grant added." : "Grants added.");
      await sc.refresh();
    },
  });
  return handle.form;
}

/** A grant that existed and was revoked is not the same as one never granted: say so, and what adding it again does not fix. */
function revokedGrantNotes(progress: OnboardingProgress): HTMLElement[] {
  const d = progress.diagnostics;
  if (!d) return [];
  const notes: HTMLElement[] = [];
  if (d.observationGrant.status === "revoked") notes.push(h("p", { class: "limitation", attrs: { role: "note" }, text: `The reporting grant for this environment was revoked (${d.observationGrant.revokedCount} earlier). Adding it again does not restore the credentials that carried the old one: issue a new credential afterwards.` }));
  if (d.releaseGrant.status === "revoked") notes.push(h("p", { class: "limitation", attrs: { role: "note" }, text: `The release grant for this service was revoked (${d.releaseGrant.revokedCount} earlier). Adding it again does not restore the credentials that carried the old one: issue a new credential afterwards.` }));
  return notes;
}

// ---- 6: credential --------------------------------------------------------------------------------------------

export function credentialStep(sc: StepContext): HTMLElement {
  const { progress, loaded } = sc;
  const identity = progress.activeIdentity;
  if (!identity || !progress.reportGrant) return h("p", { class: "muted-text", text: "Needs an identity with the reporting grant." });
  if (progress.credentials.length > 0) {
    return h(
      "div",
      null,
      h("p", null, `${progress.credentials.length} active credential${progress.credentials.length === 1 ? "" : "s"} already carr${progress.credentials.length === 1 ? "ies" : "y"} the reporting grant, so none is issued here.`),
      h("ul", { class: "plain-list" }, ...progress.credentials.map((credential) => h("li", null, identifier(credential.id), h("span", { class: "muted-text" }, " expires ", time(credential.expiresAt))))),
      ...(progress.diagnostics ? scopeWarnings(progress.diagnostics, { machineId: identity.identity.id, serviceId: loaded.service.id, environmentId: sc.environmentId! }) : []),
      h("p", { class: "field-hint", text: "A secret is shown once, when it is issued, and cannot be shown again. If it was lost, issue a new credential on the identity's page. A credential holds only the grants it was issued with, so after adding a grant issue a new one." }),
      h("p", null, link(machineHash(identity.identity.id), "Manage this identity's credentials")),
    );
  }
  if (loaded.unreadable.includes(identity.identity.id)) return h("p", { class: "muted-text", text: "This identity's credentials could not be read, so none will be issued until a reload succeeds. Issuing blindly could create a second one." });

  const counts = progress.diagnostics?.credentials.counts;
  const lifecycle = counts && counts.total > 0 ? h("p", { class: "limitation", attrs: { role: "note" }, text: `Credentials already issued to this identity: ${counts.expired} expired, ${counts.revoked} revoked, ${counts.active} active. None of the active ones carries the reporting grant for this environment, so a new one is needed. Store it in the pipeline, then remove the old secret there.` }) : null;
  const warnings = progress.diagnostics ? scopeWarnings(progress.diagnostics, { machineId: identity.identity.id, serviceId: loaded.service.id, environmentId: sc.environmentId! }) : [];
  const days = textField({ name: "days", label: "Valid for (days)", required: true, type: "number", min: 1, max: 89, value: "30", hint: "Between 1 and 89. Launchpad allows at most 90 days; the form leaves a margin for clock differences. Plan to rotate before it expires.", check: (value) => checkLifetimeDays(value) });
  const withRelease = progress.releaseGrant !== null;
  const handle = formBlock({
    children: [
      lifecycle,
      ...warnings,
      h("p", { class: "section-intro", text: `The credential will carry the reporting grant${withRelease ? " and the release grant" : ""} for ${loaded.service.name}. It can do nothing else.` }),
      days.root,
    ],
    fields: [days],
    submitLabel: "Issue credential",
    busyLabel: "Issuing…",
    context: { conflict: "A credential cannot be issued right now: the identity may have been disabled, or a grant was revoked. Reload progress.", codes: { invalid_machine_credential: "The grants or the lifetime were not accepted." } },
    onSubmit: async () => {
      const grantIds = [progress.reportGrant!.id, ...(progress.releaseGrant ? [progress.releaseGrant.id] : [])];
      const issued = await issueMachineCredential(identity.identity.id, grantIds, expiryFromDays(Number(days.control.value)), sc.signal);
      // The secret goes from the response straight into the one-time panel, and nowhere else.
      sc.showSecret("Credential issued: copy its secret now", issued.secret);
      await sc.refresh();
    },
  });
  return handle.form;
}

// ---- 7: reporter configuration ------------------------------------------------------------------------------

export function reportingStep(sc: StepContext): HTMLElement {
  const { progress, loaded } = sc;
  const destination = progress.destination;
  const source = progress.activeIdentity?.identity.source;
  if (!destination || !source) return h("p", { class: "muted-text", text: "Needs a destination and an identity with a source." });
  const config = reporterConfig({ serviceId: loaded.service.id, environmentId: sc.environmentId!, binding: destination, source, apiOrigin: window.location.origin });
  const block = (title: string, text: string, note?: string): HTMLElement => h("div", { class: "config-block" }, h("div", { class: "config-heading" }, h("h4", { text: title }), copyButton(text, "Copy")), note ? h("p", { class: "field-hint", text: note }) : null, h("pre", { class: "config-text", attrs: { tabindex: "0", "aria-label": title } }, h("code", { text })));
  return h(
    "div",
    { class: "reporting-config" },
    h("p", { class: "section-intro", text: "Add reporting around the deployment step your pipeline already has. These files contain no secret. The credential is added to your CI system's secret store, never to a file." }),
    h("div", { class: "registered-banner", attrs: { role: "note" } }, h("p", null, h("strong", { text: "A failed report never has to block a deployment." }), " The wrapper reports around your deployment command and then returns that command's own exit status. If reporting cannot be prepared it unsets the credential and runs the deployment as before. If Launchpad is unreachable or the credential is refused, the deployment still runs, and a missing report means the history is incomplete, not that the deployment failed. Do not make a deployment wait on Launchpad.")),
    h("div", { class: "config-block" }, h("h4", { text: "Before you start" }), h("ul", { class: "plain-list" }, ...config.prerequisites.map((item) => h("li", { text: item })))),
    config.qualifications.length > 0
      ? h("div", { class: "limitation", attrs: { role: "note" } }, h("p", null, h("strong", { text: config.workload === "ecs" ? "Read this first: ECS goes beyond the reviewed examples." : "Read this first." })), h("ul", { class: "plain-list" }, ...config.qualifications.map((item) => h("li", { text: item }))))
      : null,
    h(
      "ol",
      { class: "plain-list config-steps" },
      h("li", null, h("strong", { text: "Store the credential." }), ` In your CI system's secret store, as LAUNCHPAD_MACHINE_CREDENTIAL. ${source.system === "github-actions" ? "In GitHub: a repository secret." : ""}`),
      h("li", null, h("strong", { text: "Add the target file." }), ` Save the JSON below as ${config.target.filename} and replace ${config.target.placeholders.map((item) => item).join(", ")}. ${digestNote(config.workload)}`),
      h("li", null, h("strong", { text: "Add the step." }), ` Use the ${config.snippet.title} below, around your existing deployment command.`),
      h("li", null, h("strong", { text: "Check the credential." }), " Before relying on it, run the command below in the pipeline's environment: it shows the machine, organization and registered source, and nothing is changed."),
    ),
    block(`Target file: ${config.target.filename}`, config.target.text, `Pins this destination at revision ${destination.revision}. If you revise the destination, copy this again: a report must name the revision it was made against.`),
    h(
      "div",
      { class: "config-block" },
      h("h4", { text: "Environment variables" }),
      h(
        "dl",
        { class: "facts" },
        ...config.variables.flatMap((variable) => [h("dt", null, h("code", { text: variable.name })), h("dd", null, variable.value ? h("span", null, h("code", { text: variable.value }), " ", copyButton(variable.value, "Copy")) : h("em", { text: "set in the CI secret store" }), h("div", { class: "field-hint", text: variable.note }))]),
      ),
    ),
    block(config.snippet.title, config.snippet.text, "Adapted from the reviewed templates in examples/reporting. Replace the deployment command with your own."),
    block("Check the credential and source", config.verify, "Shows the machine, organization and registered source for the credential the pipeline holds. It does not test any grant: 77 means the credential or a grant was refused, 64 means the configuration is wrong."),
    integrationGuideBlock(source.system),
    h("p", { class: "field-hint", text: "Reports are claims by your pipeline. Launchpad records and correlates them. It does not run, approve or verify the deployment." }),
  );
}

// ---- 8: first observation --------------------------------------------------------------------------------------

export function observationStep(sc: StepContext, poll: { status: HTMLElement; check: () => Promise<void> }): HTMLElement {
  const { progress } = sc;
  const latest = progress.received;
  const identity = progress.activeIdentity;
  if (latest && identity) {
    const evidence = h("p", { class: "field-hint", text: "Checking which credential sent it…" });
    void credentialEvidence({ id: latest.observationId }, identity.credentials.map((credential) => credential.id), sc.signal).then((text) => {
      if (!sc.signal.aborted) evidence.textContent = text;
    });
    return h(
      "div",
      null,
      h("p", null, h("strong", { text: "Launchpad has accepted a report from this identity." }), ` It is for ${sc.loaded.service.name} in ${sc.context.directory.environmentName(sc.environmentId!)}, sent by ${identity.identity.name}. The latest was first received `, time(latest.firstReceivedAt, { relative: true }), ". This is read from the identity's whole history for this pair."),
      h("p", null, link(buildHash(["deployments", latest.observationId]), "Open the latest reported deployment")),
      evidence,
      h("p", { class: "field-hint", text: "That is receipt, not success: the report says what your pipeline claimed. Launchpad has not verified the deployment, and it did not run it." }),
    );
  }
  const other = progress.otherIdentityReport;
  const check = h("button", { class: "button button-secondary", attrs: { type: "button" }, text: "Check now", on: { click: () => void poll.check() } });
  const state = progress.evidence;
  return h(
    "div",
    null,
    h("p", { text: `Waiting for the first deployment report from ${identity ? `“${identity.identity.name}”` : "the chosen identity"} for this service and environment. Run the pipeline (a real deployment, or a rehearsal against a safe target) and this page will notice. It checks every ten seconds while it is open, and you can leave and come back: nothing here depends on this page staying open.` }),
    other
      ? h("div", { class: "limitation", attrs: { role: "note" } }, h("p", null, h("strong", { text: "A report for this service and environment already exists, but not from this identity." }), ` It came from ${other.reporterId} (`, h("a", { attrs: { href: buildHash(["deployments", other.observationId]) }, text: "open it" }), `). That does not show that this identity's credential works, so this step stays open until a report arrives from ${identity ? `“${identity.identity.name}”` : "it"}.`))
      : null,
    h("div", { class: "form-actions" }, check, poll.status),
    state.status === "error" ? h("p", { class: "muted-text", text: `Launchpad's reporting history could not be read just now (${state.problem.title}), so “nothing yet” is not certain.` }) : state.status === "pending" ? h("p", { class: "muted-text", text: "Reading the reporting history…" }) : null,
  );
}

/**
 * Which credential sent a report. A run records only the identity; the credential is on its
 * events, so this reads the run's events and compares. It says exactly what it found and
 * nothing more: a credential that is not one of this identity's, or events that cannot be
 * read, are reported as "not established", never as a failure or a confirmation.
 */
async function credentialEvidence(run: { id: string }, credentialIds: readonly string[], signal: AbortSignal): Promise<string> {
  try {
    const events = await listObservationEvents(run.id, null, signal);
    const used = [...new Set(events.items.map((event) => event.identity.credentialId))];
    if (used.length === 0) return "Which credential sent it could not be established.";
    const own = used.filter((id) => credentialIds.includes(id));
    if (own.length === used.length) return `Every event in the report was sent with credential ${own.join(", ")} of this identity.`;
    if (own.length > 0) return `Some events were sent with credential ${own.join(", ")} of this identity and some with another (${used.filter((id) => !own.includes(id)).join(", ")}).`;
    return `The report's events used credential ${used.join(", ")}, which is not among this identity's credentials listed here. Which credential you issued above sent it is not established.`;
  } catch (error) {
    if (error instanceof DOMException && error.name === "AbortError") return "";
    return "Which credential sent it could not be read just now.";
  }
}
