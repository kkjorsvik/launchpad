// Administrative actions on one machine identity. Each one explains its
// consequences before it happens (a confirmation dialog for anything that
// stops a pipeline or cannot be undone), sends the existing endpoint, and
// reports the outcome. Credential secrets pass straight from the issuing
// response into the one-time panel and nowhere else.
import type { MachineCredential, MachineGrant, MachineIdentity } from "../../api/contract";
import { describeWriteError } from "../../api/errors";
import { createMachineGrant, disableMachineIdentity, issueMachineCredential, registerMachineSource, renameMachineIdentity, revokeMachineCredential, revokeMachineGrant, rotateMachineCredential, type MachineCapability } from "../../api/writes";
import { h } from "../../lib/dom";
import { checkLifetimeDays, checkMachineName, checkSourcePart, expiryFromDays } from "../../lib/validation";
import { confirmAction } from "../../ui/dialog";
import { checkboxGroup, formBlock, selectField, textField } from "../../ui/forms";
import { secretPanel, type SecretPanel } from "../../ui/secret";
import { describedErrorBlock } from "../../ui/states";
import { type PlatformContext } from "../platform/shared";

export interface MachineActionDeps {
  context: PlatformContext;
  identity: MachineIdentity;
  signal: AbortSignal;
  /** Reload the whole page (the identity itself changed). */
  reload: () => void;
  refreshGrants: () => void;
  refreshCredentials: () => void;
  /** Where the one-time secret is shown. */
  secretHost: HTMLElement;
  status: { success(message: string): void };
}

export const capabilityLabels: Record<MachineCapability, string> = {
  "deployment.observation.report": "Report deployments for a service and environment",
  "release.register": "Register releases for a service",
};

const capabilityNotes: Record<MachineCapability, string> = {
  "release.register": "Lets a pipeline record that a release exists. It does not let it deploy anything.",
  "deployment.observation.report": "Lets a pipeline tell Launchpad about a deployment it ran. Launchpad records the report; it does not run or approve the deployment.",
};

/** Runs a button action that may fail, and shows a failure beside the button. */
function guarded(button: HTMLButtonElement, problem: HTMLElement, action: () => Promise<void>, context: Parameters<typeof describeWriteError>[1] = {}): void {
  button.disabled = true;
  problem.hidden = true;
  void action()
    .catch((error: unknown) => {
      problem.hidden = false;
      problem.replaceChildren(describedErrorBlock(describeWriteError(error, context)));
      problem.focus();
    })
    .finally(() => {
      button.disabled = false;
    });
}

function problemHost(): HTMLElement {
  const problem = h("div", { class: "form-error", attrs: { tabindex: "-1" } });
  problem.hidden = true;
  return problem;
}

// ---- rename ---------------------------------------------------------------------

export function renameForm(deps: MachineActionDeps): HTMLElement {
  const name = textField({ name: "rename", label: "Name", required: true, maxlength: 120, value: deps.identity.name, check: checkMachineName });
  const handle = formBlock({
    children: [name.root],
    fields: [name],
    submitLabel: "Rename",
    busyLabel: "Renaming…",
    validate: () => (name.control.value.trim() === deps.identity.name ? "That is already its name." : null),
    onSubmit: async () => {
      await renameMachineIdentity(deps.identity.id, name.control.value.trim(), deps.signal);
      deps.status.success("Renamed. Its ID and credentials are unchanged.");
      deps.reload();
    },
  });
  return handle.form;
}

// ---- disabling an identity ------------------------------------------------------

