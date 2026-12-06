import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { parseEnvironmentMetadata, parseServices } from "../src/api/contract";
import { Directory, loadDirectory } from "../src/api/directory";
import { environments, projects, services, teams } from "./fixtures";
import { apiError, resetDom, stubFetch } from "./helpers";

beforeEach(resetDom);
afterEach(resetDom);

describe("directory name resolution", () => {
  const known = parseServices(services);

  const labels = parseEnvironmentMetadata(environments);

  it("admin: takes environment names as given and loads teams and projects", async () => {
    const calls = stubFetch({ "GET /v1/teams": () => teams, "GET /v1/projects": () => projects });
    const directory = await loadDirectory("admin", known, labels);
    expect(directory.environmentName("env_dev")).toBe("Development");
    expect(directory.environmentNamesAvailable).toBe(true);
    expect(directory.teamName("team_a")).toBe("Platform");
    expect(directory.projectName("proj_a")).toBe("Storefront");
    expect(directory.projectNamesAvailable).toBe(true);
    // Environment names come from /v1/environment-metadata (loaded with the session), never from the admin-only list.
    expect(calls.map((call) => call.url.pathname).sort()).toEqual(["/v1/projects", "/v1/teams"]);
  });

  it("member: never requests administrator-only lists, and uses the environment names the server allows", async () => {
    const calls = stubFetch({ "GET /v1/teams": () => teams });
    const directory = await loadDirectory("member", known, [labels[0]!]);
    expect(calls.map((call) => call.url.pathname)).toEqual(["/v1/teams"]);
    expect(directory.environmentNamesAvailable).toBe(true);
    expect(directory.environmentName("env_dev")).toBe("Development");
    // An environment the server did not return keeps its ID: historical or not visible.
    expect(directory.environmentName("env_prod")).toBe("env_prod");
    expect(directory.hasEnvironmentName("env_prod")).toBe(false);
    expect(directory.projectNamesAvailable).toBe(false);
    expect(directory.teamName("team_a")).toBe("Platform");
    expect(directory.teamName("team_other")).toBe("team_other");
    expect(directory.hasTeamName("team_other")).toBe(false);
    expect(directory.projectName("proj_a")).toBe("proj_a");
  });

  it("without environment metadata every environment keeps its ID and the directory says names are unavailable", async () => {
    stubFetch({ "GET /v1/teams": () => teams });
    const directory = await loadDirectory("member", known, null);
    expect(directory.environmentNamesAvailable).toBe(false);
    expect(directory.environmentName("env_dev")).toBe("env_dev");
  });

  it("a failed name lookup degrades to IDs instead of failing the page", async () => {
    stubFetch({ "GET /v1/teams": () => apiError(503, "unavailable"), "GET /v1/projects": () => apiError(403, "access_denied") });
    const directory = await loadDirectory("admin", known, null);
    expect(directory.teamName("team_a")).toBe("team_a");
    expect(directory.projectNamesAvailable).toBe(false);
    expect(directory.serviceName("svc_catalog")).toBe("Catalog API");
  });

  it("can be built without any optional names", () => {
    const directory = new Directory(known, null);
    expect(directory.teamName("team_a")).toBe("team_a");
    expect(directory.projectNamesAvailable).toBe(false);
  });
});
