// The checklist behind guided observed-mode onboarding. It is a pure function from
// records Launchpad already returns to an ordered list of steps for ONE service and
// ONE environment, so the workflow page, a readiness summary and the tests can
// share it without a browser. Nothing here calls the API, writes, or guesses: a
// step is "done" only when a persisted record proves it, which is what makes the
// workflow resumable from any browser and keeps a revisit from creating duplicates.
import type { DestinationBinding, LatestReportEvidence, MachineCredential, MachineGrant, MachineIdentity, ReportingDiagnostics, ServiceSummary } from "../../api/contract";
import type { DescribedError } from "../../api/errors";
import type { Step } from "../../ui/steps";

export interface IdentityFacts {
  identity: MachineIdentity;
  grants: readonly MachineGrant[];
  credentials: readonly MachineCredential[];
}

/**
 * What Launchpad's reporting diagnostics say about the chosen identity, service and environment. It replaces searching
 * the newest reports: the diagnostic reads the identity's whole accepted history for exactly this pair.
 */
export type EvidenceState =
  | { status: "none" }
  | { status: "pending" }
  | { status: "error"; problem: DescribedError }
  | {
      status: "ready";
      diagnostics: ReportingDiagnostics;
      /** Set only when this identity has never reported for the pair but another identity has: the newest such report. */
      otherReport: { observationId: string; reporterId: string } | null;
    };

export interface OnboardingFacts {
  /** The service being onboarded, or null before one is chosen. */
  service: ServiceSummary | null;
  /** The environment being onboarded, or null before one is chosen. */
  environmentId: string | null;
  /** Administrator destination bindings of that service (any state, full locator). */
  bindings: readonly DestinationBinding[];
  /** Machine identities with their grants and credential metadata. */
  identities: readonly IdentityFacts[];
  /** The identity the person chose to continue with (from the address), if any. */
  selectedIdentityId?: string | null;
  /** The reporting diagnostics for the chosen identity and environment, once read. */
  evidence?: EvidenceState;
}

const reportCapability = "deployment.observation.report";
const releaseCapability = "release.register";

export type DestinationState = "none" | "disabled" | "enabled";

export interface OnboardingProgress {
  steps: Step[];
  /** The id of the step that is next, or null when everything is done. */
  currentStepId: string | null;
  destinationState: DestinationState;
  destination: DestinationBinding | null;
  /** The identity the workflow continues with: the chosen one, else the one that already reports for this pair. */
  activeIdentity: IdentityFacts | null;
  /** Active identities with a source that already hold an active report grant for the pair. */
  reporters: readonly IdentityFacts[];
  reportGrant: MachineGrant | null;
  releaseGrant: MachineGrant | null;
  /** Active, unexpired credentials that carry the report grant. Their secrets are unrecoverable by design. */
  credentials: readonly MachineCredential[];
  /** True when the service has no environment to choose from: the one thing this workflow cannot fix. */
  noEnvironments: boolean;
  /** The diagnostics, when they describe exactly the active identity, service and environment. */
  diagnostics: ReportingDiagnostics | null;
  evidence: EvidenceState;
  /**
   * The latest accepted report from the chosen identity for this exact service and environment, from the identity's
   * whole history. It is the relationship the API can establish; which credential sent it is an event-level fact.
   */
  received: LatestReportEvidence | null;
  /** A report for the same pair from a different identity. It does not confirm the chosen identity. */
  otherIdentityReport: { observationId: string; reporterId: string } | null;
}

function usable(entry: IdentityFacts): boolean {
  return entry.identity.status === "active" && entry.identity.source !== null;
}

function activeGrant(entry: IdentityFacts, capability: string, serviceId: string, environmentId: string | null): MachineGrant | null {
  return entry.grants.find((grant) => grant.revokedAt === null && grant.capability === capability && grant.serviceId === serviceId && grant.environmentId === environmentId) ?? null;
}

function isActiveCredential(credential: MachineCredential, now: Date): boolean {
  return credential.revokedAt === null && Date.parse(credential.expiresAt) > now.getTime();
}

