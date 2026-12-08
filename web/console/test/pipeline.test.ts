import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { parseEnvironmentMetadata, parseObservationRun, parsePipelineReference, parseServices } from "../src/api/contract";
import { Directory } from "../src/api/directory";
import { pipelineLink, pipelineParts, pipelineTitle } from "../src/lib/pipeline";
import { parseHash } from "../src/lib/router";
import { renderDeploymentDetail } from "../src/pages/deployments/detail";
import { renderDeploymentList } from "../src/pages/deployments/list";
import { renderOverview } from "../src/pages/overview";
import { renderServices } from "../src/pages/services";
import { activityJson, dashboardJson, digest, envSummaryJson, environments, eventJson, finishEventJson, page, runJson, serviceSummaryJson, services, summaryPage } from "./fixtures";
import { apiError, resetDom, settle, stubFetch, type Recorded } from "./helpers";

let root: HTMLElement;
const directory = () => new Directory(parseServices(services), parseEnvironmentMetadata(environments));
const woodpecker = { repository: "team/website", workflow: "release", number: "42", label: "Pipeline #42", url: "https://ci.example.test/repos/7/pipeline/42" };
const github = { repository: "team/website", workflow: "deploy", number: "17", label: "Run #17", url: "https://github.com/team/website/actions/runs/123456" };
const withReference = (reference: Record<string, unknown> | null, extra: Record<string, unknown> = {}, source = { system: "woodpecker", instance: "ci.example.test" }) =>
  runJson({ identity: { source }, reported: { run: { attempt: 2, ...(reference ? { reference } : {}) } }, ...extra });
const text = () => root.textContent ?? "";

beforeEach(() => {
  resetDom();
  root = document.createElement("div");
  document.body.append(root);
});
afterEach(resetDom);

describe("pipeline reference parsing", () => {
  it("reads the documented fields and treats anything else as no reference, never as an error", () => {
    expect(parsePipelineReference(woodpecker)).toEqual({ repository: "team/website", number: "42", workflow: "release", label: "Pipeline #42", url: woodpecker.url });
    expect(parsePipelineReference({ repository: "a/b", number: "1" })).toEqual({ repository: "a/b", number: "1", workflow: undefined, label: undefined, url: undefined });
    for (const bad of [undefined, null, "x", 3, [], {}, { repository: "a/b" }, { number: "1" }, { repository: 1, number: "1" }]) expect(parsePipelineReference(bad)).toBeUndefined();
    expect(parseObservationRun(runJson()).reported.run.reference).toBeUndefined();
    expect(parseObservationRun(withReference(woodpecker)).reported.run.reference?.number).toBe("42");
    expect(parseObservationRun(runJson({ reported: { run: { reference: "oops" } } })).id).toBe("obs_example");
  });

  it("names a pipeline by its label, or by repository and number, and lists workflow and attempt", () => {
    expect(pipelineTitle({ repository: "team/website", number: "42", workflow: undefined, label: "Pipeline #42", url: undefined })).toBe("Pipeline #42");
    expect(pipelineTitle({ repository: "team/website", number: "42", workflow: undefined, label: undefined, url: undefined })).toBe("team/website #42");
    expect(pipelineParts({ repository: "team/website", number: "42", workflow: "release", label: "Pipeline #42", url: undefined }, 2)).toEqual(["team/website", "workflow release", "attempt 2"]);
    expect(pipelineParts({ repository: "team/website", number: "42", workflow: undefined, label: undefined, url: undefined }, undefined)).toEqual([]);
  });
});

