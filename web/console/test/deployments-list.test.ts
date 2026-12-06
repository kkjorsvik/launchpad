import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { parseEnvironmentMetadata, parseServices } from "../src/api/contract";
import { Directory } from "../src/api/directory";
import { renderDeploymentList, type ListContext } from "../src/pages/deployments/list";
import { environments, page, runJson, services } from "./fixtures";
import { apiError, resetDom, settle, stubFetch, type Recorded } from "./helpers";

let root: HTMLElement;
let navigate: ReturnType<typeof vi.fn<(hash: string) => void>>;

function context(role: "admin" | "member" = "admin"): ListContext {
  const directory = new Directory(parseServices(services), role === "admin" ? parseEnvironmentMetadata(environments) : null);
  return { directory, role, navigate };
}

function mountList(query = "", role: "admin" | "member" = "admin"): () => void {
  return renderDeploymentList(root, context(role), new URLSearchParams(query));
}

const listRoute = "GET /v1/deployment-observations";
const text = () => root.textContent ?? "";

beforeEach(() => {
  resetDom();
  root = document.createElement("div");
  document.body.append(root);
  navigate = vi.fn();
});
afterEach(resetDom);

describe("deployment list", () => {
  it("says up front that these deployments were observed, not executed or approved", async () => {
    stubFetch({ [listRoute]: () => page([]) });
    mountList();
    await settle();
    const banner = root.querySelector(".observed-banner")!;
    expect(banner.textContent).toContain("Observed, not executed");
    expect(banner.textContent).toContain("did not execute or approve");
    expect(banner.textContent).toContain("not independently verified");
  });

  it("shows a loading state, then the rows with names resolved", async () => {
    let release!: (value: unknown) => void;
    stubFetch({ [listRoute]: () => new Promise((resolve) => (release = resolve)) });
    mountList();
    expect(root.querySelector(".state-loading")?.textContent).toContain("Loading deployments");
    release(page([runJson(), runJson({ id: "obs_two", derived: { state: "failed", service_id: "svc_web", environment_id: "env_prod", flags: ["release_unmatched", "binding_missing", "late_report"] } })]));
    await settle();
    const rows = root.querySelectorAll("tbody tr");
    expect(rows).toHaveLength(2);
    const first = rows[0]!.textContent!;
    expect(first).toContain("Succeeded");
    expect(first).toContain("Catalog API");
    expect(first).toContain("Development");
    expect(first).toContain("image");
    expect(first).toContain("sha256:aaaaaaaa…aaaaaa");
    expect(first).toContain("aws-ecs");
    expect(first).toContain("github-actions");
    expect(first).toContain("Matches a registered release");
    expect(rows[0]!.querySelector("a")!.getAttribute("href")).toBe("#/deployments/obs_example");
    const second = rows[1]!.textContent!;
    expect(second).toContain("Failed");
    expect(second).toContain("Web frontend");
    expect(second).toContain("Production");
    expect(second).toContain("+1"); // three flags, two shown
    expect(root.textContent).toContain("2 deployments shown");
  });

  it("labels columns as reported claims and does not claim Launchpad deployed anything", async () => {
    stubFetch({ [listRoute]: () => page([runJson()]) });
    mountList();
    await settle();
    const headers = [...root.querySelectorAll("th")].map((th) => th.textContent);
    expect(headers).toContain("Reported outcome");
    expect(headers).toContain("Release (as reported)");
    expect(headers).toContain("Destination (as reported)");
    expect(text()).not.toMatch(/deployed by launchpad|launchpad deployed/i);
  });

  it("explains how to start reporting when nothing has been reported", async () => {
    stubFetch({ [listRoute]: () => page([]) });
    mountList();
    await settle();
    expect(text()).toContain("No deployments have been reported yet");
    expect(text()).toContain("deployment.observation.report");
  });

  it("distinguishes 'no results for these filters' from 'nothing reported'", async () => {
    stubFetch({ [listRoute]: () => page([]) });
    mountList("state=failed");
    await settle();
    expect(text()).toContain("No deployments match these filters");
    expect(text()).not.toContain("No deployments have been reported yet");
  });

  it("offers a retry after a server error and recovers", async () => {
    let attempts = 0;
    stubFetch({ [listRoute]: () => (++attempts === 1 ? apiError(500, "internal_error") : page([runJson()])) });
    mountList();
    await settle();
    expect(root.querySelector(".state-error")).not.toBeNull();
    expect(text()).not.toContain("internal_error\n");
    (root.querySelector(".state-error button") as HTMLButtonElement).click();
    await settle();
    expect(root.querySelectorAll("tbody tr")).toHaveLength(1);
  });

  it("shows an unauthorized state without a retry loop for 403", async () => {
    stubFetch({ [listRoute]: () => apiError(403, "access_denied") });
    mountList();
    await settle();
    expect(root.querySelector(".state-forbidden")).not.toBeNull();
    expect(text()).toContain("You don't have access to this");
    expect(root.querySelector(".state-error button")).toBeNull();
  });

  it("sends an expired session to sign in", async () => {
    stubFetch({ [listRoute]: () => apiError(401, "authentication_required") });
    mountList();
    await settle();
    expect(text()).toContain("Your session has ended");
    expect(root.querySelector('a[href^="/auth/login"]')).not.toBeNull();
  });

  it("reports a different-version server instead of rendering garbage", async () => {
    stubFetch({ [listRoute]: () => page([{ id: "obs_bad" }]) });
    mountList();
    await settle();
    expect(text()).toContain("Unexpected response from Launchpad");
    expect(root.querySelector("tbody")).toBeNull();
  });

  it("tells the user when the observation feature is not enabled", async () => {
    stubFetch({ [listRoute]: () => apiError(503, "deployment_observations_unavailable") });
    mountList();
    await settle();
    expect(text()).toContain("This feature is not available");
  });

  it("pages with the cursor, keeps the filters, and stops when the data ends", async () => {
    const calls = stubFetch({
      [listRoute]: (req: Recorded) => (req.url.searchParams.get("after") === "cursor-1" ? page([runJson({ id: "obs_next" })]) : page([runJson(), runJson({ id: "obs_b" })], "cursor-1")),
    });
    mountList("state=succeeded&service_id=svc_catalog");
    await settle();
    expect(root.querySelectorAll("tbody tr")).toHaveLength(2);
    (root.querySelector(".list-footer button") as HTMLButtonElement).click();
    await settle();
    expect(root.querySelectorAll("tbody tr")).toHaveLength(3);
    expect(root.querySelector(".list-footer button")).toBeNull();
    const second = calls[1]!.url.searchParams;
    expect(second.get("after")).toBe("cursor-1");
    expect(second.get("state")).toBe("succeeded");
    expect(second.get("service_id")).toBe("svc_catalog");
  });

  it("keeps loaded rows and offers another try when loading more fails", async () => {
    stubFetch({ [listRoute]: (req: Recorded) => (req.url.searchParams.has("after") ? apiError(500, "internal_error") : page([runJson()], "c")) });
    mountList();
    await settle();
    (root.querySelector(".list-footer button") as HTMLButtonElement).click();
    await settle();
    expect(root.querySelectorAll("tbody tr")).toHaveLength(1);
    expect(root.querySelector(".inline-error")).not.toBeNull();
    expect((root.querySelector(".list-footer button") as HTMLButtonElement).disabled).toBe(false);
  });

  it("sends only supported, non-empty filters to the API", async () => {
    const calls = stubFetch({ [listRoute]: () => page([]) });
    mountList("state=failed&kind=rollback&stale=true&bogus=1&service_id=&since=2026-12-02T10:00:00Z");
    await settle();
    const params = calls[0]!.url.searchParams;
    expect(Object.fromEntries(params)).toEqual({ state: "failed", kind: "rollback", stale: "true", since: "2026-12-02T10:00:00Z" });
  });

  it("turns the filter form into a shareable address", async () => {
    stubFetch({ [listRoute]: () => page([]) });
    mountList();
    await settle();
    (root.querySelector('select[name="state"]') as HTMLSelectElement).value = "failed";
    (root.querySelector('select[name="service_id"]') as HTMLSelectElement).value = "svc_web";
    (root.querySelector('input[name="source_system"]') as HTMLInputElement).value = " github-actions ";
    root.querySelector("form")!.dispatchEvent(new Event("submit", { cancelable: true }));
    expect(navigate).toHaveBeenCalledOnce();
    const hash = navigate.mock.calls[0]![0];
    expect(hash).toMatch(/^#\/deployments\?/);
    const params = new URLSearchParams(hash.split("?")[1]);
    expect(Object.fromEntries(params)).toEqual({ service_id: "svc_web", state: "failed", source_system: "github-actions" });
  });

  it("clears filters by navigating to the bare list", async () => {
    stubFetch({ [listRoute]: () => page([]) });
    mountList("state=failed");
    await settle();
    ([...root.querySelectorAll("button")].find((b) => b.textContent === "Clear") as HTMLButtonElement).click();
    expect(navigate).toHaveBeenCalledWith("#/deployments");
  });

  it("preselects the filters from the address", async () => {
    stubFetch({ [listRoute]: () => page([]) });
    mountList("state=failed&kind=rollback");
    await settle();
    expect((root.querySelector('select[name="state"]') as HTMLSelectElement).value).toBe("failed");
    expect((root.querySelector('select[name="kind"]') as HTMLSelectElement).value).toBe("rollback");
  });

  it("keeps IDs and says so when environment names are not available", async () => {
    stubFetch({ [listRoute]: () => page([runJson()]) });
    mountList("", "member");
    await settle();
    const environmentCell = root.querySelectorAll("tbody td")[2]!;
    expect(environmentCell.textContent).toBe("env_dev");
    expect(environmentCell.querySelector("span")!.getAttribute("title")).toContain("Not in the environments you can see");
    expect(root.querySelector(".field-hint")?.textContent).toContain("could not be loaded");
    const options = [...(root.querySelector('select[name="environment_id"]') as HTMLSelectElement).options].map((o) => o.value);
    expect(options).toEqual(["", "env_dev", "env_prod"]);
  });

  it("renders reporter-controlled text as text only", async () => {
    const hostile = '<img src=x onerror="window.pwned=1">';
    stubFetch({
      [listRoute]: () =>
        page([
          runJson({
            identity: { source: { system: hostile } },
            reported: { run: { id: hostile }, release: { artifacts: [{ name: hostile, type: "oci-image", digest: "sha256:" + "c".repeat(64) }] }, destination: { type: hostile, locator: { cluster: hostile } } },
          }),
        ]),
    });
    mountList();
    await settle();
    expect(root.querySelectorAll("img")).toHaveLength(0);
    expect(text()).toContain(hostile);
    expect((window as any).pwned).toBeUndefined();
  });

  it("marks a stale in-progress run as unknown rather than failed", async () => {
    stubFetch({ [listRoute]: () => page([runJson({ derived: { state: "in_progress", stale: true }, reported: { terminal: undefined, finished_at: null } })]) });
    mountList();
    await settle();
    const pills = root.querySelector("tbody .state-pills")!;
    expect(pills.textContent).toContain("In progress");
    expect(pills.textContent).toContain("Stale");
    expect(pills.textContent).not.toContain("Failed");
    expect(pills.querySelector(".state-stale")!.getAttribute("title")).toContain("not a failure");
  });

  it("tags rollbacks", async () => {
    stubFetch({ [listRoute]: () => page([runJson({ reported: { kind: "rollback" } })]) });
    mountList();
    await settle();
    expect(root.querySelector(".kind-tag")?.textContent).toBe("rollback");
  });

  it("stops updating and cancels requests when the view is left", async () => {
    let release!: (value: unknown) => void;
    stubFetch({ [listRoute]: () => new Promise((resolve) => (release = resolve)) });
    const dispose = mountList();
    dispose();
    release(page([runJson()]));
    await settle();
    expect(root.querySelector("tbody")).toBeNull();
  });
});

describe("deployment list links into the catalog", () => {
  it("links the service name to its page", async () => {
    stubFetch({ [listRoute]: () => page([runJson()]) });
    mountList();
    await settle();
    const link = root.querySelector<HTMLAnchorElement>("tbody td a[href^='#/services/']")!;
    expect(link.getAttribute("href")).toBe("#/services/svc_catalog");
    expect(link.textContent).toBe("Catalog API");
  });

  it("shows a service it cannot resolve as plain text, not a dead link", async () => {
    stubFetch({ [listRoute]: () => page([runJson({ derived: { service_id: "svc_unknown" } })]) });
    mountList();
    await settle();
    expect(root.querySelector("tbody td a[href^='#/services/']")).toBeNull();
    expect(text()).toContain("svc_unknown");
  });

  it("queries by release and says so, keeps the filter when other filters change, and can remove it", async () => {
    const calls = stubFetch({ [listRoute]: () => page([runJson()]) });
    mountList("service_id=svc_catalog&release_id=rel_example");
    await settle();
    expect(calls[0]!.url.searchParams.get("release_id")).toBe("rel_example");
    const note = root.querySelector(".filter-note")!;
    expect(note.textContent).toContain("matched to registered release");
    expect(note.querySelector('a[href="#/services/svc_catalog/releases/rel_example"]')).not.toBeNull();
    expect(note.querySelector('a[href="#/deployments?service_id=svc_catalog"]')!.textContent).toBe("Remove this filter");
    root.querySelector("form")!.dispatchEvent(new Event("submit", { cancelable: true }));
    expect(navigate).toHaveBeenCalledWith(expect.stringContaining("release_id=rel_example"));
  });
});
