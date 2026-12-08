// Administrative workflows end to end against a stubbed API: forms validate
// before sending, send the documented body, explain refusals, and ask for
// confirmation, with consequences, before anything disruptive.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { parseEnvironmentMetadata, parseProjects, parseServices, parseTeams } from "../src/api/contract";
import { Directory } from "../src/api/directory";
import { parseHash } from "../src/lib/router";
import { renderDestinations } from "../src/pages/destinations";
import { renderMachines } from "../src/pages/machines";
import { renderProviders } from "../src/pages/providers";
import { renderServices } from "../src/pages/services";
import { takeFlash } from "../src/ui/flash";
import { environments, page, projects, serviceSummaries, services, summaryPage, teams } from "./fixtures";
import { apiError, jsonResponse, resetDom, settle, stubFetch, type Handler, type Recorded } from "./helpers";
import { bindingJson, bindingPage, serviceDestinationJson, credentialJson, grantJson, machineJson, providerJson, revisionJson, secretReferencePath } from "./platform-fixtures";

let root: HTMLElement;
let dispose: () => void = () => undefined;
let navigate: ReturnType<typeof vi.fn<(hash: string) => void>>;
let refresh: ReturnType<typeof vi.fn<() => Promise<void>>>;

function context(role: "admin" | "member" = "admin") {
  const directory = new Directory(parseServices(services), parseEnvironmentMetadata(environments), { teams: parseTeams(teams), projects: parseProjects(projects) });
  return { directory, role, navigate, refreshDirectory: refresh };
}
const open = (render: typeof renderServices | typeof renderDestinations | typeof renderMachines | typeof renderProviders, hash: string, role: "admin" | "member" = "admin") => {
  dispose = (render as (r: HTMLElement, c: ReturnType<typeof context>, route: ReturnType<typeof parseHash>) => () => void)(root, context(role), parseHash(hash));
};
const text = () => root.textContent ?? "";
const dialog = () => document.querySelector<HTMLElement>('[role="dialog"]');
const dialogButton = (label: string) => [...dialog()!.querySelectorAll("button")].find((b) => b.textContent === label)!;
const button = (label: string | RegExp) => [...root.querySelectorAll("button, a.button")].find((b) => (typeof label === "string" ? b.textContent === label : label.test(b.textContent ?? ""))) as HTMLElement;
const input = (name: string) => root.querySelector<HTMLInputElement | HTMLSelectElement>(`[name="${name}"]`)!;
const type = (name: string, value: string) => {
  const control = input(name);
  control.value = value;
  control.dispatchEvent(new Event("input", { bubbles: true }));
  control.dispatchEvent(new Event("change", { bubbles: true }));
};
const submit = async (form: HTMLFormElement = root.querySelector("form")!) => {
  form.dispatchEvent(new Event("submit", { cancelable: true }));
  await settle(10);
};
const json = (call: Recorded | undefined) => JSON.parse(call!.body!);
const writeCalls = (calls: Recorded[]) => calls.filter((call) => call.method !== "GET");

beforeEach(() => {
  resetDom();
  document.cookie = "launchpad_csrf=csrf-1; path=/";
  root = document.createElement("div");
  document.body.append(root);
  navigate = vi.fn();
  refresh = vi.fn(async () => undefined);
  takeFlash();
});
afterEach(() => {
  dispose();
  dispose = () => undefined;
  resetDom();
  takeFlash();
  vi.unstubAllGlobals();
});

// ---- services -----------------------------------------------------------------------------

