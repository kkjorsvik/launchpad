// The write layer: each function sends the documented method, path and body,
// carries the CSRF token, and parses the documented response. These bodies are
// the ones the pages send; the live contract test posts the same ones to a real server.
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { parseIssuedCredential } from "../src/api/contract";
import { ApiError } from "../src/api/errors";
import * as writes from "../src/api/writes";
import { bindingJson, credentialJson, grantJson, machineJson, providerJson } from "./platform-fixtures";
import { apiError, jsonResponse, resetDom, stubFetch, type Recorded } from "./helpers";

beforeEach(() => {
  resetDom();
  document.cookie = "launchpad_csrf=csrf-token-1; path=/";
});
afterEach(resetDom);

const body = (call: Recorded) => (call.body === null ? null : JSON.parse(call.body));
const settings = { destinationType: "aws-ecs", locator: { account_id: "123456789012", region: "us-east-1", cluster: "prod", service: "checkout" }, executionConnectionId: null, enabled: true };

describe("every write", () => {
  it("sends the documented method, path and body, with the CSRF token", async () => {
    const calls = stubFetch({
      "POST /v1/services": () => jsonResponse(201, { id: "svc_new", revision: 1, slug: "new", name: "New", owning_team_id: "team_a", environment_ids: ["env_dev"], requestable_environment_ids: [] }),
      "POST /v1/destination-bindings": () => jsonResponse(201, bindingJson()),
      "PUT /v1/destination-bindings/binding_example": () => bindingJson({ revision: 3 }),
      "POST /v1/destination-bindings/binding_example/disable": () => bindingJson({ enabled: false }),
      "POST /v1/provider-connections": () => jsonResponse(201, providerJson()),
      "PUT /v1/provider-connections/pc_example": () => providerJson(),
      "POST /v1/provider-connections/pc_example/disable": () => providerJson({ enabled: false }),
      "POST /v1/machine-identities": () => jsonResponse(201, machineJson()),
      "PUT /v1/machine-identities/machine_example": () => machineJson({ name: "Renamed" }),
      "POST /v1/machine-identities/machine_example/disable": () => machineJson({ status: "disabled" }),
      "PUT /v1/machine-identities/machine_example/source": () => machineJson(),
      "POST /v1/machine-identities/machine_example/grants": () => jsonResponse(201, grantJson()),
      "POST /v1/machine-identities/machine_example/grants/grant_example/revoke": () => grantJson({ revoked_at: "2026-12-04T00:00:00Z" }),
      "POST /v1/machine-identities/machine_example/credentials": () => jsonResponse(201, { credential: credentialJson({ secret: undefined, verifier: undefined }), secret: "lpm1_ISSUED" }),
      "POST /v1/machine-identities/machine_example/credentials/cred_example/revoke": () => credentialJson({ revoked_at: "2026-12-04T00:00:00Z" }),
      "POST /v1/machine-identities/machine_example/credentials/cred_example/rotate": () => jsonResponse(201, { credential: credentialJson({ id: "cred_new", rotated_from: "cred_example" }), secret: "lpm1_ROTATED" }),
    });

    await writes.createService({ slug: "new", name: "New", owningTeamId: "team_a", projectId: "proj_a", environmentIds: ["env_dev"] });
    await writes.createDestinationBinding("svc_catalog", "env_dev", settings);
    await writes.reviseDestinationBinding("binding_example", 2, { ...settings, enabled: false });
    await writes.disableDestinationBinding("binding_example", 3);
    const provider = { name: "GitHub", providerType: "github", enabled: true, configuration: { app_id: "1", endpoint: "https://api.github.com" }, credentialReferences: { private_key: "env:GITHUB_KEY" } };
    await writes.createProviderConnection(provider);
    await writes.updateProviderConnection("pc_example", provider);
    await writes.disableProviderConnection("pc_example");
    await writes.createMachineIdentity("CI");
    await writes.renameMachineIdentity("machine_example", "Renamed");
    await writes.disableMachineIdentity("machine_example");
    await writes.registerMachineSource("machine_example", "github-actions", "github.com");
    await writes.createMachineGrant("machine_example", "deployment.observation.report", "svc_catalog", "env_dev");
    await writes.revokeMachineGrant("machine_example", "grant_example");
    await writes.issueMachineCredential("machine_example", ["grant_example"], "2027-01-01T00:00:00Z");
    await writes.revokeMachineCredential("machine_example", "cred_example");
    await writes.rotateMachineCredential("machine_example", "cred_example", "2027-01-01T00:00:00Z");

    const summary = calls.map((call) => `${call.method} ${call.url.pathname}`);
    expect(summary).toEqual([
      "POST /v1/services",
      "POST /v1/destination-bindings",
      "PUT /v1/destination-bindings/binding_example",
      "POST /v1/destination-bindings/binding_example/disable",
      "POST /v1/provider-connections",
      "PUT /v1/provider-connections/pc_example",
      "POST /v1/provider-connections/pc_example/disable",
      "POST /v1/machine-identities",
      "PUT /v1/machine-identities/machine_example",
      "POST /v1/machine-identities/machine_example/disable",
      "PUT /v1/machine-identities/machine_example/source",
      "POST /v1/machine-identities/machine_example/grants",
      "POST /v1/machine-identities/machine_example/grants/grant_example/revoke",
      "POST /v1/machine-identities/machine_example/credentials",
      "POST /v1/machine-identities/machine_example/credentials/cred_example/revoke",
      "POST /v1/machine-identities/machine_example/credentials/cred_example/rotate",
    ]);
    for (const call of calls) {
      expect(call.headers.get("X-CSRF-Token"), summary[calls.indexOf(call)]).toBe("csrf-token-1");
      expect(call.credentials).toBe("same-origin");
    }
    // Bodyless actions send no body; the others send exactly the documented fields.
    expect(body(calls[0]!)).toEqual({ slug: "new", name: "New", owning_team_id: "team_a", environment_ids: ["env_dev"], project_id: "proj_a" });
    expect(body(calls[1]!)).toEqual({ service_id: "svc_catalog", environment_id: "env_dev", destination_type: "aws-ecs", locator: settings.locator, execution_connection_id: null, enabled: true });
    expect(body(calls[2]!)).toEqual({ expected_revision: 2, destination_type: "aws-ecs", locator: settings.locator, execution_connection_id: null, enabled: false });
    expect(body(calls[3]!)).toEqual({ expected_revision: 3 });
    expect(body(calls[4]!)).toEqual({ name: "GitHub", provider_type: "github", enabled: true, configuration: { app_id: "1", endpoint: "https://api.github.com" }, credential_references: { private_key: "env:GITHUB_KEY" } });
    expect(body(calls[6]!)).toBeNull();
    expect(body(calls[7]!)).toEqual({ name: "CI" });
    expect(body(calls[9]!)).toBeNull();
    expect(body(calls[10]!)).toEqual({ system: "github-actions", instance: "github.com" });
    expect(body(calls[11]!)).toEqual({ capability: "deployment.observation.report", service_id: "svc_catalog", environment_id: "env_dev" });
    expect(body(calls[12]!)).toBeNull();
    expect(body(calls[13]!)).toEqual({ grant_ids: ["grant_example"], expires_at: "2027-01-01T00:00:00Z" });
    expect(body(calls[14]!)).toBeNull();
    expect(body(calls[15]!)).toEqual({ expires_at: "2027-01-01T00:00:00Z" });
  });

  it("omits the environment from a release grant and the project from a service without one", () => {
    expect(writes.bodies.grant("release.register", "svc_catalog", null)).toEqual({ capability: "release.register", service_id: "svc_catalog" });
    expect(writes.bodies.service({ slug: "a", name: "A", owningTeamId: "t", environmentIds: [] })).toEqual({ slug: "a", name: "A", owning_team_id: "t", environment_ids: [] });
  });

  it("encodes IDs in paths", async () => {
    const calls = stubFetch({ "POST /v1/machine-identities/a%2Fb/disable": () => machineJson() });
    await writes.disableMachineIdentity("a/b");
    expect(calls[0]!.url.pathname).toBe("/v1/machine-identities/a%2Fb/disable");
  });

  it("surfaces the fixed error code of a refusal as an ApiError", async () => {
    stubFetch({ "PUT /v1/destination-bindings/binding_example": () => apiError(409, "conflict") });
    await expect(writes.reviseDestinationBinding("binding_example", 1, settings)).rejects.toMatchObject({ status: 409, code: "conflict" });
    stubFetch({ "POST /v1/services": () => apiError(403, "access_denied") });
    await expect(writes.createService({ slug: "a", name: "A", owningTeamId: "t", environmentIds: [] })).rejects.toBeInstanceOf(ApiError);
  });

  it("refuses a response that does not match the contract, instead of showing guesses", async () => {
    stubFetch({ "POST /v1/machine-identities": () => jsonResponse(201, { id: "m" }) });
    await expect(writes.createMachineIdentity("x")).rejects.toMatchObject({ name: "ContractError" });
  });
});

describe("issued credentials", () => {
  it("returns the secret alongside the metadata, and the metadata type has no secret", async () => {
    stubFetch({ "POST /v1/machine-identities/machine_example/credentials": () => jsonResponse(201, { credential: credentialJson(), secret: "lpm1_ISSUED" }) });
    const issued = await writes.issueMachineCredential("machine_example", ["grant_example"], "2027-01-01T00:00:00Z");
    expect(issued.secret).toBe("lpm1_ISSUED");
    expect(JSON.stringify(issued.credential)).not.toContain("lpm1_");
    expect(JSON.stringify(issued.credential)).not.toContain("SHOULD_NEVER_BE_RENDERED");
    expect(Object.keys(issued.credential).sort()).toEqual(["createdAt", "expiresAt", "grantIds", "id", "lastUsedAt", "revokedAt", "rotatedFrom"]);
  });

  it("requires a real secret and a credential", () => {
    expect(() => parseIssuedCredential({ credential: credentialJson(), secret: "" })).toThrow();
    expect(() => parseIssuedCredential({ credential: credentialJson() })).toThrow();
    expect(() => parseIssuedCredential({ secret: "x" })).toThrow();
  });
});
