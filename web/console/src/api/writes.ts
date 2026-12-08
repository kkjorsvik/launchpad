// Every state-changing request the console makes, against the existing
// administrator endpoints (platform/api/*.md). No endpoint is invented here.
// Request bodies are built by the exported `bodies` functions so the contract
// tests can send exactly what the pages send. The server authorizes and validates
// every one of these again; the browser session adds its CSRF token (see client.ts).
import { request } from "./client";
import {
  parseDestinationBinding,
  parseIssuedCredential,
  parseMachineCredential,
  parseMachineGrant,
  parseMachineIdentity,
  parseProviderConnection,
  parseRepositoryLink,
  parseService,
  type DestinationBinding,
  type DestinationSettings,
  type IssuedCredential,
  type MachineCredential,
  type MachineGrant,
  type MachineIdentity,
  type ProviderConnection,
  type RepositoryLink,
  type ServiceSummary,
} from "./contract";

export interface NewService {
  slug: string;
  name: string;
  owningTeamId: string;
  projectId?: string | undefined;
  /** Environments are associated when the service is registered. There is no endpoint to change them afterwards. */
  environmentIds: string[];
}

export interface ProviderSettings {
  name: string;
  providerType: string;
  enabled: boolean;
  configuration: Record<string, string>;
  /** Slot to reference (`env:NAME` or `file:/path`). References locate a secret; they are never the secret. */
  credentialReferences: Record<string, string>;
}

export type MachineCapability = "release.register" | "deployment.observation.report";

export const bodies = {
  service(input: NewService): Record<string, unknown> {
    const body: Record<string, unknown> = { slug: input.slug, name: input.name, owning_team_id: input.owningTeamId, environment_ids: input.environmentIds };
    if (input.projectId) body.project_id = input.projectId;
    return body;
  },
  bindingCreate(serviceId: string, environmentId: string, settings: DestinationSettings): Record<string, unknown> {
    return { service_id: serviceId, environment_id: environmentId, destination_type: settings.destinationType, locator: settings.locator, execution_connection_id: settings.executionConnectionId, enabled: settings.enabled };
  },
  bindingRevise(expectedRevision: number, settings: DestinationSettings): Record<string, unknown> {
    return { expected_revision: expectedRevision, destination_type: settings.destinationType, locator: settings.locator, execution_connection_id: settings.executionConnectionId, enabled: settings.enabled };
  },
  bindingDisable(expectedRevision: number): Record<string, unknown> {
    return { expected_revision: expectedRevision };
  },
  provider(settings: ProviderSettings): Record<string, unknown> {
    return { name: settings.name, provider_type: settings.providerType, enabled: settings.enabled, configuration: settings.configuration, credential_references: settings.credentialReferences };
  },
  serviceRename(expectedRevision: number, name: string): Record<string, unknown> {
    return { expected_revision: expectedRevision, name };
  },
  serviceEnvironment(expectedRevision: number, environmentId: string): Record<string, unknown> {
    return { expected_revision: expectedRevision, environment_id: environmentId };
  },
  machineName(name: string): Record<string, unknown> {
    return { name };
  },
  machineSource(system: string, instance: string): Record<string, unknown> {
    return { system, instance };
  },
  grant(capability: MachineCapability, serviceId: string, environmentId: string | null): Record<string, unknown> {
    return environmentId === null ? { capability, service_id: serviceId } : { capability, service_id: serviceId, environment_id: environmentId };
  },
  credentialIssue(grantIds: readonly string[], expiresAt: string): Record<string, unknown> {
    return { grant_ids: [...grantIds], expires_at: expiresAt };
  },
  credentialRotate(expiresAt: string): Record<string, unknown> {
    return { expires_at: expiresAt };
  },
};

const enc = encodeURIComponent;

// ---- services ------------------------------------------------------------------

export async function createService(input: NewService, signal?: AbortSignal): Promise<ServiceSummary> {
  return parseService(await request("POST", "/v1/services", withSignal({ body: bodies.service(input) }, signal)));
}