describe("register a service", () => {
  const routes = (extra: Record<string, Handler> = {}): Record<string, Handler> => ({ "GET /v1/teams": () => teams, "GET /v1/projects": () => projects, ...extra });

  it("offers the choices the server allows, and says environments cannot be changed later", async () => {
    stubFetch(routes());
    open(renderServices, "#/services/new");
    await settle();
    expect([...(input("owning_team_id") as HTMLSelectElement).options].map((o) => o.textContent)).toEqual(["Choose a team", "Platform"]);
    expect([...(input("project_id") as HTMLSelectElement).options].map((o) => o.textContent)).toEqual(["No project", "Storefront"]);
    expect([...root.querySelectorAll('fieldset input[type="checkbox"]')].map((box) => box.parentElement!.textContent)).toEqual(["Development", "Production"]);
    expect(text()).toContain("no way to change a service's environments after it is registered");
    expect(text()).toContain("It does not build, release or deploy anything");
    expect(document.activeElement).toBe(input("name"));
  });

  it("suggests a slug from the name until the person edits the slug", async () => {
    stubFetch(routes());
    open(renderServices, "#/services/new");
    await settle();
    type("name", "Checkout API");
    expect((input("slug") as HTMLInputElement).value).toBe("checkout-api");
    type("slug", "checkout");
    type("name", "Checkout API v2");
    expect((input("slug") as HTMLInputElement).value).toBe("checkout");
  });

  it("does not send an invalid form, and names each problem", async () => {
    const calls = stubFetch(routes());
    open(renderServices, "#/services/new");
    await settle();
    type("slug", "Bad Slug!");
    await submit();
    expect(writeCalls(calls)).toHaveLength(0);
    const errors = [...root.querySelectorAll(".field-error:not([hidden])")].map((e) => e.textContent);
    expect(errors).toEqual(expect.arrayContaining(["Name is required.", "Slug can use lowercase letters, digits and hyphens, and cannot start or end with a hyphen.", "Choose the team that owns this service."]));
    expect(document.activeElement).toBe(input("name"));
    expect(input("name").getAttribute("aria-invalid")).toBe("true");
  });

  it("registers the service, refreshes what the console knows, and opens it with a confirmation", async () => {
    const calls = stubFetch(routes({ "POST /v1/services": () => jsonResponse(201, { id: "svc_new", revision: 1, slug: "checkout", name: "Checkout API", owning_team_id: "team_a", environment_ids: ["env_dev"], requestable_environment_ids: [] }) }));
    open(renderServices, "#/services/new");
    await settle();
    type("name", "Checkout API");
    type("owning_team_id", "team_a");
    type("project_id", "proj_a");
    (root.querySelector('fieldset input[value="env_dev"]') as HTMLInputElement).checked = true;
    await submit();
    expect(json(writeCalls(calls)[0])).toEqual({ slug: "checkout-api", name: "Checkout API", owning_team_id: "team_a", project_id: "proj_a", environment_ids: ["env_dev"] });
    expect(refresh).toHaveBeenCalledTimes(1);
    expect(navigate).toHaveBeenCalledWith("#/services/svc_new");
    expect(takeFlash()).toContain("Nothing was deployed");
  });

  it("explains a duplicate slug and keeps what was typed", async () => {
    stubFetch(routes({ "POST /v1/services": () => apiError(409, "conflict") }));
    open(renderServices, "#/services/new");
    await settle();
    type("name", "Checkout API");
    type("owning_team_id", "team_a");
    await submit();
    expect(text()).toContain("A service with this slug already exists");
    expect((input("name") as HTMLInputElement).value).toBe("Checkout API");
    expect(navigate).not.toHaveBeenCalled();
  });

  it("explains a refusal for lack of permission", async () => {
    stubFetch(routes({ "POST /v1/services": () => apiError(403, "access_denied") }));
    open(renderServices, "#/services/new");
    await settle();
    type("name", "X");
    type("owning_team_id", "team_a");
    await submit();
    expect(text()).toContain("You are not allowed to make this change");
    expect(text()).toContain("Nothing was changed");
  });

  it("shows members nothing to fill in and makes no request", async () => {
    const calls = stubFetch(routes());
    open(renderServices, "#/services/new", "member");
    await settle();
    expect(text()).toContain("Only administrators can register services");
    expect(root.querySelector("form")).toBeNull();
    expect(calls).toHaveLength(0);
  });

  it("explains when there is no team to own a service", async () => {
    stubFetch(routes({ "GET /v1/teams": () => [] }));
    open(renderServices, "#/services/new");
    await settle();
    expect(text()).toContain("No teams exist yet");
    expect(root.querySelector('a[href="#/organization"]')).not.toBeNull();
  });

  it("shows a loading state, and an error with a retry", async () => {
    let fail = true;
    stubFetch(routes({ "GET /v1/teams": () => (fail ? apiError(500, "internal_error") : teams) }));
    open(renderServices, "#/services/new");
    expect(root.querySelector(".state-loading")).not.toBeNull();
    await settle();
    expect(root.querySelector(".state-error")).not.toBeNull();
    fail = false;
    button("Try again").click();
    await settle();
    expect(root.querySelector("form")).not.toBeNull();
  });

  it("offers the action to administrators only", async () => {
    stubFetch({ "GET /v1/service-summaries": () => summaryPage(serviceSummaries()) });
    open(renderServices, "#/services");
    await settle();
    expect(root.querySelector('a[href="#/services/new"]')).not.toBeNull();
    dispose();
    open(renderServices, "#/services", "member");
    await settle();
    expect(root.querySelector('a[href="#/services/new"]')).toBeNull();
  });
});

// ---- destinations ----------------------------------------------------------------------------

