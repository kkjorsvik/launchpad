import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { parseEnvironmentMetadata, parseServices } from "../src/api/contract";
import { Directory } from "../src/api/directory";
import { checkBaseUrl, checkEnvTokenReference, isSelfHosted, providerLabel, repositoryIsUnder, verifyProblem } from "../src/lib/scm";
import { parseHash } from "../src/lib/router";
import { renderProviders } from "../src/pages/providers";
import { allowlistExample } from "../src/pages/providers/operator";
import { takeFlash } from "../src/ui/flash";
import { environments, services } from "./fixtures";
import { jsonResponse, resetDom, settle, stubFetch, type Recorded } from "./helpers";
import { bindingPage, providerJson } from "./platform-fixtures";

let root: HTMLElement;
let dispose: () => void = () => undefined;
const navigate = vi.fn<(hash: string) => void>();
const open = (hash: string) => {
  const directory = new Directory(parseServices(services), parseEnvironmentMetadata(environments));
  dispose = renderProviders(root, { directory, role: "admin", navigate, refreshDirectory: async () => undefined }, parseHash(hash));
};
const text = () => root.textContent ?? "";
const field = (name: string) => root.querySelector<HTMLInputElement | HTMLSelectElement>(`[name="${name}"]`)!;
const type = (name: string, value: string) => {
  const control = field(name);
  control.value = value;
  control.dispatchEvent(new Event("input", { bubbles: true }));
  control.dispatchEvent(new Event("change", { bubbles: true }));
};
const submit = async () => {
  root.querySelector("form")!.dispatchEvent(new Event("submit", { cancelable: true }));
  await settle(10);
};
const writes = (calls: Recorded[]) => calls.filter((c) => c.method !== "GET");

const forgejo = (overrides: Record<string, unknown> = {}) => providerJson({ id: "pc_forgejo", name: "Team Forgejo", provider_type: "forgejo", configuration: { base_url: "https://scm.example.test:8443/git" }, credential_references: { access_token: "env:EXAMPLE_SCM_TOKEN" }, capabilities: ["source-verification"], ...overrides });
const base = (extra: Record<string, (r: Recorded) => unknown> = {}) => ({ "GET /v1/provider-connections": () => [providerJson()], "GET /v1/destination-bindings": () => bindingPage([]), ...extra });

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
  resetDom();
  takeFlash();
});

describe("installation base URL check (form only, like the server's)", () => {
  it.each([
    "https://scm.example.test",
    "https://scm.example.test:8443/git",
    "https://scm.example.test/team-git/v2",
    "https://10.0.0.5:3000",
    "https://[2001:db8::1]:3000/git",
  ])("accepts %s", (value) => expect(checkBaseUrl(value)).toBeNull());

  it.each([
    ["", "required"],
    ["http://scm.example.test", "HTTPS"],
    ["https://scm.example.test/", "trailing slash"],
    ["https://scm.example.test/git/", "trailing slash"],
    ["https://SCM.example.test", "lowercase"],
    ["https://user:pw@scm.example.test", "user name"],
    ["https://scm.example.test?x=1", "query"],
    ["https://scm.example.test#frag", "query, fragment"],
    ["https://scm.example.test/api/v1", "API address"],
    ["https://scm.example.test:99999", "port"],
    ["https://scm.example.test:080", "port"],
    ["https://scm_example.test", "host name"],
    ["https://scm.example.test/../x", "segment"],
    [" https://scm.example.test", "spaces"],
    ["https://scm.example.test/a%20b", "query, fragment, escapes"],
  ])("rejects %j", (value, expected) => expect(checkBaseUrl(value)).toContain(expected));

  it("tells an installation root apart from a repository under it", () => {
    expect(repositoryIsUnder("https://scm.example.test:8443/git/team/repo", "https://scm.example.test:8443/git")).toBe(true);
    expect(repositoryIsUnder("https://scm.example.test:8443/gitx/team/repo", "https://scm.example.test:8443/git")).toBe(false);
    expect(repositoryIsUnder("https://other.example.test/git/team/repo", "https://scm.example.test:8443/git")).toBe(false);
  });

  it("accepts only env: token references, never files and never the token", () => {
    expect(checkEnvTokenReference("env:EXAMPLE_SCM_TOKEN")).toBeNull();
    expect(checkEnvTokenReference("file:/run/secrets/token")).toContain("env:");
    expect(checkEnvTokenReference(["ghp", "_", "0123456789abcdef"].join(""))).toContain("env:");
    expect(checkEnvTokenReference("my token")).toContain("never the token");
    expect(checkEnvTokenReference("env:lowercase")).toContain("uppercase");
    expect(checkEnvTokenReference("")).toContain("required");
  });

  it("names providers and knows which are self-hosted", () => {
    expect([providerLabel("github"), providerLabel("forgejo"), providerLabel("gitea"), providerLabel("custom_thing")]).toEqual(["GitHub", "Forgejo", "Gitea", "Custom thing"]);
    expect([isSelfHosted("forgejo"), isSelfHosted("gitea"), isSelfHosted("github")]).toEqual([true, true, false]);
  });
});

