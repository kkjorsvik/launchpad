import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { parseEnvironmentMetadata, parseReportingDiagnostics, parseServices } from "../src/api/contract";
import { Directory } from "../src/api/directory";
import { parseHash } from "../src/lib/router";
import { renderMachines } from "../src/pages/machines";
import { exitStatuses, integrationGuide, integrationGuideBlock, prerequisiteChecks } from "../src/pages/onboarding/troubleshooting";
import { diagnosticsPanel, diagnosticsView, expiryText, guidanceFor, scopeMarks, type DiagnosticsContext } from "../src/ui/diagnostics";
import { getReportingDiagnostics } from "../src/api/data";
import { deriveDiagnostics, diagnosticsJson } from "./diagnostics-fixtures";
import { environments, services } from "./fixtures";
import { apiError, resetDom, settle, stubFetch } from "./helpers";
import { credentialJson, grantJson, machineJson } from "./platform-fixtures";

let root: HTMLElement;
let dispose: () => void = () => undefined;
beforeEach(() => {
  resetDom();
  root = document.createElement("div");
  document.body.append(root);
});
afterEach(() => {
  dispose();
  dispose = () => undefined;
  resetDom();
});

const ctx: DiagnosticsContext = { machineId: "machine_example", serviceId: "svc_catalog", environmentId: "env_dev", serviceName: "Catalog API", environmentName: "Development" };
const view = (overrides: Record<string, unknown> = {}) => {
  const d = parseReportingDiagnostics(diagnosticsJson(overrides));
  const el = diagnosticsView(d, ctx);
  root.append(el);
  return { d, el };
};
const text = () => root.textContent ?? "";

