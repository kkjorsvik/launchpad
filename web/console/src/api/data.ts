import { get } from "./client";
import {
  parseDestinationBinding,
  parseDestinationBindings,
  parseEnvironmentMetadata,
  parseMachineCredentials,
  parseMachineGrants,
  parseMachineIdentities,
  parseMe,
  parseObservationEvent,
  parseObservationRun,
  parsePage,
  parseProjects,
  parseProviderConnections,
  parseRegisteredReleases,
  parseRevisionPage,
  parseServices,
  parseTeams,
  type CurrentUser,
  type DestinationBinding,
  type EnvironmentLabel,
  type MachineCredential,
  type MachineGrant,
  type MachineIdentity,
  type NamedRecord,
  type ProviderConnection,
  type RevisionPage,
  type ObservationEvent,
  type ObservationRun,
  type Page,
  type RegisteredRelease,
  type ServiceSummary,
} from "./contract";
import { ApiError } from "./errors";

/** Query fields accepted by GET /v1/deployment-observations. The server rejects any other. */
export interface ObservationFilters {
  service_id?: string;
  environment_id?: string;
  /** Observations Launchpad matched to this registered release. */
  release_id?: string;
  state?: string;
  kind?: string;
  source_system?: string;
  stale?: "true" | "false";
  /** RFC 3339 instant; inclusive lower bound on first receipt. */
  since?: string;
}

export const observationFilterKeys = ["service_id", "environment_id", "release_id", "state", "kind", "source_system", "stale", "since"] as const;

export async function listObservations(filters: ObservationFilters, after?: string | null, signal?: AbortSignal, limit?: number): Promise<Page<ObservationRun>> {
  const query: Record<string, string | number | undefined> = { ...filters, after: after ?? undefined, limit };
  return parsePage(await get("/v1/deployment-observations", query, signal), "observations", parseObservationRun);
}

export async function getObservation(id: string, signal?: AbortSignal): Promise<ObservationRun> {
  return parseObservationRun(await get(`/v1/deployment-observations/${encodeURIComponent(id)}`, undefined, signal));
}

export async function listObservationEvents(id: string, after?: string | null, signal?: AbortSignal): Promise<Page<ObservationEvent>> {
  const query: Record<string, string | number | undefined> = { limit: 200, after: after ?? undefined };
  return parsePage(await get(`/v1/deployment-observations/${encodeURIComponent(id)}/events`, query, signal), "events", parseObservationEvent);
}

export async function listServices(signal?: AbortSignal): Promise<ServiceSummary[]> {
  return parseServices(await get("/v1/services", undefined, signal));
}

/** GET /v1/services/{id}/releases: a plain array, all releases. There is no single-release endpoint. */
export async function listReleases(serviceId: string, signal?: AbortSignal): Promise<RegisteredRelease[]> {
  return parseRegisteredReleases(await get(`/v1/services/${encodeURIComponent(serviceId)}/releases`, undefined, signal));
}

/** Administrators see every team; anyone else sees only teams they belong to. */
export async function listTeams(signal?: AbortSignal): Promise<NamedRecord[]> {
  return parseTeams(await get("/v1/teams", undefined, signal));
}

/** Administrator-only. */
export async function listProjects(signal?: AbortSignal): Promise<NamedRecord[]> {
  return parseProjects(await get("/v1/projects", undefined, signal));
}

/** GET /v1/me: the authoritative role and organization display metadata. */
export async function getMe(signal?: AbortSignal): Promise<CurrentUser> {
  return parseMe(await get("/v1/me", undefined, signal));
}

/** GET /v1/environment-metadata: id, slug and name of the environments this caller may know about. */
export async function listEnvironmentMetadata(signal?: AbortSignal): Promise<EnvironmentLabel[]> {
  return parseEnvironmentMetadata(await get("/v1/environment-metadata", undefined, signal));
}

// ---- platform engineering reads (administrator-only on the server) ---------------

export interface BindingFilters {
  service_id?: string;
  environment_id?: string;
  enabled?: "true" | "false";
}

