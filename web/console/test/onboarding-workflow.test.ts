// The guided onboarding workflow end to end, against a fake backend that keeps
// state: a record created by one step is read back by the next, the way the real
// server's records are. That is what makes interruption, resumption and reuse
// testable, not just the happy path.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { parseEnvironmentMetadata, parseServices } from "../src/api/contract";
import { Directory } from "../src/api/directory";
import { parseHash } from "../src/lib/router";
import { renderOnboarding } from "../src/pages/onboarding";
import { takeFlash } from "../src/ui/flash";
import { environments, page, runJson, services } from "./fixtures";
import { apiError, jsonResponse, resetDom, settle, stubFetch, type Handler, type Recorded } from "./helpers";
import { bindingJson, bindingPage, credentialJson, grantJson, machineJson } from "./platform-fixtures";
import { deriveDiagnostics } from "./diagnostics-fixtures";

type Rec = Record<string, any>;
const issuedValue = ["lpm1", "ISSUED", "VALUE", "0123456789"].join("_");
const bareService = { id: "svc_bare", revision: 1, slug: "bare", name: "Bare service", owning_team_id: "team_a", environment_ids: [], requestable_environment_ids: [] };

let root: HTMLElement;
let dispose: () => void = () => undefined;
const navigate = vi.fn<(hash: string) => void>();

function context(role: "admin" | "member" = "admin") {
  const directory = new Directory(parseServices([...services, bareService]), parseEnvironmentMetadata(environments));
  return { directory, role, navigate, refreshDirectory: async () => undefined };
}
const open = (hash: string, role: "admin" | "member" = "admin") => {
  dispose = renderOnboarding(root, context(role), parseHash(hash));
};

function fakeBackend(seed: { bindings?: Rec[]; identities?: Rec[]; grants?: Record<string, Rec[]>; credentials?: Record<string, Rec[]>; runs?: Rec[] } = {}) {
  const w = {
    bindings: [...(seed.bindings ?? [])],
    identities: [...(seed.identities ?? [])],
    grants: { ...(seed.grants ?? {}) } as Record<string, Rec[]>,
    credentials: { ...(seed.credentials ?? {}) } as Record<string, Rec[]>,
    runs: [...(seed.runs ?? [])],
    services: { svc_catalog: { ...services[0] }, svc_web: { ...services[1] }, svc_bare: { ...bareService } } as Record<string, Rec>,
    fail: new Set<string>(),
    eventCredential: "cred_1",
    seq: 100,
  };
  const next = (prefix: string): string => `${prefix}_${(w.seq += 1)}`;
  const routes: Record<string, Handler> = {};
  const failing = (key: string): Response | null => (w.fail.has(key) ? apiError(500, "internal_error") : null);
  const body = (request: Recorded): Rec => JSON.parse(request.body!);

  const register = (id: string): void => {
    w.grants[id] ??= [];
    w.credentials[id] ??= [];
    routes[`GET /v1/machine-identities/${id}/grants`] = () => failing(`GET grants ${id}`) ?? w.grants[id];
    routes[`GET /v1/machine-identities/${id}/credentials`] = () => failing(`GET credentials ${id}`) ?? w.credentials[id];
    routes[`GET /v1/machine-identities/${id}/reporting-diagnostics`] = (request) => {
      const fail = failing("GET diagnostics");
      if (fail) return fail;
      const serviceId = request.url.searchParams.get("service_id")!;
      const environmentId = request.url.searchParams.get("environment_id")!;
      const binding = w.bindings.find((b) => b.service_id === serviceId && b.environment_id === environmentId) ?? null;
      return deriveDiagnostics({ identity: w.identities.find((item) => item.id === id)!, grants: w.grants[id]!, credentials: w.credentials[id]!, binding, associated: (w.services[serviceId]?.environment_ids ?? []).includes(environmentId), serviceId, environmentId, runs: w.runs });
    };
    routes[`PUT /v1/machine-identities/${id}/source`] = (request) => {
      const fail = failing("PUT source");
      if (fail) return fail;
      const identity = w.identities.find((item) => item.id === id)!;
      identity.source = { system: body(request).system, instance: body(request).instance };
      return identity;
    };
    routes[`POST /v1/machine-identities/${id}/grants`] = (request) => {
      const fail = failing(`POST grant ${body(request).capability}`);
      if (fail) return fail;
      const grant = grantJson({ id: next("grant"), machine_identity_id: id, capability: body(request).capability, service_id: body(request).service_id, environment_id: body(request).environment_id ?? null });
      w.grants[id]!.push(grant);
      return jsonResponse(201, grant);
    };
    routes[`POST /v1/machine-identities/${id}/credentials`] = (request) => {
      const fail = failing("POST credential");
      if (fail) return fail;
      const credential = credentialJson({ id: next("cred"), machine_identity_id: id, grant_ids: body(request).grant_ids, expires_at: body(request).expires_at, secret: undefined, verifier: undefined });
      w.credentials[id]!.push(credential);
      return jsonResponse(201, { credential, secret: issuedValue });
    };
  };

  Object.assign(routes, {
    "GET /v1/services/svc_catalog": () => w.services.svc_catalog,
    "GET /v1/services/svc_web": () => w.services.svc_web,
    "GET /v1/services/svc_bare": () => failing("GET service") ?? w.services.svc_bare,
    // The lifecycle contract: an optimistic revision, 409 when stale even if the change is present, 200 without a bump when it already holds.
    "POST /v1/services/svc_bare/environments": (request: Recorded) => {
      const fail = failing("POST associate");
      if (fail) return fail;
      const current = w.services.svc_bare!;
      if (body(request).expected_revision !== current.revision) return apiError(409, "conflict");
      if (current.environment_ids.includes(body(request).environment_id)) return current;
      current.environment_ids = [...current.environment_ids, body(request).environment_id];
      current.revision += 1;
      return current;
    },
    "GET /v1/deployment-observations/obs_example/events": () => page([{ event_id: "started", sequence: 1, kind: "started", reported: { occurred_at: "2026-12-05T10:00:00Z", data: {} }, derived: { received_at: "2026-12-05T10:00:01Z", ingest_seq: 1, flags: [] }, identity: { reporter_id: "machine_1", credential_id: w.eventCredential } }]),
    "GET /v1/destination-bindings": (request: Recorded) => {
      const serviceId = request.url.searchParams.get("service_id");
      return failing("GET bindings") ?? bindingPage(w.bindings.filter((binding) => !serviceId || binding.service_id === serviceId));
    },
    "POST /v1/destination-bindings": (request: Recorded) => {
      const fail = failing("POST binding");
      if (fail) return fail;
      if (w.bindings.some((binding) => binding.service_id === body(request).service_id && binding.environment_id === body(request).environment_id)) return apiError(409, "conflict");
      const created = bindingJson({ id: next("binding"), service_id: body(request).service_id, environment_id: body(request).environment_id, destination_type: body(request).destination_type, locator: body(request).locator, enabled: body(request).enabled, revision: 1 });
      w.bindings.push(created);
      return jsonResponse(201, created);
    },
    "GET /v1/machine-identities": () => failing("GET identities") ?? w.identities,
    "POST /v1/machine-identities": (request: Recorded) => {
      const fail = failing("POST identity");
      if (fail) return fail;
      const created = machineJson({ id: next("machine"), name: body(request).name, source: null, last_used_at: null, last_reported_at: null });
      w.identities.push(created);
      register(created.id);
      return jsonResponse(201, created);
    },
    "GET /v1/deployment-observations": (request: Recorded) => failing("GET runs") ?? page(w.runs.filter((run) => (!request.url.searchParams.get("environment_id") || run.derived.environment_id === request.url.searchParams.get("environment_id")) && run.derived.service_id === request.url.searchParams.get("service_id"))),
  });
  for (const identity of w.identities) register(identity.id);
  return { w, routes, register };
}