describe("reporting diagnostics component", () => {
  it("keeps current configuration and historical evidence in separate, labelled sections", () => {
    view();
    const config = root.querySelector('[aria-labelledby="diag-config-title"]')!;
    const history = root.querySelector('[aria-labelledby="diag-history-title"]')!;
    expect(config.textContent).toContain("Current configuration");
    expect(config.textContent).toContain("Persisted records at the time above");
    expect(history.textContent).toContain("Historical reporting evidence");
    expect(history.textContent).toContain("does not rewrite it");
    expect(config.contains(history)).toBe(false);
    expect(config.querySelector(".chip-registered")).not.toBeNull();
    expect(history.querySelector(".chip-reported")).not.toBeNull();
  });

  it("shows every configuration check, and says complete configuration is not a healthy pipeline", () => {
    view();
    const rows = [...root.querySelectorAll(".diag-row")].map((row) => row.querySelector(".diag-label")!.textContent);
    expect(rows).toEqual(["Service and environment", "Registered destination", "Machine identity", "Registered source", "Release-registration grant", "Observation-reporting grant", "Credential scope", "Credential lifecycle"]);
    expect(text()).toContain("stored configuration is complete");
    expect(text()).toContain("does not show that the pipeline holds this credential, can reach Launchpad, or has run");
    expect(text()).not.toMatch(/healthy|connected|verified working|is working/i);
    expect(root.querySelector(".diag-issues")).toBeNull();
  });

  it("marks each row with a word as well as a colour", () => {
    view({ associated: false, issues: ["service_environment_not_associated"], configuration_complete: false });
    const marks = [...root.querySelectorAll(".diag-row .diag-mark")].map((m) => m.textContent);
    expect(marks.some((m) => m!.endsWith("Fix"))).toBe(true);
    expect(marks.some((m) => m!.endsWith("OK"))).toBe(true);
    expect(root.querySelector(".diag-row .visually-hidden")!.textContent).toMatch(/^(OK|Fix|Note): $/);
  });

  it("explains an observation-only credential: the release grant is missing and the reports would be unmatched", () => {
    view({ release_grant: { capability: "release.register", status: "missing", active_grant_id: null, revoked_count: 0 }, configuration_complete: false, issues: ["release_grant_missing"], credentials: { ...diagnosticsJson().credentials, counts: { ...diagnosticsJson().credentials.counts, active_with_release_scope: 0, active_with_both_scopes: 0 }, items: [{ ...diagnosticsJson().credentials.items[0], release_scope: "missing" }] } });
    const issue = root.querySelector(".diag-issue")!;
    expect(issue.textContent).toContain("No release-registration grant");
    expect(issue.textContent).toContain("unmatched");
    expect(issue.querySelector('a[href="#/machines/machine_example"]')).not.toBeNull();
    expect(root.querySelector(".diag-issue-fix")).not.toBeNull();
    expect(text()).toContain("1 configuration item to fix");
  });

  it("explains that a credential keeps the scope it was issued with when a grant was added later", () => {
    const { d } = view({ issues: ["release_scope_not_covered"], configuration_complete: false });
    expect(guidanceFor("release_scope_not_covered", d, ctx).detail).toContain("Adding a grant later does not extend a credential that already exists");
    expect(root.querySelector(".diag-issue-detail")!.textContent).toContain("Issue a new credential that includes the release grant");
  });

  it("separates 'covered by different credentials' from missing scope, as a note and not a failure", () => {
    view({ issues: ["combined_credential_missing"], configuration_complete: false });
    expect(root.querySelector(".diag-issue-note")).not.toBeNull();
    expect(root.querySelector(".diag-issue-fix")).toBeNull();
    expect(text()).toContain("different credentials");
    expect(text()).toContain("Nothing is blocking");
  });

  it("gives guidance, with a link to the existing page, for every documented code and never auto-acts", () => {
    const d = parseReportingDiagnostics(diagnosticsJson({ destination: { id: "binding_x", revision: 1, type: "kubernetes", enabled: false } }));
    const codes = ["service_environment_not_associated", "destination_missing", "destination_disabled", "identity_disabled", "source_missing", "release_grant_missing", "release_grant_revoked", "observation_grant_missing", "observation_grant_revoked", "credentials_missing", "no_active_credentials", "release_scope_not_covered", "observation_scope_not_covered", "combined_credential_missing"];
    for (const code of codes) {
      const g = guidanceFor(code, d, ctx);
      expect(g.title, code).not.toMatch(/^Launchpad reported a condition/);
      expect(g.detail.length, code).toBeGreaterThan(20);
      expect(g.detail, code).not.toMatch(/healthy|connected|verified/i);
      for (const action of g.actions) expect(action.href.startsWith("#/"), code).toBe(true);
    }
    expect(guidanceFor("destination_disabled", d, ctx).actions[0]!.href).toBe("#/destinations/binding_x/edit");
    expect(guidanceFor("destination_missing", d, ctx).actions[0]!.href).toBe("#/destinations/new?service_id=svc_catalog&environment_id=env_dev");
    expect(guidanceFor("identity_disabled", d, ctx).detail).toContain("cannot be undone");
  });

  it("renders an unknown issue code as text with the code, instead of failing", () => {
    view({ issues: ["something_new<b>"], configuration_complete: false });
    expect(root.querySelector(".diag-issue b")).toBeNull();
    expect(text()).toContain("something_new<b>");
  });

  it("says a revoked grant is not the same as one never granted, and how many were revoked", () => {
    view({ observation_grant: { capability: "deployment.observation.report", status: "revoked", active_grant_id: null, revoked_count: 2 }, issues: ["observation_grant_revoked"], configuration_complete: false });
    expect(text()).toContain("Revoked (2), none active");
    expect(text()).toContain("2 earlier grants were revoked");
  });

  it("shows credential expiry, revocation and scope compactly, with the full ID in the tooltip only", () => {
    const old = diagnosticsJson().credentials.items[0];
    view({ credentials: { counts: { total: 3, active: 1, expired: 1, revoked: 1, authentication_eligible: 1, active_with_release_scope: 1, active_with_observation_scope: 1, active_with_both_scopes: 1 }, items: [
      { ...old, id: "credential_0123456789abcdef0123456789abcdef", expires_at: new Date(Date.now() + 5 * 86_400_000).toISOString() },
      { ...old, id: "credential_expired", status: "expired", expires_at: "2026-11-01T00:00:00Z", authentication_eligible: false },
      { ...old, id: "credential_revoked", status: "revoked", revoked_at: "2026-12-01T00:00:00Z", release_scope: "revoked", observation_scope: "missing", authentication_eligible: false },
    ], next_after: null } });
    const rows = [...root.querySelectorAll(".diag-credential")];
    expect(rows).toHaveLength(3);
    expect(rows[0]!.querySelector("code")!.textContent).toBe("credential_01234…");
    expect(rows[0]!.querySelector("code")!.getAttribute("title")).toBe("credential_0123456789abcdef0123456789abcdef");
    expect(rows[0]!.textContent).not.toContain("0123456789abcdef0123456789abcdef");
    expect(rows[0]!.querySelector(".expiry-warn")!.textContent).toMatch(/^Expires in [45] days$/);
    expect(rows[1]!.querySelector(".expiry-danger")!.textContent).toMatch(/^Expired \d+ days? ago$/);
    expect(rows[2]!.textContent).toContain("Revoked 2026-12-01 00:00 UTC");
    expect(rows[2]!.querySelector(".scope-revoked")!.textContent).toBe("Release: revoked");
    expect(rows[2]!.querySelector(".scope-missing")!.textContent).toBe("Report: no");
    expect(root.querySelector("caption")!.textContent).toContain("grants each carries");
    expect([...root.querySelectorAll("thead th")].every((th) => th.getAttribute("scope") === "col")).toBe(true);
  });

  it("says when only some credentials are listed, and that the counts still cover all of them", () => {
    view({ credentials: { ...diagnosticsJson().credentials, counts: { ...diagnosticsJson().credentials.counts, total: 130 }, next_after: "credential_example" } });
    expect(text()).toContain("Showing 1 of 130 credentials");
  });

  it("distinguishes never reported from missing permission, and does not guess why", () => {
    view({ reporting: { ever_reported: false, latest: null } });
    const history = root.querySelector('[aria-labelledby="diag-history-title"]')!.textContent!;
    expect(history).toContain("Never reported for this service and environment");
    expect(history).toContain("does not say why");
    expect(history).not.toContain("permission is missing");
  });

  it("shows the latest accepted report with its historical correlation, and the current destination revision beside it", () => {
    view({ reporting: { ever_reported: true, latest: { ...diagnosticsJson().reporting.latest, release_id: null, release_match: "unmatched", binding_revision: 1 } } });
    const history = root.querySelector('[aria-labelledby="diag-history-title"]')!;
    expect(history.querySelector('a[href="#/deployments/obs_example"]')).not.toBeNull();
    expect(history.querySelector(".correlation-unmatched")).not.toBeNull();
    expect(history.textContent).toContain("revision 1");
    expect(history.textContent).toContain("The current registration is revision 2");
    expect(history.textContent).toContain("Authenticating is not reporting");
    expect(history.textContent).toContain("Across every service and environment");
  });

  it("states what the diagnostic cannot tell you", () => {
    view();
    expect(text()).toContain("cannot see which secret is installed in your pipeline");
  });

  it("formats expiry from the server's timestamps", () => {
    const now = new Date("2026-12-08T12:00:00Z");
    expect(expiryText({ expiresAt: "2026-12-20T12:00:00Z", revokedAt: null }, now)).toEqual({ text: "Expires in 12 days", tone: "warn" });
    expect(expiryText({ expiresAt: "2027-02-20T12:00:00Z", revokedAt: null }, now).tone).toBe("ok");
    expect(expiryText({ expiresAt: "2026-12-08T09:00:00Z", revokedAt: null }, now)).toEqual({ text: "Expired 3 hours ago", tone: "danger" });
    expect(expiryText({ expiresAt: "2099-01-01T00:00:00Z", revokedAt: "2026-12-01T00:00:00Z" }, now).tone).toBe("danger");
    const marks = scopeMarks({ releaseScope: "active", observationScope: "missing" });
    expect(marks.textContent).toBe("Release: yesReport: no");
  });
});

