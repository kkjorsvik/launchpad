import { listEnvironments, listProjects, listTeams } from "./data";
import type { EnvironmentSummary, NamedRecord, ServiceSummary } from "./contract";

/** Optional name sources. `null` means "this caller could not read them", which is not the same as empty. */
export interface DirectoryNames {
  teams?: readonly NamedRecord[] | null;
  projects?: readonly NamedRecord[] | null;
}

/**
 * Resolves IDs to names. Observations and services reference environments,
 * teams and projects only by ID, and the API restricts who may read each list:
 * environments and projects are administrator-only, and a member's team list
 * contains only the teams they belong to. Where a name cannot be resolved the UI
 * shows the ID and says why, instead of guessing.
 */
export class Directory {
  private readonly services = new Map<string, ServiceSummary>();
  private readonly environments = new Map<string, EnvironmentSummary>();
  private readonly teams = new Map<string, NamedRecord>();
  private readonly projects = new Map<string, NamedRecord>();
  readonly environmentNamesAvailable: boolean;
  readonly projectNamesAvailable: boolean;

  constructor(services: readonly ServiceSummary[], environments: readonly EnvironmentSummary[] | null, names: DirectoryNames = {}) {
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

  environmentList(): EnvironmentSummary[] {
    return [...this.environments.values()].sort((a, b) => a.name.localeCompare(b.name));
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

function isAbort(error: unknown): boolean {
  return error instanceof DOMException && error.name === "AbortError";
}

/** Names are an enhancement: a failure to load one list must not hide the data it decorates. */
async function bestEffort<T>(load: () => Promise<T>): Promise<T | null> {
  try {
    return await load();
  } catch (error) {
    if (isAbort(error)) throw error;
    return null;
  }
}

export async function loadDirectory(role: "admin" | "member", services: readonly ServiceSummary[], signal?: AbortSignal): Promise<Directory> {
  const admin = role === "admin";
  const [environments, teams, projects] = await Promise.all([
    admin ? bestEffort(() => listEnvironments(signal)) : null,
    bestEffort(() => listTeams(signal)),
    admin ? bestEffort(() => listProjects(signal)) : null,
  ]);
  return new Directory(services, environments, { teams, projects });
}