const text = () => root.textContent ?? "";
const step = (id: string) => root.querySelector<HTMLElement>(`section[data-step="${id}"]`)!;
const stateOf = (id: string) => step(id).querySelector(".pill")!.textContent;
const dialog = () => document.querySelector<HTMLElement>('[role="dialog"]');
const dialogButton = (label: string) => [...dialog()!.querySelectorAll("button")].find((b) => b.textContent === label)!;
const field = (scope: ParentNode, name: string) => scope.querySelector<HTMLInputElement | HTMLSelectElement>(`[name="${name}"]`)!;
const fill = (scope: ParentNode, name: string, value: string) => {
  const control = field(scope, name);
  control.value = value;
  control.dispatchEvent(new Event("input", { bubbles: true }));
  control.dispatchEvent(new Event("change", { bubbles: true }));
};
const submit = async (scope: ParentNode, selector = "form") => {
  scope.querySelector<HTMLFormElement>(selector)!.dispatchEvent(new Event("submit", { cancelable: true }));
  await settle(12);
};
const writes = (calls: Recorded[]) => calls.filter((call) => call.method !== "GET");
const writePaths = (calls: Recorded[]) => writes(calls).map((call) => `${call.method} ${call.url.pathname}`);
const body = (call: Recorded) => JSON.parse(call.body!);
const storage = () => JSON.stringify({ local: { ...localStorage }, session: { ...sessionStorage }, state: history.state, title: document.title, cookie: document.cookie });

const k8sBinding = (overrides: Rec = {}) => bindingJson({ id: "binding_k8s", service_id: "svc_web", environment_id: "env_dev", destination_type: "kubernetes", locator: { cluster_id: "homelab-k3s", namespace: "sites", workload_kind: "deployment", workload_name: "website" }, revision: 2, ...overrides });
const reporter = (overrides: Rec = {}) => machineJson({ id: "machine_1", name: "Web reporter", ...overrides });
const reportGrant = (overrides: Rec = {}) => grantJson({ id: "grant_report", machine_identity_id: "machine_1", service_id: "svc_web", environment_id: "env_dev", ...overrides });
const releaseGrant = () => grantJson({ id: "grant_release", machine_identity_id: "machine_1", capability: "release.register", service_id: "svc_web", environment_id: null });

beforeEach(() => {
  resetDom();
  document.cookie = "launchpad_csrf=csrf-1; path=/";
  root = document.createElement("div");
  document.body.append(root);
  navigate.mockReset();
  takeFlash();
});
afterEach(() => {
  dispose();
  dispose = () => undefined;
  vi.useRealTimers();
  resetDom();
  takeFlash();
  vi.unstubAllGlobals();
});

describe("choosing a service", () => {
  it("lists the services, shows the eight steps in advance, and opens the workflow for the one chosen", async () => {
    stubFetch({});
    open("#/onboarding");
    expect([...root.querySelectorAll(".stepper .step-label")].map((label) => label.textContent)).toHaveLength(8);
    expect(text()).toContain("Observed mode means Launchpad records what your pipeline reports");
    expect(text()).toContain("does not run, approve or verify it");
    const select = root.querySelector<HTMLSelectElement>('[name="onboarding_service"]')!;
    expect([...select.options].map((o) => o.textContent)).toEqual(["Choose a service", "Bare service", "Catalog API", "Web frontend"]);
    await submit(root);
    expect(navigate).not.toHaveBeenCalled();
    expect(text()).toContain("Choose a service.");
    select.value = "svc_web";
    await submit(root);
    expect(navigate).toHaveBeenCalledWith("#/onboarding/svc_web");
  });

  it("offers to register a service, and warns that an existing one needs an environment", async () => {
    stubFetch({});
    open("#/onboarding");
    expect(root.querySelector('a[href="#/services/new"]')).not.toBeNull();
    expect(text()).toContain("cannot be onboarded yet");
  });

  it("is for administrators: a member gets an explanation and no request is made", async () => {
    const calls = stubFetch({});
    open("#/onboarding", "member");
    open("#/onboarding/svc_web", "member");
    await settle();
    expect(text()).toContain("Onboarding is for administrators");
    expect(root.querySelector("form")).toBeNull();
    expect(calls).toHaveLength(0);
  });
});

describe("a service with one environment, starting from nothing", () => {
  it("reads its records, continues with the only environment, and starts at the destination", async () => {
    const { routes } = fakeBackend();
    const calls = stubFetch(routes);
    open("#/onboarding/svc_web");
    await settle(15);
    expect(root.querySelector("h2")!.textContent).toBe("Onboard Web frontend into observed mode");
    expect(window.location.hash).toBe("#/onboarding/svc_web?environment_id=env_dev");
    expect(["service", "environment", "destination", "identity", "grants", "credential", "reporting", "observation"].map(stateOf)).toEqual(["Done", "Done", "Next", "Not yet", "Not yet", "Not yet", "Not yet", "Not yet"]);
    expect(root.querySelector('.stepper [aria-current="step"]')!.getAttribute("data-step")).toBe("destination");
    expect(writes(calls)).toHaveLength(0);
    // Every record the steps depend on was read first.
    const reads = calls.map((call) => call.url.pathname);
    for (const path of ["/v1/services/svc_web", "/v1/destination-bindings", "/v1/machine-identities"]) expect(reads).toContain(path);
    // The arbitrary newest-reports search is gone: reporting history comes from the diagnostics, and only once an identity is chosen.
    expect(reads).not.toContain("/v1/deployment-observations");
  });

  it("says in the banner what observed mode is, and that nothing is verified", async () => {
    stubFetch(fakeBackend().routes);
    open("#/onboarding/svc_web");
    await settle(15);
    expect(root.querySelector(".registered-banner")!.textContent).toContain("does not build, deploy, approve or verify anything");
    expect(root.querySelector(".registered-banner")!.textContent).toContain("existing deployment keeps working");
    expect(root.querySelector(".registered-banner")!.textContent).toContain("not checked against the real infrastructure");
  });
});

describe("destination step", () => {
  it("registers a Kubernetes destination for the chosen pair and moves on to the identity step", async () => {
    const backend = fakeBackend();
    const calls = stubFetch(backend.routes);
    open("#/onboarding/svc_web");
    await settle(15);
    const scope = step("destination");
    fill(scope, "destination_type", "kubernetes");
    fill(scope, "cluster_id", "homelab-k3s");
    fill(scope, "namespace", "sites");
    fill(scope, "workload_kind", "deployment");
    fill(scope, "workload_name", "website");
    await submit(scope);
    expect(writePaths(calls)).toEqual(["POST /v1/destination-bindings"]);
    expect(body(writes(calls)[0]!)).toMatchObject({ service_id: "svc_web", environment_id: "env_dev", destination_type: "kubernetes" });
    expect(stateOf("destination")).toBe("Done");
    expect(stateOf("identity")).toBe("Next");
    expect(text()).toContain("Launchpad did not check that it exists");
  });

  it("reuses a destination that already exists: no form, no write, and its type shown", async () => {
    const backend = fakeBackend({ bindings: [k8sBinding()] });
    const calls = stubFetch(backend.routes);
    open("#/onboarding/svc_web");
    await settle(15);
    expect(stateOf("destination")).toBe("Done");
    expect(step("destination").querySelector("form")).toBeNull();
    expect(step("destination").textContent).toContain("kubernetes");
    expect(step("destination").textContent).toContain("Registered configuration, not verified infrastructure");
    expect(writes(calls)).toHaveLength(0);
  });

  it("offers a revise link, not a second destination, when the existing one is disabled", async () => {
    stubFetch(fakeBackend({ bindings: [k8sBinding({ enabled: false })] }).routes);
    open("#/onboarding/svc_web");
    await settle(15);
    expect(stateOf("destination")).toBe("Next");
    expect(step("destination").querySelector("form")).toBeNull();
    expect(step("destination").querySelector('a[href="#/destinations/binding_k8s/edit"]')).not.toBeNull();
    expect(step("destination").textContent).toContain("disabled");
  });

  it("adopts a destination created in the meantime instead of failing: a duplicate is refused and the page shows what exists", async () => {
    const backend = fakeBackend();
    const calls = stubFetch(backend.routes);
    open("#/onboarding/svc_web");
    await settle(15);
    // Someone else registers it after this page loaded.
    backend.w.bindings.push(k8sBinding());
    const scope = step("destination");
    fill(scope, "destination_type", "kubernetes");
    fill(scope, "cluster_id", "homelab-k3s");
    fill(scope, "namespace", "sites");
    fill(scope, "workload_kind", "deployment");
    fill(scope, "workload_name", "website");
    await submit(scope);
    expect(text()).toContain("already have a destination");
    [...root.querySelectorAll("button")].find((b) => b.textContent === "Reload progress")!.click();
    await settle(15);
    expect(stateOf("destination")).toBe("Done");
    expect(writes(calls)).toHaveLength(1);
  });

  it("will not create anything when a read fails, because a failed read must not look like an empty one", async () => {
    const backend = fakeBackend();
    backend.w.fail.add("GET identities");
    const calls = stubFetch(backend.routes);
    open("#/onboarding/svc_web");
    await settle(15);
    expect(root.querySelector(".state-error")).not.toBeNull();
    expect(root.querySelector("form")).toBeNull();
    expect(writes(calls)).toHaveLength(0);
    backend.w.fail.clear();
    [...root.querySelectorAll("button")].find((b) => b.textContent === "Try again")!.click();
    await settle(15);
    expect(step("destination")).not.toBeNull();
  });

  it("shows the unauthorized state when the server refuses the administrator reads", async () => {
    const backend = fakeBackend();
    backend.routes["GET /v1/machine-identities"] = () => apiError(403, "access_denied");
    stubFetch(backend.routes);
    open("#/onboarding/svc_web");
    await settle(15);
    expect(root.querySelector(".state-forbidden")).not.toBeNull();
    expect(root.querySelector("form")).toBeNull();
  });
});