/**
 * Renames a service. `expectedRevision` is the revision the caller read: a stale one is
 * refused with 409 even if the change is already present, and the caller must re-read.
 * An identical name at the current revision succeeds without a new revision.
 */
export async function renameService(id: string, expectedRevision: number, name: string, signal?: AbortSignal): Promise<ServiceSummary> {
  return parseService(await request("PUT", `/v1/services/${enc(id)}`, withSignal({ body: bodies.serviceRename(expectedRevision, name) }, signal)));
}

/** Associates an existing environment with a service. There is no way to remove one. */
export async function associateServiceEnvironment(id: string, expectedRevision: number, environmentId: string, signal?: AbortSignal): Promise<ServiceSummary> {
  return parseService(await request("POST", `/v1/services/${enc(id)}/environments`, withSignal({ body: bodies.serviceEnvironment(expectedRevision, environmentId) }, signal)));
}

// ---- destination bindings ------------------------------------------------------

export async function createDestinationBinding(serviceId: string, environmentId: string, settings: DestinationSettings, signal?: AbortSignal): Promise<DestinationBinding> {
  return parseDestinationBinding(await request("POST", "/v1/destination-bindings", withSignal({ body: bodies.bindingCreate(serviceId, environmentId, settings) }, signal)));
}

/** Appends a new immutable revision. `expectedRevision` makes a stale edit fail with 409 instead of overwriting. */
export async function reviseDestinationBinding(id: string, expectedRevision: number, settings: DestinationSettings, signal?: AbortSignal): Promise<DestinationBinding> {
  return parseDestinationBinding(await request("PUT", `/v1/destination-bindings/${enc(id)}`, withSignal({ body: bodies.bindingRevise(expectedRevision, settings) }, signal)));
}

export async function disableDestinationBinding(id: string, expectedRevision: number, signal?: AbortSignal): Promise<DestinationBinding> {
  return parseDestinationBinding(await request("POST", `/v1/destination-bindings/${enc(id)}/disable`, withSignal({ body: bodies.bindingDisable(expectedRevision) }, signal)));
}

// ---- provider connections ------------------------------------------------------

export async function createProviderConnection(settings: ProviderSettings, signal?: AbortSignal): Promise<ProviderConnection> {
  return parseProviderConnection(await request("POST", "/v1/provider-connections", withSignal({ body: bodies.provider(settings) }, signal)));
}

/** Full replacement of the settings. The server has no partial update and no version check (last write wins). */
export async function updateProviderConnection(id: string, settings: ProviderSettings, signal?: AbortSignal): Promise<ProviderConnection> {
  return parseProviderConnection(await request("PUT", `/v1/provider-connections/${enc(id)}`, withSignal({ body: bodies.provider(settings) }, signal)));
}

export async function disableProviderConnection(id: string, signal?: AbortSignal): Promise<ProviderConnection> {
  return parseProviderConnection(await request("POST", `/v1/provider-connections/${enc(id)}/disable`, withSignal({}, signal)));
}

// ---- machine identities --------------------------------------------------------

export async function createMachineIdentity(name: string, signal?: AbortSignal): Promise<MachineIdentity> {
  return parseMachineIdentity(await request("POST", "/v1/machine-identities", withSignal({ body: bodies.machineName(name) }, signal)));
}

export async function renameMachineIdentity(id: string, name: string, signal?: AbortSignal): Promise<MachineIdentity> {
  return parseMachineIdentity(await request("PUT", `/v1/machine-identities/${enc(id)}`, withSignal({ body: bodies.machineName(name) }, signal)));
}

/** Terminal: a disabled identity cannot be re-enabled. */
export async function disableMachineIdentity(id: string, signal?: AbortSignal): Promise<MachineIdentity> {
  return parseMachineIdentity(await request("POST", `/v1/machine-identities/${enc(id)}/disable`, withSignal({}, signal)));
}

