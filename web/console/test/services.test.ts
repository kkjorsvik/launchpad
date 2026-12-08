import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { parseEnvironmentMetadata, parseProjects, parseServices, parseTeams } from "../src/api/contract";
import { Directory } from "../src/api/directory";
import { parseHash } from "../src/lib/router";
import { renderServices, type ServicesContext } from "../src/pages/services";
import { environments, ociArtifactJson, page, projects, releaseJson, runJson, services, staticArtifactJson, teams } from "./fixtures";
import { apiError, resetDom, settle, stubFetch, type Recorded } from "./helpers";

let root: HTMLElement;
let navigate: ReturnType<typeof vi.fn<(hash: string) => void>>;
let dispose: () => void = () => undefined;

const openAdminPanel = vi.fn<(panel: "releases" | "repositories", service: { id: string; name: string }) => void>();

function context(role: "admin" | "member" = "admin", memberTeams = true): ServicesContext {
  const directory =
    role === "admin"
      ? new Directory(parseServices(services), parseEnvironmentMetadata(environments), { teams: parseTeams(teams), projects: parseProjects(projects) })
      : new Directory(parseServices(services), null, { teams: memberTeams ? parseTeams(teams) : [], projects: null });
  return { directory, role, navigate, refreshDirectory: async () => undefined, ...(role === "admin" ? { openAdminPanel } : {}) };
}

function open(hash: string, role: "admin" | "member" = "admin", memberTeams = true): void {
  dispose = renderServices(root, context(role, memberTeams), parseHash(hash));
}

const text = () => root.textContent ?? "";
const servicesRoute = "GET /v1/services";
const releasesRoute = "GET /v1/services/svc_catalog/releases";
const observationsRoute = "GET /v1/deployment-observations";
const serviceRoute = "GET /v1/services/svc_catalog";
const releaseRoute = "GET /v1/services/svc_catalog/releases/rel_example";
const api = { [servicesRoute]: () => services };
/** The paginated release history shape: `items` plus an opaque `next_after` cursor. */
const paged = (items: unknown[], next: string | null = null) => ({ items, next_after: next });

beforeEach(() => {
  resetDom();
  root = document.createElement("div");
  document.body.append(root);
  navigate = vi.fn();
});
afterEach(() => {
  dispose();
  dispose = () => undefined;
  resetDom();
});