describe("environments", () => {
  it("asks which environment, from the service's own environments, and keeps the choice in the address", async () => {
    stubFetch(fakeBackend().routes);
    open("#/onboarding/svc_catalog");
    await settle(15);
    expect(stateOf("environment")).toBe("Next");
    const select = field(step("environment"), "onboarding_environment") as HTMLSelectElement;
    expect([...select.options].map((o) => o.textContent)).toEqual(["Choose an environment", "Development", "Production"]);
    expect(window.location.hash).toBe("");
    fill(step("environment"), "onboarding_environment", "env_prod");
    await settle();
    expect(window.location.hash).toBe("#/onboarding/svc_catalog?environment_id=env_prod");
    expect(stateOf("environment")).toBe("Done");
    expect(stateOf("destination")).toBe("Next");
  });

  it("resumes at the chosen environment when the address already names it", async () => {
    const backend = fakeBackend({ bindings: [bindingJson({ id: "binding_dev", service_id: "svc_catalog", environment_id: "env_dev" })] });
    stubFetch(backend.routes);
    open("#/onboarding/svc_catalog?environment_id=env_dev");
    await settle(15);
    expect(stateOf("destination")).toBe("Done");
    dispose();
    open("#/onboarding/svc_catalog?environment_id=env_prod");
    await settle(15);
    expect(stateOf("destination")).toBe("Next");
  });

  describe("a service with no environment yet", () => {
    const form = () => step("environment").querySelector("form")!;

    it("offers to associate an existing environment, as the current step, not a dead end", async () => {
      stubFetch(fakeBackend().routes);
      open("#/onboarding/svc_bare");
      await settle(15);
      expect(stateOf("environment")).toBe("Next");
      expect(step("environment").textContent).toContain("has no environments yet");
      expect(step("environment").textContent).toContain("Associating is permanent");
      expect([...(field(form(), "associate_environment") as HTMLSelectElement).options].map((o) => o.textContent)).toEqual(["Choose an environment", "Development", "Production"]);
      expect(stateOf("destination")).toBe("Not yet");
    });

    it("asks for confirmation that says what association does and cannot do, and writes nothing on cancel", async () => {
      const calls = stubFetch(fakeBackend().routes);
      open("#/onboarding/svc_bare");
      await settle(15);
      fill(form(), "associate_environment", "env_dev");
      await submit(step("environment"));
      expect(dialog()!.textContent).toContain("Associate Development with Bare service?");
      expect(dialog()!.textContent).toContain("It cannot be undone");
      expect(dialog()!.textContent).toContain("environment-wide grant that already exists");
      expect(dialog()!.textContent).toContain("No destination, release, credential or deployment is created");
      dialogButton("Cancel").click();
      await settle();
      expect(writes(calls)).toHaveLength(0);
    });

    it("sends the revision it read, refreshes authoritative progress and moves on with the new environment chosen", async () => {
      const backend = fakeBackend();
      const calls = stubFetch(backend.routes);
      open("#/onboarding/svc_bare");
      await settle(15);
      fill(form(), "associate_environment", "env_dev");
      await submit(step("environment"));
      dialogButton("Associate environment").click();
      await settle(15);
      expect(writePaths(calls)).toEqual(["POST /v1/services/svc_bare/environments"]);
      expect(body(writes(calls)[0]!)).toEqual({ expected_revision: 1, environment_id: "env_dev" });
      expect(backend.w.services.svc_bare!.revision).toBe(2);
      expect(window.location.hash).toBe("#/onboarding/svc_bare?environment_id=env_dev");
      expect(stateOf("environment")).toBe("Done");
      expect(stateOf("destination")).toBe("Next");
      expect(root.querySelector(".onboarding-notice")!.textContent).toContain("Development is now associated with Bare service");
    });

    it("does not overwrite a newer change: a stale revision is refused, nothing is retried, and the page shows the current state", async () => {
      const backend = fakeBackend();
      const calls = stubFetch(backend.routes);
      open("#/onboarding/svc_bare");
      await settle(15);
      // Someone else associates Production after this page loaded.
      backend.w.services.svc_bare!.environment_ids = ["env_prod"];
      backend.w.services.svc_bare!.revision = 2;
      fill(form(), "associate_environment", "env_dev");
      await submit(step("environment"));
      dialogButton("Associate environment").click();
      await settle(15);
      expect(writePaths(calls)).toEqual(["POST /v1/services/svc_bare/environments"]);
      expect(root.querySelector(".onboarding-notice")!.textContent).toContain("changed while you were editing it (revision 1, now 2)");
      expect(root.querySelector(".onboarding-notice")!.textContent).toContain("Nothing was saved");
      // The refreshed service now has Production, and Development was not added.
      expect(backend.w.services.svc_bare!.environment_ids).toEqual(["env_prod"]);
      // The service now has exactly one environment, so the refreshed page continues with it, not with the one that was refused.
      expect(window.location.hash).toBe("#/onboarding/svc_bare?environment_id=env_prod");
      expect(stateOf("environment")).toBe("Done");
      expect(step("environment").textContent).toContain("Production");
    });

    it("treats a stale revision as a conflict even when the same change is already present", async () => {
      const backend = fakeBackend();
      const calls = stubFetch(backend.routes);
      open("#/onboarding/svc_bare");
      await settle(15);
      backend.w.services.svc_bare!.environment_ids = ["env_dev"];
      backend.w.services.svc_bare!.revision = 2;
      fill(form(), "associate_environment", "env_dev");
      await submit(step("environment"));
      dialogButton("Associate environment").click();
      await settle(15);
      expect(writes(calls)).toHaveLength(1);
      expect(root.querySelector(".onboarding-notice")!.textContent).toContain("Nothing was saved");
      expect(backend.w.services.svc_bare!.revision).toBe(2);
      expect(window.location.hash).toBe("#/onboarding/svc_bare?environment_id=env_dev");
    });

    it("explains a refusal for lack of permission without changing anything", async () => {
      const backend = fakeBackend();
      backend.routes["POST /v1/services/svc_bare/environments"] = () => apiError(403, "access_denied");
      stubFetch(backend.routes);
      open("#/onboarding/svc_bare");
      await settle(15);
      fill(form(), "associate_environment", "env_dev");
      await submit(step("environment"));
      dialogButton("Associate environment").click();
      await settle(15);
      expect(text()).toContain("Only organization administrators can associate an environment");
      expect(stateOf("environment")).toBe("Next");
    });

    it("says what to do when no environment exists at all, and never offers an empty form", async () => {
      stubFetch(fakeBackend().routes);
      const directory = new Directory(parseServices([...services, bareService]), []);
      dispose = renderOnboarding(root, { directory, role: "admin", navigate, refreshDirectory: async () => undefined }, parseHash("#/onboarding/svc_bare"));
      await settle(15);
      expect(step("environment").textContent).toContain("No environments exist in this organization yet");
      expect(step("environment").querySelector('a[href="#/delivery"]')).not.toBeNull();
      expect(step("environment").querySelector("select")).toBeNull();
    });
  });

  describe("a service that already has environments", () => {
    it("offers to associate another one, listing only the ones not yet associated", async () => {
      stubFetch(fakeBackend().routes);
      open("#/onboarding/svc_web");
      await settle(15);
      const disclosure = step("environment").querySelector("details")!;
      expect(disclosure.querySelector("summary")!.textContent).toBe("Associate another environment");
      expect([...(field(disclosure, "associate_environment") as HTMLSelectElement).options].map((o) => o.textContent)).toEqual(["Choose an environment", "Production"]);
    });

    it("says so when every environment is already associated", async () => {
      stubFetch(fakeBackend().routes);
      open("#/onboarding/svc_catalog");
      await settle(15);
      expect(step("environment").textContent).toContain("Every environment that exists is already associated");
      expect(step("environment").querySelector("details")).toBeNull();
    });
  });

  it("has no control that removes an environment anywhere in the workflow", async () => {
    stubFetch(fakeBackend().routes);
    for (const hash of ["#/onboarding/svc_web", "#/onboarding/svc_bare", "#/onboarding/svc_catalog"]) {
      open(hash);
      await settle(15);
      expect([...root.querySelectorAll("button, a")].map((el) => el.textContent).filter((label) => /remov|detach|disassociat|delete/i.test(label ?? ""))).toEqual([]);
      dispose();
    }
  });

  it("never invents an environment-association request outside the documented route", async () => {
    const calls = stubFetch(fakeBackend().routes);
    open("#/onboarding/svc_bare");
    await settle(15);
    expect(calls.filter((call) => call.method !== "GET")).toEqual([]);
    expect(calls.some((call) => call.method === "PUT" || call.method === "PATCH" || call.method === "DELETE")).toBe(false);
  });
});

