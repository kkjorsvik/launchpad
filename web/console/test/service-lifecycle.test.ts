// Renaming a service and associating an environment, from the service page, through the
// lifecycle contract: every edit carries the revision it read, a stale revision is refused
// and never retried, and what is offered depends on the role without trusting it.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { parseEnvironmentMetadata, parseService, parseServices } from "../src/api/contract";
import { Directory } from "../src/api/directory";
import { bodies } from "../src/api/writes";
import { parseHash } from "../src/lib/router";
import { renderServices } from "../src/pages/services";
import { takeFlash } from "../src/ui/flash";
import { adminCapabilities, developerCapabilities, environments, page, releaseJson, serviceSummaryJson, services, summaryPage, viewerCapabilities } from "./fixtures";
import { apiError, jsonResponse, resetDom, settle, stubFetch, type Handler, type Recorded } from "./helpers";

type Rec = Record<string, any>;
let root: HTMLElement;
let dispose: () => void = () => undefined;
let refresh: ReturnType<typeof vi.fn<() => Promise<void>>>;
const navigate = vi.fn<(hash: string) => void>();

const web = { ...services[1] };
function context(role: "admin" | "member" = "admin", withEnvironments = true) {
  const directory = new Directory(parseServices([services[0], web]), withEnvironments ? parseEnvironmentMetadata(environments) : []);
  return { directory, role, navigate, refreshDirectory: refresh };
}

/** A service that keeps its revision, like the server: stale revision -> 409; identical -> 200 without a bump. */
function backend(initial: Rec = web, capabilities: Rec = adminCapabilities) {
  const state = { service: { ...initial }, fail: new Set<string>(), capabilities };
  const body = (request: Recorded): Rec => JSON.parse(request.body!);
  const routes: Record<string, Handler> = {
    "GET /v1/services/svc_web": () => state.service,
    // The capability projection is what decides which controls are offered, not the role.
    "GET /v1/service-summaries": () => summaryPage([serviceSummaryJson({ service: { id: "svc_web", name: state.service.name, slug: "web", owning_team_id: "team_a", project_id: null, revision: state.service.revision }, capabilities: state.capabilities })]),
    "GET /v1/services/svc_web/releases": () => ({ items: [releaseJson()], next_after: null }),
    "GET /v1/services/svc_web/destination-bindings": () => [],
    "GET /v1/deployment-observations": () => page([]),
    "PUT /v1/services/svc_web": (request) => {
      if (state.fail.has("PUT")) return apiError(403, "access_denied");
      if (body(request).expected_revision !== state.service.revision) return apiError(409, "conflict");
      if (body(request).name === state.service.name) return state.service;
      state.service = { ...state.service, name: body(request).name, revision: state.service.revision + 1 };
      return state.service;
    },
    "POST /v1/services/svc_web/environments": (request) => {
      if (state.fail.has("POST")) return apiError(403, "access_denied");
      if (body(request).expected_revision !== state.service.revision) return apiError(409, "conflict");
      if (state.service.environment_ids.includes(body(request).environment_id)) return state.service;
      state.service = { ...state.service, environment_ids: [...state.service.environment_ids, body(request).environment_id], revision: state.service.revision + 1 };
      return jsonResponse(200, state.service);
    },
  };
  return { state, routes };
}

const text = () => root.textContent ?? "";
const open = (role: "admin" | "member" = "admin", withEnvironments = true) => {
  dispose = renderServices(root, context(role, withEnvironments), parseHash("#/services/svc_web"));
};
const dialog = () => document.querySelector<HTMLElement>('[role="dialog"]');
const dialogButton = (label: string) => [...dialog()!.querySelectorAll("button")].find((b) => b.textContent === label)!;
const field = (name: string) => root.querySelector<HTMLInputElement | HTMLSelectElement>(`[name="${name}"]`)!;
const type = (name: string, value: string) => {
  const control = field(name);
  control.value = value;
  control.dispatchEvent(new Event("input", { bubbles: true }));
  control.dispatchEvent(new Event("change", { bubbles: true }));
};
const submitIn = async (selector: string) => {
  root.querySelector<HTMLFormElement>(`${selector} form`)!.dispatchEvent(new Event("submit", { cancelable: true }));
  await settle(12);
};
const writes = (calls: Recorded[]) => calls.filter((call) => call.method !== "GET");
const json = (call: Recorded) => JSON.parse(call.body!);

