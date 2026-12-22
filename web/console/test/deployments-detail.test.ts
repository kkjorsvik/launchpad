import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { parseEnvironmentMetadata, parseServices } from "../src/api/contract";
import { Directory } from "../src/api/directory";
import { renderDeploymentDetail } from "../src/pages/deployments/detail";
import { digest, environments, eventJson, finishEventJson, page, runJson, services } from "./fixtures";
import { apiError, resetDom, settle, stubFetch } from "./helpers";

let root: HTMLElement;
const directory = () => new Directory(parseServices(services), parseEnvironmentMetadata(environments));
const runRoute = "GET /v1/deployment-observations/obs_example";
const eventsRoute = "GET /v1/deployment-observations/obs_example/events";

function mountDetail(role: "admin" | "member" = "member"): () => void {
  return renderDeploymentDetail(root, { directory: directory(), role }, "obs_example");
}
function section(kind: string): HTMLElement {
  const found = root.querySelector<HTMLElement>(`[data-evidence="${kind}"]`);
  if (!found) throw new Error(`no ${kind} section`);
  return found;
}
const textOf = (el: Element) => el.textContent ?? "";

beforeEach(() => {
  resetDom();
  root = document.createElement("div");
  document.body.append(root);
});
afterEach(resetDom);

describe("deployment detail", () => {
  const happy = () => stubFetch({ [runRoute]: () => runJson(), [eventsRoute]: () => page([eventJson(), finishEventJson()]) });

  it("separates identity, reported, derived and verified evidence into four panels, in that order", async () => {
    happy();
    mountDetail();
    await settle();
    const kinds = [...root.querySelectorAll("[data-evidence]")].map((el) => el.getAttribute("data-evidence"));
    expect(kinds).toEqual(["identity", "reported", "derived", "verified"]);
    for (const kind of kinds) expect(section(kind!).querySelector(".evidence-badge")).not.toBeNull();
  });

  it("states plainly that Launchpad neither executed nor authorized the deployment", async () => {
    happy();
    mountDetail();
    await settle();
    const banner = root.querySelector(".observed-banner")!;
    expect(textOf(banner)).toContain("Externally observed");
    expect(textOf(banner)).toContain("did not authorize or approve");
    expect(textOf(root)).not.toMatch(/deployed by launchpad|launchpad deployed|approved by/i);
  });

  it("keeps pipeline claims out of the derived panel and Launchpad's computations out of the reported panel", async () => {
    happy();
    mountDetail();
    await settle();
    const reported = textOf(section("reported"));
    const derived = textOf(section("derived"));
    // Claims: run reference, the artifact digest the pipeline named, the destination it named.
    expect(reported).toContain("repo-example:987");
    expect(reported).toContain("sha256:aaaaaaaa…aaaaaa");
    expect(reported).toContain("aws-ecs");
    expect(reported).toContain("The destination was changed");
    // Launchpad's own comparison results and receipt times.
    expect(derived).toContain("Matches a registered release");
    expect(derived).toContain("Matches the trusted destination binding");
    expect(derived).toContain("binding_example revision 2");
    expect(derived).toContain("computed from 2 reported events");
    expect(derived).not.toContain("repo-example:987");
    expect(derived).not.toContain("sha256:aaaaaaaa");
    expect(reported).not.toContain("Matches a registered release");
    expect(reported).not.toContain("Matches the trusted destination binding");
    // The reporter's clock is labelled as theirs.
    expect(reported).toContain("Started (reporter's clock)");
    expect(derived).toContain("First report received");
  });

  it("shows identity as who reported, not as proof of truth", async () => {
    happy();
    mountDetail();
    await settle();
    const identity = section("identity");
    expect(textOf(identity)).toContain("machine_example");
    expect(textOf(identity)).toContain("github-actions");
    expect(textOf(identity)).toContain("does not show that the content is true");
  });

  it("shows an explicit empty verified panel and never implies verification", async () => {
    happy();
    mountDetail();
    await settle();
    const verified = section("verified");
    expect(textOf(verified)).toContain("Nothing. Launchpad has not independently checked");
    expect(verified.querySelector(".verified-empty")).not.toBeNull();
    expect(textOf(verified)).toContain("did not report an expected GitOps commit");
    expect(textOf(root)).not.toMatch(/\bverified by launchpad\b/i);
  });

  it("puts pipeline-reported verification inside the reported panel, labelled as the pipeline's own check", async () => {
    stubFetch({
      [runRoute]: () => runJson({ reported: { terminal: { verification: { performed: true, method: "http-health", passed: true } } } }),
      [eventsRoute]: () => page([]),
    });
    mountDetail();
    await settle();
    expect(textOf(section("reported"))).toContain("Verification the pipeline ran");
    expect(textOf(section("reported"))).toContain("http-health");
    expect(textOf(section("verified"))).toContain("Nothing.");
  });

  it("renders each event with the reporter's clock and Launchpad's receipt clock", async () => {
    happy();
    mountDetail();
    await settle();
    const items = root.querySelectorAll(".timeline-item");
    expect(items).toHaveLength(2);
    expect(textOf(items[0]!)).toContain("Started");
    expect(textOf(items[1]!)).toContain("Finished: Succeeded");
    expect(textOf(items[1]!)).toContain("Reported");
    expect(textOf(items[1]!)).toContain("Received");
    expect(textOf(items[1]!)).toContain("event 2");
    // 10:00:00 reported, 10:01:01 received -> a visible lag.
    expect(textOf(items[0]!)).toContain("Received 1 min 1 s after it was reported");
    expect(items[0]!.querySelectorAll("time")).toHaveLength(2);
    expect(items[0]!.querySelectorAll("time")[0]!.getAttribute("title")).toContain("(UTC)");
  });

  it("explains every flag and orders alerts first", async () => {
    stubFetch({
      [runRoute]: () => runJson({ derived: { flags: ["late_report", "destination_mismatch", "release_unmatched"] } }),
      [eventsRoute]: () => page([]),
    });
    mountDetail();
    await settle();
    const items = [...section("derived").querySelectorAll(".flag-list li")];
    expect(items.map((li) => li.querySelector(".flag-pill")!.textContent)).toEqual(["Destination differs from binding", "Release not registered", "Late report"]);
    expect(items[0]!.querySelector(".flag-alert")).not.toBeNull();
    expect(textOf(items[0]!)).toContain("trusted destination binding");
  });

  it("says when there is nothing to flag", async () => {
    happy();
    mountDetail();
    await settle();
    expect(textOf(section("derived"))).toContain("No flags");
  });

  it("shows an in-progress run as unfinished and a stale one as unknown, not failed", async () => {
    stubFetch({
      [runRoute]: () => runJson({ derived: { state: "in_progress", stale: true }, reported: { finished_at: null, terminal: undefined } }),
      [eventsRoute]: () => page([eventJson()]),
    });
    mountDetail();
    await settle();
    expect(textOf(section("reported"))).toContain("No finishing report has been received yet");
    expect(textOf(root.querySelector(".observed-banner")!)).toContain("not recorded as a failure");
    expect(textOf(root.querySelector(".detail-state")!)).toContain("Stale");
    expect(textOf(root.querySelector(".detail-state")!)).not.toContain("Failed");
  });

  it("does not hide a disputed outcome", async () => {
    stubFetch({
      [runRoute]: () => runJson({ derived: { state: "disputed", flags: ["terminal_detail_differs"] } }),
      [eventsRoute]: () => page([finishEventJson(), finishEventJson({ event_id: "finish-2", sequence: 3, reported: { data: { result: "failed", destination_effect: "unknown", failure: { code: "health" } } } })]),
    });
    mountDetail();
    await settle();
    expect(textOf(root.querySelector(".detail-state")!)).toContain("Disputed");
    const titles = [...root.querySelectorAll(".timeline-title strong")].map((el) => el.textContent);
    expect(titles).toEqual(["Finished: Succeeded", "Finished: Failed"]);
  });

  it("shows rollback and failure claims from the events", async () => {
    stubFetch({
      [runRoute]: () => runJson({ derived: { state: "rolled_back" }, reported: { terminal: { result: "rolled_back", destination_effect: "restored", failure: { code: "health" }, rollback: { attempted: true, verified: true } } } }),
      [eventsRoute]: () => page([finishEventJson({ reported: { data: { result: "rolled_back", destination_effect: "restored", failure: { code: "health" }, rollback: { attempted: true, verified: true } } } })]),
    });
    mountDetail();
    await settle();
    const reported = textOf(section("reported"));
    expect(reported).toContain("Rolled back");
    expect(reported).toContain("The previous release was restored");
    expect(reported).toContain("Failure code");
    expect(reported).toContain("Attempted: Yes · verified: Yes");
    expect(textOf(root.querySelector(".timeline")!)).toContain("Failure code: health");
  });

  it("gives the full digest and commit a copy affordance while showing them short", async () => {
    happy();
    mountDetail();
    await settle();
    const code = [...section("reported").querySelectorAll("code")].find((c) => c.getAttribute("title") === digest)!;
    expect(code.textContent).toBe("sha256:aaaaaaaa…aaaaaa");
    expect(code.parentElement!.querySelector("button")!.textContent).toBe("Copy");
  });

  it("loads more events when there are more than one page", async () => {
    const calls = stubFetch({
      [runRoute]: () => runJson(),
      [eventsRoute]: (req) => (req.url.searchParams.get("after") === "e1" ? page([finishEventJson()]) : page([eventJson({ event_id: "e1" })], "e1")),
    });
    mountDetail();
    await settle();
    expect(root.querySelectorAll(".timeline-item")).toHaveLength(1);
    (root.querySelector(".timeline-host button") as HTMLButtonElement).click();
    await settle();
    expect(root.querySelectorAll(".timeline-item")).toHaveLength(2);
    expect(calls.filter((c) => c.url.pathname.endsWith("/events")).at(-1)!.url.searchParams.get("after")).toBe("e1");
  });

  it("shows not-found for a hidden or absent deployment without revealing which", async () => {
    stubFetch({ [runRoute]: () => apiError(404, "not_found"), [eventsRoute]: () => apiError(404, "not_found") });
    mountDetail();
    await settle();
    expect(textOf(root)).toContain("Deployment not found");
    expect(textOf(root)).toContain("or you do not have access");
    expect(root.querySelector('a[href="#/deployments"]')).not.toBeNull();
  });

  it("offers retry for transient failures and no retry for access denial", async () => {
    stubFetch({ [runRoute]: () => apiError(500, "internal_error"), [eventsRoute]: () => page([]) });
    mountDetail();
    await settle();
    expect(root.querySelector(".state-error button")).not.toBeNull();
    resetDom();
    root = document.createElement("div");
    document.body.append(root);
    stubFetch({ [runRoute]: () => apiError(403, "access_denied"), [eventsRoute]: () => page([]) });
    mountDetail();
    await settle();
    expect(root.querySelector(".state-forbidden")).not.toBeNull();
    expect(root.querySelector(".state-error button")).toBeNull();
  });

  it("renders hostile reporter text as text", async () => {
    const hostile = '<script>window.pwned=1</script><img src=x onerror="window.pwned=1">';
    stubFetch({
      [runRoute]: () => runJson({ reported: { run: { id: hostile, job: hostile }, destination: { type: "aws-ecs", locator: { cluster: hostile } }, terminal: { failure: { code: hostile } } } }),
      [eventsRoute]: () => page([finishEventJson({ event_id: "e<script>", reported: { data: { result: "failed", failure: { code: hostile } } } })]),
    });
    mountDetail();
    await settle();
    expect(root.querySelectorAll("script, img")).toHaveLength(0);
    expect(textOf(root)).toContain(hostile);
    expect((window as any).pwned).toBeUndefined();
  });

  it("falls back to IDs when names are not available to the viewer", async () => {
    stubFetch({ [runRoute]: () => runJson(), [eventsRoute]: () => page([]) });
    renderDeploymentDetail(root, { directory: new Directory([], null), role: "member" }, "obs_example");
    await settle();
    expect(textOf(root.querySelector(".detail-header")!)).toContain("svc_catalog → env_dev");
  });

  it("does not render after it has been disposed", async () => {
    let release!: (v: unknown) => void;
    stubFetch({ [runRoute]: () => new Promise((resolve) => (release = resolve)), [eventsRoute]: () => page([]) });
    const dispose = mountDetail();
    dispose();
    release(runJson());
    await settle();
    expect(root.querySelector("[data-evidence]")).toBeNull();
  });
});