describe("machine identity step", () => {
  const withDestination = (extra: Parameters<typeof fakeBackend>[0] = {}) => fakeBackend({ bindings: [k8sBinding()], ...extra });

  it("creates an identity and registers its source, after confirming the source is permanent", async () => {
    const backend = withDestination();
    const calls = stubFetch(backend.routes);
    open("#/onboarding/svc_web");
    await settle(15);
    const scope = step("identity");
    expect((scope.querySelector("details") as HTMLDetailsElement).open).toBe(true);
    fill(scope, "ci_system", "github-actions");
    expect((field(scope, "instance") as HTMLInputElement).value).toBe("github.com");
    await submit(scope);
    expect(dialog()!.textContent).toContain("permanent source");
    expect(dialog()!.textContent).toContain("never be changed");
    dialogButton("Cancel").click();
    await settle();
    expect(writes(calls)).toHaveLength(0);
    await submit(scope);
    dialogButton("Create identity").click();
    await settle(15);
    expect(writePaths(calls)).toEqual(["POST /v1/machine-identities", expect.stringMatching(/^PUT \/v1\/machine-identities\/machine_\d+\/source$/)]);
    expect(body(writes(calls)[0]!)).toEqual({ name: "Web frontend reporter" });
    expect(body(writes(calls)[1]!)).toEqual({ system: "github-actions", instance: "github.com" });
    expect(stateOf("identity")).toBe("Done");
    expect(window.location.hash).toContain("machine_id=machine_");
    expect(stateOf("grants")).toBe("Next");
  });

  it("refuses a name that is already taken, instead of creating a second identity", async () => {
    const backend = withDestination({ identities: [reporter({ source: null })] });
    const calls = stubFetch(backend.routes);
    open("#/onboarding/svc_web");
    await settle(15);
    const scope = step("identity");
    fill(scope, "identity_name", "  web REPORTER ");
    await submit(scope, "details form");
    expect(dialog()).toBeNull();
    expect(text()).toContain("An identity named “Web reporter” already exists");
    expect(writes(calls)).toHaveLength(0);
  });

  it("selects an existing identity instead of creating one, and records the choice in the address", async () => {
    const backend = withDestination({ identities: [reporter()] });
    const calls = stubFetch(backend.routes);
    open("#/onboarding/svc_web");
    await settle(15);
    const select = field(step("identity"), "onboarding_identity") as HTMLSelectElement;
    expect([...select.options].map((o) => o.textContent)).toEqual(["Choose an identity", "Web reporter (github-actions · github.com)"]);
    expect((step("identity").querySelector("details") as HTMLDetailsElement).open).toBe(false);
    fill(step("identity"), "onboarding_identity", "machine_1");
    await settle();
    expect(window.location.hash).toBe("#/onboarding/svc_web?environment_id=env_dev&machine_id=machine_1");
    expect(stateOf("identity")).toBe("Done");
    expect(writes(calls)).toHaveLength(0);
  });

  it("resumes with the identity that already reports for this pair, without being asked", async () => {
    const backend = withDestination({ identities: [reporter()], grants: { machine_1: [reportGrant()] } });
    stubFetch(backend.routes);
    open("#/onboarding/svc_web");
    await settle(15);
    expect(stateOf("identity")).toBe("Done");
    expect(stateOf("grants")).toBe("Done");
    expect(stateOf("credential")).toBe("Next");
    expect((field(step("identity"), "onboarding_identity") as HTMLSelectElement).selectedOptions[0]!.textContent).toContain("already holds the reporting grant here");
  });

  it("marks disabled identities as unusable by not offering them", async () => {
    stubFetch(withDestination({ identities: [reporter({ status: "disabled" })] }).routes);
    open("#/onboarding/svc_web");
    await settle(15);
    expect(root.querySelector('[name="onboarding_identity"]')).toBeNull();
  });

  it("recovers from a failure between creating the identity and registering its source, without creating another", async () => {
    const backend = withDestination();
    backend.w.fail.add("PUT source");
    const calls = stubFetch(backend.routes);
    open("#/onboarding/svc_web");
    await settle(15);
    const scope = step("identity");
    await submit(scope);
    dialogButton("Create identity").click();
    await settle(15);
    expect(writePaths(calls).filter((path) => path === "POST /v1/machine-identities")).toHaveLength(1);
    expect(root.querySelector(".onboarding-notice")!.textContent).toContain("was created, but its source could not be registered");
    expect(root.querySelector(".onboarding-notice")!.textContent).toContain("Do not create another");
    // The new identity is selected and now asks only for its source.
    expect(stateOf("identity")).toBe("Next");
    expect(step("identity").textContent).toContain("has no source yet");
    backend.w.fail.clear();
    const sourceForm = [...step("identity").querySelectorAll("form")].find((form) => form.textContent!.includes("has no source yet"))!;
    fill(sourceForm, "ci_system", "github-actions");
    await submit(sourceForm.parentElement!, "form");
    dialogButton("Register source").click();
    await settle(15);
    expect(writePaths(calls).filter((path) => path === "POST /v1/machine-identities")).toHaveLength(1);
    expect(stateOf("identity")).toBe("Done");
  });
});

describe("grants step", () => {
  const ready = (extra: Parameters<typeof fakeBackend>[0] = {}) => fakeBackend({ bindings: [k8sBinding()], identities: [reporter()], ...extra });
  const open1 = async () => {
    open("#/onboarding/svc_web?environment_id=env_dev&machine_id=machine_1");
    await settle(15);
  };

  it("adds exactly the reporting grant for this pair, and the optional release grant for the service", async () => {
    const backend = ready();
    const calls = stubFetch(backend.routes);
    await open1();
    expect(stateOf("grants")).toBe("Next");
    expect(step("grants").textContent).toContain("report deployments");
    expect(step("grants").textContent).toContain("in Development");
    await submit(step("grants"));
    const bodies = writes(calls).map(body);
    expect(bodies).toEqual([
      { capability: "deployment.observation.report", service_id: "svc_web", environment_id: "env_dev" },
      { capability: "release.register", service_id: "svc_web" },
    ]);
    expect(stateOf("grants")).toBe("Done");
    expect(stateOf("credential")).toBe("Next");
  });

  it("can skip the optional release grant", async () => {
    const calls = stubFetch(ready().routes);
    await open1();
    (field(step("grants"), "also_release") as HTMLInputElement).checked = false;
    await submit(step("grants"));
    expect(writes(calls).map(body)).toEqual([{ capability: "deployment.observation.report", service_id: "svc_web", environment_id: "env_dev" }]);
  });

  it("creates only what is missing when revisited, never a duplicate", async () => {
    const calls = stubFetch(ready({ grants: { machine_1: [reportGrant()] } }).routes);
    await open1();
    expect(stateOf("grants")).toBe("Done");
    expect(step("grants").textContent).toContain("Done: report deployments");
    expect(step("grants").textContent).toContain("Recommended: register releases");
    await submit(step("grants"));
    expect(writes(calls).map(body)).toEqual([{ capability: "release.register", service_id: "svc_web" }]);
  });

  it("does nothing at all when both grants already exist", async () => {
    const calls = stubFetch(ready({ grants: { machine_1: [reportGrant(), releaseGrant()] } }).routes);
    await open1();
    expect(step("grants").querySelector("form")).toBeNull();
    expect(writes(calls)).toHaveLength(0);
  });

  it("does not offer a grant for the wrong environment as the right one", async () => {
    stubFetch(ready({ grants: { machine_1: [reportGrant({ environment_id: "env_prod" })] } }).routes);
    await open1();
    expect(stateOf("grants")).toBe("Next");
  });

  it("recovers from a failure after the first grant: reloads, and the retry adds only the missing one", async () => {
    const backend = ready();
    backend.w.fail.add("POST grant release.register");
    const calls = stubFetch(backend.routes);
    await open1();
    await submit(step("grants"));
    expect(root.querySelector(".onboarding-notice")!.textContent).toContain("1 grant was added, but the next one failed");
    expect(stateOf("grants")).toBe("Done");
    backend.w.fail.clear();
    await submit(step("grants"));
    expect(writes(calls).map((call) => body(call).capability)).toEqual(["deployment.observation.report", "release.register", "release.register"]);
  });

  it("will not create grants for an identity whose grants could not be read", async () => {
    const backend = ready();
    backend.w.fail.add("GET grants machine_1");
    const calls = stubFetch(backend.routes);
    await open1();
    expect(step("grants").textContent).toContain("could not be read");
    expect(step("grants").querySelector("form")).toBeNull();
    expect(writes(calls)).toHaveLength(0);
  });
});

