import { describe, expect, it } from "vitest";
import { parseDestinationBinding, parseMachineCredential, parseMachineGrant, parseMachineIdentity, parseReportingDiagnostics, parseService } from "../src/api/contract";
import { onboardingProgress, type EvidenceState, type IdentityFacts, type OnboardingFacts } from "../src/pages/onboarding/model";
import { diagnosticsJson } from "./diagnostics-fixtures";
import { bindingJson, credentialJson, grantJson, machineJson } from "./platform-fixtures";

const now = new Date("2026-12-05T00:00:00Z");
const service = parseService({ id: "svc_catalog", revision: 1, slug: "catalog", name: "Catalog API", owning_team_id: "team_a", environment_ids: ["env_dev", "env_prod"] });
const binding = (environmentId: string, enabled = true) => parseDestinationBinding(bindingJson({ id: `binding_${environmentId}`, environment_id: environmentId, enabled }));
const identity = (grants: Record<string, unknown>[], credentials: Record<string, unknown>[], overrides: Record<string, unknown> = {}): IdentityFacts => ({ identity: parseMachineIdentity(machineJson(overrides)), grants: grants.map((grant) => parseMachineGrant(grant)), credentials: credentials.map((credential) => parseMachineCredential(credential)) });
const report = (environmentId: string, overrides: Record<string, unknown> = {}) => grantJson({ id: `grant_${environmentId}`, environment_id: environmentId, ...overrides });
const release = () => grantJson({ id: "grant_release", capability: "release.register", environment_id: null });
const credential = (grantIds: string[], overrides: Record<string, unknown> = {}) => credentialJson({ grant_ids: grantIds, ...overrides });
/**
 * What the diagnostics say about `reporterId` reporting for a pair: it has reported (the identity's own latest report),
 * or it never has and, optionally, another identity did.
 */
const evidence = (opts: { environmentId?: string; serviceId?: string; machineId?: string; reported?: boolean; other?: boolean } = {}): EvidenceState => {
  const { environmentId = "env_dev", serviceId = "svc_catalog", machineId = "machine_example", reported = true, other = false } = opts;
  const json = diagnosticsJson({ service_id: serviceId, environment_id: environmentId, machine: { ...diagnosticsJson().machine, id: machineId }, reporting: reported ? diagnosticsJson().reporting : { ever_reported: false, latest: null } });
  return { status: "ready", diagnostics: parseReportingDiagnostics(json), otherReport: other ? { observationId: "obs_other", reporterId: "machine_other" } : null };
};
const facts = (overrides: Partial<OnboardingFacts> = {}): OnboardingFacts => ({ service, environmentId: "env_dev", bindings: [], identities: [], ...overrides });
const states = (f: OnboardingFacts) => Object.fromEntries(onboardingProgress(f, now).steps.map((step) => [step.id, step.state]));
const current = (f: OnboardingFacts) => onboardingProgress(f, now).currentStepId;

