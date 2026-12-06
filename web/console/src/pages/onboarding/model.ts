// The checklist behind the guided "observed mode" onboarding (design: docs/web-console.md).
// It is a pure function from records Launchpad already returns to an ordered list
// of steps, so the future workflow page and any readiness summary can share it and
// it can be tested without a browser. Nothing here calls the API, writes, or
// guesses: a step is "done" only when a record proves it.
import type { DestinationBinding, MachineCredential, MachineGrant, MachineIdentity, ObservationRun, ServiceSummary } from "../../api/contract";
import type { Step } from "../../ui/steps";

export interface OnboardingFacts {
  /** The service being onboarded, or null before one is chosen. */
  service: ServiceSummary | null;
  /** Destination bindings of that service (any state). */
  bindings: readonly DestinationBinding[];
  /** Machine identities, with their grants and credential metadata, keyed by identity ID. */
  identities: readonly { identity: MachineIdentity; grants: readonly MachineGrant[]; credentials: readonly MachineCredential[] }[];
  /** Reported deployments for that service (a first page is enough to see that one exists). */
  observations: readonly ObservationRun[];
}

const reportCapability = "deployment.observation.report";

function isActiveCredential(credential: MachineCredential, now: Date): boolean {
  return credential.revokedAt === null && Date.parse(credential.expiresAt) > now.getTime();
}

/**
 * The environments of the service for which something is still missing at each stage.
 * Returned alongside the steps so the UI can say *which* environment is missing a
 * destination rather than only that one is.
 */
export interface OnboardingProgress {
  steps: Step[];
  environmentsWithoutDestination: string[];
  environmentsWithoutReporter: string[];
}

export function onboardingProgress(facts: OnboardingFacts, now: Date = new Date()): OnboardingProgress {
  const { service } = facts;
  const environmentIds = service?.environmentIds ?? [];
  const enabled = new Set(facts.bindings.filter((binding) => binding.enabled).map((binding) => binding.environmentId));
  const withoutDestination = environmentIds.filter((id) => !enabled.has(id));

  const reporters = facts.identities.filter(({ identity }) => identity.status === "active" && identity.source !== null);
  // An environment can be reported for when an active reporter holds an active report grant for it and an active credential carries that grant.
  const covered = new Set<string>();
  let hasScopedGrant = false;
  let hasCredential = false;
  for (const { grants, credentials } of reporters) {
    for (const grant of grants) {
      if (grant.revokedAt !== null || grant.capability !== reportCapability || grant.serviceId !== service?.id || grant.environmentId === null) continue;
      hasScopedGrant = true;
      if (credentials.some((credential) => credential.grantIds.includes(grant.id) && isActiveCredential(credential, now))) {
        hasCredential = true;
        covered.add(grant.environmentId);
      }
    }
  }
  const withoutReporter = environmentIds.filter((id) => !covered.has(id));
  const firstObservation = facts.observations.length > 0;

  const done = {
    service: service !== null,
    environments: environmentIds.length > 0,
    destinations: environmentIds.length > 0 && withoutDestination.length === 0,
    identity: reporters.length > 0,
    grants: hasScopedGrant,
    credential: hasCredential,
    // The pipeline's own configuration is invisible to Launchpad. The only proof it exists is that a report arrived.
    reporting: firstObservation,
    observation: firstObservation,
  };

  const order: [keyof typeof done, string, string][] = [
    ["service", "Choose the service", "An existing service in the catalog."],
    ["environments", "Associate its environments", "Environments are chosen when a service is registered. The API cannot add one to an existing service."],
    ["destinations", "Register a destination for each environment", "Where deployments to each environment are expected to go. Registered configuration, not checked."],
    ["identity", "Create a machine identity with a source", "What the pipeline authenticates as, and which CI/CD system it reports from."],
    ["grants", "Grant it reporting for exactly those environments", "One grant per service and environment pair. Never a wildcard."],
    ["credential", "Issue a scoped credential", "The secret is shown once and stored in your CI/CD system's secret store."],
    ["reporting", "Configure the pipeline to report", "Done in your CI/CD system, where Launchpad cannot see it. Confirmed by the first report."],
    ["observation", "Confirm the first reported deployment", "Launchpad has received a report for this service. It does not mean the deployment succeeded."],
  ];
  let currentSet = false;
  const steps: Step[] = order.map(([id, label, detail]) => {
    let state: Step["state"];
    if (done[id]) state = "done";
    else if (!currentSet) {
      state = "current";
      currentSet = true;
    } else state = "todo";
    return { id, label, detail, state };
  });
  return { steps, environmentsWithoutDestination: withoutDestination, environmentsWithoutReporter: withoutReporter };
}