describe("credential step", () => {
  const ready = (extra: Parameters<typeof fakeBackend>[0] = {}) => fakeBackend({ bindings: [k8sBinding()], identities: [reporter()], grants: { machine_1: [reportGrant(), releaseGrant()] }, ...extra });
  const open1 = async () => {
    open("#/onboarding/svc_web?environment_id=env_dev&machine_id=machine_1");
    await settle(15);
  };

  it("issues a credential that carries only the reporting and release grants, and shows the secret once", async () => {
    const calls = stubFetch(ready().routes);
    await open1();
    expect(stateOf("credential")).toBe("Next");
    await submit(step("credential"));
    const issue = writes(calls)[0]!;
    expect(issue.url.pathname).toBe("/v1/machine-identities/machine_1/credentials");
    expect(body(issue).grant_ids).toEqual(["grant_report", "grant_release"]);
    expect(body(issue).expires_at).toMatch(/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/);
    const panel = root.querySelector("[data-secret-panel]")!;
    expect(panel.textContent).toContain(issuedValue);
    expect(panel.textContent).toContain("only time the secret is shown");
    expect(document.activeElement).toBe(panel.querySelector("code"));
  });

  it("holds the later steps until the person says the secret is stored", async () => {
    stubFetch(ready().routes);
    await open1();
    await submit(step("credential"));
    expect(stateOf("credential")).toBe("Done");
    for (const id of ["reporting", "observation"]) expect(step(id).textContent).toContain("copy the credential's secret and press “I have stored it” first");
    expect(step("reporting").querySelector(".reporting-config")).toBeNull();
    [...root.querySelectorAll("button")].find((b) => b.textContent!.includes("Hide the secret"))!.click();
    expect(root.querySelector("[data-secret-panel]")).toBeNull();
    expect(step("reporting").querySelector(".reporting-config")).not.toBeNull();
    expect(root.innerHTML).not.toContain(issuedValue);
  });

  it("keeps the secret out of storage, the address, the title and the console, and out of the generated configuration", async () => {
    const log = vi.spyOn(console, "log");
    const warn = vi.spyOn(console, "warn");
    const error = vi.spyOn(console, "error");
    stubFetch(ready().routes);
    await open1();
    await submit(step("credential"));
    expect(storage()).not.toContain(issuedValue);
    expect(window.location.href).not.toContain(issuedValue);
    expect(root.innerHTML.split(issuedValue)).toHaveLength(2);
    [...root.querySelectorAll("button")].find((b) => b.textContent!.includes("Hide the secret"))!.click();
    expect(document.body.innerHTML).not.toContain(issuedValue);
    for (const spy of [log, warn, error]) expect(JSON.stringify(spy.mock.calls)).not.toContain(issuedValue);
    log.mockRestore();
    warn.mockRestore();
    error.mockRestore();
  });

  it("erases the secret if the person leaves, and a later visit has only metadata", async () => {
    stubFetch(ready().routes);
    await open1();
    await submit(step("credential"));
    dispose();
    expect(document.body.innerHTML).not.toContain(issuedValue);
    open("#/onboarding/svc_web?environment_id=env_dev&machine_id=machine_1");
    await settle(15);
    expect(document.body.innerHTML).not.toContain(issuedValue);
    expect(stateOf("credential")).toBe("Done");
    expect(step("credential").textContent).toContain("cannot be shown again");
  });

  it("does not issue a second credential when one already carries the reporting grant", async () => {
    const calls = stubFetch(ready({ credentials: { machine_1: [credentialJson({ id: "cred_old", machine_identity_id: "machine_1", grant_ids: ["grant_report"], secret: undefined, verifier: undefined })] } }).routes);
    await open1();
    expect(stateOf("credential")).toBe("Done");
    expect(step("credential").querySelector("form")).toBeNull();
    expect(step("credential").textContent).toContain("1 active credential already carries the reporting grant");
    expect(step("credential").textContent).toContain("issue a new credential");
    expect(writes(calls)).toHaveLength(0);
  });

  it("issues again if the only credential was revoked or has expired", async () => {
    stubFetch(ready({ credentials: { machine_1: [credentialJson({ id: "cred_a", grant_ids: ["grant_report"], revoked_at: "2026-12-01T00:00:00Z", secret: undefined }), credentialJson({ id: "cred_b", grant_ids: ["grant_report"], expires_at: "2020-01-01T00:00:00Z", secret: undefined })] } }).routes);
    await open1();
    expect(stateOf("credential")).toBe("Next");
    expect(step("credential").querySelector("form")).not.toBeNull();
  });

  it("will not issue when the credentials could not be read, which could create a second one", async () => {
    const backend = ready();
    backend.w.fail.add("GET credentials machine_1");
    const calls = stubFetch(backend.routes);
    await open1();
    expect(step("credential").textContent).toContain("could not be read");
    expect(step("credential").querySelector("form")).toBeNull();
    expect(writes(calls)).toHaveLength(0);
  });

  it("validates the lifetime and reports a refusal without showing a secret", async () => {
    const backend = ready();
    backend.w.fail.add("POST credential");
    stubFetch(backend.routes);
    await open1();
    fill(step("credential"), "days", "120");
    await submit(step("credential"));
    expect(text()).toContain("Enter between 1 and 89 days.");
    fill(step("credential"), "days", "30");
    await submit(step("credential"));
    expect(root.querySelector("[data-secret-panel]")).toBeNull();
    expect(step("credential").querySelector(".form-error [role=alert]")).not.toBeNull();
  });
});

