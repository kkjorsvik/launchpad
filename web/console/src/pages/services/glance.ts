import { policySection } from "../../ui/policy";
import { baselineSection } from "../../ui/baseline";
import type { ActivityRun, EnvironmentSummary, ObservationRun, ServiceOperationalSummary, SummaryRange } from "../../api/contract";
import type { Directory } from "../../api/directory";
import { h } from "../../lib/dom";
import { buildHash } from "../../lib/router";
import { identifier, statePill, time } from "../../ui/components";
import { pipelineCell } from "../../ui/pipeline";
import { correlationChip, evidenceChip } from "../../ui/evidence";
import { rangeLabels } from "../../ui/operational";
import { bindingMatchLabel, matchLabel } from "../deployments/labels";
import { latestReported } from "./catalog-model";
import { releaseHash } from "./shared";

/**
 * The developer's questions about one service, answered from GET /v1/service-summaries?service_id=:
 * who owns it, where it is expected to deploy, what was last registered, what was last reported and with what
 * outcome, and whether it has ever reported. Registration, destination configuration and reports stay in separate
 * places with separate labels: none of them says what is running now.
 */
export function serviceGlance(item: ServiceOperationalSummary, directory: Directory, range: SummaryRange): HTMLElement {
  const { service } = item;
  const latest = latestReported(item);
  const team = directory.hasTeamName(service.owningTeamId) ? directory.teamName(service.owningTeamId) : `${service.owningTeamId} (team names are shown for teams you belong to)`;
  const project = service.projectId ? (directory.hasProjectName(service.projectId) ? directory.projectName(service.projectId) : `${service.projectId} (project names are visible to administrators)`) : "Not part of a project";
  const destinations = item.environments.filter((e) => e.destination);
  const o = item.observations;

  const answers = h(
    "div",
    { class: "answer-grid" },
    answer("Who owns it", h("span", null, h("strong", { text: team }), h("br"), h("span", { class: "muted-text", text: project }))),
    answer(
      "Where it is expected to deploy",
      destinations.length === 0
        ? h("span", { class: "muted-text", text: item.environments.length === 0 ? "No environment is attached." : "No destination is registered yet." })
        : h("span", null, h("strong", { text: `${destinations.length} of ${item.environments.length} environment${item.environments.length === 1 ? "" : "s"}` }), h("br"), h("span", { class: "muted-text", text: destinations.map((e) => `${e.name}: ${e.destination?.type}${e.destination?.enabled ? "" : " (disabled)"}`).join(" · ") })),
      evidenceChip("registered"),
    ),
    answer(
      "Latest registered release",
      item.latestRegisteredRelease
        ? h("span", null, h("a", { class: "row-link", attrs: { href: releaseHash(service.id, item.latestRegisteredRelease.id) }, text: item.latestRegisteredRelease.id }), h("br"), time(item.latestRegisteredRelease.createdAt, { relative: true }), item.latestRegisteredRelease.sourceCommit ? h("span", null, h("br"), identifier(item.latestRegisteredRelease.sourceCommit, "commit")) : null)
        : h("span", { class: "muted-text", text: "None registered" }),
      evidenceChip("registered"),
    ),
    answer(
      "Latest reported deployment",
      latest
        ? h("span", null, h("a", { class: "row-link", attrs: { href: buildHash(["deployments", latest.id]), "aria-label": "Open the latest reported deployment" } }, statePill(latest.state, latest.stale)), h("br"), h("span", { class: "muted-text" }, `${environmentName(item, latest.environmentId)} · `, time(latest.firstReceivedAt, { relative: true })))
        : h("span", { class: "muted-text", text: "Nothing reported yet" }),
      evidenceChip("reported"),
    ),
    answer(
      "Has it ever reported",
      item.neverReported
        ? h("span", null, h("strong", { text: "Never" }), h("br"), h("span", { class: "muted-text", text: item.capabilities?.manageTrustedDestinations ? "No report has been received. Onboarding connects a pipeline." : "No report has been received for this service." }))
        : h("span", null, h("strong", { text: "Yes" }), h("br"), h("span", { class: "muted-text" }, "Last report received ", time(item.lastReceivedAt, { relative: true }))),
      evidenceChip("reported"),
    ),
    answer(
      `Reports, ${rangeLabels[range].toLowerCase()}`,
      o.total === 0
        ? h("span", { class: "muted-text", text: item.neverReported ? "—" : "None in this window" })
        : h("span", null, h("strong", { text: String(o.total) }), h("br"), h("span", { class: "muted-text", text: `${o.succeeded} reported succeeded · ${o.failed} failed · ${o.rolledBack} rolled back${o.disputed ? ` · ${o.disputed} disputed` : ""}${o.inProgress ? ` · ${o.inProgress} in progress${o.stale ? ` (${o.stale} stale)` : ""}` : ""}` })),
      evidenceChip("reported"),
    ),
  );
  return h("div", null, answers);
}

