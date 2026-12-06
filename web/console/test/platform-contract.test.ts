import { describe, expect, it } from "vitest";
import {
  parseDestinationBinding,
  parseServiceDestination,
  parseServiceDestinations,
  parseEnvironmentMetadata,
  parseMachineCredentials,
  parseMachineGrants,
  parseMachineIdentities,
  parseMe,
  parseProviderConnections,
  parseRevisionPage,
} from "../src/api/contract";
import { ContractError } from "../src/api/errors";
import { changedFields } from "../src/pages/destinations/history";
import { bindingJson, serviceDestinationJson, credentialJson, grantJson, machineJson, providerJson, revisionJson, secretReferencePath } from "./platform-fixtures";

const me = { user_id: "usr_example", organization: { id: "org_example", slug: "personal", name: "Personal projects" }, organization_role: "member" };

describe("console context contract", () => {
  it("reads GET /v1/me exactly as documented", () => {
    expect(parseMe(me)).toEqual({ userId: "usr_example", organization: { id: "org_example", slug: "personal", name: "Personal projects" }, role: "member" });
    expect(parseMe({ ...me, organization_role: "admin" }).role).toBe("admin");
  });

  it("fails closed on a role or shape it does not know", () => {
    for (const role of ["owner", "", "ADMIN", null, 1]) expect(() => parseMe({ ...me, organization_role: role })).toThrow(ContractError);
    expect(() => parseMe({ ...me, organization: null })).toThrow(ContractError);
    expect(() => parseMe({ ...me, organization: { id: "o", slug: "s" } })).toThrow(ContractError);
    expect(() => parseMe({ organization: me.organization, organization_role: "member" })).toThrow(ContractError);
    expect(() => parseMe([])).toThrow(ContractError);
  });

  it("reads GET /v1/environment-metadata as a plain array of id, slug and name only", () => {
    const parsed = parseEnvironmentMetadata([{ id: "env_home", slug: "home", name: "Homelab", approval_policy: "required", locator: { x: "y" } }]);
    expect(parsed).toEqual([{ id: "env_home", slug: "home", name: "Homelab" }]);
    expect(parseEnvironmentMetadata([])).toEqual([]);
    expect(() => parseEnvironmentMetadata({ environments: [] })).toThrow(ContractError);
    expect(() => parseEnvironmentMetadata([{ id: "e", slug: "s" }])).toThrow(ContractError);
  });
});

describe("destination binding contract", () => {
  it("reads a binding, with a null execution connection", () => {
    const binding = parseDestinationBinding(bindingJson());
    expect(binding).toMatchObject({ id: "binding_example", serviceId: "svc_catalog", environmentId: "env_dev", revision: 2, destinationType: "aws-ecs", executionConnectionId: null, enabled: true, createdBy: "usr_admin", updatedBy: "usr_admin2" });
    expect(binding.locator).toEqual({ account_id: "123456789012", region: "us-east-1", cluster: "prod", service: "checkout" });
    expect(parseDestinationBinding(bindingJson({ execution_connection_id: "pc_example" })).executionConnectionId).toBe("pc_example");
  });

  it("keeps unknown locator keys of a future destination type, and refuses a nested locator", () => {
    expect(parseDestinationBinding(bindingJson({ destination_type: "future", locator: { namespace: "x", port: 8080, tls: true } })).locator).toEqual({ namespace: "x", port: "8080", tls: "true" });
    expect(() => parseDestinationBinding(bindingJson({ locator: { nested: { a: 1 } } }))).toThrow(ContractError);
  });

  it("rejects a binding with a missing required field", () => {
    for (const field of ["id", "service_id", "environment_id", "revision", "destination_type", "enabled", "created_at", "updated_at"]) {
      const broken = bindingJson();
      delete broken[field];
      expect(() => parseDestinationBinding(broken), field).toThrow(ContractError);
    }
  });

  it("reads the reduced service-scoped destination exactly as documented", () => {
    const destination = parseServiceDestination(serviceDestinationJson());
    expect(destination).toEqual({ id: "binding_example", serviceId: "svc_catalog", environmentId: "env_dev", revision: 2, destinationType: "aws-ecs", enabled: true, display: { region: "us-east-1", service: "checkout" }, revisionCreatedAt: "2026-12-02T09:30:00Z" });
    expect(parseServiceDestinations([serviceDestinationJson(), serviceDestinationJson({ id: "b2", enabled: false })]).map((d) => d.enabled)).toEqual([true, false]);
    expect(parseServiceDestinations([])).toEqual([]);
  });

  it("carries only the documented fields: a locator or connection in the response cannot get through", () => {
    const parsed = parseServiceDestination(serviceDestinationJson({ locator: { account_id: "123456789012", cluster: "x" }, execution_connection_id: "pc_1", created_by: "usr_1" }));
    expect(Object.keys(parsed).sort()).toEqual(["destinationType", "display", "enabled", "environmentId", "id", "revision", "revisionCreatedAt", "serviceId"]);
    expect(JSON.stringify(parsed)).not.toContain("123456789012");
  });

  it("accepts an empty display value (an S3 prefix at the bucket root) and rejects a malformed record", () => {
    expect(parseServiceDestination(serviceDestinationJson({ destination_type: "aws-s3", display: { region: "us-east-1", prefix: "" } })).display.prefix).toBe("");
    for (const field of ["id", "service_id", "environment_id", "revision", "destination_type", "enabled", "display", "revision_created_at"]) {
      const broken = serviceDestinationJson();
      delete broken[field];
      expect(() => parseServiceDestination(broken), field).toThrow(ContractError);
    }
    expect(() => parseServiceDestination(serviceDestinationJson({ display: { region: 5 } }))).toThrow(ContractError);
    expect(() => parseServiceDestinations({ items: [] })).toThrow(ContractError);
  });

  it("reads a revision page with its cursor", () => {
    const page = parseRevisionPage({ revisions: [revisionJson(1), revisionJson(2)], next_after_revision: 2 });
    expect(page.revisions.map((r) => r.revision)).toEqual([1, 2]);
    expect(page.nextAfterRevision).toBe(2);
    expect(parseRevisionPage({ revisions: [revisionJson(3)], next_after_revision: null }).nextAfterRevision).toBeNull();
    expect(parseRevisionPage({ revisions: [] }).nextAfterRevision).toBeNull();
    expect(() => parseRevisionPage({ revisions: [], next_after_revision: "2" })).toThrow(ContractError);
    expect(() => parseRevisionPage({ next_after_revision: null })).toThrow(ContractError);
  });
});