export function disableIdentityButton(deps: MachineActionDeps): HTMLElement {
  const problem = problemHost();
  const button = h("button", {
    class: "button button-danger-quiet",
    attrs: { type: "button" },
    text: "Disable identity",
    on: {
      click: () => {
        void (async () => {
          const confirmed = await confirmAction({
            title: `Disable “${deps.identity.name}”?`,
            summary: "This identity will be permanently disabled.",
            consequences: [
              "Every credential issued to it stops authenticating at once. Pipelines using them can no longer register releases or report deployments, and their requests are refused.",
              "It cannot be enabled again. To restore the automation you would create a new identity, register its source and issue new credentials.",
              "Its name, grants, credentials and the deployments it reported stay on record.",
            ],
            confirmLabel: "Disable identity permanently",
            danger: true,
            requireText: { label: "the identity's name", value: deps.identity.name },
          });
          if (!confirmed) return;
          guarded(button, problem, async () => {
            await disableMachineIdentity(deps.identity.id, deps.signal);
            deps.status.success("Identity disabled. All of its credentials have stopped working.");
            deps.reload();
          });
        })();
      },
    },
  });
  return h("div", { class: "detail-admin" }, h("div", { class: "detail-actions" }, button), problem);
}

// ---- source ---------------------------------------------------------------------

export function sourceForm(deps: MachineActionDeps): HTMLElement {
  const system = textField({ name: "system", label: "System", required: true, monospace: true, maxlength: 128, placeholder: "github-actions", hint: "The CI/CD system that will report, for example github-actions or gitlab-ci.", check: (value) => checkSourcePart(value, "System") });
  const instance = textField({ name: "instance", label: "Instance", required: true, monospace: true, maxlength: 128, placeholder: "github.com", hint: "Which installation of it, for example github.com or your own host name.", check: (value) => checkSourcePart(value, "Instance") });
  const handle = formBlock({
    children: [system.root, instance.root],
    fields: [system, instance],
    submitLabel: "Register source",
    busyLabel: "Registering…",
    context: { conflict: "A source is already registered for this identity. A source cannot be changed.", codes: { invalid_machine_identity: "The system or instance was not accepted." } },
    onSubmit: async () => {
      const confirmed = await confirmAction({
        title: "Register this source permanently?",
        summary: `Reports from this identity will be recorded as coming from ${system.control.value.trim()} at ${instance.control.value.trim()}.`,
        consequences: ["The source can never be changed or removed. If it is wrong, you would have to create a new identity.", "Launchpad shows the source with every deployment this identity reports. It does not verify that a report really came from that system."],
        confirmLabel: "Register source",
      });
      if (!confirmed) return;
      await registerMachineSource(deps.identity.id, system.control.value.trim(), instance.control.value.trim(), deps.signal);
      deps.status.success("Source registered. This identity can now be issued credentials.");
      deps.reload();
    },
  });
  return handle.form;
}

// ---- grants ---------------------------------------------------------------------

export function addGrantForm(deps: MachineActionDeps): HTMLElement {
  const { directory } = deps.context;
  const services = directory.serviceList();
  const capability = selectField({ name: "capability", label: "What it may do", required: true, options: (Object.keys(capabilityLabels) as MachineCapability[]).map((value): [string, string] => [value, capabilityLabels[value]]), hint: capabilityNotes["deployment.observation.report"] });
  const service = selectField({ name: "service_id", label: "Service", required: true, options: [["", "Choose a service"], ...services.map((s): [string, string] => [s.id, s.name])], check: (value) => (value === "" ? "Choose a service." : null) });
  const environment = selectField({ name: "environment_id", label: "Environment", required: true, options: [["", "Choose a service first"]], hint: "Reporting is allowed for exactly one service and environment pair. Grants are never wildcards.", check: (value) => (capability.control.value === "release.register" || value !== "" ? null : "Choose an environment.") });
  const sync = (): void => {
    const reports = capability.control.value === "deployment.observation.report";
    environment.root.hidden = !reports;
    const hint = capability.root.querySelector(".field-hint");
    if (hint) hint.textContent = capabilityNotes[capability.control.value as MachineCapability];
    const options = (directory.service(service.control.value)?.environmentIds ?? []).map((id): [string, string] => [id, directory.environmentName(id)]);
    environment.control.replaceChildren(h("option", { attrs: { value: "" }, text: service.control.value === "" ? "Choose a service first" : options.length === 0 ? "This service has no environments" : "Choose an environment" }), ...options.map(([value, label]) => h("option", { attrs: { value }, text: label })));
  };
  capability.control.addEventListener("change", sync);
  service.control.addEventListener("change", sync);
  sync();
  const handle = formBlock({
    children: [capability.root, service.root, environment.root],
    fields: [capability, service, environment],
    submitLabel: "Add grant",
    busyLabel: "Adding…",
    context: { conflict: "This identity already has that grant, or it is disabled.", notFound: "The service or environment is not associated, or no longer exists.", codes: { invalid_machine_grant: "That combination is not allowed. A report grant needs an environment the service is associated with." } },
    onSubmit: async () => {
      const reports = capability.control.value === "deployment.observation.report";
      await createMachineGrant(deps.identity.id, capability.control.value as MachineCapability, service.control.value, reports ? environment.control.value : null, deps.signal);
      deps.status.success("Grant added. Existing credentials do not gain it: issue a new credential to use it.");
      deps.refreshGrants();
      deps.refreshCredentials();
    },
  });
  return handle.form;
}

