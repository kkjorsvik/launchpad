import { get } from "./client";
import {
  parseEnvironments,
  parseObservationEvent,
  parseObservationRun,
  parsePage,
  parseProjects,
  parseRegisteredReleases,
  parseServices,
  parseTeams,
  type EnvironmentSummary,
  type NamedRecord,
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

export async function listEnvironments(signal?: AbortSignal): Promise<EnvironmentSummary[]> {
  return parseEnvironments(await get("/v1/environments", undefined, signal));
}

// ---- session -------------------------------------------------------------------

export type SessionState =
  | { kind: "signed_out" }
  /** Authenticated at the identity provider, but not linked to a Launchpad user. */
  | { kind: "unlinked" }
  | { kind: "ready"; role: "admin" | "member"; services: ServiceSummary[] };

/**
 * Works out what to show after sign-in, using only endpoints that exist:
 *
 *   GET /auth/session  401 -> signed out
 *   GET /v1/services   401 -> signed in at the IdP but not a Launchpad user
 *   GET /v1/users      200 -> organization administrator, 403 -> member
 *
 * There is no "who am I" endpoint, so the role is *inferred* from whether an
 * administrator-only read succeeds. That decides only what the UI offers; the
 * server authorizes every request itself, so a wrong inference can never grant
 * access (it would at worst show a screen whose requests are refused).
 */
export async function detectSession(signal?: AbortSignal): Promise<SessionState> {
  try {
    await get("/auth/session", undefined, signal);
  } catch (error) {
    if (error instanceof ApiError && error.status === 401) return { kind: "signed_out" };
    throw error;
  }
  let services: ServiceSummary[];
  try {
    services = await listServices(signal);
  } catch (error) {
    if (error instanceof ApiError && error.status === 401) return { kind: "unlinked" };
    throw error;
  }
  try {
    await get("/v1/users", undefined, signal);
    return { kind: "ready", role: "admin", services };
  } catch (error) {
    if (error instanceof ApiError && error.status === 403) return { kind: "ready", role: "member", services };
    throw error;
  }
}