describe("reporter configuration step", () => {
  const done = (binding: Rec, system = "github-actions", instance = "github.com") =>
    fakeBackend({ bindings: [binding], identities: [reporter({ source: { system, instance } })], grants: { machine_1: [reportGrant()] }, credentials: { machine_1: [credentialJson({ id: "cred_1", machine_identity_id: "machine_1", grant_ids: ["grant_report"], secret: undefined, verifier: undefined })] } });
  const openFor = async (backend: ReturnType<typeof fakeBackend>, hash = "#/onboarding/svc_web?environment_id=env_dev&machine_id=machine_1") => {
    stubFetch(backend.routes);
    open(hash);
    await settle(15);
  };
  const blocks = () => Object.fromEntries([...step("reporting").querySelectorAll(".config-block")].map((block) => [block.querySelector("h4")!.textContent, block.querySelector("pre")?.textContent ?? ""]));

  it("presents the target file, variables, CI step and credential check, all without a secret", async () => {
    await openFor(done(k8sBinding()));
    expect(stateOf("reporting")).toBe("Next");
    const found = blocks();
    const target = JSON.parse(found["Target file: ci/launchpad-target.json"]!);
    expect(target.header.destination).toEqual({ type: "kubernetes", locator: k8sBinding().locator });
    expect(target.header.binding).toEqual({ id: "binding_k8s", revision: 2 });
    expect(target.header.source).toEqual({ system: "github-actions", instance: "github.com" });
    expect(found["GitHub Actions step"]).toContain("${{ secrets.LAUNCHPAD_MACHINE_CREDENTIAL }}");
    expect(found["Check the credential and source"]).toBe("launchpad-report identity");
    expect(step("reporting").textContent).toContain(window.location.origin);
    expect(step("reporting").textContent).toContain("set in the CI secret store");
    expect(step("reporting").innerHTML).not.toMatch(/lpm1/);
  });

  it("explains that a failed report never has to block a deployment", async () => {
    await openFor(done(k8sBinding()));
    const note = step("reporting").querySelector(".registered-banner")!.textContent!;
    expect(note).toContain("A failed report never has to block a deployment");
    expect(note).toContain("returns that command's own exit status");
    expect(note).toContain("unsets the credential and runs the deployment as before");
    expect(note).toContain("Do not make a deployment wait on Launchpad");
  });

  it("has the pieces for ECS and S3 workloads too", async () => {
    await openFor(done(bindingJson({ id: "binding_ecs", service_id: "svc_web", environment_id: "env_dev", destination_type: "aws-ecs", revision: 1 })));
    expect(blocks()["GitHub Actions step"]).toContain("./ci/deploy-ecs");
    dispose();
    await openFor(done(bindingJson({ id: "binding_s3", service_id: "svc_web", environment_id: "env_dev", destination_type: "aws-s3", locator: { account_id: "123456789012", region: "us-east-1", bucket: "example-site", prefix: "www" }, revision: 5 })));
    expect(blocks()["GitHub Actions step"]).toContain("--object-version");
    expect(JSON.parse(blocks()["Target file: ci/launchpad-target.json"]!).artifact.type).toBe("static-bundle");
    expect(step("reporting").textContent).toContain("immutable object version");
  });

  it("matches the CI system the identity is registered for", async () => {
    await openFor(done(k8sBinding(), "woodpecker", "ci.example.com"));
    expect(Object.keys(blocks())).toContain("Woodpecker step");
    dispose();
    await openFor(done(k8sBinding(), "jenkins", "jenkins.example.com"));
    expect(Object.keys(blocks())).toContain("Jenkins stage");
  });

  it("lists what the pipeline owner still has to fill in, and the revision it pins", async () => {
    await openFor(done(k8sBinding()));
    expect(step("reporting").textContent).toContain("REPLACE_REGISTRY, REPLACE_REPOSITORY");
    expect(step("reporting").textContent).toContain("Pins this destination at revision 2");
  });

  it("offers copy buttons and no download of any kind", async () => {
    await openFor(done(k8sBinding()));
    expect([...step("reporting").querySelectorAll("button")].filter((b) => b.textContent === "Copy").length).toBeGreaterThanOrEqual(3);
    expect(step("reporting").querySelector("a[download], a[href^='blob:'], a[href^='data:']")).toBeNull();
  });

  it("keeps the code blocks reachable by keyboard", async () => {
    await openFor(done(k8sBinding()));
    for (const pre of step("reporting").querySelectorAll("pre")) {
      expect(pre.getAttribute("tabindex")).toBe("0");
      expect(pre.getAttribute("aria-label")).toBeTruthy();
    }
  });

  it("is not shown before there is a destination and an identity with a source", async () => {
    await openFor(fakeBackend({ bindings: [], identities: [] }), "#/onboarding/svc_web?environment_id=env_dev");
    expect(step("reporting").querySelector(".reporting-config")).toBeNull();
  });
});

describe("first reported deployment", () => {
  const waiting = () => fakeBackend({ bindings: [k8sBinding()], identities: [reporter()], grants: { machine_1: [reportGrant(), releaseGrant()] }, credentials: { machine_1: [credentialJson({ id: "cred_1", machine_identity_id: "machine_1", grant_ids: ["grant_report", "grant_release"], secret: undefined, verifier: undefined })] } });
  const addRun = (backend: ReturnType<typeof fakeBackend>, environmentId = "env_dev", reporterId = "machine_1") => {
    const run = runJson();
    run.derived.service_id = "svc_web";
    run.derived.environment_id = environmentId;
    run.identity.reporter_id = reporterId;
    backend.w.runs.push(run);
  };
  const openWaiting = async (backend: ReturnType<typeof fakeBackend>) => {
    stubFetch(backend.routes);
    open("#/onboarding/svc_web?environment_id=env_dev&machine_id=machine_1");
    await settle(15);
  };

  it("waits, says what it is waiting for, and notices the report on a manual check", async () => {
    const backend = waiting();
    await openWaiting(backend);
    expect(stateOf("observation")).toBe("Not yet");
    expect(stateOf("reporting")).toBe("Next");
    expect(step("observation").textContent).toContain("Waiting for the first deployment report from “Web reporter”");
    addRun(backend);
    [...step("observation").querySelectorAll("button")].find((b) => b.textContent === "Check now")!.click();
    await settle(15);
    expect(stateOf("observation")).toBe("Done");
    expect(stateOf("reporting")).toBe("Done");
    expect(text()).toContain("Onboarding is complete for this environment");
    expect(step("observation").querySelector('a[href^="#/deployments/obs_"]')).not.toBeNull();
    expect(step("observation").textContent).toContain("That is receipt, not success");
    expect(step("observation").textContent).toContain("accepted a report from this identity");
    expect(step("observation").textContent).toContain("sent by Web reporter");
  });

  describe("what the completion actually establishes", () => {
    it("names the service, the environment and the identity, and which credential sent it when the events say so", async () => {
      const backend = waiting();
      addRun(backend);
      await openWaiting(backend);
      expect(step("observation").textContent).toContain("It is for Web frontend in Development");
      expect(step("observation").textContent).toContain("sent by Web reporter");
      expect(step("observation").textContent).toContain("Every event in the report was sent with credential cred_1 of this identity");
    });

    it("says the credential is not established when the events used one that is not among this identity's", async () => {
      const backend = waiting();
      backend.w.eventCredential = "cred_unknown";
      addRun(backend);
      await openWaiting(backend);
      expect(step("observation").textContent).toContain("cred_unknown, which is not among this identity's credentials");
      expect(step("observation").textContent).toContain("is not established");
      expect(stateOf("observation")).toBe("Done");
    });

    it("says so, rather than guessing, when the events cannot be read", async () => {
      const backend = waiting();
      addRun(backend);
      backend.routes["GET /v1/deployment-observations/obs_example/events"] = () => apiError(500, "internal_error");
      await openWaiting(backend);
      expect(step("observation").textContent).toContain("Which credential sent it could not be read just now");
      expect(stateOf("observation")).toBe("Done");
    });

    it("does not call a report from another identity a confirmation, and stays open with an explanation", async () => {
      const backend = waiting();
      addRun(backend, "env_dev", "machine_other");
      await openWaiting(backend);
      expect(stateOf("observation")).toBe("Not yet");
      expect(step("observation").textContent).toContain("A report for this service and environment already exists, but not from this identity");
      expect(step("observation").textContent).toContain("does not show that this identity's credential works");
      expect(root.textContent).not.toContain("Onboarding is complete");
    });

    it("closes when the chosen identity's own report arrives, even though another identity reported first", async () => {
      const backend = waiting();
      addRun(backend, "env_dev", "machine_other");
      await openWaiting(backend);
      addRun(backend, "env_dev", "machine_1");
      [...step("observation").querySelectorAll("button")].find((b) => b.textContent === "Check now")!.click();
      await settle(15);
      expect(stateOf("observation")).toBe("Done");
      expect(root.textContent).toContain("Onboarding is complete for this environment");
    });

    it("tells the person when only other identities have reported, on a manual check", async () => {
      const backend = waiting();
      await openWaiting(backend);
      addRun(backend, "env_dev", "machine_other");
      [...step("observation").querySelectorAll("button")].find((b) => b.textContent === "Check now")!.click();
      await settle(15);
      expect(step("observation").textContent).toContain("Only reports from other identities so far");
      expect(stateOf("observation")).toBe("Not yet");
    });

    it("does not read the first report's events until a matching report exists", async () => {
      const backend = waiting();
      const calls = stubFetch(backend.routes);
      open("#/onboarding/svc_web?environment_id=env_dev&machine_id=machine_1");
      await settle(15);
      expect(calls.map((call) => call.url.pathname).some((path) => path.endsWith("/events"))).toBe(false);
    });
  });

  it("checks again by itself every ten seconds while open, and stops when left", async () => {
    vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
    const backend = waiting();
    await openWaiting(backend);
    const calls = stubFetch(backend.routes);
    const before = calls.length;
    await vi.advanceTimersByTimeAsync(10_000);
    await settle(10);
    expect(calls.length).toBeGreaterThan(before);
    // The check reads the identity's diagnostics for this exact pair, not a window of recent reports.
    expect(calls.at(-1)!.url.pathname).toBe("/v1/deployment-observations");
    expect(calls.some((c) => c.url.pathname === "/v1/machine-identities/machine_1/reporting-diagnostics" && c.url.searchParams.get("service_id") === "svc_web" && c.url.searchParams.get("environment_id") === "env_dev")).toBe(true);
    addRun(backend);
    await vi.advanceTimersByTimeAsync(10_000);
    await settle(15);
    expect(stateOf("observation")).toBe("Done");
    dispose();
    const after = calls.length;
    await vi.advanceTimersByTimeAsync(60_000);
    expect(calls.length).toBe(after);
  });

  it("does not take a report for another environment as this one's first", async () => {
    const backend = waiting();
    addRun(backend, "env_prod");
    await openWaiting(backend);
    expect(stateOf("observation")).toBe("Not yet");
  });

  it("opens already complete when a report has arrived, and makes no write", async () => {
    const backend = waiting();
    addRun(backend);
    stubFetch(backend.routes);
    const calls = stubFetch(backend.routes);
    open("#/onboarding/svc_web?environment_id=env_dev&machine_id=machine_1");
    await settle(15);
    expect(["service", "environment", "destination", "identity", "grants", "credential", "reporting", "observation"].map(stateOf)).toEqual(Array(8).fill("Done"));
    expect(writes(calls)).toHaveLength(0);
    expect(root.querySelector('.stepper [aria-current="step"]')).toBeNull();
  });

  it("says that nothing is known when the reports cannot be read, instead of claiming there are none", async () => {
    const backend = waiting();
    backend.w.fail.add("GET diagnostics");
    await openWaiting(backend);
    expect(step("observation").textContent).toContain("could not be read just now");
    expect(stateOf("observation")).toBe("Not yet");
  });
});