/** Not paginated by the server. Disabled bindings are included unless filtered. */
export async function listDestinationBindings(filters: BindingFilters = {}, signal?: AbortSignal): Promise<DestinationBinding[]> {
  return parseDestinationBindings(await get("/v1/destination-bindings", { ...filters }, signal));
}

export async function getDestinationBinding(id: string, signal?: AbortSignal): Promise<DestinationBinding> {
  return parseDestinationBinding(await get(`/v1/destination-bindings/${encodeURIComponent(id)}`, undefined, signal));
}

/** Immutable history, oldest first. `after` is the last revision already shown. */
export async function listBindingRevisions(id: string, after?: number | null, signal?: AbortSignal, limit = 50): Promise<RevisionPage> {
  const query: Record<string, string | number | undefined> = { limit, after_revision: after ?? undefined };
  return parseRevisionPage(await get(`/v1/destination-bindings/${encodeURIComponent(id)}/revisions`, query, signal));
}

export async function listProviderConnections(signal?: AbortSignal): Promise<ProviderConnection[]> {
  return parseProviderConnections(await get("/v1/provider-connections", undefined, signal));
}

export async function listMachineIdentities(signal?: AbortSignal): Promise<MachineIdentity[]> {
  return parseMachineIdentities(await get("/v1/machine-identities", undefined, signal));
}

export async function listMachineGrants(id: string, signal?: AbortSignal): Promise<MachineGrant[]> {
  return parseMachineGrants(await get(`/v1/machine-identities/${encodeURIComponent(id)}/grants`, undefined, signal));
}

/** Metadata only. Secrets exist only in the one response that issues or rotates a credential, which this console never calls. */
export async function listMachineCredentials(id: string, signal?: AbortSignal): Promise<MachineCredential[]> {
  return parseMachineCredentials(await get(`/v1/machine-identities/${encodeURIComponent(id)}/credentials`, undefined, signal));
}

// ---- session -------------------------------------------------------------------

export type SessionState =
  | { kind: "signed_out" }
  /**
   * Authenticated at the identity provider, but /v1/me says there is no active
   * membership. The server does not say why (no invitation yet, a suspended
   * membership and others look the same), so the UI must not claim more.
   */
  | { kind: "no_membership" }
  /** /v1/me refused the caller (for example a suspended user or archived organization). */
  | { kind: "denied" }
  | { kind: "ready"; me: CurrentUser; role: "admin" | "member"; services: ServiceSummary[]; environments: EnvironmentLabel[] | null };

/**
 * Works out what to show after sign-in:
 *
 *   GET /auth/session            401 -> signed out
 *   GET /v1/me                   401 -> no active membership, 403 -> access denied,
 *                                200 -> authoritative role and organization
 *   GET /v1/services             the services this caller may view
 *   GET /v1/environment-metadata labels for environments (best effort)
 *
 * Any other failure (5xx, network, an unexpected response) is thrown so the
 * caller can offer a retry: it is neither "signed out" nor "no access". The role
 * only decides what the UI offers; the server authorizes every request itself.
 */
export async function detectSession(signal?: AbortSignal): Promise<SessionState> {
  try {
    await get("/auth/session", undefined, signal);
  } catch (error) {
    if (error instanceof ApiError && error.status === 401) return { kind: "signed_out" };
    throw error;
  }
  let me: CurrentUser;
  try {
    me = await getMe(signal);
  } catch (error) {
    if (error instanceof ApiError && error.status === 401) return { kind: "no_membership" };
    if (error instanceof ApiError && error.status === 403) return { kind: "denied" };
    throw error;
  }
  const [services, environments] = await Promise.all([listServices(signal), bestEffort(() => listEnvironmentMetadata(signal))]);
  return { kind: "ready", me, role: me.role, services, environments };
}

/** Names are an enhancement: failing to load them must not hide the data they decorate. */
export async function bestEffort<T>(load: () => Promise<T>): Promise<T | null> {
  try {
    return await load();
  } catch (error) {
    if (error instanceof DOMException && error.name === "AbortError") throw error;
    return null;
  }
}