describe("destinations", () => {
  const base = (extra: Record<string, Handler> = {}): Record<string, Handler> => ({
    // What is already registered for a service comes from the service-scoped read.
    "GET /v1/services/svc_catalog/destination-bindings": () => [serviceDestinationJson()],
    "GET /v1/services/svc_web/destination-bindings": () => [],
    "GET /v1/provider-connections": () => [providerJson()],
    ...extra,
  });
  const fillLocator = (overrides: Record<string, string> = {}) => {
    const values = { account_id: "123456789012", region: "us-east-1", cluster: "prod", ecs_service: "checkout", ...overrides };
    for (const [name, value] of Object.entries(values)) type(name, value);
  };

  it("offers only environments the service has and that have no destination yet", async () => {
    stubFetch(base());
    open(renderDestinations, "#/destinations/new");
    await settle();
    type("service_id", "svc_catalog");
    await settle();
    // svc_catalog has dev and prod; dev already has a destination.
    expect([...(input("environment_id") as HTMLSelectElement).options].map((o) => o.textContent)).toEqual(["Choose an environment", "Production"]);
    type("service_id", "svc_web");
    await settle();
    expect([...(input("environment_id") as HTMLSelectElement).options].map((o) => o.textContent)).toEqual(["Choose an environment", "Development"]);
  });

  it("asks the service-scoped read which pairs are taken, not the whole inventory", async () => {
    const calls = stubFetch(base());
    open(renderDestinations, "#/destinations/new?service_id=svc_catalog");
    await settle();
    expect(calls.map((call) => call.url.pathname)).toContain("/v1/services/svc_catalog/destination-bindings");
    expect(calls.map((call) => call.url.pathname)).not.toContain("/v1/destination-bindings");
  });

  it("still lists the associated environments, and says so, when the existing destinations cannot be read", async () => {
    stubFetch(base({ "GET /v1/services/svc_catalog/destination-bindings": () => apiError(503, "destination_bindings_unavailable") }));
    open(renderDestinations, "#/destinations/new?service_id=svc_catalog");
    await settle();
    expect([...(input("environment_id") as HTMLSelectElement).options].map((o) => o.textContent)).toEqual(["Choose an environment", "Development", "Production"]);
    expect(text()).toContain("Could not check which environments already have a destination");
  });

  describe("destination types", () => {
    const pair = "#/destinations/new?service_id=svc_catalog&environment_id=env_prod";
    const names = () => [...root.querySelectorAll(".field-group input, .field-group select")].map((c) => (c as HTMLInputElement).name);

    it("offers the three supported types, each with its own locator fields", async () => {
      stubFetch(base());
      open(renderDestinations, pair);
      await settle();
      expect([...(input("destination_type") as HTMLSelectElement).options].map((o) => o.value)).toEqual(["aws-ecs", "kubernetes", "aws-s3"]);
      expect(names()).toEqual(["account_id", "region", "cluster", "ecs_service"]);
      type("destination_type", "kubernetes");
      expect(names()).toEqual(["cluster_id", "namespace", "workload_kind", "workload_name"]);
      type("destination_type", "aws-s3");
      expect(names()).toEqual(["account_id", "region", "bucket", "prefix"]);
    });

    it("registers a Kubernetes workload with exactly the four documented keys", async () => {
      const calls = stubFetch(base({ "POST /v1/destination-bindings": () => jsonResponse(201, bindingJson({ id: "binding_k8s", revision: 1 })) }));
      open(renderDestinations, pair);
      await settle();
      type("destination_type", "kubernetes");
      type("cluster_id", "homelab-k3s");
      type("namespace", "sites");
      type("workload_kind", "deployment");
      type("workload_name", "website");
      await submit();
      expect(json(writeCalls(calls)[0])).toEqual({ service_id: "svc_catalog", environment_id: "env_prod", destination_type: "kubernetes", locator: { cluster_id: "homelab-k3s", namespace: "sites", workload_kind: "deployment", workload_name: "website" }, execution_connection_id: null, enabled: true });
      expect(text()).not.toContain("kubeconfig is");
    });

    it("explains that a cluster ID is a name, never a URL or credential", async () => {
      stubFetch(base());
      open(renderDestinations, pair);
      await settle();
      type("destination_type", "kubernetes");
      expect(text()).toContain("no URL, kubeconfig or token belongs here");
      type("cluster_id", "10.0.0.1");
      type("namespace", "Sites");
      type("workload_kind", "");
      type("workload_name", "a b");
      await submit();
      expect([...root.querySelectorAll(".field-error:not([hidden])")].map((e) => e.textContent)).toEqual([
        "Cluster ID cannot look like an IP address.",
        "Namespace is a lowercase DNS label: letters, digits and hyphens, up to 63 characters.",
        "Choose a workload kind.",
        "Workload name uses lowercase letters, digits, hyphens and dots, up to 253 characters.",
      ]);
    });

    it("registers an S3 website with an empty prefix for the bucket root, and says that is broader", async () => {
      const calls = stubFetch(base({ "POST /v1/destination-bindings": () => jsonResponse(201, bindingJson({ id: "binding_s3", revision: 1 })) }));
      open(renderDestinations, pair);
      await settle();
      type("destination_type", "aws-s3");
      expect(text()).toContain("bucket root, which is a broader target");
      type("account_id", "123456789012");
      type("region", "us-east-1");
      type("bucket", "example-site");
      await submit();
      expect(json(writeCalls(calls)[0]).locator).toEqual({ account_id: "123456789012", region: "us-east-1", bucket: "example-site", prefix: "" });
    });

    it("validates S3 buckets and prefixes the way the server does", async () => {
      const calls = stubFetch(base());
      open(renderDestinations, pair);
      await settle();
      type("destination_type", "aws-s3");
      type("account_id", "123456789012");
      type("region", "us-east-1");
      type("bucket", "xn--bucket");
      type("prefix", "/leading/");
      await submit();
      expect(writeCalls(calls)).toHaveLength(0);
      expect([...root.querySelectorAll(".field-error:not([hidden])")].map((e) => e.textContent)).toEqual(["That bucket name is in a reserved family.", "Prefix is slash-separated names of letters, digits, _ . and -, with no leading or trailing slash and no . or .. parts."]);
    });

    it("revises a Kubernetes destination with its own fields and cannot change its type", async () => {
      const k8s = bindingJson({ id: "binding_k8s", destination_type: "kubernetes", locator: { cluster_id: "homelab-k3s", namespace: "sites", workload_kind: "deployment", workload_name: "website" }, revision: 4 });
      const calls = stubFetch(base({ "GET /v1/destination-bindings/binding_k8s": () => k8s, "PUT /v1/destination-bindings/binding_k8s": () => bindingJson({ ...k8s, revision: 5 }) }));
      open(renderDestinations, "#/destinations/binding_k8s/edit");
      await settle();
      expect((input("destination_type") as HTMLSelectElement).disabled).toBe(true);
      expect((input("workload_name") as HTMLInputElement).value).toBe("website");
      type("workload_name", "website-v2");
      await submit();
      expect(json(writeCalls(calls)[0])).toEqual({ expected_revision: 4, destination_type: "kubernetes", locator: { cluster_id: "homelab-k3s", namespace: "sites", workload_kind: "deployment", workload_name: "website-v2" }, execution_connection_id: null, enabled: true });
    });

    it("says it cannot edit a destination type it does not know, instead of guessing its fields", async () => {
      const calls = stubFetch(base({ "GET /v1/destination-bindings/binding_x": () => bindingJson({ id: "binding_x", destination_type: "future-type", locator: { thing: "x" } }) }));
      open(renderDestinations, "#/destinations/binding_x/edit");
      await settle();
      expect(text()).toContain("cannot edit the locator of this destination type");
      await submit();
      expect(text()).toContain("cannot edit this destination type");
      expect(writeCalls(calls)).toHaveLength(0);
    });
  });

  it("is preselected from the link on an environment that has no destination", async () => {
    stubFetch(base());
    open(renderDestinations, "#/destinations/new?service_id=svc_catalog&environment_id=env_prod");
    await settle();
    expect((input("service_id") as HTMLSelectElement).value).toBe("svc_catalog");
    expect((input("environment_id") as HTMLSelectElement).value).toBe("env_prod");
  });

  it("states that registering checks form only and deploys nothing", async () => {
    stubFetch(base());
    open(renderDestinations, "#/destinations/new");
    await settle();
    expect(root.querySelector(".registered-banner")!.textContent).toContain("not discovered infrastructure");
    expect(text()).toContain("Saving it checks the form of the values only");
    expect(text()).toContain("nothing is deployed");
  });

  it("validates the locator before sending", async () => {
    const calls = stubFetch(base());
    open(renderDestinations, "#/destinations/new?service_id=svc_catalog&environment_id=env_prod");
    await settle();
    fillLocator({ account_id: "1234", cluster: "arn:aws:ecs:us-east-1:123456789012:cluster/prod", ecs_service: "has space" });
    await submit();
    expect(writeCalls(calls)).toHaveLength(0);
    const errors = [...root.querySelectorAll(".field-error:not([hidden])")].map((e) => e.textContent);
    expect(errors).toEqual(["Account ID must be exactly 12 digits.", "Cluster must be a name, not an ARN or URL.", "Service name can use 1 to 255 letters, digits, underscores and hyphens."]);
    expect(document.activeElement).toBe(input("account_id"));
  });

  it("registers a destination as revision 1 and opens it", async () => {
    const calls = stubFetch(base({ "POST /v1/destination-bindings": () => jsonResponse(201, bindingJson({ id: "binding_new", revision: 1 })) }));
    open(renderDestinations, "#/destinations/new?service_id=svc_catalog&environment_id=env_prod");
    await settle();
    fillLocator();
    await submit();
    expect(json(writeCalls(calls)[0])).toEqual({ service_id: "svc_catalog", environment_id: "env_prod", destination_type: "aws-ecs", locator: { account_id: "123456789012", region: "us-east-1", cluster: "prod", service: "checkout" }, execution_connection_id: null, enabled: true });
    expect(navigate).toHaveBeenCalledWith("#/destinations/binding_new");
    expect(takeFlash()).toContain("Nothing was deployed or checked");
  });

  it("explains that no connection can execute yet, and keeps the choice at None", async () => {
    stubFetch(base());
    open(renderDestinations, "#/destinations/new");
    await settle();
    const select = input("execution_connection_id") as HTMLSelectElement;
    expect(select.disabled).toBe(true);
    expect(text()).toContain("Launchpad does not execute deployments today");
  });

  it("only offers an enabled connection that can execute", async () => {
    stubFetch(base({ "GET /v1/provider-connections": () => [providerJson({ id: "pc_exec", name: "Runner", capabilities: ["deployment-execution"] }), providerJson({ id: "pc_off", name: "Off", enabled: false, capabilities: ["deployment-execution"] }), providerJson()] }));
    open(renderDestinations, "#/destinations/new");
    await settle();
    expect([...(input("execution_connection_id") as HTMLSelectElement).options].map((o) => o.textContent)).toEqual(["None", "Runner"]);
  });

  it("explains a duplicate pair and keeps the values", async () => {
    stubFetch(base({ "POST /v1/destination-bindings": () => apiError(409, "conflict") }));
    open(renderDestinations, "#/destinations/new?service_id=svc_catalog&environment_id=env_prod");
    await settle();
    fillLocator();
    await submit();
    expect(text()).toContain("already have a destination");
    expect((input("cluster") as HTMLInputElement).value).toBe("prod");
  });

  it("explains when there are no services", async () => {
    const directory = new Directory([], null);
    stubFetch(base());
    dispose = renderDestinations(root, { directory, role: "admin", navigate, refreshDirectory: refresh }, parseHash("#/destinations/new"));
    await settle();
    expect(text()).toContain("No services exist yet");
  });

  describe("revising", () => {
    const detail = (extra: Record<string, Handler> = {}) => base({ "GET /v1/destination-bindings/binding_example": () => bindingJson({ revision: 2 }), ...extra });

    it("starts from the current settings and cannot change what identifies the destination", async () => {
      stubFetch(detail());
      open(renderDestinations, "#/destinations/binding_example/edit");
      await settle();
      expect((input("cluster") as HTMLInputElement).value).toBe("prod");
      expect(root.querySelector('[name="service_id"], [name="environment_id"]')).toBeNull();
      expect(text()).toContain("cannot be changed");
      expect(root.querySelector('button[type="submit"]')!.textContent).toBe("Save as revision 3");
    });

    it("refuses to save when nothing changed", async () => {
      const calls = stubFetch(detail());
      open(renderDestinations, "#/destinations/binding_example/edit");
      await settle();
      await submit();
      expect(writeCalls(calls)).toHaveLength(0);
      expect(text()).toContain("Nothing changed");
    });

    it("sends the revision it was opened at, so a concurrent change cannot be overwritten", async () => {
      const calls = stubFetch(detail({ "PUT /v1/destination-bindings/binding_example": () => bindingJson({ revision: 3 }) }));
      open(renderDestinations, "#/destinations/binding_example/edit");
      await settle();
      type("ecs_service", "checkout-v2");
      await submit();
      expect(json(writeCalls(calls)[0])).toEqual({ expected_revision: 2, destination_type: "aws-ecs", locator: { account_id: "123456789012", region: "us-east-1", cluster: "prod", service: "checkout-v2" }, execution_connection_id: null, enabled: true });
      expect(navigate).toHaveBeenCalledWith("#/destinations/binding_example");
      expect(takeFlash()).toContain("Saved as revision 3");
    });

    it("tells the person a stale revision was refused and nothing was saved", async () => {
      stubFetch(detail({ "PUT /v1/destination-bindings/binding_example": () => apiError(409, "conflict") }));
      open(renderDestinations, "#/destinations/binding_example/edit");
      await settle();
      type("ecs_service", "checkout-v2");
      await submit();
      expect(text()).toContain("changed after you opened it");
      expect(text()).toContain("revision 2");
      expect(text()).toContain("Nothing was saved");
      expect(navigate).not.toHaveBeenCalled();
    });

    it("can enable a disabled destination again", async () => {
      const calls = stubFetch(detail({ "GET /v1/destination-bindings/binding_example": () => bindingJson({ revision: 3, enabled: false }), "PUT /v1/destination-bindings/binding_example": () => bindingJson({ revision: 4 }) }));
      open(renderDestinations, "#/destinations/binding_example/edit");
      await settle();
      expect(text()).toContain("This destination is disabled");
      (root.querySelector('input[name="enabled"]') as HTMLInputElement).checked = true;
      await submit();
      expect(json(writeCalls(calls)[0]).enabled).toBe(true);
      expect(json(writeCalls(calls)[0]).expected_revision).toBe(3);
    });
  });

  describe("disabling", () => {
    const detailRoutes = (extra: Record<string, Handler> = {}) => ({
      "GET /v1/destination-bindings/binding_example": () => bindingJson({ revision: 2 }),
      "GET /v1/destination-bindings/binding_example/revisions": () => ({ revisions: [revisionJson(1), revisionJson(2)], next_after_revision: null }),
      "GET /v1/deployment-observations": () => page([]),
      "GET /v1/provider-connections": () => [],
      ...extra,
    });

    it("asks first, lists what it means, and does nothing on cancel", async () => {
      const calls = stubFetch(detailRoutes());
      open(renderDestinations, "#/destinations/binding_example");
      await settle(15);
      button("Disable").click();
      await settle();
      expect(dialog()!.textContent).toContain("Disable this destination?");
      expect(dialog()!.textContent).toContain("stops being acceptable for new work");
      expect(dialog()!.textContent).toContain("Launchpad does not deploy to or manage the infrastructure");
      dialogButton("Cancel").click();
      await settle();
      expect(writeCalls(calls)).toHaveLength(0);
      expect(dialog()).toBeNull();
    });

    it("disables with the revision it was shown at, then reloads", async () => {
      const calls = stubFetch(detailRoutes({ "POST /v1/destination-bindings/binding_example/disable": () => bindingJson({ revision: 3, enabled: false }) }));
      open(renderDestinations, "#/destinations/binding_example");
      await settle(15);
      button("Disable").click();
      await settle();
      dialogButton("Disable destination").click();
      await settle(10);
      expect(json(writeCalls(calls)[0])).toEqual({ expected_revision: 2 });
      expect(navigate).toHaveBeenCalledWith("#/destinations/binding_example");
      expect(takeFlash()).toContain("revision 3");
    });

    it("reports a stale revision without disabling anything", async () => {
      stubFetch(detailRoutes({ "POST /v1/destination-bindings/binding_example/disable": () => apiError(409, "conflict") }));
      open(renderDestinations, "#/destinations/binding_example");
      await settle(15);
      button("Disable").click();
      await settle();
      dialogButton("Disable destination").click();
      await settle(10);
      expect(text()).toContain("so nothing was disabled");
      expect(navigate).not.toHaveBeenCalled();
      expect((button("Disable") as HTMLButtonElement).disabled).toBe(false);
    });

    it("offers revise and disable to administrators only, and only disable while it is enabled", async () => {
      stubFetch(detailRoutes());
      open(renderDestinations, "#/destinations/binding_example", "member");
      await settle(15);
      expect(button("Disable")).toBeUndefined();
      expect(root.querySelector('a[href$="/edit"]')).toBeNull();
      dispose();
      stubFetch(detailRoutes({ "GET /v1/destination-bindings/binding_example": () => bindingJson({ enabled: false }) }));
      open(renderDestinations, "#/destinations/binding_example");
      await settle(15);
      expect(button("Disable")).toBeUndefined();
      expect(root.querySelector('a[href$="/edit"]')).not.toBeNull();
    });
  });
});

