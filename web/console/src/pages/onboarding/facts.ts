import type { DestinationBinding, ObservationRun, ServiceSummary } from "../../api/contract";
import { bestEffort, getService, listAllDestinationBindings, listMachineCredentials, listMachineGrants, listMachineIdentities, listObservations } from "../../api/data";
import type { IdentityFacts, OnboardingFacts } from "./model";

export interface LoadedFacts {
  service: ServiceSummary;
  bindings: DestinationBinding[];
  identities: IdentityFacts[];
  observations: ObservationRun[];
  /** The observation read failed, so "no report yet" is unknown rather than known. */
  observationsUnknown: boolean;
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
  const [service, bindings, identityList, observations] = await Promise.all([
    getService(serviceId, signal),
    listAllDestinationBindings({ service_id: serviceId }, signal),
    listMachineIdentities(signal),
    bestEffort(() => listObservations({ service_id: serviceId }, null, signal, 25)),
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
  return { service, bindings: bindings.items, bindingsPartial: !bindings.complete, identities, observations: observations?.items ?? [], observationsUnknown: observations === null, unreadable };
}

export function toFacts(loaded: LoadedFacts, environmentId: string | null, selectedIdentityId: string | null): OnboardingFacts {
  return { service: loaded.service, environmentId, bindings: loaded.bindings, identities: loaded.identities, selectedIdentityId, observations: loaded.observations };
}