/** One-time: a registered source can never be changed. */
export async function registerMachineSource(id: string, system: string, instance: string, signal?: AbortSignal): Promise<MachineIdentity> {
  return parseMachineIdentity(await request("PUT", `/v1/machine-identities/${enc(id)}/source`, withSignal({ body: bodies.machineSource(system, instance) }, signal)));
}

export async function createMachineGrant(id: string, capability: MachineCapability, serviceId: string, environmentId: string | null, signal?: AbortSignal): Promise<MachineGrant> {
  return parseMachineGrant(await request("POST", `/v1/machine-identities/${enc(id)}/grants`, withSignal({ body: bodies.grant(capability, serviceId, environmentId) }, signal)));
}

export async function revokeMachineGrant(id: string, grantId: string, signal?: AbortSignal): Promise<MachineGrant> {
  return parseMachineGrant(await request("POST", `/v1/machine-identities/${enc(id)}/grants/${enc(grantId)}/revoke`, withSignal({}, signal)));
}

/** The response carries the secret, once. Hand it to the one-time display and keep it nowhere else. */
export async function issueMachineCredential(id: string, grantIds: readonly string[], expiresAt: string, signal?: AbortSignal): Promise<IssuedCredential> {
  return parseIssuedCredential(await request("POST", `/v1/machine-identities/${enc(id)}/credentials`, withSignal({ body: bodies.credentialIssue(grantIds, expiresAt) }, signal)));
}

export async function revokeMachineCredential(id: string, credentialId: string, signal?: AbortSignal): Promise<MachineCredential> {
  return parseMachineCredential(await request("POST", `/v1/machine-identities/${enc(id)}/credentials/${enc(credentialId)}/revoke`, withSignal({}, signal)));
}

/** Revokes the old credential and returns a replacement with the same scope. The response carries the new secret, once. */
export async function rotateMachineCredential(id: string, credentialId: string, expiresAt: string, signal?: AbortSignal): Promise<IssuedCredential> {
  return parseIssuedCredential(await request("POST", `/v1/machine-identities/${enc(id)}/credentials/${enc(credentialId)}/rotate`, withSignal({ body: bodies.credentialRotate(expiresAt) }, signal)));
}

function withSignal<T extends { body?: unknown }>(options: T, signal?: AbortSignal): T & { signal?: AbortSignal } {
  return signal ? { ...options, signal } : options;
}

// ---- repository links ------------------------------------------------------------------------------------------------

/** Links a repository URL and source path to a service. It checks the URL's form only; nothing is contacted until Verify. */
export async function linkServiceRepository(serviceId: string, repositoryUrl: string, sourcePath: string, signal?: AbortSignal): Promise<RepositoryLink> {
  return parseRepositoryLink(await request("POST", `/v1/services/${enc(serviceId)}/repositories`, withSignal({ body: { repository_url: repositoryUrl, source_path: sourcePath } }, signal)));
}

export async function unlinkServiceRepository(serviceId: string, linkId: string, signal?: AbortSignal): Promise<void> {
  await request("DELETE", `/v1/services/${enc(serviceId)}/repositories/${enc(linkId)}`, withSignal({}, signal));
}

/** Asks the link's provider (through its connection) to confirm the repository and source directory. The result is recorded on the link. */
export async function verifyServiceRepository(serviceId: string, linkId: string, signal?: AbortSignal): Promise<RepositoryLink> {
  return parseRepositoryLink(await request("POST", `/v1/services/${enc(serviceId)}/repositories/${enc(linkId)}/verify`, withSignal({}, signal)));
}

/** Administrators: routes a link through a registered provider connection. There is no call that removes the assignment again. */
export async function setRepositoryProviderConnection(serviceId: string, linkId: string, connectionId: string, signal?: AbortSignal): Promise<void> {
  await request("PUT", `/v1/services/${enc(serviceId)}/repositories/${enc(linkId)}/provider-connection`, withSignal({ body: { provider_connection_id: connectionId } }, signal));
}