describe("only a safe address on the registered host becomes a link", () => {
  const ref = (url: string | undefined) => ({ repository: "a/b", number: "1", workflow: undefined, label: undefined, url });

  it("accepts a plain HTTPS address on the registered installation, whatever the case or an explicit 443", () => {
    expect(pipelineLink(ref(woodpecker.url), "ci.example.test")).toEqual({ link: { href: woodpecker.url, host: "ci.example.test" } });
    expect(pipelineLink(ref(github.url), "github.com")).toMatchObject({ link: { host: "github.com" } });
    expect(pipelineLink(ref(woodpecker.url), "CI.Example.Test")).toMatchObject({ link: { host: "ci.example.test" } });
    expect(pipelineLink(ref("https://ci.example.test:443/repos/7/pipeline/42"), "ci.example.test")).toMatchObject({ link: { host: "ci.example.test" } });
  });

  it("offers no link when there is none", () => expect(pipelineLink(ref(undefined), "ci.example.test")).toEqual({ link: null, reason: "none" }));

  it.each([
    ["http://ci.example.test/repos/7", "unsafe"],
    ["javascript:alert(1)", "unsafe"],
    ["data:text/html,<b>", "unsafe"],
    ["//ci.example.test/x", "unsafe"],
    ["https://user:pw@ci.example.test/x", "unsafe"],
    ["https://ci.example.test/x?token=1", "unsafe"],
    ["https://ci.example.test/x#frag", "unsafe"],
    ["https://ci.example.test:8443/x", "unsafe"],
    ["https://ci.example.test/x/", "unsafe"],
    ["https://ci.example.test/x//y", "unsafe"],
    ["https://ci.example.test/../x", "unsafe"],
    ["https://ci.example.test/a%2Fb", "unsafe"],
    ["https://ci.example.test/a b", "unsafe"],
    ["https://ci.example.test/a\\b", "unsafe"],
    [`https://ci.example.test/${"a".repeat(800)}`, "unsafe"],
    ["https://evil.example.test/repos/7/pipeline/42", "other_host"],
    ["https://ci.example.test.evil.test/x", "other_host"],
    ["https://sub.ci.example.test/x", "other_host"],
  ])("refuses %j", (url, reason) => expect(pipelineLink(ref(url), "ci.example.test")).toEqual({ link: null, reason }));
});

describe("deployment list", () => {
  const list = (items: Record<string, unknown>[]) => {
    const calls = stubFetch({ "GET /v1/deployment-observations": () => page(items) });
    const dispose = renderDeploymentList(root, { directory: directory(), role: "admin", navigate: vi.fn() }, new URLSearchParams());
    return { calls, dispose };
  };

  it("shows a Woodpecker pipeline: name, repository, workflow, attempt, the reporting system and an explicit link naming its host", async () => {
    const { calls } = list([withReference(woodpecker)]);
    await settle();
    const cell = root.querySelector(".pipeline-cell")!;
    expect(cell.querySelector(".pipeline-title")!.textContent).toBe("Pipeline #42");
    expect(cell.querySelector(".pipeline-parts")!.textContent).toBe("team/website · workflow release · attempt 2");
    expect(cell.querySelector(".pipeline-system")!.textContent).toBe("woodpecker");
    const link = cell.querySelector<HTMLAnchorElement>("a.pipeline-link")!;
    expect(link.textContent).toBe("Open on ci.example.test ↗");
    expect(link.getAttribute("href")).toBe(woodpecker.url);
    expect(link.getAttribute("target")).toBe("_blank");
    expect(link.getAttribute("rel")).toContain("noopener");
    expect(link.getAttribute("rel")).toContain("noreferrer");
    expect(link.getAttribute("aria-label")).toBe("Open Pipeline #42 on ci.example.test. This is an external site and opens in a new tab.");
    // The complete opaque run ID stays one hover away, and nothing is fetched from the pipeline's address.
    expect(cell.querySelector(".pipeline-title")!.getAttribute("title")).toContain("repo-example:987");
    expect(calls.every((c) => c.url.pathname.startsWith("/v1/"))).toBe(true);
  });

  it("shows a GitHub Actions pipeline the same way", async () => {
    list([withReference(github, {}, { system: "github-actions", instance: "github.com" })]);
    await settle();
    expect(root.querySelector(".pipeline-title")!.textContent).toBe("Run #17");
    expect(root.querySelector("a.pipeline-link")!.textContent).toBe("Open on github.com ↗");
  });

  it("falls back to repository and number when no label was sent, and shows metadata with no link when none was sent", async () => {
    list([withReference({ repository: "team/website", number: "9" })]);
    await settle();
    expect(root.querySelector(".pipeline-title")!.textContent).toBe("team/website #9");
    expect(root.querySelector("a.pipeline-link")).toBeNull();
  });

  it("keeps a historical observation exactly as before: the system and a short run ID", async () => {
    list([withReference(null)]);
    await settle();
    expect(root.querySelector(".pipeline-cell")).toBeNull();
    expect(root.querySelector(".obs-reporter")!.textContent).toContain("woodpecker");
    expect(root.querySelector(".obs-reporter code.run-id")!.getAttribute("title")).toBe("repo-example:987");
  });

  it("renders a hostile label as text, and never makes a link of an address on another host or a script", async () => {
    list([
      withReference({ ...woodpecker, label: "<img src=x onerror=alert(1)>" }),
      withReference({ ...woodpecker, url: "https://evil.example.test/x" }, { id: "obs_b" }),
      withReference({ ...woodpecker, url: "javascript:alert(1)" }, { id: "obs_c" }),
    ]);
    await settle();
    expect(root.querySelector("img")).toBeNull();
    expect(text()).toContain("<img src=x onerror=alert(1)>");
    expect(root.querySelectorAll("a.pipeline-link")).toHaveLength(1); // only the first, whose host matches
    expect([...root.querySelectorAll("a")].some((a) => /^javascript:/i.test(a.getAttribute("href") ?? ""))).toBe(false);
  });

  it("never navigates by itself: the link is only an anchor", async () => {
    list([withReference(woodpecker)]);
    await settle();
    expect(document.querySelectorAll("iframe, embed, object, link[rel=preload], img[src^=http]")).toHaveLength(0);
    expect(root.querySelector('meta[http-equiv="refresh"]')).toBeNull();
  });
});

