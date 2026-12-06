import { describe, expect, it } from "vitest";
import { parseDestinationBinding, parseMachineCredential, parseMachineGrant, parseMachineIdentity, parseObservationRun, parseService } from "../src/api/contract";
import { onboardingProgress, type OnboardingFacts } from "../src/pages/onboarding/model";
import { runJson } from "./fixtures";
import { bindingJson, credentialJson, grantJson, machineJson } from "./platform-fixtures";

const now = new Date("2026-12-05T00:00:00Z");
const service = parseService({ id: "svc_catalog", slug: "catalog", name: "Catalog API", owning_team_id: "team_a", environment_ids: ["env_dev", "env_prod"] });
const binding = (environmentId: string, enabled = true) => parseDestinationBinding(bindingJson({ id: `binding_${environmentId}`, environment_id: environmentId, enabled }));
const reporter = (grants: Record<string, unknown>[], credentials: Record<string, unknown>[], identity: Record<string, unknown> = {}) => ({ identity: parseMachineIdentity(machineJson(identity)), grants: grants.map((grant) => parseMachineGrant(grant)), credentials: credentials.map((credential) => parseMachineCredential(credential)) });
const report = (environmentId: string) => grantJson({ id: `grant_${environmentId}`, environment_id: environmentId });
const credential = (grantIds: string[], overrides: Record<string, unknown> = {}) => credentialJson({ grant_ids: grantIds, ...overrides });
const facts = (overrides: Partial<OnboardingFacts> = {}): OnboardingFacts => ({ service, bindings: [], identities: [], observations: [], ...overrides });
const states = (f: OnboardingFacts) => Object.fromEntries(onboardingProgress(f, now).steps.map((step) => [step.id, step.state]));

describe("onboarding progress derives from records, never from assumption", () => {
  it("starts at choosing a service", () => {
    const progress = onboardingProgress(facts({ service: null }), now);
    expect(progress.steps.map((step) => step.state)).toEqual(["current", "todo", "todo", "todo", "todo", "todo", "todo", "todo"]);
    expect(progress.steps[0]!.label).toBe("Choose the service");
  });

  it("moves step by step as records appear, with exactly one current step", () => {
    const progression: OnboardingFacts[] = [
      facts({}),
      facts({ bindings: [binding("env_dev"), binding("env_prod")] }),
      facts({ bindings: [binding("env_dev"), binding("env_prod")], identities: [reporter([], [])] }),
      facts({ bindings: [binding("env_dev"), binding("env_prod")], identities: [reporter([report("env_dev"), report("env_prod")], [])] }),
      facts({ bindings: [binding("env_dev"), binding("env_prod")], identities: [reporter([report("env_dev"), report("env_prod")], [credential(["grant_env_dev", "grant_env_prod"])])] }),
      facts({ bindings: [binding("env_dev"), binding("env_prod")], identities: [reporter([report("env_dev"), report("env_prod")], [credential(["grant_env_dev", "grant_env_prod"])])], observations: [parseObservationRun(runJson())] }),
    ];
    const current = progression.map((f) => onboardingProgress(f, now).steps.find((step) => step.state === "current")?.id);
    expect(current).toEqual(["destinations", "identity", "grants", "credential", "reporting", undefined]);
    for (const f of progression) expect(onboardingProgress(f, now).steps.filter((step) => step.state === "current").length).toBeLessThanOrEqual(1);
    expect(states(progression[5]!)).toEqual({ service: "done", environments: "done", destinations: "done", identity: "done", grants: "done", credential: "done", reporting: "done", observation: "done" });
  });

  it("names the environments still missing a destination, and ignores a disabled one", () => {
    const f = facts({ bindings: [binding("env_dev"), binding("env_prod", false)] });
    expect(onboardingProgress(f, now).environmentsWithoutDestination).toEqual(["env_prod"]);
    expect(states(f).destinations).toBe("current");
  });

  it("does not count a service with no environments as having destinations", () => {
    const bare = parseService({ id: "s", slug: "s", name: "S", owning_team_id: "t", environment_ids: [] });
    const s = states(facts({ service: bare }));
    expect(s.environments).toBe("current");
    expect(s.destinations).toBe("todo");
  });

  it("only counts a credential that is active and carries an active report grant for the service and environment", () => {
    const base = { bindings: [binding("env_dev"), binding("env_prod")] };
    const covered = (identities: OnboardingFacts["identities"]) => onboardingProgress(facts({ ...base, identities }), now).environmentsWithoutReporter;
    expect(covered([reporter([report("env_dev")], [credential(["grant_env_dev"])])])).toEqual(["env_prod"]);
    // revoked credential, expired credential, revoked grant, wrong capability, other service, disabled identity, no source
    expect(covered([reporter([report("env_dev")], [credential(["grant_env_dev"], { revoked_at: "2026-12-01T00:00:00Z" })])])).toEqual(["env_dev", "env_prod"]);
    expect(covered([reporter([report("env_dev")], [credential(["grant_env_dev"], { expires_at: "2026-12-01T00:00:00Z" })])])).toEqual(["env_dev", "env_prod"]);
    expect(covered([reporter([{ ...report("env_dev"), revoked_at: "2026-12-01T00:00:00Z" }], [credential(["grant_env_dev"])])])).toEqual(["env_dev", "env_prod"]);
    expect(covered([reporter([{ ...report("env_dev"), capability: "release.register", environment_id: null }], [credential(["grant_env_dev"])])])).toEqual(["env_dev", "env_prod"]);
    expect(covered([reporter([{ ...report("env_dev"), service_id: "svc_other" }], [credential(["grant_env_dev"])])])).toEqual(["env_dev", "env_prod"]);
    expect(covered([reporter([report("env_dev")], [credential(["grant_env_dev"])], { status: "disabled" })])).toEqual(["env_dev", "env_prod"]);
    expect(covered([reporter([report("env_dev")], [credential(["grant_env_dev"])], { source: null })])).toEqual(["env_dev", "env_prod"]);
    // a credential that does not carry the grant proves nothing
    expect(covered([reporter([report("env_dev")], [credential(["grant_other"])])])).toEqual(["env_dev", "env_prod"]);
  });

  it("treats pipeline configuration as unknowable until a report arrives", () => {
    const ready = facts({ bindings: [binding("env_dev"), binding("env_prod")], identities: [reporter([report("env_dev"), report("env_prod")], [credential(["grant_env_dev", "grant_env_prod"])])] });
    const before = onboardingProgress(ready, now).steps;
    expect(before.find((step) => step.id === "reporting")!.state).toBe("current");
    expect(before.find((step) => step.id === "reporting")!.detail).toContain("Launchpad cannot see it");
    const after = onboardingProgress({ ...ready, observations: [parseObservationRun(runJson())] }, now).steps;
    expect(after.find((step) => step.id === "reporting")!.state).toBe("done");
    expect(after.find((step) => step.id === "observation")!.detail).toContain("does not mean the deployment succeeded");
  });
});