// ---- providers -------------------------------------------------------------------------------

describe("provider connections", () => {
  const list = (extra: Record<string, Handler> = {}): Record<string, Handler> => ({ "GET /v1/provider-connections": () => [providerJson()], "GET /v1/destination-bindings": () => bindingPage([]), ...extra });

  it("registers a GitHub connection from a reference, and says GitHub was not contacted", async () => {
    const calls = stubFetch(list({ "POST /v1/provider-connections": () => jsonResponse(201, providerJson()) }));
    open(renderProviders, "#/providers/new");
    await settle();
    expect(text()).toContain("A reference, not the key");
    expect(text()).toContain("never shows a saved reference back");
    type("name", "Corporate GitHub");
    type("app_id", "12345");
    type("private_key_reference", "env:GITHUB_APP_KEY");
    await submit();
    expect(json(writeCalls(calls)[0])).toEqual({ name: "Corporate GitHub", provider_type: "github", enabled: true, configuration: { app_id: "12345", endpoint: "https://api.github.com" }, credential_references: { private_key: "env:GITHUB_APP_KEY" } });
    expect(navigate).toHaveBeenCalledWith("#/providers");
    expect(takeFlash()).toContain("has not contacted GitHub");
  });

  it("refuses a pasted private key before it is ever sent, and keeps it out of the error text", async () => {
    const calls = stubFetch(list());
    open(renderProviders, "#/providers/new");
    await settle();
    const pem = "-----BEGIN RSA PRIVATE KEY-----\nMIIEsecretsecret\n-----END RSA PRIVATE KEY-----";
    type("name", "GH");
    type("app_id", "1");
    type("private_key_reference", pem);
    await submit();
    expect(writeCalls(calls)).toHaveLength(0);
    expect(root.querySelector(".field-error:not([hidden])")!.textContent).toContain("never the key");
    expect(root.querySelector(".field-error:not([hidden])")!.textContent).not.toContain("MIIEsecret");
  });

  it("validates the App ID and reference format", async () => {
    stubFetch(list());
    open(renderProviders, "#/providers/new");
    await settle();
    type("name", "GH");
    type("app_id", "0");
    type("private_key_reference", "vault:secret/x");
    await submit();
    expect([...root.querySelectorAll(".field-error:not([hidden])")].map((e) => e.textContent)).toEqual(["App ID must be a positive whole number without leading zeros.", "Use an env: or file: reference. Other kinds are not supported yet."]);
  });

  it("has a fixed, read-only endpoint", async () => {
    stubFetch(list());
    open(renderProviders, "#/providers/new");
    await settle();
    expect((input("endpoint") as HTMLInputElement).readOnly).toBe(true);
    expect((input("endpoint") as HTMLInputElement).value).toBe("https://api.github.com");
  });

  it("edits with the existing settings but never the saved reference, which must be entered again", async () => {
    const calls = stubFetch(list({ "GET /v1/provider-connections/pc_example": () => providerJson(), "PUT /v1/provider-connections/pc_example": () => providerJson({ name: "Renamed" }) }));
    open(renderProviders, "#/providers/pc_example/edit");
    await settle();
    expect((input("name") as HTMLInputElement).value).toBe("Corporate GitHub");
    expect((input("app_id") as HTMLInputElement).value).toBe("12345");
    expect((input("private_key_reference") as HTMLInputElement).value).toBe("");
    expect(root.innerHTML).not.toContain("github-app-private-key");
    expect(text()).toContain("enter the reference again");
    type("name", "Renamed");
    await submit();
    expect(writeCalls(calls)).toHaveLength(0);
    type("private_key_reference", "file:/run/secrets/new.pem");
    await submit();
    expect(writeCalls(calls)[0]!.method).toBe("PUT");
    expect(json(writeCalls(calls)[0]).credential_references).toEqual({ private_key: "file:/run/secrets/new.pem" });
  });

  it("asks before disabling and explains the effect on release verification and destinations", async () => {
    const calls = stubFetch(list({ "GET /v1/destination-bindings": () => bindingPage([bindingJson({ execution_connection_id: "pc_example" })]), "POST /v1/provider-connections/pc_example/disable": () => providerJson({ enabled: false }) }));
    open(renderProviders, "#/providers");
    await settle(10);
    button(/^Disable$/).click();
    await settle();
    expect(dialog()!.textContent).toContain("source-verification");
    expect(dialog()!.textContent).toContain("new releases cannot have their commits checked");
    expect(dialog()!.textContent).toContain("1 destination names this connection");
    dialogButton("Cancel").click();
    await settle();
    expect(writeCalls(calls)).toHaveLength(0);
    button(/^Disable$/).click();
    await settle();
    dialogButton("Disable connection").click();
    await settle(10);
    expect(writeCalls(calls)[0]!.url.pathname).toBe("/v1/provider-connections/pc_example/disable");
    expect(takeFlash()).toContain("disabled");
  });

  it("does not offer Disable for a connection that is already disabled", async () => {
    stubFetch(list({ "GET /v1/provider-connections": () => [providerJson({ enabled: false })] }));
    open(renderProviders, "#/providers");
    await settle(10);
    expect(button(/^Disable$/)).toBeUndefined();
    expect(root.querySelector('a[href="#/providers/pc_example/edit"]')).not.toBeNull();
  });

  it("never renders the credential reference anywhere", async () => {
    stubFetch(list());
    open(renderProviders, "#/providers");
    await settle(10);
    expect(root.innerHTML).not.toContain(secretReferencePath);
    expect(root.innerHTML).not.toContain("github-app-private-key");
  });
});