describe("deployment detail links into the catalog", () => {
  it("links the service and the matched registered release", async () => {
    stubFetch({ [runRoute]: () => runJson(), [eventsRoute]: () => page([eventJson(), finishEventJson()]) });
    mountDetail();
    await settle();
    const derived = section("derived");
    expect(derived.querySelector('a[href="#/services/svc_catalog"]')).not.toBeNull();
    expect(derived.querySelector('a[href="#/services/svc_catalog/releases/rel_example"]')!.textContent).toBe("View registered release");
  });

  it("offers no release link when no registered release matched", async () => {
    stubFetch({ [runRoute]: () => runJson({ derived: { release: { id: null, match: "unmatched", artifact_ids: [] } } }), [eventsRoute]: () => page([]) });
    mountDetail();
    await settle();
    expect(section("derived").querySelector('a[href*="/releases/"]')).toBeNull();
  });
});

describe("deployment detail shows the exact registered revision the report referenced", () => {
  const revisionRoute = "GET /v1/services/svc_catalog/destination-bindings/binding_example/revisions/2";
  const destination = (overrides: Record<string, unknown> = {}) => ({ id: "binding_example", service_id: "svc_catalog", environment_id: "env_dev", revision: 2, destination_type: "kubernetes", enabled: true, display: { namespace: "sites", workload_kind: "deployment", workload_name: "website" }, revision_created_at: "2026-12-02T09:30:00Z", ...overrides });
  const routes = (extra: Record<string, () => unknown> = {}) => ({ [runRoute]: () => runJson(), [eventsRoute]: () => page([]), [revisionRoute]: () => destination(), ...extra });
  const registered = () => textOf(root.querySelector(".registered-revision")!);

  it("requests exactly the recorded binding and revision, for the run's own service", async () => {
    const calls = stubFetch(routes());
    mountDetail();
    await settle();
    const paths = calls.map((call) => `${call.method} ${call.url.pathname}`);
    expect(paths).toContain(revisionRoute);
    expect(registered()).toContain("Revision 2");
    expect(registered()).toContain("kubernetes");
    expect(registered()).toContain("website");
    expect(registered()).toContain("not today's");
    expect(registered()).toContain("Launchpad has not verified the infrastructure");
  });

  it("never asks for the current destination, the service's destinations, or the administrator binding", async () => {
    const calls = stubFetch(routes({ "GET /v1/services/svc_catalog/destination-bindings": () => [destination({ revision: 9 })], "GET /v1/destination-bindings/binding_example": () => destination({ revision: 9 }) }));
    mountDetail("admin");
    await settle();
    const paths = calls.map((call) => `${call.method} ${call.url.pathname}`);
    expect(paths).not.toContain("GET /v1/services/svc_catalog/destination-bindings");
    expect(paths.filter((p) => p.startsWith("GET /v1/destination-bindings"))).toEqual([]);
    expect(paths.filter((p) => p.includes("/destination-bindings/"))).toEqual([revisionRoute]);
  });

  it("shows that revision's own state, even when the destination is enabled today", async () => {
    stubFetch(routes({ [revisionRoute]: () => destination({ enabled: false, revision_created_at: "2026-11-01T00:00:00Z" }), "GET /v1/services/svc_catalog/destination-bindings": () => [destination({ revision: 5, enabled: true })] }));
    mountDetail();
    await settle();
    expect(registered()).toContain("Disabled");
    expect(registered()).not.toContain("Revision 5");
  });

  it("does not substitute the current revision when the exact one cannot be read", async () => {
    const calls = stubFetch(routes({ [revisionRoute]: () => apiError(404, "not_found"), "GET /v1/services/svc_catalog/destination-bindings": () => [destination({ revision: 5 })] }));
    mountDetail();
    await settle();
    expect(registered()).toContain("Revision 2 of this destination cannot be shown");
    expect(registered()).toContain("deliberately not shown in its place");
    expect(calls.map((call) => call.url.pathname)).not.toContain("/v1/services/svc_catalog/destination-bindings");
  });

  it("explains a temporary failure without falling back, and without hiding the rest of the page", async () => {
    stubFetch(routes({ [revisionRoute]: () => apiError(503, "destination_bindings_unavailable") }));
    mountDetail();
    await settle();
    expect(registered()).toContain("could not be loaded");
    expect(registered()).toContain("deliberately not shown in its place");
    expect(root.querySelectorAll("[data-evidence]")).toHaveLength(4);
  });

  it("makes no destination request at all when the report referenced no binding", async () => {
    const run = runJson();
    run.derived.binding = { reference: null, match: "not_referenced", disabled: false };
    run.reported.binding = null;
    const calls = stubFetch(routes({ [runRoute]: () => run }));
    mountDetail();
    await settle();
    expect(calls.map((call) => call.url.pathname).filter((path) => path.includes("destination-bindings"))).toEqual([]);
    expect(registered()).toContain("did not reference a registered destination");
    expect(registered()).toContain("did not look one up");
  });

  it("keeps the reported destination and the registered one apart, with different labels", async () => {
    stubFetch(routes());
    mountDetail();
    await settle();
    expect(textOf(section("reported"))).toContain("Destination");
    expect(section("reported").querySelector(".registered-revision")).toBeNull();
    expect(section("derived").querySelector(".registered-revision")).not.toBeNull();
    expect(textOf(section("verified"))).toContain("Nothing.");
  });

  it("shows a member and an administrator the same registered revision", async () => {
    stubFetch(routes());
    mountDetail("member");
    await settle();
    const asMember = registered();
    resetDom();
    root = document.createElement("div");
    document.body.append(root);
    mountDetail("admin");
    await settle();
    expect(registered()).toBe(asMember);
  });

  it("stops asking when the page is left", async () => {
    const calls = stubFetch(routes());
    const dispose = mountDetail();
    dispose();
    await settle();
    expect(calls.map((call) => call.url.pathname)).not.toContain("/v1/services/svc_catalog/destination-bindings/binding_example/revisions/2");
  });
});