export function revokeGrantButton(deps: MachineActionDeps, grant: MachineGrant): HTMLElement {
  const problem = problemHost();
  const { directory } = deps.context;
  const where = `${directory.serviceName(grant.serviceId)}${grant.environmentId ? ` in ${directory.environmentName(grant.environmentId)}` : ""}`;
  const button = h("button", {
    class: "button button-danger-quiet",
    attrs: { type: "button", "aria-label": `Revoke grant: ${capabilityLabels[grant.capability as MachineCapability] ?? grant.capability}, ${where}` },
    text: "Revoke",
    on: {
      click: () => {
        void (async () => {
          const confirmed = await confirmAction({
            title: "Revoke this grant?",
            summary: `${deps.identity.name} will no longer be allowed to ${(capabilityLabels[grant.capability as MachineCapability] ?? grant.capability).toLowerCase()}: ${where}.`,
            consequences: ["Credentials that include this grant stop being able to use it, immediately. A credential that also holds other grants keeps working for those.", "A revoked grant cannot be restored. Granting again creates a new grant with a new ID, and credentials issued before it do not gain it.", "The grant stays in the list as history."],
            confirmLabel: "Revoke grant",
            danger: true,
          });
          if (!confirmed) return;
          guarded(button, problem, async () => {
            await revokeMachineGrant(deps.identity.id, grant.id, deps.signal);
            deps.status.success("Grant revoked.");
            deps.refreshGrants();
            deps.refreshCredentials();
          });
        })();
      },
    },
  });
  return h("div", null, button, problem);
}

// ---- credentials ----------------------------------------------------------------

function showSecret(deps: MachineActionDeps, heading: string, secret: string): SecretPanel {
  const panel = secretPanel({ heading, secret });
  deps.secretHost.replaceChildren(panel.element);
  panel.element.querySelector<HTMLElement>("code")?.focus();
  return panel;
}

