import { get } from "./client";
import {
  parseDashboardSummary,
  parseReportingDiagnostics,
  parseServiceSummaryPage,
  parseRepositoryLinks,
  parseDestinationBinding,
  parseServiceDestination,
  parseServiceDestinations,
  parseEnvironmentMetadata,
  parseMachineCredentials,
  parseMachineGrants,
  parseMachineIdentities,
  parseMe,
  parseObservationEvent,
  parseObservationRun,
  parsePage,
  parseProjects,
  parseProviderConnection,
  parseProviderConnections,
  parseCatalogMetadata,
  parseRegisteredRelease,
  parseService,
  parseRevisionPage,
  parseServices,
  parseTeams,
  type CurrentUser,
  type DashboardSummary,
  type ReportingDiagnostics,
  type ServiceSummaryPage,
  type RepositoryLink,
  type SummaryRange,
  type ServiceOperationalSummary,
  type DestinationBinding,
  type EnvironmentLabel,
  type MachineCredential,
  type MachineGrant,
  type MachineIdentity,
  type NamedRecord,
  type ProviderConnection,
  type RevisionPage,
  type ServiceDestination,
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
  /** RFC 3339 instant; EXCLUSIVE upper bound on first receipt. With `since` it reproduces a summary window exactly. */
  until?: string;
  /** What the reported destination type was, as the report said (kubernetes, aws-s3, aws-ecs). Not the current configuration. */
  destination_type?: string;
  /** Historical release correlation: matched, not_matched (the aggregate), or one of artifacts_only, reference_only, ambiguous, unmatched. */
  release_match?: string;
}

export const observationFilterKeys = ["service_id", "environment_id", "release_id", "state", "kind", "source_system", "destination_type", "release_match", "stale", "since", "until"] as const;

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

/** GET /v1/services/{id}: one service the caller may view. 404 for a missing and a hidden service alike. */
export async function getService(id: string, signal?: AbortSignal): Promise<ServiceSummary> {
  return parseService(await get(`/v1/services/${encodeURIComponent(id)}`, undefined, signal));
}

/** GET /v1/services/{id}/releases/{releaseId}: one release of that service. */
export async function getRelease(serviceId: string, releaseId: string, signal?: AbortSignal): Promise<RegisteredRelease> {
  return parseRegisteredRelease(await get(`/v1/services/${encodeURIComponent(serviceId)}/releases/${encodeURIComponent(releaseId)}`, undefined, signal));
}

export const releasePageSize = 25;

/**
 * One page of release history, newest first. `after` is the opaque `next_after`
 * of the previous page of the same service; it is passed back unchanged and never
 * built by the client. Asking for `limit` opts in to the paginated response shape.
 */
export async function listReleasePage(serviceId: string, after?: string | null, signal?: AbortSignal, limit = releasePageSize): Promise<Page<RegisteredRelease>> {
  const query: Record<string, string | number | undefined> = { limit, after: after ?? undefined };
  return parsePage(await get(`/v1/services/${encodeURIComponent(serviceId)}/releases`, query, signal), "releases", parseRegisteredRelease);
}

/** Display names for the teams and projects the visible services reference. Scoped by the server to this caller. */
export async function getCatalogMetadata(signal?: AbortSignal): Promise<{ teams: NamedRecord[]; projects: NamedRecord[] }> {
  return parseCatalogMetadata(await get("/v1/catalog-metadata", undefined, signal));
}

/** Administrators see every team; anyone else sees only teams they belong to. Used by administrator forms; names for display come from getCatalogMetadata. */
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

export const bindingPageSize = 25;

/**
 * One page of the administrator destination inventory, in the server's order
 * (service, environment, id). `after` is the opaque `next_after` of the previous
 * page and must be sent with the same filters. Asking for `limit` opts in to the
 * paginated shape; the plain array the endpoint returns without it is not used.
 */
export async function listDestinationBindingsPage(filters: BindingFilters = {}, after?: string | null, signal?: AbortSignal, limit = bindingPageSize): Promise<Page<DestinationBinding>> {
  const query: Record<string, string | number | undefined> = { ...filters, limit, after: after ?? undefined };
  return parsePage(await get("/v1/destination-bindings", query, signal), "destination-bindings", parseDestinationBinding);
}

/**
 * Reads every page of a bounded query (a filter by service, or a connection's
 * users) by following the server's cursor. Stops after `maxPages` and says so, so
 * a caller never presents a partial list as complete.
 */
export async function listAllDestinationBindings(filters: BindingFilters = {}, signal?: AbortSignal, maxPages = 20): Promise<{ items: DestinationBinding[]; complete: boolean }> {
  const items: DestinationBinding[] = [];
  let after: string | null = null;
  for (let page = 0; page < maxPages; page += 1) {
    const result: Page<DestinationBinding> = await listDestinationBindingsPage(filters, after, signal, 100);
    items.push(...result.items);
    if (!result.nextAfter) return { items, complete: true };
    after = result.nextAfter;
  }
  return { items, complete: false };
}