describe("deployment detail", () => {
  const mount = (run: Record<string, unknown>) => {
    stubFetch({ "GET /v1/deployment-observations/obs_example": () => run, "GET /v1/deployment-observations/obs_example/events": () => page([eventJson(), finishEventJson()]) });
    return renderDeploymentDetail(root, { directory: directory(), role: "member" }, "obs_example");
  };
  const reported = () => root.querySelector<HTMLElement>('[data-evidence="reported"]')!;

  it("shows every reported field, the link with its host, the full opaque run ID, and that none of it is verified", async () => {
    mount(withReference(woodpecker));
    await settle();
    const t = reported().textContent!;
    for (const part of ["Pipeline", "Pipeline #42", "team/website", "release", "Run number", "42", "Attempt", "2"]) expect(t).toContain(part);
    expect(t).toContain("as the pipeline numbered it; not the run's identity");
    const link = reported().querySelector<HTMLAnchorElement>("a.pipeline-link-full")!;
    expect(link.textContent).toBe("ci.example.test/repos/7/pipeline/42");
    expect(link.getAttribute("rel")).toContain("noreferrer");
    expect(t).toContain("Opens ci.example.test, an external site, in a new tab, only if you choose to");
    expect(t).toContain("Launchpad has not fetched it, and does not know whether the run exists or what state it is in");
    expect(t).toContain("Run ID (opaque)");
    expect(reported().querySelector(".identifier code")!.getAttribute("title")).toBe("repo-example:987");
    expect(root.querySelector('[data-evidence="verified"]')!.textContent).toContain("Nothing");
  });

  it("explains a reference with no link, and one with a link it will not offer", async () => {
    mount(withReference({ repository: "team/website", number: "42" }));
    await settle();
    expect(reported().textContent).toContain("The pipeline reported no link");
    root.replaceChildren();
    mount(withReference({ ...woodpecker, url: "https://evil.example.test/x" }));
    await settle();
    expect(reported().querySelector("a.pipeline-link-full")).toBeNull();
    expect(reported().textContent).toContain("on a different host from the reporting system's registered installation");
    expect(reported().querySelector("code")!.textContent).toBeTruthy();
  });

  it("says plainly that an older report carries no pipeline reference, and still shows the run", async () => {
    mount(withReference(null));
    await settle();
    expect(reported().textContent).toContain("carries no pipeline reference");
    expect(reported().textContent).toContain("Run ID (opaque)");
    expect(reported().querySelector("a.pipeline-link-full")).toBeNull();
  });

  it("shows several attempts of one run as separate observations with their own attempt number", async () => {
    mount(withReference(woodpecker, { reported: { run: { attempt: 3, reference: woodpecker } } }));
    await settle();
    expect(reported().textContent).toContain("Attempt3");
  });
});