describe("service catalog list", () => {
  it("lists services with ownership and links to each service", async () => {
    stubFetch(api);
    open("#/services");
    await settle();
    const rows = [...root.querySelectorAll("tbody tr.service-row")];
    expect(rows.map((row) => row.querySelector("a")!.textContent)).toEqual(["Catalog API", "Web frontend"]);
    expect(rows[0]!.querySelector("a")!.getAttribute("href")).toBe("#/services/svc_catalog");
    expect(rows[0]!.textContent).toContain("catalog");
    expect(rows[0]!.textContent).toContain("Platform");
    expect(rows[0]!.textContent).toContain("Development, Production");
    expect(text()).toContain("2 services");
  });

  it("shows counts instead of environment names to members, and says why", async () => {
    stubFetch(api);
    open("#/services", "member");
    await settle();
    const first = root.querySelector("tbody tr")!;
    expect(first.textContent).toContain("2 environments");
    expect(first.textContent).not.toContain("Development");
    expect(text()).toContain("visible to administrators");
  });

  it("falls back to the team ID, never a guess, when the team name is not available", async () => {
    stubFetch(api);
    open("#/services", "member", false);
    await settle();
    const cell = root.querySelector("tbody tr td span[title]")!;
    expect(cell.textContent).toBe("team_a");
    expect(cell.getAttribute("title")).toContain("teams you belong to");
  });

  it("filters as you type, announces the count, and keeps the search in the address", async () => {
    stubFetch(api);
    open("#/services");
    await settle();
    const input = root.querySelector<HTMLInputElement>("#services-page-search")!;
    input.value = "web";
    input.dispatchEvent(new Event("input"));
    expect([...root.querySelectorAll("tbody tr.service-row")].map((row) => row.getAttribute("data-service-id"))).toEqual(["svc_web"]);
    expect(root.querySelector(".list-count")!.textContent).toBe("1 of 2 services");
    expect(window.location.hash).toBe("#/services?q=web");
    input.value = "zzz";
    input.dispatchEvent(new Event("input"));
    expect(text()).toContain("No services match this search.");
    input.value = "";
    input.dispatchEvent(new Event("input"));
    expect(window.location.hash).toBe("#/services");
  });

  it("opens with a search from the address and can search by team name", async () => {
    stubFetch(api);
    open("#/services?q=platform");
    await settle();
    expect(root.querySelectorAll("tbody tr.service-row")).toHaveLength(2);
    expect(root.querySelector<HTMLInputElement>("#services-page-search")!.value).toBe("platform");
  });

  it("labels the search input and the table for assistive technology", async () => {
    stubFetch(api);
    open("#/services");
    await settle();
    expect(root.querySelector('label[for="services-page-search"]')!.textContent).toBe("Find a service");
    expect(root.querySelector("caption")!.textContent).toBe("Services you can view");
    expect([...root.querySelectorAll("thead th")].every((th) => th.getAttribute("scope") === "col")).toBe(true);
    expect(root.querySelector('[role="status"][aria-live="polite"]')).not.toBeNull();
  });

  it("shows an empty state that differs for administrators and members", async () => {
    stubFetch({ [servicesRoute]: () => [] });
    open("#/services", "admin");
    await settle();
    expect(text()).toContain("No services are registered yet");
    expect(root.querySelector('a[href="#/catalog"]')).not.toBeNull();
    dispose();
    open("#/services", "member");
    await settle();
    expect(text()).toContain("No services are visible to you");
    expect(root.querySelector('a[href="#/catalog"]')).toBeNull();
  });

  it("shows a loading state, then an error with a working retry", async () => {
    let fail = true;
    stubFetch({ [servicesRoute]: () => (fail ? apiError(500, "internal_error") : services) });
    open("#/services");
    expect(root.querySelector('[role="status"]')!.textContent).toContain("Loading services");
    await settle();
    expect(root.querySelector('[role="alert"]')).not.toBeNull();
    fail = false;
    root.querySelector<HTMLButtonElement>("button")!.click();
    await settle();
    expect(root.querySelectorAll("tbody tr.service-row")).toHaveLength(2);
  });

  it("shows an unauthorized state, without a retry, on 403", async () => {
    stubFetch({ [servicesRoute]: () => apiError(403, "access_denied") });
    open("#/services");
    await settle();
    expect(root.querySelector(".state-forbidden")).not.toBeNull();
    expect(root.querySelector("button")).toBeNull();
  });

  it("offers sign-in when the session is gone", async () => {
    stubFetch({ [servicesRoute]: () => apiError(401, "authentication_required") });
    open("#/services");
    await settle();
    expect(root.querySelector('a[href^="/auth/login"]')).not.toBeNull();
  });

  it("renders service names as text, never markup", async () => {
    stubFetch({ [servicesRoute]: () => [{ ...services[0], name: "<img src=x onerror=alert(1)>" }] });
    open("#/services");
    await settle();
    expect(root.querySelector("img")).toBeNull();
    expect(text()).toContain("<img src=x onerror=alert(1)>");
  });
});