describe("diagnostics panel states", () => {
  const load = (fn: () => Promise<unknown>) => diagnosticsPanel(root, ctx, async () => (await fn()) as never);

  it("shows loading, then the result with a check-again control that reads again", async () => {
    let n = 0;
    const calls = stubFetch({ "GET /v1/machine-identities/machine_example/reporting-diagnostics": () => diagnosticsJson({ as_of: `2026-12-08T12:0${(n += 1)}:00Z` }) });
    dispose = diagnosticsPanel(root, ctx, (signal) => getReportingDiagnostics("machine_example", "svc_catalog", "env_dev", signal));
    expect(root.querySelector('[role="status"]')!.textContent).toContain("Reading Launchpad's records");
    await settle();
    expect(root.querySelector(".diagnostics")).not.toBeNull();
    expect(calls[0]!.url.searchParams.get("service_id")).toBe("svc_catalog");
    expect(calls[0]!.url.searchParams.get("environment_id")).toBe("env_dev");
    expect(calls[0]!.url.searchParams.get("limit")).toBe("100");
    [...root.querySelectorAll("button")].find((b) => b.textContent === "Check again")!.click();
    await settle();
    expect(calls).toHaveLength(2);
    expect(text()).toContain("12:02 UTC");
  });

  it.each([
    [403, "access_denied", "for organization administrators", false],
    [404, "not_found", "was not found", true],
    [503, "reporting_diagnostics_unavailable", "not available on this installation", true],
    [500, "internal_error", "could not complete", true],
  ])("explains a %i answer in plain words", async (status, code, expected, retry) => {
    stubFetch({ "GET /v1/machine-identities/machine_example/reporting-diagnostics": () => apiError(status, code) });
    dispose = diagnosticsPanel(root, ctx, (signal) => getReportingDiagnostics("machine_example", "svc_catalog", "env_dev", signal));
    await settle();
    expect(text()).toContain(expected);
    expect(root.querySelector(".state-block button") !== null).toBe(retry && status !== 403);
    expect(root.querySelector(".diagnostics")).toBeNull();
  });

  it("rejects a malformed response instead of showing guesses", async () => {
    stubFetch({ "GET /v1/machine-identities/machine_example/reporting-diagnostics": () => diagnosticsJson({ associated: "yes" }) });
    dispose = diagnosticsPanel(root, ctx, (signal) => getReportingDiagnostics("machine_example", "svc_catalog", "env_dev", signal));
    await settle();
    expect(text()).toContain("Unexpected response");
    void load;
  });
});