describe("dashboard activity and service environment cards", () => {
  const overview = (runs: Record<string, unknown>[] | "fail") => {
    const calls = stubFetch({
      "GET /v1/dashboard/summary": () => dashboardJson({ recent_activity: [activityJson({ id: "obs_example" }), activityJson({ id: "obs_old", state: "failed" })] }),
      "GET /v1/deployment-observations": () => (runs === "fail" ? apiError(500, "internal_error") : page(runs)),
    });
    const dispose = renderOverview(root, { directory: directory(), role: "admin" }, parseHash("#/overview"));
    return { calls, dispose };
  };

  it("adds the pipeline to a recent report from one bounded read of the same window, and leaves other rows alone", async () => {
    const { calls } = overview([withReference(woodpecker), runJson({ id: "obs_old" })]);
    await settle();
    const rows = [...root.querySelectorAll(".activity-item")];
    expect(rows[0]!.querySelector(".pipeline-note")!.textContent).toContain("Pipeline #42");
    expect(rows[0]!.querySelector("a.pipeline-link")!.getAttribute("href")).toBe(woodpecker.url);
    expect(rows[1]!.querySelector(".pipeline-note")).toBeNull();
    const read = calls.find((c) => c.url.pathname === "/v1/deployment-observations")!;
    expect(read.url.searchParams.get("until")).toBe("2026-12-08T10:00:00Z");
    expect(read.url.searchParams.get("limit")).toBe("10");
  });

  it("is unaffected when that read fails: the summary still shows", async () => {
    overview("fail");
    await settle();
    expect(root.querySelectorAll(".activity-item")).toHaveLength(2);
    expect(root.querySelector(".pipeline-note")).toBeNull();
    expect(root.querySelector('[role="alert"]')).toBeNull();
  });

  it("shows the pipeline on a service's environment card and in its deployment table", async () => {
    const run = withReference(woodpecker, { derived: { service_id: "svc_catalog", environment_id: "env_dev" } });
    const handlers: Record<string, (r: Recorded) => unknown> = {
      "GET /v1/services/svc_catalog": () => services[0],
      "GET /v1/services/svc_catalog/releases": () => ({ items: [], next_after: null }),
      "GET /v1/services/svc_catalog/destination-bindings": () => [],
      "GET /v1/services/svc_catalog/repositories": () => [],
      "GET /v1/service-summaries": () => summaryPage([serviceSummaryJson({ environments: [envSummaryJson({ latest_reported_deployment: activityJson({ id: "obs_example" }) })] })]),
      "GET /v1/deployment-observations/obs_example": () => run,
      "GET /v1/deployment-observations": () => page([run]),
    };
    stubFetch(handlers);
    const dispose = renderServices(root, { directory: directory(), role: "admin", navigate: vi.fn(), refreshDirectory: async () => undefined }, parseHash("#/services/svc_catalog"));
    await settle(20);
    expect(root.querySelector('section[aria-label="Environment Development"] .pipeline-title')!.textContent).toBe("Pipeline #42");
    expect(root.querySelector(".observations-table .pipeline-title")!.textContent).toBe("Pipeline #42");
    expect(digest.length).toBeGreaterThan(0);
    dispose();
  });
});

describe("service page: order, navigation and reporting setup", () => {
  const open = (role: "admin" | "member", caps?: Record<string, boolean>) => {
    const item = serviceSummaryJson({ environments: [envSummaryJson({ latest_reported_deployment: activityJson({ id: "obs_example" }) })], ...(caps ? { capabilities: caps } : {}) });
    stubFetch({
      "GET /v1/services/svc_catalog": () => services[0],
      "GET /v1/services/svc_catalog/releases": () => ({ items: [], next_after: null }),
      "GET /v1/services/svc_catalog/destination-bindings": () => [],
      "GET /v1/services/svc_catalog/repositories": () => [],
      "GET /v1/service-summaries": () => summaryPage([item]),
      "GET /v1/deployment-observations/obs_example": () => runJson(),
      "GET /v1/deployment-observations": () => page([runJson()]),
    });
    return renderServices(root, { directory: directory(), role, navigate: vi.fn(), refreshDirectory: async () => undefined }, parseHash("#/services/svc_catalog"));
  };

  it("lists what is deployed and its history before configuration", async () => {
    open("admin");
    await settle(20);
    const ids = [...root.querySelectorAll("section.catalog-section")].map((s) => s.getAttribute("aria-labelledby")!.replace("section-", ""));
    expect(ids).toEqual(["glance", "environments", "deployments", "releases", "repositories", "destinations", "details", "manage"]);
  });

  it("offers keyboard buttons that move to each section and put focus on its heading, without changing the address", async () => {
    open("admin");
    await settle(20);
    window.location.hash = "#/services/svc_catalog";
    const nav = root.querySelector('nav[aria-label="On this page"]')!;
    const labels = [...nav.querySelectorAll("button")].map((b) => b.textContent);
    expect(labels).toEqual(["At a glance", "Environments", "Deployments", "Releases", "Repositories", "Destinations", "Details", "Manage"]);
    [...nav.querySelectorAll("button")].find((b) => b.textContent === "Repositories")!.click();
    expect(document.activeElement!.id).toBe("section-repositories");
    expect(window.location.hash).toBe("#/services/svc_catalog");
    expect(nav.querySelector("a")).toBeNull();
  });

  it("points an account that manages destinations to the reporting setup and its checks, and others to nothing", async () => {
    open("admin");
    await settle(20);
    expect(root.querySelector('section[aria-label="Environment Development"] a[href="#/onboarding/svc_catalog?environment_id=env_dev"]')!.textContent).toBe("Reporting setup and checks");
  });

  it("offers no reporting setup link to an account without that capability", async () => {
    open("member", { rename: true, associate_environment: false, manage_repository_associations: true, manage_repository_provider_connection: false, register_release: true, manage_trusted_destinations: false });
    await settle(20);
    expect(root.querySelector('a[href^="#/onboarding"]')).toBeNull();
  });
});