describe("interruption and resumption", () => {
  it("lands on the right step from any point, in any browser, because progress comes from records", async () => {
    const snapshots: [string, Parameters<typeof fakeBackend>[0], string][] = [
      ["nothing", {}, "destination"],
      ["destination only", { bindings: [k8sBinding()] }, "identity"],
      ["identity without source", { bindings: [k8sBinding()], identities: [reporter({ source: null })] }, "identity"],
      ["identity exists but was not chosen", { bindings: [k8sBinding()], identities: [reporter()] }, "identity"],
      ["grants only", { bindings: [k8sBinding()], identities: [reporter()], grants: { machine_1: [reportGrant()] } }, "credential"],
      ["credential issued", { bindings: [k8sBinding()], identities: [reporter()], grants: { machine_1: [reportGrant()] }, credentials: { machine_1: [credentialJson({ id: "c", grant_ids: ["grant_report"], secret: undefined })] } }, "reporting"],
    ];
    for (const [label, seed, expected] of snapshots) {
      resetDom();
      root = document.createElement("div");
      document.body.append(root);
      // The identity is named in the address only after it was chosen; resuming from a fresh browser has no address state, so the workflow must find it.
      const { routes } = fakeBackend(seed);
      stubFetch(routes);
      open("#/onboarding/svc_web");
      await settle(15);
      expect(root.querySelector('.stepper [aria-current="step"]')!.getAttribute("data-step"), label).toBe(expected);
      dispose();
    }
  });

  it("makes no write when it is only opened, however far along it is", async () => {
    const backend = fakeBackend({ bindings: [k8sBinding()], identities: [reporter()], grants: { machine_1: [reportGrant(), releaseGrant()] } });
    const calls = stubFetch(backend.routes);
    open("#/onboarding/svc_web");
    await settle(15);
    open("#/onboarding/svc_web");
    await settle(15);
    expect(writes(calls)).toHaveLength(0);
  });

  it("reloading progress re-reads the server and keeps the person's place", async () => {
    const backend = fakeBackend({ bindings: [k8sBinding()] });
    const calls = stubFetch(backend.routes);
    open("#/onboarding/svc_web");
    await settle(15);
    backend.w.identities.push(reporter());
    backend.routes["GET /v1/machine-identities/machine_1/grants"] = () => [reportGrant()];
    backend.routes["GET /v1/machine-identities/machine_1/credentials"] = () => [];
    const before = calls.length;
    [...root.querySelectorAll("button")].find((b) => b.textContent === "Reload progress")!.click();
    await settle(15);
    expect(calls.length).toBeGreaterThan(before);
    expect(stateOf("identity")).toBe("Done");
    expect(window.location.hash).toBe("#/onboarding/svc_web?environment_id=env_dev");
  });

  it("keeps showing what it knew, with a warning, when a reload fails, and offers nothing new to create", async () => {
    const backend = fakeBackend({ bindings: [k8sBinding()] });
    stubFetch(backend.routes);
    open("#/onboarding/svc_web");
    await settle(15);
    backend.w.fail.add("GET identities");
    [...root.querySelectorAll("button")].find((b) => b.textContent === "Reload progress")!.click();
    await settle(15);
    expect(root.querySelector(".onboarding-notice")!.textContent).toContain("do not create anything until it reloads");
    expect(stateOf("destination")).toBe("Done");
  });
});

describe("accessibility", () => {
  it("is a labelled sequence of sections, with the next step marked and every control labelled", async () => {
    stubFetch(fakeBackend({ bindings: [k8sBinding()], identities: [reporter()] }).routes);
    open("#/onboarding/svc_web");
    await settle(15);
    expect(root.querySelector(".stepper")!.getAttribute("aria-label")).toContain("Onboarding progress for Web frontend");
    const sections = [...root.querySelectorAll("section.onboarding-step")];
    expect(sections).toHaveLength(8);
    for (const section of sections) expect(section.querySelector(`#${section.getAttribute("aria-labelledby")}`)).not.toBeNull();
    for (const control of root.querySelectorAll("input:not([type=hidden]), select")) {
      const id = (control as HTMLElement).id;
      expect(root.querySelector(`label[for="${id}"]`), (control as HTMLInputElement).name).not.toBeNull();
    }
    expect(root.querySelectorAll('[aria-current="step"]')).toHaveLength(1);
    expect(sections.every((section) => section.querySelector("h3 .pill")!.textContent!.length > 0)).toBe(true);
  });
});

describe("reporter configuration guidance in the page", () => {
  const ready = (binding: Rec) => fakeBackend({ bindings: [binding], identities: [reporter()], grants: { machine_1: [reportGrant()] }, credentials: { machine_1: [credentialJson({ id: "cred_1", machine_identity_id: "machine_1", grant_ids: ["grant_report"], secret: undefined, verifier: undefined })] } });
  const show = async (binding: Rec) => {
    stubFetch(ready(binding).routes);
    open("#/onboarding/svc_web?environment_id=env_dev&machine_id=machine_1");
    await settle(15);
    return step("reporting");
  };
  const ecsBinding = bindingJson({ id: "binding_ecs", service_id: "svc_web", environment_id: "env_dev", destination_type: "aws-ecs", revision: 1 });

  it("lists what to have ready before the step, for every workload", async () => {
    const panel = await show(k8sBinding());
    const before = [...panel.querySelectorAll(".config-block")].find((block) => block.querySelector("h4")!.textContent === "Before you start")!;
    expect(before.textContent).toContain("reviewed launchpad-report binary");
    expect(before.textContent).toContain("prepare.py and observe.py copied from examples/reporting");
    expect(before.textContent).toContain("relative to your checkout");
  });

  it("shows no qualification for Kubernetes", async () => {
    expect((await show(k8sBinding())).querySelector(".limitation")).toBeNull();
  });

  it("puts the ECS qualification above the steps, as a note, before anything can be copied", async () => {
    const panel = await show(ecsBinding);
    const note = panel.querySelector(".limitation")!;
    expect(note.textContent).toContain("Read this first: ECS goes beyond the reviewed examples.");
    expect(note.textContent).toContain("There is no reviewed ECS example");
    expect(note.textContent).toContain("placeholder for your own ECS deployment step");
    expect(note.getAttribute("role")).toBe("note");
    const order = [...panel.querySelectorAll(".limitation, .config-steps, .config-text")];
    expect(order[0]).toBe(note);
  });

  it("states what a report proves, and that Launchpad did not check the infrastructure", async () => {
    const panel = await show(ecsBinding);
    expect(panel.textContent).toContain("Reports are claims by your pipeline");
    expect(panel.textContent).toContain("does not run, approve or verify the deployment");
  });
});

// ---- reporting diagnostics inside the workflow -----------------------------------------------------------------------