export function onboardingProgress(facts: OnboardingFacts, now: Date = new Date()): OnboardingProgress {
  const { service } = facts;
  const environmentIds = service?.environmentIds ?? [];
  const environmentId = service && facts.environmentId && environmentIds.includes(facts.environmentId) ? facts.environmentId : null;

  const destination = service && environmentId ? (facts.bindings.find((binding) => binding.serviceId === service.id && binding.environmentId === environmentId) ?? null) : null;
  const destinationState: DestinationState = destination === null ? "none" : destination.enabled ? "enabled" : "disabled";

  const reporters = service && environmentId ? facts.identities.filter((entry) => usable(entry) && activeGrant(entry, reportCapability, service.id, environmentId) !== null) : [];
  const chosen = facts.identities.find((entry) => entry.identity.id === facts.selectedIdentityId) ?? null;
  // The chosen identity wins. Without a choice, resuming picks the identity that already reports for this pair, but only when that is unambiguous.
  const activeIdentity = chosen ?? (reporters.length === 1 ? reporters[0]! : null);

  const reportGrant = service && environmentId && activeIdentity ? activeGrant(activeIdentity, reportCapability, service.id, environmentId) : null;
  const releaseGrant = service && activeIdentity ? activeGrant(activeIdentity, releaseCapability, service.id, null) : null;
  const credentials = reportGrant && activeIdentity ? activeIdentity.credentials.filter((credential) => credential.grantIds.includes(reportGrant.id) && isActiveCredential(credential, now)) : [];
  const evidence: EvidenceState = facts.evidence ?? { status: "none" };
  // Diagnostics for another identity or pair (a stale read) must never count for this one.
  const diagnostics = evidence.status === "ready" && service && environmentId && activeIdentity && evidence.diagnostics.machine.id === activeIdentity.identity.id && evidence.diagnostics.serviceId === service.id && evidence.diagnostics.environmentId === environmentId ? evidence.diagnostics : null;
  const received = diagnostics?.reporting.latest ?? null;
  const otherIdentityReport = diagnostics && received === null && evidence.status === "ready" ? evidence.otherReport : null;

  const done = {
    service: service !== null,
    environment: environmentId !== null,
    destination: destinationState === "enabled",
    identity: activeIdentity !== null && usable(activeIdentity),
    grants: reportGrant !== null,
    credential: credentials.length > 0,
    // The pipeline's own configuration is invisible to Launchpad. The only proof it exists is that a report arrived.
    reporting: received !== null,
    observation: received !== null,
  };

  const noEnvironments = service !== null && environmentIds.length === 0;
  const detail: Record<keyof typeof done, string> = {
    service: "An existing service in the catalog.",
    environment: noEnvironments ? "This service has no environments yet. Associate an existing one." : "One of the service's associated environments.",
    destination: destinationState === "disabled" ? "A destination is registered but disabled. Enable it by revising it." : "Where deployments to this environment are expected to go. Registered configuration, not checked.",
    identity: "What the pipeline authenticates as, and which CI/CD system it reports from.",
    grants: "One grant for exactly this service and environment. Never a wildcard.",
    credential: "The secret is shown once and stored in your CI/CD system's secret store.",
    reporting: "Done in your CI/CD system, where Launchpad cannot see it. Confirmed by the first report.",
    observation: "Launchpad has accepted a report for this service and environment from this identity, read from its whole history. It does not mean the deployment succeeded.",
  };
  const labels: Record<keyof typeof done, string> = {
    service: "Choose the service",
    environment: "Choose an environment",
    destination: "Register a destination",
    identity: "Choose a machine identity",
    grants: "Grant it reporting for this environment",
    credential: "Issue a reporting credential",
    reporting: "Configure the pipeline to report",
    observation: "Confirm the first reported deployment",
  };
  const order = Object.keys(labels) as (keyof typeof done)[];
  let currentSet = false;
  const steps: Step[] = order.map((id) => {
    let state: Step["state"];
    if (done[id]) state = "done";
    else if (!currentSet) {
      currentSet = true;
      state = "current";
    } else state = "todo";
    return { id, label: labels[id], detail: detail[id], state };
  });
  const current = steps.find((step) => step.state === "current" || step.state === "blocked");
  return { steps, currentStepId: current?.id ?? null, destinationState, destination, activeIdentity, reporters, reportGrant, releaseGrant, credentials, noEnvironments, diagnostics, evidence, received, otherIdentityReport };
}