beforeEach(() => {
  resetDom();
  document.cookie = "launchpad_csrf=csrf-1; path=/";
  root = document.createElement("div");
  document.body.append(root);
  refresh = vi.fn(async () => undefined);
  navigate.mockReset();
  takeFlash();
});
afterEach(() => {
  dispose();
  dispose = () => undefined;
  resetDom();
  takeFlash();
  vi.unstubAllGlobals();
});

describe("the service revision", () => {
  it("is required by the contract, and must be a positive whole number", () => {
    const base = { id: "s", slug: "s", name: "S", owning_team_id: "t", environment_ids: [] };
    expect(parseService({ ...base, revision: 3 }).revision).toBe(3);
    for (const revision of [undefined, null, 0, -1, 1.5, "1"]) expect(() => parseService({ ...base, revision }), String(revision)).toThrow();
  });

  it("is sent as expected_revision by both lifecycle bodies", () => {
    expect(bodies.serviceRename(4, "New")).toEqual({ expected_revision: 4, name: "New" });
    expect(bodies.serviceEnvironment(4, "env_x")).toEqual({ expected_revision: 4, environment_id: "env_x" });
  });

  it("is shown on the service page, with what it covers", async () => {
    stubFetch(backend().routes);
    open();
    await settle(15);
    expect(text()).toContain("Revision 1");
    expect(text()).toContain("covers the name and the environments");
  });
});