describe("onboarding progress derives from records, never from assumption", () => {
  it("starts at choosing a service, then an environment", () => {
    expect(current(facts({ service: null, environmentId: null }))).toBe("service");
    expect(current(facts({ environmentId: null }))).toBe("environment");
    expect(states(facts({ environmentId: null }))).toMatchObject({ service: "done", environment: "current", destination: "todo" });
  });

  it("ignores an environment the service is not associated with", () => {
    expect(current(facts({ environmentId: "env_other" }))).toBe("environment");
  });

  it("moves step by step as records appear, with exactly one current step", () => {
    const g = [report("env_dev"), release()];
    const full = identity(g, [credential(["grant_env_dev", "grant_release"])]);
    const progression: OnboardingFacts[] = [
      facts({}),
      facts({ bindings: [binding("env_dev")] }),
      facts({ bindings: [binding("env_dev")], identities: [identity([], [])], selectedIdentityId: "machine_example" }),
      facts({ bindings: [binding("env_dev")], identities: [identity([], [])], selectedIdentityId: "machine_example" }),
      facts({ bindings: [binding("env_dev")], identities: [identity(g, [])], selectedIdentityId: "machine_example" }),
      facts({ bindings: [binding("env_dev")], identities: [full], selectedIdentityId: "machine_example" }),
      facts({ bindings: [binding("env_dev")], identities: [full], selectedIdentityId: "machine_example", evidence: evidence() }),
    ];
    expect(progression.map(current)).toEqual(["destination", "identity", "grants", "grants", "credential", "reporting", null]);
    for (const f of progression) expect(onboardingProgress(f, now).steps.filter((step) => step.state === "current" || step.state === "blocked").length).toBeLessThanOrEqual(1);
    expect(states(progression[6]!)).toEqual({ service: "done", environment: "done", destination: "done", identity: "done", grants: "done", credential: "done", reporting: "done", observation: "done" });
  });

  it("treats a disabled destination as not done, and says so", () => {
    const p = onboardingProgress(facts({ bindings: [binding("env_dev", false)] }), now);
    expect(p.destinationState).toBe("disabled");
    expect(p.currentStepId).toBe("destination");
    expect(p.steps.find((s) => s.id === "destination")!.detail).toContain("disabled");
  });

  it("only looks at the chosen environment", () => {
    const f = facts({ bindings: [binding("env_prod")], environmentId: "env_dev" });
    expect(onboardingProgress(f, now).destinationState).toBe("none");
    expect(onboardingProgress({ ...f, environmentId: "env_prod" }, now).destinationState).toBe("enabled");
  });

  it("makes associating an environment the current step when the service has none, instead of blocking", () => {
    const bare = parseService({ id: "s", revision: 1, slug: "s", name: "S", owning_team_id: "t", environment_ids: [] });
    const p = onboardingProgress(facts({ service: bare, environmentId: null }), now);
    expect(p.noEnvironments).toBe(true);
    expect(p.steps.find((s) => s.id === "environment")!.state).toBe("current");
    expect(p.steps.find((s) => s.id === "environment")!.detail).toContain("Associate an existing one");
    expect(p.steps.find((s) => s.id === "destination")!.state).toBe("todo");
    expect(p.currentStepId).toBe("environment");
  });

  it("moves on as soon as the environment is associated and chosen", () => {
    const now2 = parseService({ id: "s", revision: 2, slug: "s", name: "S", owning_team_id: "t", environment_ids: ["env_dev"] });
    const p = onboardingProgress(facts({ service: now2, environmentId: "env_dev" }), now);
    expect(p.noEnvironments).toBe(false);
    expect(p.currentStepId).toBe("destination");
  });
});

describe("resuming picks up the right identity without creating another", () => {
  const g = [report("env_dev")];
  const base = { bindings: [binding("env_dev")] };

  it("continues with the identity that already reports for this pair when that is unambiguous", () => {
    const p = onboardingProgress(facts({ ...base, identities: [identity([], [], { id: "machine_other" }), identity(g, [])] }), now);
    expect(p.activeIdentity!.identity.id).toBe("machine_example");
    expect(p.currentStepId).toBe("credential");
  });

  it("does not pick one when two identities qualify: the person must choose", () => {
    const p = onboardingProgress(facts({ ...base, identities: [identity(g, [], { id: "machine_a" }), identity(g, [], { id: "machine_b" })] }), now);
    expect(p.reporters).toHaveLength(2);
    expect(p.activeIdentity).toBeNull();
    expect(p.currentStepId).toBe("identity");
  });

  it("prefers the identity that was chosen, even over one that already reports", () => {
    const p = onboardingProgress(facts({ ...base, identities: [identity(g, [], { id: "machine_a" }), identity([], [], { id: "machine_b" })], selectedIdentityId: "machine_b" }), now);
    expect(p.activeIdentity!.identity.id).toBe("machine_b");
    expect(p.currentStepId).toBe("grants");
  });

  it("keeps an identity without a source at the identity step, so the source is registered rather than a new identity created", () => {
    const p = onboardingProgress(facts({ ...base, identities: [identity([], [], { source: null })], selectedIdentityId: "machine_example" }), now);
    expect(p.currentStepId).toBe("identity");
    expect(p.activeIdentity!.identity.source).toBeNull();
  });

  it("does not continue with a disabled identity", () => {
    const p = onboardingProgress(facts({ ...base, identities: [identity(g, [], { status: "disabled" })], selectedIdentityId: "machine_example" }), now);
    expect(p.steps.find((s) => s.id === "identity")!.state).toBe("current");
  });

  it("separates the reporting grant from the optional release grant", () => {
    const p = onboardingProgress(facts({ ...base, identities: [identity([report("env_dev")], [])], selectedIdentityId: "machine_example" }), now);
    expect(p.reportGrant).not.toBeNull();
    expect(p.releaseGrant).toBeNull();
    expect(p.steps.find((s) => s.id === "grants")!.state).toBe("done");
  });
});