it("keeps earlier Argo confirmation apart from current health and the original report", async () => {
  const expected = "c".repeat(40);
  const check = { provider: "https://argo.test", application: "argo/default/app", expected_revision: expected,
    observed_revision: expected, sync: "Synced", health: "Healthy", result: "confirmed", checked_at: "2026-12-02T10:02:00Z" };
  const run = runJson();
  run.identity.source.system = "woodpecker";
  run.reported.run.job = "gitops-landed";
  run.reported.run.expected_gitops_commit = expected;
  run.reported.run.pipeline_trigger_commit = "b".repeat(40);
  run.argo_checks = [{ ...check, observed_revision: "d".repeat(40), result: "mismatch", checked_at: "2026-12-02T10:03:00Z" }, check];
  stubFetch({ [runRoute]: () => run, [eventsRoute]: () => page([finishEventJson()]) });
  mountDetail();
  await settle();
  expect(textOf(section("reported"))).toContain("Expected GitOps commit");
  expect(textOf(section("reported"))).toContain("Pipeline trigger commit");
  expect(textOf(section("reported"))).toContain("GitOps change landed");
  const evidence = textOf(section("verified"));
  expect(evidence).toMatch(/Latest check.*A different revision is synchronized.*Healthy.*Earlier confirmation.*Expected revision confirmed at check time/);
  expect(evidence).not.toContain("Nothing.");
  expect(textOf(section("reported"))).not.toContain("Healthy");
});