describe("configuration check from the reporting diagnostics", () => {
  const cred = (id: string, grantIds: string[], extra: Rec = {}) => credentialJson({ id, machine_identity_id: "machine_1", grant_ids: grantIds, secret: undefined, verifier: undefined, ...extra });
  const reported = (backend: ReturnType<typeof fakeBackend>, reporterId = "machine_1", environmentId = "env_dev") => {
    const run = runJson();
    run.derived.service_id = "svc_web";
    run.derived.environment_id = environmentId;
    run.identity.reporter_id = reporterId;
    backend.w.runs.push(run);
  };
  const seeded = (seed: Parameters<typeof fakeBackend>[0], hasReported = false, identityOverrides: Rec = {}) => {
    const backend = fakeBackend({ bindings: [k8sBinding()], identities: [reporter(identityOverrides)], ...seed });
    if (hasReported) reported(backend);
    return backend;
  };
  const openWith = async (backend: ReturnType<typeof fakeBackend>, hash = "#/onboarding/svc_web?environment_id=env_dev&machine_id=machine_1") => {
    const calls = stubFetch(backend.routes);
    open(hash);
    await settle(20);
    return calls;
  };
  const check = () => root.querySelector('section[aria-labelledby="onboarding-config-check"]');
  const issueCodes = () => [...(check()?.querySelectorAll(".diag-issue-title") ?? [])].map((el) => (el.textContent ?? "").replace(/^(Fix|Note) /, ""));
  const both = { machine_1: [reportGrant(), releaseGrant()] };

  it("calls onboarding complete only when a report arrived and the stored configuration is complete", async () => {
    const calls = await openWith(seeded({ grants: both, credentials: { machine_1: [cred("cred_1", ["grant_report", "grant_release"])] } }, true));
    expect(text()).toContain("Onboarding is complete for this environment");
    expect(text()).toContain("says nothing about whether the deployment succeeded or the pipeline is healthy");
    expect(check()!.textContent).toContain("stored configuration is complete");
    expect(root.querySelector(".status-warning")).toBeNull();
    expect(writes(calls)).toHaveLength(0);
  });

  it("does not call a half-configured setup complete: a report without a release grant is progress, not completion", async () => {
    const backend = seeded({ grants: { machine_1: [reportGrant()] }, credentials: { machine_1: [cred("cred_1", ["grant_report"])] } }, true);
    const calls = await openWith(backend);
    expect(["service", "environment", "destination", "identity", "grants", "credential", "reporting", "observation"].map(stateOf)).toEqual(Array(8).fill("Done"));
    expect(text()).not.toContain("Onboarding is complete");
    expect(root.querySelector(".status-warning")!.textContent).toContain("A report has arrived, but the configuration is not complete");
    expect(root.querySelector(".status-warning")!.textContent).toContain("will show as unmatched");
    expect(issueCodes().join(" ")).toContain("No release-registration grant");
    expect(writes(calls)).toHaveLength(0);
  });

  it("explains that a grant added after the credential was issued is not on that credential, and creates nothing", async () => {
    const backend = seeded({ grants: both, credentials: { machine_1: [cred("cred_old", ["grant_report"])] } });
    const calls = await openWith(backend);
    expect(step("credential").textContent).toContain("A release grant exists, but no active credential carries it");
    expect(step("credential").textContent).toContain("Adding a grant later does not extend a credential that already exists");
    expect(step("credential").querySelector('a[href="#/machines/machine_1"]')).not.toBeNull();
    expect(issueCodes()).toContain("A release grant exists, but no active credential carries it");
    expect(writes(calls)).toHaveLength(0);
  });

  it("tells a revoked grant apart from a missing one, and says adding it again does not restore old credentials", async () => {
    const backend = seeded({ grants: { machine_1: [reportGrant({ id: "grant_old", revoked_at: "2026-12-01T00:00:00Z" })] } });
    const calls = await openWith(backend);
    expect(stateOf("grants")).toBe("Next");
    expect(step("grants").textContent).toContain("The reporting grant for this environment was revoked (1 earlier)");
    expect(step("grants").textContent).toContain("issue a new credential afterwards");
    expect(issueCodes()).toContain("The observation-reporting grant was revoked");
    expect(writes(calls)).toHaveLength(0);
  });

  it("explains expired and revoked credentials where a new one is needed", async () => {
    const backend = seeded({ grants: both, credentials: { machine_1: [cred("cred_exp", ["grant_report", "grant_release"], { expires_at: "2026-11-01T00:00:00Z" }), cred("cred_rev", ["grant_report", "grant_release"], { revoked_at: "2026-12-01T00:00:00Z" })] } });
    await openWith(backend);
    expect(stateOf("credential")).toBe("Next");
    expect(step("credential").textContent).toContain("1 expired, 1 revoked, 0 active");
    expect(step("credential").textContent).toContain("a new one is needed");
    expect(issueCodes()).toContain("Every credential has expired or been revoked");
    // Issuing is still the existing, deliberate form; nothing was issued by looking.
    expect(step("credential").querySelector("form")).not.toBeNull();
  });

  it("separates 'different credentials cover each scope' from missing scope, as a note", async () => {
    const backend = seeded({ grants: both, credentials: { machine_1: [cred("cred_a", ["grant_report"]), cred("cred_b", ["grant_release"])] } });
    await openWith(backend);
    expect(check()!.querySelector(".diag-issue-note")).not.toBeNull();
    expect(issueCodes()).toContain("Releases and reports are covered by different credentials");
    expect(check()!.querySelector(".diag-issue-fix")).toBeNull();
  });

  it("shows a disabled identity and a disabled destination as things to fix, with links to the existing pages", async () => {
    const backend = seeded({ bindings: [k8sBinding({ enabled: false })], grants: both, credentials: { machine_1: [cred("cred_1", ["grant_report", "grant_release"])] } }, false, { status: "disabled" });
    await openWith(backend);
    expect(issueCodes()).toEqual(expect.arrayContaining(["The registered destination is disabled", "The machine identity is disabled"]));
    expect(check()!.querySelector('a[href="#/destinations/binding_k8s/edit"]')).not.toBeNull();
    expect(check()!.querySelector('a[href="#/machines/new"]')).not.toBeNull();
  });

  it("keeps a report from another identity apart from this identity's history", async () => {
    const backend = seeded({ grants: both, credentials: { machine_1: [cred("cred_1", ["grant_report", "grant_release"])] } });
    reported(backend, "machine_other");
    await openWith(backend);
    expect(stateOf("observation")).toBe("Not yet");
    expect(step("observation").textContent).toContain("already exists, but not from this identity");
    expect(step("observation").querySelector('a[href="#/deployments/obs_example"]')).not.toBeNull();
    expect(check()!.textContent).toContain("Never reported for this service and environment");
    expect(text()).not.toContain("Onboarding is complete");
  });

  it("reads the diagnostics once per identity and environment, reads them again after a change, and never writes", async () => {
    const backend = seeded({ grants: { machine_1: [reportGrant()] }, credentials: { machine_1: [cred("cred_1", ["grant_report"])] } });
    const calls = await openWith(backend);
    const diagnosticReads = () => calls.filter((c) => c.url.pathname.endsWith("reporting-diagnostics")).length;
    expect(diagnosticReads()).toBe(1);
    [...root.querySelectorAll("button")].find((b) => b.textContent === "Reload progress")!.click();
    await settle(20);
    expect(diagnosticReads()).toBe(2);
    expect(writes(calls)).toHaveLength(0);
  });

  it("does not show the configuration check before an identity and environment are chosen, and does not read anything for it", async () => {
    const backend = fakeBackend({ bindings: [k8sBinding()], identities: [reporter(), reporter({ id: "machine_2", name: "Other" })] });
    const calls = await openWith(backend, "#/onboarding/svc_web?environment_id=env_dev");
    expect(check()).toBeNull();
    expect(calls.some((c) => c.url.pathname.endsWith("reporting-diagnostics"))).toBe(false);
  });

  it("says the check could not be read, and that 'nothing yet' is not certain, when diagnostics fail", async () => {
    const backend = seeded({ grants: both, credentials: { machine_1: [cred("cred_1", ["grant_report", "grant_release"])] } });
    backend.w.fail.add("GET diagnostics");
    await openWith(backend);
    expect(check()!.textContent).toContain("Configuration check");
    expect(check()!.textContent).toContain("Launchpad could not complete the request");
    expect(stateOf("observation")).toBe("Not yet");
    expect(text()).not.toContain("Onboarding is complete");
  });

  it("includes the troubleshooting guide for the registered CI system in the reporter step", async () => {
    const backend = seeded({ grants: both, credentials: { machine_1: [cred("cred_1", ["grant_report", "grant_release"])] } }, false, { source: { system: "woodpecker", instance: "ci.example.test" } });
    await openWith(backend);
    const guide = step("reporting").querySelector(".integration-guide")!;
    expect(guide.textContent).toContain("Woodpecker: common problems");
    expect(guide.textContent).toContain("does not test any grant");
    expect(step("reporting").textContent).toContain("It does not test any grant");
  });
});