describe("service detail", () => {
  const routes = (extra: Record<string, (request: Recorded) => unknown> = {}) => ({
    ...api,
    [serviceRoute]: () => services[0],
    [releasesRoute]: () => paged([releaseJson(), releaseJson({ id: "rel_older", created_at: "2026-11-01T09:00:00Z", source_commit: "f".repeat(40) })]),
    [observationsRoute]: () => page([runJson()]),
    ...extra,
  });

  it("shows ownership, metadata, releases and reported deployments, each framed for what it is", async () => {
    const calls = stubFetch(routes());
    open("#/services/svc_catalog");
    await settle();
    expect(root.querySelector("h2")!.textContent).toBe("Catalog API");
    const details = root.querySelector('section[aria-labelledby="section-details"]')!.textContent!;
    expect(details).toContain("Platform");
    expect(details).toContain("team_a");
    expect(details).toContain("svc_catalog");
    expect(details).toContain("Not part of a project");
    expect(details).toContain("Development");
    const releases = root.querySelector('section[aria-labelledby="section-releases"]')!;
    expect(releases.textContent).toContain("Registered, not deployed.");
    expect(releases.textContent).toContain("does not build, upload, check or deploy anything");
    expect([...releases.querySelectorAll("tbody tr")].map((row) => row.querySelector("a")!.textContent)).toEqual(["rel_example", "rel_older"]);
    const deployments = root.querySelector('section[aria-labelledby="section-deployments"]')!;
    expect(deployments.textContent).toContain("Launchpad did not run or approve these deployments");
    expect(deployments.querySelectorAll("tbody tr")).toHaveLength(1);
    const observation = calls.find((call) => call.url.pathname === "/v1/deployment-observations")!;
    expect(observation.url.searchParams.get("service_id")).toBe("svc_catalog");
    expect(observation.url.searchParams.get("limit")).toBe("5");
  });

  it("shows releases in the order the server returns them and does not re-sort", async () => {
    stubFetch(routes({ [releasesRoute]: () => paged([releaseJson({ id: "rel_first", created_at: "2026-01-01T00:00:00Z" }), releaseJson({ id: "rel_second", created_at: "2026-06-01T00:00:00Z" })]) }));
    open("#/services/svc_catalog");
    await settle();
    expect([...root.querySelectorAll(".releases-table tbody tr")].map((row) => row.querySelector("a")!.textContent)).toEqual(["rel_first", "rel_second"]);
  });

  it("asks only for the one service and the first page of its releases, not for whole lists", async () => {
    const calls = stubFetch(routes());
    open("#/services/svc_catalog");
    await settle();
    const paths = calls.map((call) => `${call.method} ${call.url.pathname}`);
    expect(paths).toContain("GET /v1/services/svc_catalog");
    expect(paths).not.toContain("GET /v1/services");
    const history = calls.find((call) => call.url.pathname === "/v1/services/svc_catalog/releases")!;
    expect(history.url.searchParams.get("limit")).toBe("25");
    expect(history.url.searchParams.has("after")).toBe(false);
  });

  it("links each release, each environment and the full deployment list", async () => {
    stubFetch(routes());
    open("#/services/svc_catalog");
    await settle();
    expect(root.querySelector('a[href="#/services/svc_catalog/releases/rel_example"]')).not.toBeNull();
    expect(root.querySelector('a[href="#/deployments?service_id=svc_catalog&environment_id=env_dev"]')).not.toBeNull();
    expect(root.querySelector('a[href^="#/deployments/obs_example"]')).not.toBeNull();
    expect(root.querySelector('a[href="#/deployments?service_id=svc_catalog"]')!.textContent).toContain("Deployments");
  });

  it("follows the server's cursor for more history, and only while there is one", async () => {
    const pageOne = Array.from({ length: 25 }, (_, i) => releaseJson({ id: `rel_a${String(i).padStart(2, "0")}` }));
    const pageTwo = Array.from({ length: 3 }, (_, i) => releaseJson({ id: `rel_b${i}` }));
    const calls = stubFetch(routes({ [releasesRoute]: (request) => (request.url.searchParams.get("after") === "rel_a24" ? paged(pageTwo) : paged(pageOne, "rel_a24")) }));
    open("#/services/svc_catalog");
    await settle();
    expect(root.querySelectorAll(".releases-table tbody tr")).toHaveLength(25);
    expect(text()).toContain("25 releases shown, newest first");
    [...root.querySelectorAll("button")].find((b) => b.textContent === "Show more")!.click();
    await settle();
    expect(root.querySelectorAll(".releases-table tbody tr")).toHaveLength(28);
    expect(text()).toContain("That is all of them");
    expect([...root.querySelectorAll("button")].some((b) => b.textContent === "Show more")).toBe(false);
    const requests = calls.filter((call) => call.url.pathname === "/v1/services/svc_catalog/releases");
    expect(requests.map((call) => call.url.searchParams.get("after"))).toEqual([null, "rel_a24"]);
    expect(requests.every((call) => call.url.searchParams.get("limit") === "25")).toBe(true);
  });

  it("retries a failed continuation without losing the releases already shown", async () => {
    let fail = true;
    stubFetch(routes({ [releasesRoute]: (request) => (request.url.searchParams.has("after") ? (fail ? apiError(500, "internal_error") : paged([releaseJson({ id: "rel_next" })])) : paged([releaseJson()], "rel_example")) }));
    open("#/services/svc_catalog");
    await settle();
    [...root.querySelectorAll("button")].find((b) => b.textContent === "Show more")!.click();
    await settle();
    expect(root.querySelectorAll(".releases-table tbody tr")).toHaveLength(1);
    expect(root.querySelector(".release-history [role=alert]")).not.toBeNull();
    fail = false;
    [...root.querySelectorAll<HTMLButtonElement>(".release-history button")].find((b) => b.textContent === "Try again")!.click();
    await settle();
    expect(root.querySelectorAll(".releases-table tbody tr")).toHaveLength(2);
  });

  it("starts again from the first page when the service changes", async () => {
    const calls = stubFetch(routes({ [releasesRoute]: () => paged([releaseJson()], "rel_example") }));
    open("#/services/svc_catalog");
    await settle();
    dispose();
    open("#/services/svc_catalog");
    await settle();
    const requests = calls.filter((call) => call.url.pathname === "/v1/services/svc_catalog/releases");
    expect(requests.map((call) => call.url.searchParams.get("after"))).toEqual([null, null]);
  });

  it("labels machine-registered releases as such and never as a deployer", async () => {
    stubFetch(routes({ [releasesRoute]: () => paged([releaseJson({ created_by: "", created_by_machine_id: "machine_ci", created_by_credential_id: "mcred_1" })]) }));
    open("#/services/svc_catalog");
    await settle();
    const row = root.querySelector(".releases-table tbody tr")!.textContent!;
    expect(row).toContain("Machine identity");
    expect(row).toContain("machine_ci");
    expect(row.toLowerCase()).not.toContain("deployed by");
  });

  it("keeps the rest of the page when releases cannot be read, and says why", async () => {
    stubFetch(routes({ [releasesRoute]: () => apiError(403, "access_denied") }));
    open("#/services/svc_catalog");
    await settle();
    expect(root.querySelector('section[aria-labelledby="section-releases"] .state-forbidden')).not.toBeNull();
    expect(root.querySelectorAll('section[aria-labelledby="section-deployments"] tbody tr')).toHaveLength(1);
    expect(root.querySelector("h2")!.textContent).toBe("Catalog API");
  });

  it("retries a failed section on its own", async () => {
    let fail = true;
    stubFetch(routes({ [releasesRoute]: () => (fail ? apiError(500, "internal_error") : paged([releaseJson()])) }));
    open("#/services/svc_catalog");
    await settle();
    const section = root.querySelector('section[aria-labelledby="section-releases"]')!;
    expect(section.querySelector('[role="alert"]')).not.toBeNull();
    fail = false;
    section.querySelector<HTMLButtonElement>("button")!.click();
    await settle();
    expect(section.querySelectorAll("tbody tr")).toHaveLength(1);
  });

  it("shows empty states for no releases and no reported deployments", async () => {
    stubFetch(routes({ [releasesRoute]: () => paged([]), [observationsRoute]: () => page([]) }));
    open("#/services/svc_catalog");
    await settle();
    expect(text()).toContain("No releases registered for this service");
    expect(text()).toContain("No deployments have been reported for this service");
  });

  it("does not claim a service exists when it is absent or not visible", async () => {
    stubFetch(routes());
    open("#/services/svc_hidden");
    await settle();
    expect(text()).toContain("Service not found");
    expect(text()).toContain("does not exist, or you do not have access");
    expect(root.querySelector('a[href="#/services"]')).not.toBeNull();
  });

  it("offers administrators, and only administrators, the record-a-release and repository panels", async () => {
    stubFetch(routes());
    open("#/services/svc_catalog", "admin");
    await settle();
    expect(root.querySelector(".admin-note")).not.toBeNull();
    // The v0.1 pointers to the Catalog and Delivery pages are gone: those pages were folded into this one.
    expect(root.querySelector(".admin-note a")).toBeNull();
    const buttons = [...root.querySelectorAll<HTMLButtonElement>(".detail-header button")];
    expect(buttons.map((b) => b.textContent)).toEqual(["Record a release", "Source repositories"]);
    buttons[0]!.click();
    buttons[1]!.click();
    expect(openAdminPanel.mock.calls.map(([panel, service]) => [panel, service.id])).toEqual([["releases", "svc_catalog"], ["repositories", "svc_catalog"]]);
    dispose();
    open("#/services/svc_catalog", "member");
    await settle();
    expect(root.querySelector(".admin-note")).toBeNull();
    expect([...root.querySelectorAll(".detail-header button")]).toHaveLength(0);
  });

  it("shows IDs and an explanation to members where names are not available to them", async () => {
    stubFetch(routes());
    open("#/services/svc_catalog", "member", false);
    await settle();
    const details = root.querySelector('section[aria-labelledby="section-details"]')!.textContent!;
    expect(details).toContain("Team names are shown for teams you belong to.");
    expect(details).toContain("env_dev");
    expect(details).toContain("Environment names could not be loaded");
  });

  it("shows the project name to administrators and an ID plus explanation otherwise", async () => {
    const withProject = [{ ...services[0], project_id: "proj_a" }];
    stubFetch(routes({ [serviceRoute]: () => withProject[0] }));
    open("#/services/svc_catalog", "admin");
    await settle();
    expect(text()).toContain("Storefront");
    dispose();
    open("#/services/svc_catalog", "member");
    await settle();
    expect(text()).toContain("proj_a");
    expect(text()).toContain("Project names are visible to administrators");
  });

  it("stops requesting when the page is left", async () => {
    const calls = stubFetch(routes());
    open("#/services/svc_catalog");
    dispose();
    await settle();
    expect(calls.filter((call) => call.url.pathname.endsWith("/releases"))).toHaveLength(0);
  });
});