describe("verification problems are explained for the provider that was used", () => {
  it("says what the operator must do when a self-hosted connection is not configured, and that registering did not do it", () => {
    const m = verifyProblem("source_control_not_configured", "forgejo");
    expect(m).toContain("environment");
    expect(m).toContain("allowlist");
    expect(m).toContain("restart");
    expect(m).toContain("does not do any of that");
  });

  it("explains an unsupported host, an unreadable repository and an unreachable server in provider terms", () => {
    expect(verifyProblem("unsupported_repository_host", "gitea")).toContain("installation base URL");
    expect(verifyProblem("repository_unavailable", "gitea")).toContain("read:repository");
    expect(verifyProblem("source_control_provider_unavailable", "forgejo")).toContain("private certificate authority");
    expect(verifyProblem("repository_unavailable", "github")).toContain("app installation");
    expect(verifyProblem("repository_commit_unavailable", "github")).toContain("commit");
    expect(verifyProblem("something_new", "github")).toBe("Verification did not complete.");
  });
});

describe("registering a Forgejo or Gitea connection", () => {
  it("shows GitHub by default, and Forgejo and Gitea as choices", async () => {
    stubFetch(base());
    open("#/providers/new");
    await settle();
    expect([...field("provider_type").querySelectorAll("option")].map((o) => o.textContent)).toEqual(["GitHub", "Forgejo", "Gitea"]);
    expect(field("app_id").closest<HTMLElement>(".provider-fields")!.hidden).toBe(false);
    expect(field("base_url").closest<HTMLElement>(".provider-fields")!.hidden).toBe(true);
    expect(root.querySelector(".operator-checklist")).toBeNull();
  });

  it.each(["forgejo", "gitea"])("sends a %s connection with only the base URL and an env: token reference", async (kind) => {
    const calls = stubFetch(base({ "POST /v1/provider-connections": () => jsonResponse(201, forgejo({ provider_type: kind })) }));
    open("#/providers/new");
    await settle();
    type("provider_type", kind);
    expect(field("base_url").closest<HTMLElement>(".provider-fields")!.hidden).toBe(false);
    expect(field("app_id").closest<HTMLElement>(".provider-fields")!.hidden).toBe(true);
    type("name", "Team SCM");
    type("base_url", "https://scm.example.test:8443/git");
    type("token_reference", "env:EXAMPLE_SCM_TOKEN");
    await submit();
    expect(JSON.parse(writes(calls)[0]!.body!)).toEqual({ name: "Team SCM", provider_type: kind, enabled: true, configuration: { base_url: "https://scm.example.test:8443/git" }, credential_references: { access_token: "env:EXAMPLE_SCM_TOKEN" } });
    expect(navigate).toHaveBeenCalledWith("#/providers");
    const flash = takeFlash();
    expect(flash).toContain("has not contacted");
    expect(flash).toContain("cannot tell whether the operator's token, allowlist entry and certificate trust are in place");
  });

  it("does not ask for a token anywhere, and refuses one pasted into the reference", async () => {
    const calls = stubFetch(base());
    open("#/providers/new");
    await settle();
    type("provider_type", "forgejo");
    expect(root.querySelector('input[type="password"]')).toBeNull();
    expect(text()).toContain("A reference, not the token");
    expect(text()).toContain("Never paste the token here");
    type("name", "SCM");
    type("base_url", "https://scm.example.test");
    // Built from pieces so the file holds nothing that looks like a token: this stands for one being pasted.
    const pasted = ["0123456789", "abcdef0123", "456789abcd", "ef01234567"].join("");
    type("token_reference", pasted);
    await submit();
    expect(writes(calls)).toHaveLength(0);
    expect(root.querySelector(".field-error:not([hidden])")!.textContent).toContain("env:");
    expect(root.querySelector(".field-error:not([hidden])")!.textContent).not.toContain(pasted.slice(0, 16));
  });

  it("explains each address mistake before sending and refuses a file: reference", async () => {
    const calls = stubFetch(base());
    open("#/providers/new");
    await settle();
    type("provider_type", "gitea");
    type("name", "SCM");
    type("base_url", "http://scm.example.test/");
    type("token_reference", "file:/run/secrets/token");
    await submit();
    expect(writes(calls)).toHaveLength(0);
    const errors = [...root.querySelectorAll(".field-error:not([hidden])")].map((e) => e.textContent);
    expect(errors.some((e) => e!.includes("HTTPS"))).toBe(true);
    expect(errors.some((e) => e!.includes("Files are not supported"))).toBe(true);
  });

  it("warns, without blocking the form on a guess, when another connection of the same kind uses the address", async () => {
    const calls = stubFetch(base({ "GET /v1/provider-connections": () => [forgejo()] }));
    open("#/providers/new");
    await settle();
    type("provider_type", "forgejo");
    type("name", "Again");
    type("base_url", "https://scm.example.test:8443/git");
    type("token_reference", "env:OTHER_TOKEN");
    await submit();
    expect(writes(calls)).toHaveLength(0);
    expect(root.querySelector(".field-error:not([hidden])")!.textContent).toContain("one connection per installation");
    // A different kind may share an address: only the same kind is a repeat.
    type("provider_type", "gitea");
    type("base_url", "https://scm.example.test:8443/git");
    expect([...root.querySelectorAll(".field-error:not([hidden])")].length).toBe(0);
  });

  it("explains the operator's part: token, allowlist for this exact URL, private CA, restart, one per installation, then verify", async () => {
    stubFetch(base());
    open("#/providers/new");
    await settle();
    type("provider_type", "forgejo");
    type("base_url", "https://scm.example.test:8443/git");
    const checklist = root.querySelector(".operator-checklist") as HTMLDetailsElement;
    expect(checklist.open).toBe(true);
    for (const phrase of ["read:repository", "environment variable", "exact base URL", "private CA", "SSL_CERT_FILE", "Restart Launchpad", "One connection per installation", "Verification checks that the repository"]) expect(checklist.textContent).toContain(phrase);
    const entry = checklist.querySelector("code")!.textContent!;
    expect(JSON.parse(entry.slice(entry.indexOf("[")))[0]).toMatchObject({ provider_type: "forgejo", slot: "access_token", base_url: "https://scm.example.test:8443/git" });
    expect(checklist.textContent).not.toMatch(/ghp_|-----BEGIN|Bearer /);
  });

  it("keeps the GitHub flow unchanged", async () => {
    const calls = stubFetch(base({ "POST /v1/provider-connections": () => jsonResponse(201, providerJson()) }));
    open("#/providers/new");
    await settle();
    type("name", "Corporate GitHub");
    type("app_id", "12345");
    type("private_key_reference", "env:GITHUB_APP_KEY");
    await submit();
    expect(JSON.parse(writes(calls)[0]!.body!)).toEqual({ name: "Corporate GitHub", provider_type: "github", enabled: true, configuration: { app_id: "12345", endpoint: "https://api.github.com" }, credential_references: { private_key: "env:GITHUB_APP_KEY" } });
    expect(takeFlash()).toContain("has not contacted GitHub");
  });
});