export function issueCredentialForm(deps: MachineActionDeps, grants: readonly MachineGrant[], onPanel: (panel: SecretPanel) => void): HTMLElement {
  const { directory } = deps.context;
  const active = grants.filter((grant) => grant.revokedAt === null);
  if (deps.identity.source === null) return h("p", { class: "muted-text", text: "Register a source for this identity before issuing a credential." });
  if (active.length === 0) return h("p", { class: "muted-text", text: "This identity has no active grants. Add a grant first: a credential only carries grants that already exist." });
  const chosen = checkboxGroup({
    legend: "Grants this credential carries",
    hint: "A credential can use only the grants chosen here. It never gains grants added later.",
    options: active.map((grant): [string, string] => [grant.id, `${capabilityLabels[grant.capability as MachineCapability] ?? grant.capability}: ${directory.serviceName(grant.serviceId)}${grant.environmentId ? ` in ${directory.environmentName(grant.environmentId)}` : ""}`]),
    selected: active.length === 1 ? [active[0]!.id] : [],
  });
  const days = textField({ name: "days", label: "Valid for (days)", required: true, type: "number", min: 1, max: 89, value: "30", hint: "Between 1 and 89. Launchpad allows at most 90 days; the form leaves a margin for clock differences.", check: (value) => checkLifetimeDays(value) });
  const handle = formBlock({
    children: [chosen.root, days.root],
    fields: [days],
    submitLabel: "Issue credential",
    busyLabel: "Issuing…",
    validate: () => (chosen.values().length === 0 ? "Choose at least one grant for the credential to carry." : null),
    context: { conflict: "This identity cannot be issued a credential right now: it may be disabled, or a chosen grant was revoked. Reload and try again.", codes: { invalid_machine_credential: "The grants or the lifetime were not accepted." } },
    onSubmit: async () => {
      const issued = await issueMachineCredential(deps.identity.id, chosen.values(), expiryFromDays(Number(days.control.value)), deps.signal);
      // The secret goes from the response straight into the one-time panel. Nothing else receives it.
      onPanel(showSecret(deps, "Credential issued: copy its secret now", issued.secret));
      deps.status.success("Credential issued.");
      deps.refreshCredentials();
    },
  });
  return handle.form;
}

export function credentialActions(deps: MachineActionDeps, credential: MachineCredential, state: string, onPanel: (panel: SecretPanel) => void): HTMLElement {
  if (state !== "active") return h("span", { class: "muted-text", text: "—" });
  const problem = problemHost();
  const revoke = h("button", {
    class: "button button-danger-quiet",
    attrs: { type: "button", "aria-label": `Revoke credential ${credential.id}` },
    text: "Revoke",
    on: {
      click: () => {
        void (async () => {
          const confirmed = await confirmAction({
            title: "Revoke this credential?",
            summary: `Credential ${credential.id} will stop working.`,
            consequences: ["Any pipeline still using it is refused from this moment: its release registrations and deployment reports fail until it is given a new credential.", "It cannot be restored, and its secret cannot be recovered.", "Other credentials of this identity are not affected. The grants stay."],
            confirmLabel: "Revoke credential",
            danger: true,
          });
          if (!confirmed) return;
          guarded(revoke, problem, async () => {
            await revokeMachineCredential(deps.identity.id, credential.id, deps.signal);
            deps.status.success("Credential revoked.");
            deps.refreshCredentials();
          });
        })();
      },
    },
  });
  const rotate = h("button", {
    class: "button button-secondary",
    attrs: { type: "button", "aria-label": `Rotate credential ${credential.id}` },
    text: "Rotate",
    on: {
      click: () => {
        void (async () => {
          const days = textField({ name: "rotate_days", label: "New credential valid for (days)", required: true, type: "number", min: 1, max: 89, value: "30", check: (value) => checkLifetimeDays(value) });
          const confirmed = await confirmAction({
            title: "Rotate this credential?",
            summary: `Credential ${credential.id} will be revoked and replaced by a new one with the same grants.`,
            consequences: ["The old credential stops working immediately. Pipelines keep failing until you give them the new secret, so have the place to store it ready.", "The new secret is shown once, on the next screen. Launchpad cannot show it again.", "If rotation fails, the old credential is not revoked and nothing is lost."],
            confirmLabel: "Rotate credential",
            danger: true,
            extra: days.root,
            beforeConfirm: () => {
              const message = days.check();
              days.setError(message);
              if (message) days.control.focus();
              return message === null;
            },
          });
          if (!confirmed) return;
          guarded(rotate, problem, async () => {
            const issued = await rotateMachineCredential(deps.identity.id, credential.id, expiryFromDays(Number(days.control.value)), deps.signal);
            onPanel(showSecret(deps, "Credential rotated: copy the new secret now", issued.secret));
            deps.status.success("Credential rotated. The old one no longer works.");
            deps.refreshCredentials();
          });
        })();
      },
    },
  });
  return h("div", { class: "row-actions" }, rotate, revoke, problem);
}