describe("a credential only counts when it can actually report", () => {
  const ready = (overrides: Partial<OnboardingFacts> = {}) => facts({ bindings: [binding("env_dev")], selectedIdentityId: "machine_example", ...overrides });
  const credentialsOf = (id: IdentityFacts) => onboardingProgress(ready({ identities: [id] }), now).credentials.length;

  it("counts an active, unexpired credential that carries the reporting grant", () => {
    expect(credentialsOf(identity([report("env_dev")], [credential(["grant_env_dev"])]))).toBe(1);
  });

  it("ignores revoked, expired, wrong-grant and wrong-environment credentials, and revoked or wrong grants", () => {
    expect(credentialsOf(identity([report("env_dev")], [credential(["grant_env_dev"], { revoked_at: "2026-12-01T00:00:00Z" })]))).toBe(0);
    expect(credentialsOf(identity([report("env_dev")], [credential(["grant_env_dev"], { expires_at: "2026-12-01T00:00:00Z" })]))).toBe(0);
    expect(credentialsOf(identity([report("env_dev")], [credential(["grant_other"])]))).toBe(0);
    expect(credentialsOf(identity([report("env_prod", { id: "grant_prod" })], [credential(["grant_prod"])]))).toBe(0);
    expect(credentialsOf(identity([{ ...report("env_dev"), revoked_at: "2026-12-01T00:00:00Z" }], [credential(["grant_env_dev"])]))).toBe(0);
    expect(credentialsOf(identity([{ ...report("env_dev"), service_id: "svc_other" }], [credential(["grant_env_dev"])]))).toBe(0);
    expect(credentialsOf(identity([{ ...report("env_dev"), capability: "release.register" }], [credential(["grant_env_dev"])]))).toBe(0);
  });
});

describe("a report only counts when the chosen identity sent it, read from its whole history", () => {
  const ready = facts({ bindings: [binding("env_dev")], selectedIdentityId: "machine_example", identities: [identity([report("env_dev")], [credential(["grant_env_dev"])])] });

  it("is received when the diagnostics show the chosen identity reported for this service and environment", () => {
    const p = onboardingProgress({ ...ready, evidence: evidence() }, now);
    expect(p.received).not.toBeNull();
    expect(p.received!.observationId).toBe("obs_example");
    expect(p.currentStepId).toBeNull();
  });

  it("is not enough that another identity reported: it leaves the step open and is surfaced", () => {
    const p = onboardingProgress({ ...ready, evidence: evidence({ reported: false, other: true }) }, now);
    expect(p.received).toBeNull();
    expect(p.otherIdentityReport).toEqual({ observationId: "obs_other", reporterId: "machine_other" });
    expect(p.currentStepId).toBe("reporting");
    expect(p.steps.find((s) => s.id === "observation")!.state).toBe("todo");
  });

  it("never uses diagnostics read for another environment, service or identity", () => {
    for (const stale of [evidence({ environmentId: "env_prod" }), evidence({ serviceId: "svc_other" }), evidence({ machineId: "machine_other" })]) {
      const p = onboardingProgress({ ...ready, evidence: stale }, now);
      expect(p.received).toBeNull();
      expect(p.diagnostics).toBeNull();
    }
  });

  it("treats reading the history as unknown, not as 'never reported', while pending or after an error", () => {
    for (const state of [{ status: "pending" } as const, { status: "error", problem: { kind: "server", title: "x", detail: "y" } } as const, { status: "none" } as const]) {
      const p = onboardingProgress({ ...ready, evidence: state }, now);
      expect(p.received).toBeNull();
      expect(p.otherIdentityReport).toBeNull();
      expect(p.evidence.status).toBe(state.status);
    }
  });

  it("has nothing to match without a chosen identity", () => {
    const p = onboardingProgress({ ...ready, selectedIdentityId: null, identities: [], evidence: evidence() }, now);
    expect(p.received).toBeNull();
  });
});

describe("the first report", () => {
  const ready = facts({ bindings: [binding("env_dev")], selectedIdentityId: "machine_example", identities: [identity([report("env_dev")], [credential(["grant_env_dev"])])] });

  it("is only the one for this service and environment", () => {
    expect(current(ready)).toBe("reporting");
    expect(current({ ...ready, evidence: evidence({ environmentId: "env_prod" }) })).toBe("reporting");
    expect(current({ ...ready, evidence: evidence({ serviceId: "svc_other" }) })).toBe("reporting");
    expect(current({ ...ready, evidence: evidence() })).toBeNull();
  });

  it("treats pipeline configuration as unknowable until a report arrives", () => {
    const before = onboardingProgress(ready, now).steps;
    expect(before.find((s) => s.id === "reporting")!.detail).toContain("Launchpad cannot see it");
    expect(before.find((s) => s.id === "observation")!.state).toBe("todo");
    const after = onboardingProgress({ ...ready, evidence: evidence() }, now).steps;
    expect(after.find((s) => s.id === "reporting")!.state).toBe("done");
    expect(after.find((s) => s.id === "observation")!.detail).toContain("does not mean the deployment succeeded");
  });
});
