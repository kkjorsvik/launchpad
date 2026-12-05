import { listEnvironments } from "./data";
import type { EnvironmentSummary, ServiceSummary } from "./contract";

/**
 * Resolves IDs to names. Observations and services reference environments only
 * by ID, and GET /v1/environments is administrator-only, so a member can see
 * service names but not environment names. Where a name cannot be resolved the
 * UI shows the ID and says why, instead of guessing.
 */
export class Directory {
  private readonly services = new Map<string, ServiceSummary>();
  private readonly environments = new Map<string, EnvironmentSummary>();
  readonly environmentNamesAvailable: boolean;

  constructor(services: readonly ServiceSummary[], environments: readonly EnvironmentSummary[] | null) {
    for (const service of services) this.services.set(service.id, service);
    for (const environment of environments ?? []) this.environments.set(environment.id, environment);
    this.environmentNamesAvailable = environments !== null;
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
}

export async function loadDirectory(role: "admin" | "member", services: readonly ServiceSummary[], signal?: AbortSignal): Promise<Directory> {
  if (role !== "admin") return new Directory(services, null);
  try {
    return new Directory(services, await listEnvironments(signal));
  } catch (error) {
    if (error instanceof DOMException && error.name === "AbortError") throw error;
    // Names are an enhancement; a failure here must not hide deployment history.
    return new Directory(services, null);
  }
}
