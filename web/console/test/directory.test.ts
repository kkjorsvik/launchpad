import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { parseServices } from "../src/api/contract";
import { Directory, loadDirectory } from "../src/api/directory";
import { environments, projects, services, teams } from "./fixtures";
import { apiError, resetDom, stubFetch } from "./helpers";

beforeEach(resetDom);
afterEach(resetDom);

describe("directory name resolution", () => {
  const known = parseServices(services);

  it("admin: loads environments, teams and projects", async () => {
    const calls = stubFetch({ "GET /v1/environments": () => environments, "GET /v1/teams": () => teams, "GET /v1/projects": () => projects });
    const directory = await loadDirectory("admin", known);
    expect(directory.environmentName("env_dev")).toBe("Development");
    expect(directory.teamName("team_a")).toBe("Platform");
    expect(directory.projectName("proj_a")).toBe("Storefront");
    expect(directory.projectNamesAvailable).toBe(true);
    expect(calls).toHaveLength(3);
  });

  it("member: never requests administrator-only lists, and keeps IDs where names are unavailable", async () => {
    const calls = stubFetch({ "GET /v1/teams": () => teams });
    const directory = await loadDirectory("member", known);
    expect(calls.map((call) => call.url.pathname)).toEqual(["/v1/teams"]);
    expect(directory.environmentNamesAvailable).toBe(false);
    expect(directory.projectNamesAvailable).toBe(false);
    expect(directory.teamName("team_a")).toBe("Platform");
    expect(directory.teamName("team_other")).toBe("team_other");
    expect(directory.hasTeamName("team_other")).toBe(false);
    expect(directory.environmentName("env_dev")).toBe("env_dev");
    expect(directory.projectName("proj_a")).toBe("proj_a");
  });

  it("a failed name lookup degrades to IDs instead of failing the page", async () => {
    stubFetch({ "GET /v1/environments": () => apiError(500, "internal_error"), "GET /v1/teams": () => apiError(503, "unavailable"), "GET /v1/projects": () => apiError(403, "access_denied") });
    const directory = await loadDirectory("admin", known);
    expect(directory.teamName("team_a")).toBe("team_a");
    expect(directory.environmentNamesAvailable).toBe(false);
    expect(directory.projectNamesAvailable).toBe(false);
    expect(directory.serviceName("svc_catalog")).toBe("Catalog API");
  });

  it("can be built without any optional names", () => {
    const directory = new Directory(known, null);
    expect(directory.teamName("team_a")).toBe("team_a");
    expect(directory.projectNamesAvailable).toBe(false);
  });
});