describe("what changed between revisions", () => {
  const base = parseRevisionPage({ revisions: [revisionJson(1)] }).revisions[0]!;
  const next = (overrides: Record<string, unknown>) => parseRevisionPage({ revisions: [revisionJson(2, overrides)] }).revisions[0]!;

  it("has nothing to compare for the first revision", () => {
    expect(changedFields(null, base)).toEqual([]);
  });

  it("names each changed setting", () => {
    expect(changedFields(base, next({}))).toEqual([]);
    expect(changedFields(base, next({ locator: { ...base.locator, service: "checkout-v2" } }))).toEqual(["service: checkout → checkout-v2"]);
    expect(changedFields(base, next({ enabled: false }))).toEqual(["disabled"]);
    expect(changedFields(next({ enabled: false }), next({ enabled: true }))).toEqual(["enabled"]);
    expect(changedFields(base, next({ execution_connection_id: "pc_example" }))).toEqual(["execution connection: none → pc_example"]);
    expect(changedFields(base, next({ destination_type: "other" }))).toEqual(["type: aws-ecs → other"]);
  });

  it("reports added and removed locator keys", () => {
    const added = next({ locator: { ...base.locator, extra: "x" } });
    expect(changedFields(base, added)).toEqual(["extra added: x"]);
    expect(changedFields(added, base)).toEqual(["extra removed"]);
  });
});

describe("provider connection contract", () => {
  it("keeps settings, capabilities and the kind of each credential slot", () => {
    const [connection] = parseProviderConnections([providerJson()]);
    expect(connection).toMatchObject({ id: "pc_example", name: "Corporate GitHub", providerType: "github", enabled: true, capabilities: ["source-verification"], configuration: { app_id: "12345", endpoint: "https://api.github.com" } });
    expect(connection!.credentialSlots).toEqual([{ slot: "private_key", referenceKind: "file" }]);
  });

  it("never carries the credential reference text out of the parser", () => {
    const parsed = parseProviderConnections([providerJson({ credential_references: { private_key: secretReferencePath, other: "env:SOME_SECRET_NAME" } })]);
    const serialized = JSON.stringify(parsed);
    expect(serialized).not.toContain("github-app-private-key");
    expect(serialized).not.toContain("/run/secrets");
    expect(serialized).not.toContain("SOME_SECRET_NAME");
    expect(parsed[0]!.credentialSlots.map((s) => s.referenceKind)).toEqual(["env", "file"]);
  });

  it("tolerates a connection without references or capabilities and rejects a malformed one", () => {
    const [bare] = parseProviderConnections([providerJson({ credential_references: null, capabilities: null, configuration: null })]);
    expect(bare).toMatchObject({ credentialSlots: [], capabilities: [], configuration: {} });
    expect(() => parseProviderConnections([providerJson({ enabled: "yes" })])).toThrow(ContractError);
    expect(() => parseProviderConnections([providerJson({ credential_references: { a: 1 } })])).toThrow(ContractError);
    expect(() => parseProviderConnections({})).toThrow(ContractError);
  });
});

describe("machine identity contract", () => {
  it("reads reporting timestamps, which are null until the identity has authenticated or reported", () => {
    const [reported, quiet] = parseMachineIdentities([machineJson(), machineJson({ id: "m2", source: null, last_used_at: null, last_reported_at: null })]);
    expect(reported).toMatchObject({ id: "machine_example", status: "active", source: { system: "github-actions", instance: "github.com" }, lastUsedAt: "2026-12-03T10:00:00Z", lastReportedAt: "2026-12-03T09:00:00Z" });
    expect(quiet).toMatchObject({ source: null, lastUsedAt: null, lastReportedAt: null });
    expect(() => parseMachineIdentities([machineJson({ name: undefined })])).toThrow(ContractError);
  });

  it("reads grants, including revoked ones and grants not tied to an environment", () => {
    const grants = parseMachineGrants([grantJson(), grantJson({ id: "g2", capability: "release.register", environment_id: null, revoked_at: "2026-12-02T00:00:00Z" })]);
    expect(grants[1]).toMatchObject({ environmentId: null, revokedAt: "2026-12-02T00:00:00Z" });
    expect(grants[0]!.revokedAt).toBeNull();
  });

  it("copies only credential metadata: a secret or verifier in the response cannot get through", () => {
    const [credential] = parseMachineCredentials([credentialJson()]);
    const serialized = JSON.stringify(credential);
    expect(serialized).not.toContain("SHOULD_NEVER_BE_RENDERED");
    expect(Object.keys(credential!).sort()).toEqual(["createdAt", "expiresAt", "grantIds", "id", "lastUsedAt", "revokedAt", "rotatedFrom"]);
  });
});
