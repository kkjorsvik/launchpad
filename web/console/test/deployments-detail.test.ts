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