describe("release detail", () => {
  const rel = "#/services/svc_catalog/releases/rel_example";
  const releaseRoutes = (release: Record<string, any> = releaseJson(), extra: Record<string, () => unknown> = {}) => ({
    ...api,
    [serviceRoute]: () => services[0],
    [releaseRoute]: () => release,
    [observationsRoute]: () => page([runJson()]),
    ...extra,
  });

  it("states that a release is registered, not deployed, and that artifacts were not checked", async () => {
    stubFetch(releaseRoutes());
    open(rel);
    await settle();
    const banner = root.querySelector(".registered-banner")!;
    expect(banner.textContent).toContain("Registered, not deployed.");
    expect(banner.textContent).toContain("did not build, upload, check or deploy anything");
    expect(banner.textContent).toContain("has not confirmed that these artifacts exist");
    expect(root.querySelector(".observed-banner")).toBeNull();
  });

  it("shows registration facts and who registered it", async () => {
    stubFetch(releaseRoutes());
    open(rel);
    await settle();
    expect(root.querySelector("h2")!.textContent).toBe("rel_example");
    const registration = root.querySelector('section[aria-labelledby="section-registration"]')!.textContent!;
    expect(registration).toContain("rel_example");
    expect(registration).toContain("Catalog API");
    expect(registration).toContain("User");
    expect(registration).toContain("usr_human");
    expect(registration).not.toContain("Credential");
    expect(root.querySelector('.detail-sub a[href="#/services/svc_catalog"]')).not.toBeNull();
    expect(root.querySelector('a.back-link[href="#/services/svc_catalog"]')).not.toBeNull();
  });

  it("shows the machine and credential that registered it", async () => {
    stubFetch(releaseRoutes(releaseJson({ created_by: "", created_by_machine_id: "machine_ci", created_by_credential_id: "mcred_1" })));
    open(rel);
    await settle();
    const registration = root.querySelector('section[aria-labelledby="section-registration"]')!.textContent!;
    expect(registration).toContain("Machine identity");
    expect(registration).toContain("machine_ci");
    expect(registration).toContain("mcred_1");
    expect(registration).not.toContain("User ");
  });

  it("describes an OCI image artifact by its recorded identity and assembles a pinned reference", async () => {
    stubFetch(releaseRoutes());
    open(rel);
    await settle();
    const card = root.querySelector('[data-artifact-type="oci-image"]')!;
    expect(card.querySelector(".artifact-type-tag")!.textContent).toBe("OCI image");
    expect(card.textContent).toContain("art_oci");
    expect(card.textContent).toContain("registry.example.com");
    expect(card.textContent).toContain("acme/catalog");
    expect(card.textContent).toContain("application/vnd.oci.image.manifest.v1+json");
    expect(card.textContent).toContain(`registry.example.com/acme/catalog@sha256:${"a".repeat(64)}`);
    // The full digest is copyable, not only the abbreviated one.
    expect(card.querySelector(`code[title="sha256:${"a".repeat(64)}"]`)).not.toBeNull();
  });

  it("describes a static bundle by bucket, key and object version", async () => {
    stubFetch(releaseRoutes(releaseJson({ image_digest: "", artifacts: [staticArtifactJson()] })));
    open(rel);
    await settle();
    const card = root.querySelector('[data-artifact-type="static-bundle"]')!;
    expect(card.querySelector(".artifact-type-tag")!.textContent).toBe("Static bundle");
    for (const label of ["Bucket", "Object key", "Object version"]) expect(card.textContent).toContain(label);
    expect(card.textContent).toContain("acme-artifacts");
    expect(card.textContent).toContain("site/1.2.3/site.zip");
    expect(card.textContent).toContain("3sL4kqtJlcpXroDTDmJ");
    expect(card.textContent).toContain("application/zip");
    expect(card.textContent).not.toContain("Pinned reference");
  });

  it("only assembles a pinned reference for OCI images, even if another type carries similar-looking fields", async () => {
    stubFetch(releaseRoutes(releaseJson({ image_digest: "", artifacts: [{ id: "art_x", name: "odd", type: "static-bundle", digest: `sha256:${"c".repeat(64)}`, media_type: "application/zip", locator: { registry: "registry.example.com", repository: "acme/odd" } }] })));
    open(rel);
    await settle();
    expect(root.querySelector(".artifact-card")!.textContent).not.toContain("Pinned reference");
  });

  it("shows every artifact of a multi-artifact release in registration order", async () => {
    stubFetch(releaseRoutes(releaseJson({ image_digest: "", artifacts: [ociArtifactJson(), staticArtifactJson()] })));
    open(rel);
    await settle();
    expect([...root.querySelectorAll(".artifact-card-title")].map((title) => title.textContent)).toEqual(["app", "site"]);
  });

  it("says plainly when a legacy artifact has no recorded media type or location, and does not invent one", async () => {
    stubFetch(releaseRoutes(releaseJson({ artifacts: [{ id: "art_legacy", name: "image", type: "oci-image", digest: `sha256:${"a".repeat(64)}`, media_type: "", locator: {} }] })));
    open(rel);
    await settle();
    const card = root.querySelector(".artifact-card")!;
    expect(card.textContent).toContain("Not recorded");
    expect(card.textContent).toContain("Launchpad does not guess one");
    expect(card.textContent).not.toContain("Pinned reference");
  });

  it("still renders an artifact type or locator field it does not know", async () => {
    stubFetch(releaseRoutes(releaseJson({ artifacts: [{ id: "art_x", name: "chart", type: "helm-chart", digest: `sha256:${"c".repeat(64)}`, media_type: "application/x-helm", locator: { repo: "oci://example/charts", extra_field: "kept" } }] })));
    open(rel);
    await settle();
    const card = root.querySelector(".artifact-card")!;
    expect(card.querySelector(".artifact-type-tag")!.textContent).toBe("helm-chart");
    expect(card.textContent).toContain("oci://example/charts");
    expect(card.textContent).toContain("Extra field");
    expect(card.textContent).toContain("kept");
  });

  it("renders artifact data as text and never makes a locator a link", async () => {
    stubFetch(releaseRoutes(releaseJson({ artifacts: [ociArtifactJson({ name: "<img src=x onerror=alert(1)>", locator: { registry: "javascript:alert(1)", repository: "a/b" } })] })));
    open(rel);
    await settle();
    expect(root.querySelector("img")).toBeNull();
    expect(root.querySelector('a[href^="javascript"]')).toBeNull();
    expect(root.querySelectorAll('a[href^="http"]')).toHaveLength(0);
    expect(text()).toContain("<img src=x onerror=alert(1)>");
  });

  it("distinguishes commits verified against source control from a claimed commit", async () => {
    const sha = "0123456789abcdef0123456789abcdef01234567";
    stubFetch(releaseRoutes(releaseJson({ source_commit: "", sources: [{ id: "relsrc_1", service_repository_id: "link_1", repository_id: "repo_1", repository_url: "https://github.com/acme/catalog", source_path: ".", commit: sha }] })));
    open(rel);
    await settle();
    let source = root.querySelector('section[aria-labelledby="section-source"]')!.textContent!;
    expect(source).toContain("checked against its linked repository");
    expect(source).toContain("https://github.com/acme/catalog");
    expect(source).not.toContain("claimed");
    dispose();
    stubFetch(releaseRoutes());
    open(rel);
    await settle();
    source = root.querySelector('section[aria-labelledby="section-source"]')!.textContent!;
    expect(source).toContain("did not verify it");
    expect(source).toContain("Commit (claimed)");
  });

  it("lists deployments Launchpad matched to this release, queried by release and service", async () => {
    const calls = stubFetch(releaseRoutes());
    open(rel);
    await settle();
    const request = calls.find((call: Recorded) => call.url.pathname === "/v1/deployment-observations")!;
    expect(request.url.searchParams.get("release_id")).toBe("rel_example");
    expect(request.url.searchParams.get("service_id")).toBe("svc_catalog");
    const section = root.querySelector('section[aria-labelledby="section-deployments"]')!;
    expect(section.textContent).toContain("Launchpad did not run or approve these deployments");
    expect(section.querySelectorAll("tbody tr")).toHaveLength(1);
    expect(section.querySelector('a[href="#/deployments?service_id=svc_catalog&release_id=rel_example"]')).not.toBeNull();
  });

  it("explains an empty deployment list without implying failure", async () => {
    stubFetch(releaseRoutes(releaseJson(), { [observationsRoute]: () => page([]) }));
    open(rel);
    await settle();
    expect(text()).toContain("No reported deployments are matched to this release");
  });

  it("does not hide the release when the deployment lookup fails", async () => {
    stubFetch(releaseRoutes(releaseJson(), { [observationsRoute]: () => apiError(500, "internal_error") }));
    open(rel);
    await settle();
    expect(root.querySelectorAll(".artifact-card")).toHaveLength(1);
    expect(root.querySelector('section[aria-labelledby="section-deployments"] [role="alert"]')).not.toBeNull();
  });

  it("reports an unknown release or service as not found, the same way as one the viewer may not see", async () => {
    stubFetch(releaseRoutes());
    open("#/services/svc_catalog/releases/rel_missing");
    await settle();
    expect(text()).toContain("Release not found");
    expect(text()).toContain("do not have access");
    dispose();
    open("#/services/svc_hidden/releases/rel_example");
    await settle();
    expect(text()).toContain("Release not found");
    expect(root.querySelector('a[href="#/services/svc_hidden"]')).not.toBeNull();
    dispose();
    stubFetch(releaseRoutes(releaseJson(), { [releaseRoute]: () => apiError(404, "not_found") }));
    open(rel);
    await settle();
    expect(text()).toContain("Release not found");
  });

  it("shows an unauthorized state when the release read is forbidden", async () => {
    stubFetch(releaseRoutes(releaseJson(), { [releaseRoute]: () => apiError(403, "access_denied") }));
    open(rel);
    await settle();
    expect(root.querySelector(".state-forbidden")).not.toBeNull();
  });

  it("does not retry through a broader route when the release is not found", async () => {
    const calls = stubFetch(releaseRoutes(releaseJson(), { [releaseRoute]: () => apiError(404, "not_found") }));
    open(rel);
    await settle();
    expect(calls.map((call) => call.url.pathname)).not.toContain("/v1/services/svc_catalog/releases");
    expect(calls.map((call) => call.url.pathname)).not.toContain("/v1/services");
  });

  it("shows a loading state first", async () => {
    stubFetch(releaseRoutes());
    open(rel);
    expect(root.querySelector('[role="status"]')!.textContent).toContain("Loading release");
    await settle();
  });

  it("uses a heading outline a screen reader can navigate", async () => {
    stubFetch(releaseRoutes());
    open(rel);
    await settle();
    expect([...root.querySelectorAll("h2, h3")].map((h) => h.tagName)).toContain("H2");
    for (const section of root.querySelectorAll("section.catalog-section")) {
      const labelledBy = section.getAttribute("aria-labelledby")!;
      expect(section.querySelector(`#${labelledBy}`)).not.toBeNull();
    }
  });

  it("reads exactly the service, the release and its matched deployments", async () => {
    const calls = stubFetch(releaseRoutes());
    open(rel);
    await settle();
    const requested = new Set(calls.map((call) => `${call.method} ${call.url.pathname}`));
    expect([...requested].sort()).toEqual(["GET /v1/deployment-observations", "GET /v1/services/svc_catalog", "GET /v1/services/svc_catalog/releases/rel_example"].sort());
  });
});