describe("editing and listing self-hosted connections", () => {
  it("locks the provider of an existing connection and asks for the reference again", async () => {
    const calls = stubFetch(base({ "GET /v1/provider-connections/pc_forgejo": () => forgejo(), "PUT /v1/provider-connections/pc_forgejo": () => forgejo({ name: "Renamed" }) }));
    open("#/providers/pc_forgejo/edit");
    await settle();
    expect(field("provider_type").disabled).toBe(true);
    expect(field("provider_type").value).toBe("forgejo");
    expect(field("base_url").value).toBe("https://scm.example.test:8443/git");
    expect(field("token_reference").value).toBe("");
    expect(text()).toContain("Saving replaces every setting");
    type("token_reference", "env:EXAMPLE_SCM_TOKEN");
    await submit();
    expect(JSON.parse(writes(calls)[0]!.body!)).toMatchObject({ provider_type: "forgejo", configuration: { base_url: "https://scm.example.test:8443/git" } });
  });

  it("lists several independent installations by kind, each with its own address and checklist", async () => {
    stubFetch(base({ "GET /v1/provider-connections": () => [providerJson(), forgejo(), forgejo({ id: "pc_gitea", name: "Lab Gitea", provider_type: "gitea", configuration: { base_url: "https://git.lab.example.test" } })] }));
    open("#/providers");
    await settle();
    const cards = [...root.querySelectorAll(".provider-card")];
    expect(cards.map((c) => c.querySelector("h2")!.textContent)).toEqual(["Team Forgejo", "Lab Gitea", "Corporate GitHub"]);
    expect(cards[0]!.textContent).toContain("https://scm.example.test:8443/git");
    expect(cards[1]!.textContent).toContain("https://git.lab.example.test");
    expect(cards[0]!.textContent).toContain("Forgejo");
    expect(cards[2]!.querySelector(".operator-checklist")).toBeNull();
    // The entry names this connection, and the token's variable stays a placeholder: this console never keeps it.
    const entry = JSON.parse(cards[0]!.querySelector(".operator-checklist code")!.textContent!.replace(/^[^[]*/, ""));
    expect(entry[0]).toMatchObject({ connection_id: "pc_forgejo", organization_id: "org_example", base_url: "https://scm.example.test:8443/git" });
    expect(entry[0].reference).toContain("<");
  });

  it("does not present a registered connection as proof that it works", async () => {
    stubFetch(base({ "GET /v1/provider-connections": () => [forgejo()] }));
    open("#/providers");
    await settle();
    const card = root.querySelector(".provider-card")!.textContent!;
    expect(card).toContain("Launchpad has not read or tested");
    expect(card).toContain("not visible here");
    expect(card).toContain("not a statement that it is working");
    expect(card).not.toMatch(/is connected|connection works|verified connection|is healthy|ready to use/i);
    expect(card).not.toContain("EXAMPLE_SCM_TOKEN");
  });

  it("builds the allowlist example from identifiers only", () => {
    const entry = JSON.parse(allowlistExample({ providerType: "gitea", baseUrl: "https://git.example.test", connectionId: "pc_1", organizationId: "org_1" }));
    expect(Object.keys(entry[0]).sort()).toEqual(["base_url", "connection_id", "organization_id", "provider_type", "reference", "slot"]);
  });
});