it.each([
  ["pending", true, "comparing the expected revision, but it is out of sync"],
  ["mismatch", false, "out of sync and comparing a different revision"],
  ["pending", false, "out of sync and comparing a different revision"],
] as const)("describes OutOfSync %s with matching SHA %s", async (result, match, message) => {
  const run = runJson();
  const expected = "a".repeat(40);
  run.reported.run.expected_gitops_commit = expected;
  run.argo_checks = [{ provider: "https://argo.test", application: "argo/default/app", expected_revision: expected,
    observed_revision: match ? expected : "b".repeat(40), sync: "OutOfSync", health: "Healthy", result, checked_at: "2026-12-02T10:03:00Z" }];
  stubFetch({ [runRoute]: () => run, [eventsRoute]: () => page([finishEventJson()]) });
  mountDetail();
  await settle();
  const evidence = textOf(section("verified"));
  expect(evidence).toContain(message);
  expect(evidence).toContain("Application healthHealthy");
  expect(evidence).not.toMatch(/queued|pending|deployed|is synchronized|confirmed at check time/i);
});

it("separates a runtime mismatch and the historical match from Argo and the report", async () => {
  const previous = {
    cluster: "lab", namespace: "runtime", deployment: "sleeper", container: "app",
    expected_digest: digest, declared_image: "example.test/app@" + digest,
    result: "confirmed", reason: "all_running_match", checked_at: "2026-12-02T10:05:00Z",
    running: 1, desired: 1, active: 1, terminating: 0, replicas: [{ pod: "pod-a", image_id: "example.test/app@" + digest }],
  };
  const latest = { ...previous, checked_at: "2026-12-02T11:00:00Z", result: "mismatch", reason: "different_manifest",
    replicas: [{pod: "pod-b", image_id: "example.test/app@sha256:" + "b".repeat(64)}] };
  const run = runJson({ runtime_checks: [latest, previous] });
  stubFetch({ [runRoute]: () => run, [eventsRoute]: () => page([finishEventJson()]) });
  mountDetail();
  await settle();
  const runtime = section("runtime");
  expect(textOf(runtime)).toMatch(/Latest runtime check.*Mismatch.*Earlier runtime confirmation.*Confirmed/);
  expect(textOf(runtime)).toContain("lab / runtime / sleeper / app");
  expect([...runtime.querySelectorAll("time")].map(t => t.dateTime)).toEqual([latest.checked_at, previous.checked_at]);
  expect(textOf(section("reported"))).toContain("Succeeded");
  expect(textOf(section("verified"))).not.toContain("Nothing.");
});