describe("reporting guidance", () => {
  it("lists the reporter's real exit statuses and the checks a person should run, without claiming to inspect anything", () => {
    expect(exitStatuses.map(([code]) => code)).toEqual(["64", "65", "73", "75", "77", "130"]);
    expect(prerequisiteChecks.map((c) => c.title)).toEqual(["The reporter runs on the runner", "The credential is accepted", "The source matches", "The grants are carried by that credential", "Run it, then look again"]);
    const identityCheck = prerequisiteChecks.find((c) => c.title === "The credential is accepted")!;
    expect(identityCheck.detail).toContain("launchpad-report identity");
    expect(identityCheck.detail).toContain("does not test any grant");
  });

  it("has provider-specific problems for Woodpecker and GitHub Actions", () => {
    expect(integrationGuide("woodpecker").provider.title).toBe("Woodpecker");
    expect(integrationGuide("woodpecker").provider.items.join(" ")).toContain("launchpad_machine_credential");
    expect(integrationGuide("github-actions").provider.items.join(" ")).toContain("pull requests from forks");
    expect(integrationGuide("github-actions").provider.items.join(" ")).toContain("environment secret");
    expect(integrationGuide("something-else").provider.items.length).toBeGreaterThan(0);
  });

  it("renders as a disclosure, says Launchpad cannot see the pipeline's secret, and contains no credential-looking value", () => {
    const block = integrationGuideBlock("woodpecker");
    root.append(block);
    expect(block.tagName).toBe("DETAILS");
    expect(block.textContent).toContain("cannot see the secret installed in your pipeline");
    expect(block.textContent).toContain("never fails the deployment");
    expect(block.textContent).not.toMatch(/lpm1_|Bearer /);
    expect(block.querySelector("caption")!.textContent).toBe("launchpad-report exit statuses");
  });
});