describe("rename", () => {
  it("sends the revision it read and shows the saved state, refreshing what the console knows", async () => {
    const b = backend();
    const calls = stubFetch(b.routes);
    open();
    await settle(15);
    type("service_name", "Storefront");
    await submitIn(".manage-rename");
    expect(writes(calls)).toHaveLength(1);
    expect(writes(calls)[0]!.method).toBe("PUT");
    expect(json(writes(calls)[0]!)).toEqual({ expected_revision: 1, name: "Storefront" });
    expect(refresh).toHaveBeenCalledTimes(1);
    expect(root.querySelector("h2")!.textContent).toBe("Storefront");
    expect(text()).toContain("Renamed to “Storefront”. Its ID and slug are unchanged.");
    expect(text()).toContain("Revision 2");
  });

  it("explains that only the display name changes", async () => {
    stubFetch(backend().routes);
    open();
    await settle(15);
    expect(root.querySelector(".manage-rename")!.textContent).toContain("The slug, ID, owning team and project do not change");
  });

  it("refuses an empty or unchanged name before sending anything", async () => {
    const calls = stubFetch(backend().routes);
    open();
    await settle(15);
    type("service_name", "   ");
    await submitIn(".manage-rename");
    expect(text()).toContain("Name is required.");
    type("service_name", "Web frontend");
    await submitIn(".manage-rename");
    expect(text()).toContain("That is already its name.");
    expect(writes(calls)).toHaveLength(0);
  });

  it("sends a trimmed name", async () => {
    const calls = stubFetch(backend().routes);
    open();
    await settle(15);
    type("service_name", "  Storefront  ");
    await submitIn(".manage-rename");
    expect(json(writes(calls)[0]!).name).toBe("Storefront");
  });

  it("reports a stale revision as a conflict: nothing is saved, nothing is retried, the current state is shown and the draft is kept", async () => {
    const b = backend();
    const calls = stubFetch(b.routes);
    open();
    await settle(15);
    // Another person renames it after this page loaded.
    b.state.service = { ...b.state.service, name: "Web shop", revision: 2 };
    type("service_name", "Storefront");
    await submitIn(".manage-rename");
    expect(writes(calls)).toHaveLength(1);
    expect(root.querySelector("h2")!.textContent).toBe("Web shop");
    const notice = root.querySelector(".manage-service .status-error")!;
    expect(notice.textContent).toContain("changed while you were editing it (revision 1, now 2)");
    expect(notice.textContent).toContain("Nothing was saved");
    expect((field("service_name") as HTMLInputElement).value).toBe("Storefront");
    expect((root.querySelector(".manage-rename") as HTMLDetailsElement).open).toBe(true);
    expect(b.state.service.name).toBe("Web shop");
    expect(text()).toContain("Revision 2");
  });

  it("lets the person reconcile: the same draft can then be saved against the new revision", async () => {
    const b = backend();
    const calls = stubFetch(b.routes);
    open();
    await settle(15);
    b.state.service = { ...b.state.service, name: "Web shop", revision: 2 };
    type("service_name", "Storefront");
    await submitIn(".manage-rename");
    await submitIn(".manage-rename");
    expect(writes(calls).map((call) => json(call).expected_revision)).toEqual([1, 2]);
    expect(b.state.service.name).toBe("Storefront");
  });

  it("is a conflict even when the name is already what the person asked for, because the revision is stale", async () => {
    const b = backend();
    const calls = stubFetch(b.routes);
    open();
    await settle(15);
    b.state.service = { ...b.state.service, name: "Storefront", revision: 2 };
    type("service_name", "Storefront");
    await submitIn(".manage-rename");
    expect(writes(calls)).toHaveLength(1);
    expect(root.querySelector(".manage-service .status-error")!.textContent).toContain("Nothing was saved");
  });

  it("is not a change when the server already has that name at the current revision", async () => {
    const b = backend();
    stubFetch(b.routes);
    open();
    await settle(15);
    // The page's copy is stale in name only; the revision is current.
    b.state.service = { ...b.state.service, name: "Storefront" };
    type("service_name", "Storefront");
    await submitIn(".manage-rename");
    expect(text()).toContain("Nothing changed: it already had that name.");
    expect(text()).toContain("Revision 1");
  });

  it("offers the rename to administrators without caveat", async () => {
    stubFetch(backend().routes);
    open("admin");
    await settle(15);
    expect(root.querySelector(".manage-rename")).not.toBeNull();
    expect(root.querySelector(".manage-rename > .field-hint")).toBeNull();
  });

  it("offers a developer of the owning team the rename, because the server's projection allows it", async () => {
    stubFetch(backend(web, developerCapabilities).routes);
    open("member");
    await settle(15);
    expect(root.querySelector(".manage-rename")).not.toBeNull();
    expect(root.querySelector(".manage-associate")).toBeNull();
  });

  it("offers a viewer nothing to change, and says so, rather than guessing from the role", async () => {
    stubFetch(backend(web, viewerCapabilities).routes);
    open("member");
    await settle(15);
    expect(root.querySelector(".manage-rename")).toBeNull();
    expect(root.querySelector(".manage-associate")).toBeNull();
    expect(text()).toContain("You can view this service but not change it");
  });

  it("offers nothing, and says why, when the capabilities could not be read, even to an administrator", async () => {
    const b = backend();
    b.routes["GET /v1/service-summaries"] = () => apiError(503, "operational_summary_unavailable");
    stubFetch(b.routes);
    open("admin");
    await settle(15);
    expect(root.querySelector(".manage-rename")).toBeNull();
    expect(text()).toContain("could not be determined");
  });

  it("still explains a refusal from the server when the permission changed after the page was read", async () => {
    const b = backend(web, developerCapabilities);
    b.state.fail.add("PUT");
    stubFetch(b.routes);
    open("member");
    await settle(15);
    type("service_name", "Storefront");
    await submitIn(".manage-rename");
    expect(text()).toContain("Only administrators, and owners or developers of the owning team, can rename a service");
    expect(text()).toContain("nothing was changed");
    expect(root.querySelector("h2")!.textContent).toBe("Web frontend");
  });
});

