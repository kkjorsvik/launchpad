import type { DestinationBinding, ServiceSummary } from "../../api/contract";
import { bestEffort, getReportingDiagnostics, getService, listAllDestinationBindings, listMachineCredentials, listMachineGrants, listMachineIdentities, listObservations } from "../../api/data";
import { diagnosticsProblem } from "../../ui/diagnostics";
import type { EvidenceState, IdentityFacts, OnboardingFacts } from "./model";

export interface LoadedFacts {
  service: ServiceSummary;
  bindings: DestinationBinding[];
  identities: IdentityFacts[];
  /** Identities whose grants or credentials could not be read. Nothing is created for them until a reload succeeds. */
  unreadable: string[];
  /** The service has more destinations than were read (never expected: one per environment). */
  bindingsPartial: boolean;
}

/** More identities than this and the grants of the rest are not read; the page says so. */
const identityReadLimit = 100;

/**
 * Reads every record the checklist depends on, from the server, for one service.
 * The reads that decide whether something must be created (the service, its
 * destinations and the identity list) are required: if one fails the whole load
 * fails, so a failed read can never look like "nothing exists yet" and lead to a
 * duplicate. Per-identity reads degrade into `unreadable`, which blocks writes for
 * just that identity.
 */
export async function loadOnboardingFacts(serviceId: string, signal: AbortSignal): Promise<LoadedFacts> {
  const [service, bindings, identityList] = await Promise.all([
    getService(serviceId, signal),
    listAllDestinationBindings({ service_id: serviceId }, signal),
    listMachineIdentities(signal),
  ]);
  const unreadable: string[] = [];
  const identities: IdentityFacts[] = [];
  await Promise.all(
    identityList.slice(0, identityReadLimit).map(async (identity) => {
      const grants = await bestEffort(() => listMachineGrants(identity.id, signal));
      if (grants === null) {
        unreadable.push(identity.id);
        identities.push({ identity, grants: [], credentials: [] });
        return;
      }
      // Credentials matter only for an identity that holds a grant for this service.
      const relevant = grants.some((grant) => grant.serviceId === serviceId && grant.revokedAt === null);
      const credentials = relevant ? await bestEffort(() => listMachineCredentials(identity.id, signal)) : [];
      if (credentials === null) unreadable.push(identity.id);
      identities.push({ identity, grants, credentials: credentials ?? [] });
    }),
  );
  // Promise.all finishes in any order: put the identities back in the server's order.
  const order = new Map(identityList.map((identity, index) => [identity.id, index]));
  identities.sort((a, b) => (order.get(a.identity.id) ?? 0) - (order.get(b.identity.id) ?? 0));
  return { service, bindings: bindings.items, bindingsPartial: !bindings.complete, identities, unreadable };
}

export function toFacts(loaded: LoadedFacts, environmentId: string | null, selectedIdentityId: string | null, evidence: EvidenceState = { status: "none" }): OnboardingFacts {
  return { service: loaded.service, environmentId, bindings: loaded.bindings, identities: loaded.identities, selectedIdentityId, evidence };
}

/**
 * Reads the reporting diagnostics for one identity and pair. When that identity has never reported for the pair it
 * also asks, exactly, whether any other identity has (the single newest report for the pair), so the page can say
 * "someone else reported" without scanning a window of recent reports. A failure is returned as `error`, never as
 * "nothing reported": an unknown must not look like a known absence.
 */
export async function loadEvidence(machineId: string, serviceId: string, environmentId: string, signal: AbortSignal): Promise<Extract<EvidenceState, { status: "ready" | "error" }>> {
  try {
    const diagnostics = await getReportingDiagnostics(machineId, serviceId, environmentId, signal);
    let otherReport: { observationId: string; reporterId: string } | null = null;
    if (!diagnostics.reporting.everReported) {
      const newest = await bestEffort(() => listObservations({ service_id: serviceId, environment_id: environmentId }, null, signal, 1));
      const run = newest?.items[0];
      if (run && run.identity.reporterId !== machineId) otherReport = { observationId: run.id, reporterId: run.identity.reporterId };
    }
    return { status: "ready", diagnostics, otherReport };
  } catch (error) {
    if (error instanceof DOMException && error.name === "AbortError") throw error;
    return { status: "error", problem: diagnosticsProblem(error) };
  }
}
