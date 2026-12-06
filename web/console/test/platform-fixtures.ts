// Server-shaped JSON for the platform engineering endpoints (administrator-only).
// Synthetic values only: no real accounts, secrets or credential references.

type Json = Record<string, any>;

export const locatorJson = { account_id: "123456789012", region: "us-east-1", cluster: "prod", service: "checkout" };

export function bindingJson(overrides: Json = {}): Json {
  return {
    id: "binding_example",
    organization_id: "org_example",
    service_id: "svc_catalog",
    environment_id: "env_dev",
    revision: 2,
    destination_type: "aws-ecs",
    locator: { ...locatorJson },
    execution_connection_id: null,
    enabled: true,
    created_by: "usr_admin",
    created_at: "2026-12-01T10:00:00Z",
    updated_by: "usr_admin2",
    updated_at: "2026-12-02T09:30:00Z",
    ...overrides,
  };
}

export function revisionJson(revision: number, overrides: Json = {}): Json {
  return {
    binding_id: "binding_example",
    organization_id: "org_example",
    revision,
    destination_type: "aws-ecs",
    locator: { ...locatorJson },
    execution_connection_id: null,
    enabled: true,
    created_by: "usr_admin",
    created_at: `2026-12-0${revision}T10:00:00Z`,
    ...overrides,
  };
}

/** A GitHub connection as GET /v1/provider-connections returns it. The reference text must never reach the page. */
export const secretReferencePath = "file:/run/secrets/github-app-private-key.pem";

export function providerJson(overrides: Json = {}): Json {
  return {
    id: "pc_example",
    organization_id: "org_example",
    name: "Corporate GitHub",
    provider_type: "github",
    enabled: true,
    configuration: { app_id: "12345", endpoint: "https://api.github.com" },
    credential_references: { private_key: secretReferencePath },
    capabilities: ["source-verification"],
    created_by: "usr_admin",
    updated_by: "usr_admin",
    created_at: "2026-11-01T10:00:00Z",
    updated_at: "2026-11-02T10:00:00Z",
    ...overrides,
  };
}

export function machineJson(overrides: Json = {}): Json {
  return {
    id: "machine_example",
    organization_id: "org_example",
    name: "GitHub Actions reporter",
    status: "active",
    source: { system: "github-actions", instance: "github.com" },
    created_by: "usr_admin",
    updated_by: "usr_admin",
    created_at: "2026-11-01T10:00:00Z",
    updated_at: "2026-11-01T10:00:00Z",
    last_used_at: "2026-12-03T10:00:00Z",
    last_reported_at: "2026-12-03T09:00:00Z",
    ...overrides,
  };
}

export function grantJson(overrides: Json = {}): Json {
  return {
    id: "grant_example",
    organization_id: "org_example",
    machine_identity_id: "machine_example",
    capability: "deployment.observation.report",
    service_id: "svc_catalog",
    environment_id: "env_dev",
    granted_by: "usr_admin",
    granted_at: "2026-11-01T11:00:00Z",
    revoked_by: null,
    revoked_at: null,
    ...overrides,
  };
}

/** Credential metadata. `secret` and `verifier` are included on purpose: the page must never show them. */
export function credentialJson(overrides: Json = {}): Json {
  return {
    id: "cred_example",
    organization_id: "org_example",
    machine_identity_id: "machine_example",
    grant_ids: ["grant_example"],
    created_by: "usr_admin",
    created_at: "2026-11-01T12:00:00Z",
    expires_at: "2099-01-01T00:00:00Z",
    last_used_at: "2026-12-03T10:00:00Z",
    revoked_by: null,
    revoked_at: null,
    rotated_from: null,
    secret: "lpm1_SHOULD_NEVER_BE_RENDERED",
    verifier: "VERIFIER_SHOULD_NEVER_BE_RENDERED",
    ...overrides,
  };
}

/** The paginated administrator inventory shape: `items` plus an opaque `next_after` cursor. */
export const bindingPage = (items: Json[], next: string | null = null): Json => ({ items, next_after: next });

/** A destination as GET /v1/services/{id}/destination-bindings returns it: reduced labels only. */
export function serviceDestinationJson(overrides: Json = {}): Json {
  return {
    id: "binding_example",
    service_id: "svc_catalog",
    environment_id: "env_dev",
    revision: 2,
    destination_type: "aws-ecs",
    enabled: true,
    display: { region: "us-east-1", service: "checkout" },
    revision_created_at: "2026-12-02T09:30:00Z",
    ...overrides,
  };
}