// ---- machine identities --------------------------------------------------------------------

describe("machine identities", () => {
  const secret = ["lpm1", "ISSUED", "VALUE", "ABCDEF0123456789"].join("_");
  const rotatedValue = ["lpm1", "ROTATED", "VALUE", "XYZ"].join("_");
  const stored = () => JSON.stringify({ local: { ...localStorage }, session: { ...sessionStorage }, state: history.state, hash: location.hash, title: document.title, cookie: document.cookie });
  const detail = (extra: Record<string, Handler> = {}, identity = machineJson()): Record<string, Handler> => ({
    "GET /v1/machine-identities": () => [identity],
    "GET /v1/machine-identities/machine_example/grants": () => [grantJson(), grantJson({ id: "grant_gone", revoked_at: "2026-12-02T00:00:00Z" })],
    "GET /v1/machine-identities/machine_example/credentials": () => [credentialJson()],
    ...extra,
  });
  const openDetail = async (role: "admin" | "member" = "admin") => {
    open(renderMachines, "#/machines/machine_example", role);
    await settle(15);
  };

  it("creates an identity, says it can do nothing yet, and opens it", async () => {
    const calls = stubFetch({ "POST /v1/machine-identities": () => jsonResponse(201, machineJson({ id: "machine_new" })) });
    open(renderMachines, "#/machines/new");
    expect(text()).toContain("does not give it a credential");
    await submit();
    expect(writeCalls(calls)).toHaveLength(0);
    expect(text()).toContain("Name is required.");
    type("name", "  GitHub Actions: checkout ");
    await submit();
    // Surrounding spaces are trimmed before sending: the server refuses a name that has them.
    expect(json(writeCalls(calls)[0])).toEqual({ name: "GitHub Actions: checkout" });
    expect(navigate).toHaveBeenCalledWith("#/machines/machine_new");
    expect(takeFlash()).toContain("cannot do anything yet");
  });

  it("offers creation to administrators only", async () => {
    stubFetch({ "GET /v1/machine-identities": () => [machineJson()] });
    open(renderMachines, "#/machines");
    await settle();
    expect(root.querySelector('a[href="#/machines/new"]')).not.toBeNull();
    dispose();
    open(renderMachines, "#/machines/new", "member");
    expect(text()).toContain("Only administrators");
    expect(root.querySelector("form")).toBeNull();
  });

  it("registers a source only after a confirmation that says it is permanent", async () => {
    const calls = stubFetch(detail({ "PUT /v1/machine-identities/machine_example/source": () => machineJson() }, machineJson({ source: null })));
    await openDetail();
    expect(text()).toContain("it can never be changed");
    type("system", "GitHub");
    await submit(root.querySelector('form:has([name="system"])') as HTMLFormElement);
    expect(text()).toContain("System can use lowercase letters");
    type("system", "github-actions");
    type("instance", "github.com");
    await submit(root.querySelector('form:has([name="system"])') as HTMLFormElement);
    expect(dialog()!.textContent).toContain("can never be changed or removed");
    dialogButton("Cancel").click();
    await settle();
    expect(writeCalls(calls)).toHaveLength(0);
    await submit(root.querySelector('form:has([name="system"])') as HTMLFormElement);
    dialogButton("Register source").click();
    await settle(10);
    expect(json(writeCalls(calls)[0])).toEqual({ system: "github-actions", instance: "github.com" });
  });

  it("will not offer to issue a credential until a source is registered", async () => {
    stubFetch(detail({}, machineJson({ source: null })));
    await openDetail();
    expect(text()).toContain("Register a source for this identity before issuing a credential");
    expect(root.querySelector('[name="days"]')).toBeNull();
  });

  describe("grants", () => {
    it("adds a reporting grant for one service and environment, and says existing credentials do not gain it", async () => {
      const calls = stubFetch(detail({ "POST /v1/machine-identities/machine_example/grants": () => jsonResponse(201, grantJson()) }));
      await openDetail();
      const form = root.querySelector('form:has([name="capability"])') as HTMLFormElement;
      type("service_id", "svc_catalog");
      expect([...(input("environment_id") as HTMLSelectElement).options].map((o) => o.textContent)).toEqual(["Choose an environment", "Development", "Production"]);
      await submit(form);
      expect(text()).toContain("Choose an environment.");
      type("environment_id", "env_prod");
      await submit(form);
      expect(json(writeCalls(calls)[0])).toEqual({ capability: "deployment.observation.report", service_id: "svc_catalog", environment_id: "env_prod" });
      expect(text()).toContain("Existing credentials do not gain it");
    });

    it("does not ask for an environment for a release grant, and sends none", async () => {
      const calls = stubFetch(detail({ "POST /v1/machine-identities/machine_example/grants": () => jsonResponse(201, grantJson({ capability: "release.register", environment_id: null })) }));
      await openDetail();
      type("capability", "release.register");
      expect((input("environment_id").closest(".field") as HTMLElement).hidden).toBe(true);
      type("service_id", "svc_catalog");
      await submit(root.querySelector('form:has([name="capability"])') as HTMLFormElement);
      expect(json(writeCalls(calls)[0])).toEqual({ capability: "release.register", service_id: "svc_catalog" });
    });

    it("revokes a grant only after explaining that it cannot be restored", async () => {
      const calls = stubFetch(detail({ "POST /v1/machine-identities/machine_example/grants/grant_example/revoke": () => grantJson({ revoked_at: "2026-12-04T00:00:00Z" }) }));
      await openDetail();
      const rows = [...root.querySelectorAll("tr.grant-row")];
      expect(rows[1]!.querySelector("button")).toBeNull();
      (rows[0]!.querySelector("button") as HTMLElement).click();
      await settle();
      expect(dialog()!.textContent).toContain("cannot be restored");
      expect(dialog()!.textContent).toContain("keeps working for those");
      dialogButton("Cancel").click();
      await settle();
      expect(writeCalls(calls)).toHaveLength(0);
      (rows[0]!.querySelector("button") as HTMLElement).click();
      await settle();
      dialogButton("Revoke grant").click();
      await settle(10);
      expect(writeCalls(calls)[0]!.url.pathname).toBe("/v1/machine-identities/machine_example/grants/grant_example/revoke");
      expect(text()).toContain("Grant revoked.");
    });
  });

  describe("credentials", () => {
    const issueRoutes = (extra: Record<string, Handler> = {}) => detail({ "POST /v1/machine-identities/machine_example/credentials": () => jsonResponse(201, { credential: credentialJson({ id: "cred_new", secret: undefined, verifier: undefined }), secret }), ...extra });
    const issueForm = () => root.querySelector('form:has([name="days"])') as HTMLFormElement;

    it("needs a grant, and a sensible lifetime, before it issues anything", async () => {
      const calls = stubFetch(issueRoutes({ "GET /v1/machine-identities/machine_example/grants": () => [grantJson(), grantJson({ id: "grant_b", service_id: "svc_web" })] }));
      await openDetail();
      type("days", "120");
      await submit(issueForm());
      expect(text()).toContain("Enter between 1 and 89 days.");
      type("days", "30");
      await submit(issueForm());
      expect(text()).toContain("Choose at least one grant");
      expect(writeCalls(calls)).toHaveLength(0);
    });

    it("explains when there is no active grant to carry", async () => {
      stubFetch(issueRoutes({ "GET /v1/machine-identities/machine_example/grants": () => [grantJson({ revoked_at: "2026-12-02T00:00:00Z" })] }));
      await openDetail();
      expect(text()).toContain("This identity has no active grants");
      expect(root.querySelector('[name="days"]')).toBeNull();
    });

    it("issues a credential, shows its secret once, and sends only the chosen grants and an expiry", async () => {
      const calls = stubFetch(issueRoutes());
      await openDetail();
      await submit(issueForm());
      const call = writeCalls(calls)[0]!;
      expect(call.url.pathname).toBe("/v1/machine-identities/machine_example/credentials");
      expect(json(call).grant_ids).toEqual(["grant_example"]);
      expect(json(call).expires_at).toMatch(/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/);
      const panel = root.querySelector("[data-secret-panel]")!;
      expect(panel.textContent).toContain(secret);
      expect(panel.textContent).toContain("only time the secret is shown");
      expect(document.activeElement).toBe(panel.querySelector("code"));
    });

    it("keeps the secret out of everything but the panel: not the credential list, not storage, not the address, not the console", async () => {
      const log = vi.spyOn(console, "log");
      const warn = vi.spyOn(console, "warn");
      const error = vi.spyOn(console, "error");
      stubFetch(issueRoutes({ "GET /v1/machine-identities/machine_example/credentials": () => [credentialJson(), credentialJson({ id: "cred_new" })] }));
      await openDetail();
      await submit(issueForm());
      await settle(10);
      // The list was refreshed after issuing, and lists the new credential by metadata only.
      expect(root.querySelector('[data-credential-id="cred_new"]')).not.toBeNull();
      expect(root.querySelector(".credentials-table")!.textContent).not.toContain(secret);
      expect(root.querySelectorAll(`[data-secret-panel]`)).toHaveLength(1);
      expect(root.innerHTML.split(secret)).toHaveLength(2);
      expect(stored()).not.toContain(secret);
      for (const spy of [log, warn, error]) expect(JSON.stringify(spy.mock.calls)).not.toContain(secret);
      log.mockRestore();
      warn.mockRestore();
      error.mockRestore();
    });

    it("erases the secret when it is dismissed", async () => {
      stubFetch(issueRoutes());
      await openDetail();
      await submit(issueForm());
      button(/Hide the secret/).click();
      expect(document.body.innerHTML).not.toContain(secret);
      expect(root.querySelector("[data-secret-panel]")).toBeNull();
    });

    it("erases the secret when the person navigates away, and a later visit never has it", async () => {
      stubFetch(issueRoutes());
      await openDetail();
      await submit(issueForm());
      window.dispatchEvent(new HashChangeEvent("hashchange"));
      expect(document.body.innerHTML).not.toContain(secret);
      dispose();
      open(renderMachines, "#/machines/machine_example");
      await settle(15);
      expect(document.body.innerHTML).not.toContain(secret);
      expect(stored()).not.toContain(secret);
    });

    it("erases the secret when the page is left through the router", async () => {
      stubFetch(issueRoutes());
      await openDetail();
      await submit(issueForm());
      dispose();
      expect(document.body.innerHTML).not.toContain(secret);
    });

    it("reports a refused issue without showing a secret", async () => {
      stubFetch(issueRoutes({ "POST /v1/machine-identities/machine_example/credentials": () => apiError(409, "conflict") }));
      await openDetail();
      await submit(issueForm());
      expect(text()).toContain("cannot be issued a credential right now");
      expect(root.querySelector("[data-secret-panel]")).toBeNull();
    });

    it("revokes a credential only after saying that pipelines using it are refused", async () => {
      const calls = stubFetch(issueRoutes({ "POST /v1/machine-identities/machine_example/credentials/cred_example/revoke": () => credentialJson({ revoked_at: "2026-12-04T00:00:00Z" }) }));
      await openDetail();
      const revoke = root.querySelector<HTMLButtonElement>('button[aria-label="Revoke credential cred_example"]')!;
      revoke.click();
      await settle();
      expect(dialog()!.textContent).toContain("refused from this moment");
      expect(dialog()!.textContent).toContain("secret cannot be recovered");
      dialogButton("Cancel").click();
      await settle();
      expect(writeCalls(calls)).toHaveLength(0);
      revoke.click();
      await settle();
      dialogButton("Revoke credential").click();
      await settle(10);
      expect(writeCalls(calls)[0]!.url.pathname).toBe("/v1/machine-identities/machine_example/credentials/cred_example/revoke");
    });

    it("rotates after explaining the old one stops at once, asks for a lifetime, and shows the new secret once", async () => {
      const calls = stubFetch(issueRoutes({ "POST /v1/machine-identities/machine_example/credentials/cred_example/rotate": () => jsonResponse(201, { credential: credentialJson({ id: "cred_rot", rotated_from: "cred_example", secret: undefined, verifier: undefined }), secret: rotatedValue }) }));
      await openDetail();
      root.querySelector<HTMLButtonElement>('button[aria-label="Rotate credential cred_example"]')!.click();
      await settle();
      expect(dialog()!.textContent).toContain("stops working immediately");
      expect(dialog()!.textContent).toContain("old credential is not revoked and nothing is lost");
      const days = dialog()!.querySelector<HTMLInputElement>('input[name="rotate_days"]')!;
      days.value = "400";
      dialogButton("Rotate credential").click();
      expect(dialog()).not.toBeNull();
      expect(dialog()!.textContent).toContain("Enter between 1 and 89 days.");
      expect(writeCalls(calls)).toHaveLength(0);
      days.value = "14";
      dialogButton("Rotate credential").click();
      await settle(10);
      expect(json(writeCalls(calls)[0]).expires_at).toMatch(/Z$/);
      expect(root.querySelector("[data-secret-panel]")!.textContent).toContain(rotatedValue);
      expect(stored()).not.toContain(rotatedValue);
      expect(root.querySelector(".credentials-table")!.textContent).not.toContain("lpm1_");
    });

    it("offers revoke and rotate for active credentials only", async () => {
      stubFetch(issueRoutes({ "GET /v1/machine-identities/machine_example/credentials": () => [credentialJson(), credentialJson({ id: "cred_old", revoked_at: "2026-12-01T00:00:00Z" }), credentialJson({ id: "cred_exp", expires_at: "2020-01-01T00:00:00Z" })] }));
      await openDetail();
      expect(root.querySelector('[data-credential-id="cred_example"] td:last-child button')).not.toBeNull();
      expect(root.querySelector('[data-credential-id="cred_old"] td:last-child button')).toBeNull();
      expect(root.querySelector('[data-credential-id="cred_exp"] td:last-child button')).toBeNull();
    });
  });

  describe("identity", () => {
    it("renames it", async () => {
      const calls = stubFetch(detail({ "PUT /v1/machine-identities/machine_example": () => machineJson({ name: "New name" }) }));
      await openDetail();
      const form = root.querySelector('form:has([name="rename"])') as HTMLFormElement;
      await submit(form);
      expect(text()).toContain("That is already its name.");
      type("rename", "New name");
      await submit(form);
      expect(json(writeCalls(calls)[0])).toEqual({ name: "New name" });
    });

    it("disables it only after the name is typed, and says it is permanent", async () => {
      const calls = stubFetch(detail({ "POST /v1/machine-identities/machine_example/disable": () => machineJson({ status: "disabled" }) }));
      await openDetail();
      button("Disable identity").click();
      await settle();
      expect(dialog()!.textContent).toContain("cannot be enabled again");
      expect(dialog()!.textContent).toContain("Every credential issued to it stops authenticating at once");
      const confirm = dialogButton("Disable identity permanently") as HTMLButtonElement;
      expect(confirm.disabled).toBe(true);
      const typed = dialog()!.querySelector("input")!;
      typed.value = "GitHub Actions reporter";
      typed.dispatchEvent(new Event("input"));
      confirm.click();
      await settle(10);
      expect(writeCalls(calls)[0]!.url.pathname).toBe("/v1/machine-identities/machine_example/disable");
    });

    it("shows a disabled identity as final, with no way to act on it", async () => {
      stubFetch(detail({}, machineJson({ status: "disabled" })));
      await openDetail();
      expect(text()).toContain("This identity is disabled. That cannot be undone");
      expect(root.querySelector("form")).toBeNull();
      expect(button("Disable identity")).toBeUndefined();
    });

    it("gives a member the read-only view and requests nothing it could not use", async () => {
      const calls = stubFetch(detail());
      await openDetail("member");
      expect(root.querySelector("form")).toBeNull();
      expect(root.querySelector(".grants-table th:last-child")!.textContent).not.toBe("Action");
      expect([...root.querySelectorAll("button")].map((b) => b.textContent).filter((t) => /Revoke|Rotate|Disable|Issue/.test(t ?? ""))).toEqual([]);
      expect(calls.some((call) => call.url.pathname.endsWith("/grants") && call.url.searchParams.size === 0)).toBe(true);
    });

    it("explains a refusal by the server for lack of permission", async () => {
      stubFetch(detail({ "POST /v1/machine-identities/machine_example/disable": () => apiError(403, "access_denied") }));
      await openDetail();
      button("Disable identity").click();
      await settle();
      const typed = dialog()!.querySelector("input")!;
      typed.value = "GitHub Actions reporter";
      typed.dispatchEvent(new Event("input"));
      dialogButton("Disable identity permanently").click();
      await settle(10);
      expect(text()).toContain("You are not allowed to make this change");
    });
  });
});