describe("machine identity page: diagnostics for a chosen service and environment", () => {
  const diagnosticsRoute = "GET /v1/machine-identities/machine_1/reporting-diagnostics";
  const identity = machineJson({ id: "machine_1", name: "Web reporter", source: { system: "woodpecker", instance: "ci.example.test" } });
  const grants = [grantJson({ id: "grant_report", machine_identity_id: "machine_1", service_id: "svc_web", environment_id: "env_dev" })];
  const base = (extra: Record<string, (r: import("./helpers").Recorded) => unknown> = {}) => ({
    "GET /v1/machine-identities": () => [identity],
    "GET /v1/machine-identities/machine_1/grants": () => grants,
    "GET /v1/machine-identities/machine_1/credentials": () => [credentialJson({ id: "cred_0123456789abcdef0123456789abcdef", machine_identity_id: "machine_1", grant_ids: ["grant_report"], secret: undefined, verifier: undefined })],
    [diagnosticsRoute]: (request: import("./helpers").Recorded) => deriveDiagnostics({ identity, grants, credentials: [credentialJson({ id: "cred_1", grant_ids: ["grant_report"] })], binding: null, associated: true, serviceId: request.url.searchParams.get("service_id")!, environmentId: request.url.searchParams.get("environment_id")!, runs: [] }),
    ...extra,
  });
  const open = (hash: string, role: "admin" | "member" = "admin") => {
    const directory = new Directory(parseServices(services), parseEnvironmentMetadata(environments));
    dispose = renderMachines(root, { directory, role, navigate: vi.fn(), refreshDirectory: async () => undefined }, parseHash(hash));
  };

  it("suggests the pair this identity holds an active reporting grant for, and runs the diagnostic for it", async () => {
    const calls = stubFetch(base());
    open("#/machines/machine_1");
    await settle(15);
    const section = root.querySelector('section[aria-labelledby="section-diagnostics"]')!;
    expect((section.querySelector('[name="diag_service"]') as HTMLSelectElement).value).toBe("svc_web");
    expect((section.querySelector('[name="diag_environment"]') as HTMLSelectElement).value).toBe("env_dev");
    expect(calls.find((c) => c.url.pathname.endsWith("reporting-diagnostics"))!.url.searchParams.get("service_id")).toBe("svc_web");
    expect(section.querySelector(".diagnostics")).not.toBeNull();
    // The destination is missing in this fake, which the diagnostic reports as a fix, not as an error.
    expect(section.textContent).toContain("No destination is registered for this environment");
    expect(window.location.hash).toBe("#/machines/machine_1?service_id=svc_web&environment_id=env_dev");
  });

  it("offers only the chosen service's associated environments, and reads again when the choice changes", async () => {
    const calls = stubFetch(base());
    open("#/machines/machine_1?service_id=svc_catalog&environment_id=env_dev");
    await settle(15);
    const environment = root.querySelector<HTMLSelectElement>('[name="diag_environment"]')!;
    expect([...environment.options].map((o) => o.value)).toEqual(["", "env_dev", "env_prod"]);
    environment.value = "env_prod";
    environment.dispatchEvent(new Event("change"));
    await settle(15);
    expect(calls.filter((c) => c.url.pathname.endsWith("reporting-diagnostics")).map((c) => c.url.searchParams.get("environment_id"))).toEqual(["env_dev", "env_prod"]);
    const service = root.querySelector<HTMLSelectElement>('[name="diag_service"]')!;
    service.value = "svc_web";
    service.dispatchEvent(new Event("change"));
    await settle(15);
    expect(environment.value).toBe("");
    expect(root.querySelector('section[aria-labelledby="section-diagnostics"]')!.textContent).toContain("Choose a service and an environment");
  });

  it("asks the person to choose when nothing can be suggested, and makes no diagnostic request", async () => {
    const calls = stubFetch(base({ "GET /v1/machine-identities/machine_1/grants": () => [] }));
    open("#/machines/machine_1");
    await settle(15);
    expect(root.querySelector('section[aria-labelledby="section-diagnostics"]')!.textContent).toContain("holds no active reporting grant to suggest one");
    expect(calls.some((c) => c.url.pathname.endsWith("reporting-diagnostics"))).toBe(false);
  });

  it("keeps the rest of the page when diagnostics fail", async () => {
    stubFetch(base({ [diagnosticsRoute]: () => apiError(503, "reporting_diagnostics_unavailable") }));
    open("#/machines/machine_1");
    await settle(15);
    expect(root.querySelector('section[aria-labelledby="section-diagnostics"]')!.textContent).toContain("not available on this installation");
    expect(root.querySelector('section[aria-labelledby="section-credentials"] .credential-row')).not.toBeNull();
    expect(root.querySelector("h2")!.textContent).toBe("Web reporter");
  });

  it("is shown to administrators only", async () => {
    stubFetch(base());
    open("#/machines/machine_1", "member");
    await settle(15);
    expect(root.querySelector('section[aria-labelledby="section-diagnostics"]')).toBeNull();
  });

  it("includes the troubleshooting guide for the identity's registered source", async () => {
    stubFetch(base());
    open("#/machines/machine_1");
    await settle(15);
    expect(root.querySelector(".integration-guide")!.textContent).toContain("Woodpecker: common problems");
  });

  it("shows credential expiry and the grants each credential carries, with IDs short in the list and full in the detail", async () => {
    stubFetch(base());
    open("#/machines/machine_1");
    await settle(15);
    const row = root.querySelector(".credential-row")!;
    expect(row.querySelector("code")!.textContent).toBe("cred_0123456789a…");
    expect(row.querySelector("code")!.getAttribute("title")).toBe("cred_0123456789abcdef0123456789abcdef");
    expect(row.textContent).toContain("1 · report");
    expect(row.querySelector(".expiry")).not.toBeNull();
    // The identity's own full ID stays in its detail view.
    expect(root.textContent).toContain("machine_1");
  });

  it("keeps the identity inventory compact: a short ID with the full value on hover", async () => {
    stubFetch({ "GET /v1/machine-identities": () => [machineJson({ id: "machine_0123456789abcdef0123456789abcdef", name: "Long" })] });
    open("#/machines");
    await settle(15);
    const id = root.querySelector(".machine-row .muted-text")!;
    expect(id.textContent).toBe("machine_01234567…");
    expect(id.getAttribute("title")).toBe("machine_0123456789abcdef0123456789abcdef");
  });
});
