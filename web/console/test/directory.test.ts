import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { parseEnvironmentMetadata, parseServices } from "../src/api/contract";
import { Directory, loadDirectory, reloadDirectory } from "../src/api/directory";
import { environments, projects, services, teams } from "./fixtures";
import { apiError, resetDom, stubFetch } from "./helpers";

beforeEach(resetDom);
afterEach(resetDom);

describe("directory name resolution", () => {
  const known = parseServices(services);
  const labels = parseEnvironmentMetadata(environments);
  const catalog = { teams, projects };

  it("takes environment names as given and loads team and project names from the scoped catalog metadata", async () => {
    const calls = stubFetch({ "GET /v1/catalog-metadata": () => catalog });
    const directory = await loadDirectory(known, labels);
    expect(directory.environmentName("env_dev")).toBe("Development");
    expect(directory.environmentNamesAvailable).toBe(true);
    expect(directory.teamName("team_a")).toBe("Platform");
    expect(directory.projectName("proj_a")).toBe("Storefront");
    expect(directory.projectNamesAvailable).toBe(true);
    // Everyone uses the same scoped endpoint: no administrator-only list is read for display names.
    expect(calls.map((call) => call.url.pathname)).toEqual(["/v1/catalog-metadata"]);
  });

  it("an ID the server did not name stays an ID, and the directory says so", async () => {
    stubFetch({ "GET /v1/catalog-metadata": () => ({ teams, projects: [] }) });
    const directory = await loadDirectory(known, [labels[0]!]);
    expect(directory.environmentName("env_dev")).toBe("Development");
    expect(directory.environmentName("env_prod")).toBe("env_prod");
    expect(directory.hasEnvironmentName("env_prod")).toBe(false);
    expect(directory.teamName("team_other")).toBe("team_other");
    expect(directory.hasTeamName("team_other")).toBe(false);
    expect(directory.projectName("proj_a")).toBe("proj_a");
    expect(directory.hasProjectName("proj_a")).toBe(false);
    expect(directory.projectNamesAvailable).toBe(true);
  });

  it("without environment metadata every environment keeps its ID and the directory says names are unavailable", async () => {
    stubFetch({ "GET /v1/catalog-metadata": () => catalog });
    const directory = await loadDirectory(known, null);
    expect(directory.environmentNamesAvailable).toBe(false);
    expect(directory.environmentName("env_dev")).toBe("env_dev");
  });

  it("a failed name lookup degrades to IDs instead of failing the page", async () => {
    stubFetch({ "GET /v1/catalog-metadata": () => apiError(503, "catalog_read_unavailable") });
    const directory = await loadDirectory(known, null);
    expect(directory.teamName("team_a")).toBe("team_a");
    expect(directory.projectNamesAvailable).toBe(false);
    expect(directory.serviceName("svc_catalog")).toBe("Catalog API");
  });

  it("can be built without any optional names", () => {
    const directory = new Directory(known, null);
    expect(directory.teamName("team_a")).toBe("team_a");
    expect(directory.projectNamesAvailable).toBe(false);
  });

  it("updates in place, so pages holding it see an administrator's change", async () => {
    const directory = new Directory(known, labels, catalog);
    stubFetch({
      "GET /v1/services": () => [...services, { id: "svc_new", revision: 1, slug: "new", name: "Brand new", owning_team_id: "team_a", environment_ids: [], requestable_environment_ids: [] }],
      "GET /v1/environment-metadata": () => environments,
      "GET /v1/catalog-metadata": () => catalog,
    });
    expect(directory.service("svc_new")).toBeUndefined();
    await reloadDirectory(directory);
    expect(directory.serviceName("svc_new")).toBe("Brand new");
    expect(directory.teamName("team_a")).toBe("Platform");
  });
});