/** The registered destinations of one service, reduced for anyone who can view it. A plain array, one per associated environment at most. */
export async function listServiceDestinations(serviceId: string, signal?: AbortSignal): Promise<ServiceDestination[]> {
  return parseServiceDestinations(await get(`/v1/services/${encodeURIComponent(serviceId)}/destination-bindings`, undefined, signal));
}

/**
 * Exactly one historical revision of a destination, never the current one. Use
 * the binding ID and revision an observation recorded, and nothing else.
 */
export async function getServiceDestinationRevision(serviceId: string, bindingId: string, revision: number, signal?: AbortSignal): Promise<ServiceDestination> {
  return parseServiceDestination(await get(`/v1/services/${encodeURIComponent(serviceId)}/destination-bindings/${encodeURIComponent(bindingId)}/revisions/${revision}`, undefined, signal));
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

export async function getProviderConnection(id: string, signal?: AbortSignal): Promise<ProviderConnection> {
  return parseProviderConnection(await get(`/v1/provider-connections/${encodeURIComponent(id)}`, undefined, signal));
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

// ---- operational summaries ----------------------------------------------------------

/** GET /v1/dashboard/summary: authoritative counts for the caller's visible services over a rolling window. */
export async function getDashboardSummary(range: SummaryRange, signal?: AbortSignal): Promise<DashboardSummary> {
  return parseDashboardSummary(await get("/v1/dashboard/summary", { range }, signal));
}

export const serviceSummaryPageSize = 25;

/** The sort orders GET /v1/service-summaries documents. `id` is the server's default and uses a plain service-ID cursor. */
export const serviceSummarySorts = ["id", "name_asc", "name_desc", "owner_asc", "owner_desc", "last_received_asc", "last_received_desc", "failed_asc", "failed_desc"] as const;
export type ServiceSummarySort = (typeof serviceSummarySorts)[number];

export interface ServiceSummaryQuery {
  range: SummaryRange;
  limit?: number;
  /** Search the display name or slug: a literal substring, trimmed, 1 to 200 bytes. */
  search?: string;
  teamId?: string;
  /** A project ID, or the reserved value `none` for services without a project. */
  projectId?: string;
  environmentId?: string;
  /** `ever` or `never` received a report, over all time and independent of the range. */
  reporting?: "ever" | "never";
  sort?: ServiceSummarySort;
}

/**
 * One page of the service catalog, filtered and ordered by the server. `after` is the previous page's opaque `next_after`:
 * it is sent back unchanged and never inspected, and it is only valid with the same filters, sort and range, so a caller
 * starts again without one whenever the query changes. The page carries the exact `total` of matching services.
 */
export async function listServiceSummaryPage(query: ServiceSummaryQuery, after?: string | null, signal?: AbortSignal): Promise<ServiceSummaryPage> {
  const search = query.search?.trim();
  const params: Record<string, string | number | undefined> = {
    range: query.range,
    limit: query.limit ?? serviceSummaryPageSize,
    after: after ?? undefined,
    search: search ? search : undefined,
    team_id: query.teamId || undefined,
    project_id: query.projectId || undefined,
    environment_id: query.environmentId || undefined,
    reporting: query.reporting,
    sort: query.sort && query.sort !== "id" ? query.sort : undefined,
  };
  return parseServiceSummaryPage(await get("/v1/service-summaries", params, signal));
}

/** GET /v1/service-summaries?service_id=: one service without paging the catalog. The server answers 404 for a missing and a hidden service alike. */
export async function getServiceOperationalSummary(serviceId: string, range: SummaryRange, signal?: AbortSignal): Promise<ServiceOperationalSummary | null> {
  const page = parseServiceSummaryPage(await get("/v1/service-summaries", { range, service_id: serviceId }, signal));
  return page.items[0] ?? null;
}

// ---- repository links ---------------------------------------------------------------------------------------------

export async function listServiceRepositories(serviceId: string, signal?: AbortSignal): Promise<RepositoryLink[]> {
  return parseRepositoryLinks(await get(`/v1/services/${encodeURIComponent(serviceId)}/repositories`, undefined, signal));
}

// ---- reporting diagnostics (administrator-only) -----------------------------------------

/**
 * GET /v1/machine-identities/{id}/reporting-diagnostics: persisted configuration and historical accepted-report
 * evidence for one identity, service and environment. It does not test a credential or a pipeline. Credential
 * metadata is one page (up to 100); the counts always cover every credential.
 */
export async function getReportingDiagnostics(machineId: string, serviceId: string, environmentId: string, signal?: AbortSignal): Promise<ReportingDiagnostics> {
  const query: Record<string, string | number | undefined> = { service_id: serviceId, environment_id: environmentId, limit: 100 };
  return parseReportingDiagnostics(await get(`/v1/machine-identities/${encodeURIComponent(machineId)}/reporting-diagnostics`, query, signal));
}