describe("associate an environment", () => {
  const associate = () => root.querySelector(".manage-associate")!;

  it("is offered when the capability allows it, and not to a developer or viewer", async () => {
    stubFetch(backend().routes);
    open("admin");
    await settle(15);
    expect(associate()).not.toBeNull();
    dispose();
    stubFetch(backend(web, developerCapabilities).routes);
    open("member");
    await settle(15);
    expect(root.querySelector(".manage-associate")).toBeNull();
    expect(root.querySelector('[name="associate_environment"]')).toBeNull();
  });

  it("lists only environments the service does not have yet", async () => {
    stubFetch(backend().routes);
    open();
    await settle(15);
    expect([...(field("associate_environment") as HTMLSelectElement).options].map((o) => o.textContent)).toEqual(["Choose an environment", "Production"]);
  });

  it("explains before submitting, and asks for confirmation that says what it cannot undo", async () => {
    const calls = stubFetch(backend().routes);
    open();
    await settle(15);
    expect(associate().textContent).toContain("Associations cannot be removed");
    expect(associate().textContent).toContain("creates no destination, release, grant or deployment");
    type("associate_environment", "env_prod");
    await submitIn(".manage-associate");
    expect(dialog()!.textContent).toContain("Associate Production with Web frontend?");
    expect(dialog()!.textContent).toContain("It cannot be undone");
    expect(dialog()!.textContent).toContain("An environment-wide grant that already exists for Production can start applying to this service");
    dialogButton("Cancel").click();
    await settle();
    expect(writes(calls)).toHaveLength(0);
  });

  it("sends the revision it read and shows the new association, refreshing what the console knows", async () => {
    const b = backend();
    const calls = stubFetch(b.routes);
    open();
    await settle(15);
    type("associate_environment", "env_prod");
    await submitIn(".manage-associate");
    dialogButton("Associate environment").click();
    await settle(15);
    expect(writes(calls)).toHaveLength(1);
    expect(writes(calls)[0]!.url.pathname).toBe("/v1/services/svc_web/environments");
    expect(json(writes(calls)[0]!)).toEqual({ expected_revision: 1, environment_id: "env_prod" });
    expect(refresh).toHaveBeenCalledTimes(1);
    expect(text()).toContain("Production is now associated with Web frontend");
    expect(text()).toContain("Revision 2");
    expect(root.querySelector('[name="associate_environment"]')).toBeNull();
    expect(text()).toContain("Every environment that exists is already associated with this service");
  });

  it("reports a stale revision as a conflict and shows the current state, without retrying", async () => {
    const b = backend();
    const calls = stubFetch(b.routes);
    open();
    await settle(15);
    b.state.service = { ...b.state.service, name: "Web shop", revision: 2 };
    type("associate_environment", "env_prod");
    await submitIn(".manage-associate");
    dialogButton("Associate environment").click();
    await settle(15);
    expect(writes(calls)).toHaveLength(1);
    expect(root.querySelector("h2")!.textContent).toBe("Web shop");
    expect(root.querySelector(".manage-service .status-error")!.textContent).toContain("changed while you were editing it (revision 1, now 2)");
    expect(b.state.service.environment_ids).toEqual(["env_dev"]);
    expect((root.querySelector(".manage-associate") as HTMLDetailsElement).open).toBe(true);
    expect((field("associate_environment") as HTMLSelectElement).value).toBe("env_prod");
  });

  it("is a conflict, not a success, when someone already added that environment at a newer revision", async () => {
    const b = backend();
    stubFetch(b.routes);
    open();
    await settle(15);
    b.state.service = { ...b.state.service, environment_ids: ["env_dev", "env_prod"], revision: 2 };
    type("associate_environment", "env_prod");
    await submitIn(".manage-associate");
    dialogButton("Associate environment").click();
    await settle(15);
    expect(root.querySelector(".manage-service .status-error")!.textContent).toContain("Nothing was saved");
    expect(text()).toContain("Every environment that exists is already associated");
  });

  it("explains a refusal for lack of permission", async () => {
    const b = backend();
    b.state.fail.add("POST");
    stubFetch(b.routes);
    open();
    await settle(15);
    type("associate_environment", "env_prod");
    await submitIn(".manage-associate");
    dialogButton("Associate environment").click();
    await settle(15);
    expect(text()).toContain("Only organization administrators can associate an environment");
  });

  it("says what to do when no environment exists to choose", async () => {
    stubFetch(backend().routes);
    open("admin", false);
    await settle(15);
    expect(associate().textContent).toContain("No environments exist in this organization yet");
    expect(associate().querySelector('a[href="#/delivery"]')).not.toBeNull();
  });

  it("has no control that removes an environment, for anyone", async () => {
    for (const role of ["admin", "member"] as const) {
      stubFetch(backend().routes);
      open(role);
      await settle(15);
      expect([...root.querySelectorAll("button, a, summary")].map((el) => el.textContent).filter((label) => /remov|detach|disassociat|delete/i.test(label ?? ""))).toEqual([]);
      dispose();
    }
  });
});

describe("every request a lifecycle edit makes", () => {
  it("is one write to the documented route, after the reads the page already needed", async () => {
    const b = backend();
    const calls = stubFetch(b.routes);
    open();
    await settle(15);
    type("service_name", "Storefront");
    await submitIn(".manage-rename");
    expect(writes(calls).map((call) => `${call.method} ${call.url.pathname}`)).toEqual(["PUT /v1/services/svc_web"]);
    expect(writes(calls)[0]!.headers.get("X-CSRF-Token")).toBe("csrf-1");
  });
});
