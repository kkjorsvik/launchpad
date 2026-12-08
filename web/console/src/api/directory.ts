import { bestEffort, getCatalogMetadata, listEnvironmentMetadata, listServices } from "./data";
import type { EnvironmentLabel, NamedRecord, ServiceSummary } from "./contract";

/** Optional name sources. `null` means "this caller could not read them", which is not the same as empty. */
export interface DirectoryNames {
  teams?: readonly NamedRecord[] | null;
  projects?: readonly NamedRecord[] | null;
}

/**
 * Resolves IDs to names. Observations and services reference environments,
 * teams and projects only by ID, and the server scopes every name list to what
 * the caller may see (see loadDirectory). Where a name cannot be resolved the UI
 * shows the ID and says why, instead of guessing.
 */
export class Directory {
  private readonly services = new Map<string, ServiceSummary>();
  private readonly environments = new Map<string, EnvironmentLabel>();
  private readonly teams = new Map<string, NamedRecord>();
  private readonly projects = new Map<string, NamedRecord>();
  environmentNamesAvailable = false;
  projectNamesAvailable = false;

  constructor(services: readonly ServiceSummary[], environments: readonly EnvironmentLabel[] | null, names: DirectoryNames = {}) {
    this.update(services, environments, names);
  }

  /** Replaces everything in place, so pages holding this directory see fresh data after an administrator changes the catalog. */
  update(services: readonly ServiceSummary[], environments: readonly EnvironmentLabel[] | null, names: DirectoryNames = {}): void {
    this.services.clear();
    this.environments.clear();
    this.teams.clear();
    this.projects.clear();
    for (const service of services) this.services.set(service.id, service);
    for (const environment of environments ?? []) this.environments.set(environment.id, environment);
    for (const team of names.teams ?? []) this.teams.set(team.id, team);
    for (const project of names.projects ?? []) this.projects.set(project.id, project);
    this.environmentNamesAvailable = environments !== null;
    this.projectNamesAvailable = names.projects !== null && names.projects !== undefined;
  }

  serviceList(): ServiceSummary[] {
    return [...this.services.values()].sort((a, b) => a.name.localeCompare(b.name));
  }

  environmentList(): EnvironmentLabel[] {
    return [...this.environments.values()].sort((a, b) => a.name.localeCompare(b.name));
  }

  /** Teams this caller may see by name: all of them for an administrator, their own for a member. */
  teamList(): NamedRecord[] {
    return [...this.teams.values()].sort((a, b) => a.name.localeCompare(b.name));
  }

  /** Projects the visible services reference, by name where the server named them. */
  projectList(): NamedRecord[] {
    return [...this.projects.values()].sort((a, b) => a.name.localeCompare(b.name));
  }

  /** Environment IDs reachable through the visible services, for members who cannot list environments. */
  visibleEnvironmentIds(): string[] {
    const ids = new Set<string>();
    for (const service of this.services.values()) for (const id of service.environmentIds) ids.add(id);
    return [...ids].sort();
  }

  service(id: string): ServiceSummary | undefined {
    return this.services.get(id);
  }

  serviceName(id: string): string {
    return this.services.get(id)?.name ?? id;
  }

  environmentName(id: string): string {
    return this.environments.get(id)?.name ?? id;
  }

  hasEnvironmentName(id: string): boolean {
    return this.environments.has(id);
  }

  teamName(id: string): string {
    return this.teams.get(id)?.name ?? id;
  }

  hasTeamName(id: string): boolean {
    return this.teams.has(id);
  }

  projectName(id: string): string {
    return this.projects.get(id)?.name ?? id;
  }

  hasProjectName(id: string): boolean {
    return this.projects.has(id);
  }
}

/**
 * Environment labels come from GET /v1/environment-metadata (loaded with the
 * session) and team and project labels from GET /v1/catalog-metadata. Both are
 * scoped by the server to what this caller may see: administrators get every
 * environment but only the teams and projects their services reference, and a
 * member gets those of the services they can view. A name the server did not
 * return stays an ID.
 */
export async function loadDirectory(services: readonly ServiceSummary[], environments: readonly EnvironmentLabel[] | null, signal?: AbortSignal): Promise<Directory> {
  const catalog = await bestEffort(() => getCatalogMetadata(signal));
  return new Directory(services, environments, { teams: catalog?.teams ?? null, projects: catalog?.projects ?? null });
}

/** Re-reads services and names after an administrator changed the catalog. A failed refresh keeps what was already known. */
export async function reloadDirectory(directory: Directory, signal?: AbortSignal): Promise<void> {
  const [services, environments, catalog] = await Promise.all([listServices(signal), bestEffort(() => listEnvironmentMetadata(signal)), bestEffort(() => getCatalogMetadata(signal))]);
  directory.update(services, environments, { teams: catalog?.teams ?? null, projects: catalog?.projects ?? null });
}