function environmentName(item: ServiceOperationalSummary, id: string): string {
  return item.environments.find((e) => e.id === id)?.name ?? id;
}

function answer(question: string, body: Node, chip?: Node): HTMLElement {
  return h("div", { class: "env-card" }, h("p", { class: "metric-label" }, question, chip ? h("span", null, " ", chip) : null), h("div", { class: "answer-body" }, body));
}

/** One card per associated environment: the current destination, the latest reported deployment, and links to the records behind them. */
export function environmentCards(item: ServiceOperationalSummary, observations: ReadonlyMap<string, ObservationRun>, signal: AbortSignal): HTMLElement {
  if (item.environments.length === 0) return h("p", { class: "muted-text", text: "No environment is attached to this service." });
  const grid = h("div", { class: "env-cards" });
  for (const env of item.environments) grid.append(environmentCard(item, env, observations, signal));
  return grid;
}

function environmentCard(item: ServiceOperationalSummary, env: EnvironmentSummary, observations: ReadonlyMap<string, ObservationRun>, signal: AbortSignal): HTMLElement {
  // Destination configuration is offered by capability, not role: the server says whether this account may manage it.
  const manageDestinations = item.capabilities?.manageTrustedDestinations === true;
  const run = env.latestReportedDeployment;
  const destination = env.destination
    ? h("span", null, h("strong", { text: env.destination.type }), h("span", { class: "muted-text", text: ` · revision ${env.destination.revision} · ${env.destination.enabled ? "enabled" : "disabled"}` }))
    : h("span", { class: "muted-text", text: "No destination is registered for this environment." });
  const links = h(
    "div",
    { class: "env-card-links" },
    h("a", { attrs: { href: buildHash(["deployments"], { service_id: item.service.id, environment_id: env.id }) }, text: "All reports for this environment" }),
    run ? h("a", { attrs: { href: buildHash(["deployments", run.id]) }, text: "Latest report" }) : null,
    run?.releaseId ? h("a", { attrs: { href: releaseHash(item.service.id, run.releaseId) }, text: "Reported release" }) : null,
    manageDestinations ? h("a", { attrs: { href: buildHash(["onboarding", item.service.id], { environment_id: env.id }) }, text: "Reporting setup and checks" }) : null,
    manageDestinations && env.destination ? h("a", { attrs: { href: buildHash(["destinations", env.destination.id]) }, text: "Destination settings" }) : null,
    manageDestinations && !env.destination ? h("a", { attrs: { href: buildHash(["destinations", "new"], { service_id: item.service.id, environment_id: env.id }) }, text: "Register a destination" }) : null,
  );
  return h(
    "section",
    { class: "env-card", attrs: { "aria-label": `Environment ${env.name}` } },
    h("h4", { text: env.name }),
    h(
      "dl",
      null,
      h("div", null, h("dt", null, "Expected destination ", evidenceChip("registered")), h("dd", null, destination)),
      h("div", null, h("dt", null, "Latest reported deployment ", evidenceChip("reported")), h("dd", null, run ? reportedBlock(run, env, observations.get(run.id)) : h("span", { class: "muted-text", text: "Nothing has been reported for this environment." }))),
    ),
    env.baseline ? baselineSection(env.baseline, signal) : null,
    policySection(item.service.id, env.id, signal),
    links,
  );
}

function reportedBlock(run: ActivityRun, env: EnvironmentSummary, full: ObservationRun | undefined): HTMLElement {
  const current = env.destination;
  // The binding a report referred to is history; the registered destination may have been revised since. Say both.
  const against = run.bindingId
    ? current && current.id === run.bindingId && current.revision !== run.bindingRevision
      ? `Reported against destination revision ${run.bindingRevision}; the registered destination is now revision ${current.revision}.`
      : `${bindingMatchLabel(run.bindingMatch)}${run.bindingRevision ? ` (revision ${run.bindingRevision})` : ""}.`
    : bindingMatchLabel(run.bindingMatch) + ".";
  return h(
    "div",
    { class: "summary-cell" },
    h("span", null, statePill(run.state, run.stale), " ", time(run.firstReceivedAt, { relative: true })),
    h("span", { class: "muted-text", text: `${run.sourceSystem} reported ${run.destinationType}` }),
    full ? pipelineCell(full) : h("a", { attrs: { href: buildHash(["deployments", run.id]) }, text: "View report and pipeline" }),
    h("span", null, correlationChip(run.releaseMatch, matchLabel(run.releaseMatch))),
    h("span", { class: "muted-text", text: against }),
  );
}

export function glanceFootnote(): HTMLElement {
  return h("p", { class: "field-hint", text: "Registered means Launchpad was told it exists. Reported means a CI/CD system said it deployed. Neither is checked against the running system, and the latest of either is not necessarily what is running now." });
}