it.each([
  ["mixed_digests", "Mixed runtime digests. The sampled replicas reported different image digests."],
  ["replicas_transitioning", "Deployment replicas transitioning"],
])("explains stored rollout results using %s", async (reason, explanation) => {
  const check = {
    cluster: "lab", namespace: "runtime", deployment: "sleeper", container: "app",
    expected_digest: digest, declared_image: "example.test/app@" + digest,
    result: "rollout", reason, checked_at: "2026-12-02T10:05:00Z",
    running: 2, desired: reason === "mixed_digests" ? 2 : 3, active: 2, terminating: 0,
    replicas: [
      { pod: "pod-a", image_id: "example.test/app@" + digest },
      { pod: "pod-b", image_id: "example.test/app@" + (reason === "mixed_digests" ? "sha256:" + "b".repeat(64) : digest) },
    ],
  };
  const run = runJson({ runtime_checks: [check] });
  stubFetch({ [runRoute]: () => run, [eventsRoute]: () => page([finishEventJson()]) });
  mountDetail();
  await settle();
  const text = textOf(section("runtime"));
  expect(text).toContain(explanation);
  if (reason === "mixed_digests") expect(text).not.toMatch(/rollout|transition/i);
});

describe("verification baseline", () => {
  const baseline = {
    observation_id: "obs_example", selected_at: "2026-12-02T09:00:00Z",
    application: "argo/default/sleeper", workload: "lab/ns/sleeper/app", newer_report: false,
    argo: { result: "unchecked" }, kubernetes: { result: "unchecked" },
  };
  async function show(selection: object) {
    const run = runJson({ baseline: selection });
    stubFetch({ [runRoute]: () => run, [eventsRoute]: () => page([finishEventJson()]) });
    mountDetail();
    await settle();
    return section("baseline");
  }
  it("shows a new selection as unchecked separately from the report", async () => {
    const panel = await show(baseline);
    expect(textOf(panel)).toContain("This deployment");
    expect(textOf(panel)).toContain("Status not reported");
    expect(textOf(panel).match(/Unchecked/g)).toHaveLength(2);
    expect(textOf(section("reported"))).toContain("Succeeded");
  });
  it("links the prior selection and distinguishes unavailable, mismatch and confirmation times", async () => {
    const argo = { result: "unavailable", checked_at: "2026-12-02T12:01:00Z", confirmed_at: "2026-12-02T09:01:00Z" };
    const kubernetes = { result: "mismatch", checked_at: "2026-12-02T12:02:00Z", confirmed_at: "2026-12-02T09:02:00Z" };
    const panel = await show({ ...baseline, destination_status: "eligible", observation_id: "obs_first", newer_report: true, argo, kubernetes });
    expect(panel.querySelector("a")?.getAttribute("href")).toBe("#/deployments/obs_first");
    expect(textOf(panel)).toContain("Eligible");
    expect(panel.querySelector(".baseline-invalid")).toBeNull();
    expect(textOf(panel)).toMatch(/newer report.*Argo CD revision.*Unavailable.*Kubernetes runtime.*Mismatch/);
    expect([...panel.querySelectorAll("time")].map(t => t.dateTime)).toEqual([
      baseline.selected_at, argo.checked_at, argo.confirmed_at, kubernetes.checked_at, kubernetes.confirmed_at,
    ]);
  });
  it.each([
    ["disabled", "The destination binding is disabled."],
    ["revision_changed", "The destination binding changed."],
    ["unavailable", "The destination binding is unavailable."],
  ])("shows %s above historical results without changing confirmations", async (status, reason) => {
    const a = "2026-12-02T10:05:00Z";
    const k = "2026-12-02T10:06:00Z";
    const panel = await show({ ...baseline, destination_status: status, newer_report: true,
      argo: { result: "confirmed", checked_at: a, confirmed_at: a },
      kubernetes: { result: "confirmed", checked_at: k, confirmed_at: k },
    });
    expect(textOf(panel)).toContain("Baseline needs review. " + reason);
    expect(textOf(panel)).toMatch(/Baseline needs review.*newer report.*Argo CD revision.*Historical resultConfirmed.*Kubernetes runtime.*Historical resultConfirmed/);
    expect(textOf(panel)).not.toContain("Latest result");
    expect([...panel.querySelectorAll("time")].map(t => t.dateTime)).toEqual([baseline.selected_at, a, a, k, k]);
  });
});

it("keeps a matched failed pipeline separate from the report after an ambiguous read", async () => {
  const check = { provider: "https://ci.test", repository: "org/repo", repository_id: 7, number: "8",
    expected_commit: "a".repeat(40), commit: "a".repeat(40), rerun_count: 0,
    status: "failure", result: "confirmed", reason: "matched", checked_at: "2026-12-02T10:02:00Z" };
  const run = runJson({ woodpecker_checks: [
    { ...check, status: "", result: "ambiguous", reason: "restart", rerun_count: 1, checked_at: "2026-12-02T10:03:00Z" }, check,
  ] });
  run.identity.source.system = "woodpecker";
  stubFetch({ [runRoute]: () => run, [eventsRoute]: () => page([finishEventJson()]) });
  mountDetail();
  await settle();
  expect(textOf(section("woodpecker"))).toMatch(/Latest check.*Ambiguous.*Unverified.*Earlier confirmation.*Run matched.*Pipeline failed/);
  expect(textOf(section("reported"))).not.toContain("Pipeline failed");
});
