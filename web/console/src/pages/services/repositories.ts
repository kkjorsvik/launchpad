// A service's repository links: which source repositories its releases come from, and through which provider connection
// each is verified. What a person may do here comes from the service's capabilities (GET /v1/service-summaries), never
// from their organization role, and a visible action can still be refused if permissions changed since.
import type { ProviderConnection, RepositoryLink, ServiceCapabilities } from "../../api/contract";
import { bestEffort, listProviderConnections, listServiceRepositories } from "../../api/data";
import { ApiError, describeWriteError } from "../../api/errors";
import { linkServiceRepository, setRepositoryProviderConnection, unlinkServiceRepository, verifyServiceRepository } from "../../api/writes";
import { h, mount, type Child } from "../../lib/dom";
import { formatUtcMinute, shortRunId } from "../../lib/format";
import { providerLabel, verifyProblem } from "../../lib/scm";
import { buildHash } from "../../lib/router";
import { time } from "../../ui/components";
import { confirmAction } from "../../ui/dialog";
import { formBlock, selectField, statusLine, textField } from "../../ui/forms";
import { emptyBlock, errorBlock, loadingBlock } from "../../ui/states";
import { isAbort } from "./shared";

export interface RepositoryDeps {
  service: { id: string; name: string };
  /** Null when the server sent no projection: the list is read-only and says why. */
  capabilities: ServiceCapabilities | null;
  signal: AbortSignal;
}

/** How a link is routed, in words: the connection it uses, or the original GitHub routing when it has none. */
export function routingLabel(link: RepositoryLink, connections: readonly ProviderConnection[] | null): { text: string; detail: string } {
  if (!link.providerConnectionId) return { text: "GitHub, original routing", detail: "No provider connection is assigned. Only GitHub repositories can be verified this way." };
  const connection = connections?.find((c) => c.id === link.providerConnectionId);
  if (!connection) return { text: `Provider connection ${shortRunId(link.providerConnectionId)}`, detail: "Connection names are visible to administrators." };
  const base = connection.configuration.base_url;
  return { text: `${connection.name} (${providerLabel(connection.providerType)})`, detail: base ? base : "" };
}

function checkRepositoryUrl(value: string): string | null {
  if (value === "") return "A repository URL is required.";
  try {
    const url = new URL(value);
    if (url.protocol !== "https:") return "Use an HTTPS address.";
    if (url.username || url.password || url.search || url.hash) return "Remove user information, the query and the fragment.";
    if (url.pathname.split("/").filter(Boolean).length < 2) return "The address needs an owner and a repository, for example https://host/owner/repository.";
    return null;
  } catch {
    return "That is not a valid address.";
  }
}

export function repositorySection(deps: RepositoryDeps): HTMLElement {
  const { service, capabilities: caps, signal } = deps;
  const status = statusLine();
  const host = h("div", { class: "section-host" });
  const formHost = h("div");
  let connections: ProviderConnection[] | null = null;

  const note = (message: string, kind: "success" | "error"): void => {
    status.element.hidden = false;
    status.element.className = `status-line ${kind === "success" ? "status-success" : "status-error"}`;
    status.element.setAttribute("role", kind === "error" ? "alert" : "status");
    status.element.textContent = message;
  };

  async function load(): Promise<void> {
    mount(host, loadingBlock("Loading repositories…"));
    try {
      const [links, loaded] = await Promise.all([listServiceRepositories(service.id, signal), caps?.manageRepositoryProviderConnection ? bestEffort(() => listProviderConnections(signal)) : Promise.resolve(null)]);
      if (signal.aborted) return;
      connections = loaded;
      mount(host, links.length === 0 ? emptyBlock("No repositories are linked to this service", caps?.manageRepositoryAssociations ? "Link one below. Releases that name a linked repository have their commit checked against it." : "A team owner or developer, or an administrator, can link one.") : table(links));
    } catch (error) {
      if (signal.aborted || isAbort(error)) return;
      mount(host, errorBlock(error, () => void load()));
    }
  }

  function table(links: RepositoryLink[]): HTMLElement {
    const columns = ["Repository", "Source directory", "Routing", "Verification", ...(caps?.manageRepositoryAssociations ? ["Actions"] : [])];
    return h(
      "div",
      { class: "table-wrap" },
      h("table", { class: "data-table repositories-table" }, h("caption", { class: "visually-hidden", text: `Repositories linked to ${service.name}` }), h("thead", null, h("tr", null, ...columns.map((c) => h("th", { text: c, attrs: { scope: "col" } })))), h("tbody", null, ...links.map(row))),
    );
  }

  function row(link: RepositoryLink): HTMLElement {
    const routing = routingLabel(link, connections);
    const providerType = link.providerConnectionId ? (connections?.find((c) => c.id === link.providerConnectionId)?.providerType ?? null) : "github";
    const verification: Child = link.verifiedAt
      ? h("span", null, h("strong", { text: "Verified" }), " ", time(link.verifiedAt, { relative: true }), h("div", { class: "muted-text", text: `${link.provider ? providerLabel(link.provider) : "provider"}${link.defaultBranch ? ` · default branch ${link.defaultBranch}` : ""}` }), h("div", { class: "muted-text", attrs: { title: formatUtcMinute(link.verifiedAt) }, text: "The repository and directory existed when checked. Not a statement about builds or deployments." }))
      : h("span", { class: "muted-text", text: "Not verified. Registering or assigning a connection does not test it." });
    return h(
      "tr",
      { class: "repository-row", attrs: { "data-link-id": link.id } },
      // An address a person typed is shown as text, not as a link: the console never navigates to one.
      h("th", { attrs: { scope: "row" } }, h("code", { class: "repo-url", text: link.repositoryUrl })),
      h("td", null, h("code", { text: link.sourcePath || "." })),
      h("td", null, h("span", { text: routing.text }), routing.detail ? h("div", { class: "muted-text", text: routing.detail }) : null, caps?.manageRepositoryProviderConnection ? assignControl(link) : null),
      h("td", null, verification),
      caps?.manageRepositoryAssociations ? h("td", null, h("div", { class: "row-actions" }, button("Verify", () => void verify(link, providerType)), button("Unlink", () => void unlink(link)))) : null,
    );
  }

  const button = (label: string, onClick: () => void): HTMLElement => h("button", { class: "button button-small button-manage", attrs: { type: "button" }, text: label, on: { click: onClick } });

  async function verify(link: RepositoryLink, providerType: string | null): Promise<void> {
    note("Asking the provider…", "success");
    try {
      const updated = await verifyServiceRepository(service.id, link.id, signal);
      note(`Verified: ${providerLabel(updated.provider || providerType || "provider")} confirmed the repository and the source directory${updated.defaultBranch ? ` on ${updated.defaultBranch}` : ""}. That does not say anything about builds or deployments.`, "success");
      await load();
    } catch (error) {
      if (isAbort(error)) return;
      note(`Could not verify ${link.repositoryUrl}. ${verifyProblem(error instanceof ApiError ? error.code : "unknown", providerType)}`, "error");
    }
  }

  async function unlink(link: RepositoryLink): Promise<void> {
    const confirmed = await confirmAction({ title: "Unlink this repository?", summary: `${link.repositoryUrl} will no longer be linked to ${service.name}.`, consequences: ["Releases that name this link can no longer be registered with it.", "Releases already registered keep their recorded sources."], confirmLabel: "Unlink", danger: true });
    if (!confirmed) return;
    try {
      await unlinkServiceRepository(service.id, link.id, signal);
      note("Repository unlinked.", "success");
      await load();
    } catch (error) {
      if (isAbort(error)) return;
      note(`Could not unlink: ${describeWriteError(error, { notFound: "It is already gone. Reload the list." }).title}.`, "error");
    }
  }

  /** Administrators route a link through a registered connection. The API has no call that removes an assignment. */
  function assignControl(link: RepositoryLink): HTMLElement {
    const usable = (connections ?? []).filter((c) => c.enabled && c.capabilities.includes("source-verification") && c.id !== link.providerConnectionId);
    if (connections === null) return h("p", { class: "field-hint", text: "Provider connections could not be read, so none can be assigned now." });
    if (usable.length === 0) return h("p", { class: "field-hint" }, "No other enabled connection can verify sources. ", h("a", { attrs: { href: buildHash(["providers"]) }, text: "Providers" }));
    const choice = selectField({ name: `route_${link.id}`, label: link.providerConnectionId ? "Route through another connection" : "Route through a connection", options: [["", "Choose a connection"], ...usable.map((c): [string, string] => [c.id, `${c.name} (${providerLabel(c.providerType)}${c.configuration.base_url ? `, ${c.configuration.base_url}` : ""})`])] });
    const apply = h("button", { class: "button button-small button-manage", attrs: { type: "button" }, text: "Assign" });
    apply.addEventListener("click", async () => {
      const id = choice.control.value;
      if (!id) return;
      const picked = usable.find((c) => c.id === id)!;
      const confirmed = await confirmAction({
        title: `Route this repository through “${picked.name}”?`,
        summary: `Verifying ${link.repositoryUrl} will use the ${providerLabel(picked.providerType)} connection “${picked.name}”.`,
        consequences: ["An assignment cannot be removed afterwards; it can only be replaced by another connection.", "Nothing is contacted now. Verify the link to find out whether the provider can be reached."],
        confirmLabel: "Assign",
      });
      if (!confirmed) return;
      try {
        await setRepositoryProviderConnection(service.id, link.id, id, signal);
        note(`Routed through “${picked.name}”. Nothing was contacted: verify the link to test it.`, "success");
        await load();
      } catch (error) {
        if (isAbort(error)) return;
        note(`Could not assign the connection: ${describeWriteError(error, { codes: { invalid_provider_connection: "That connection cannot be used for this link. It may be disabled or have changed." } }).title}.`, "error");
      }
    });
    return h("div", { class: "assign-control" }, choice.root, apply);
  }

  function linkForm(): HTMLElement {
    const url = textField({ name: "repository_url", label: "HTTPS repository URL", required: true, monospace: true, placeholder: "https://github.com/example/platform-api", hint: "The address of the repository. For a Forgejo or Gitea installation use the same origin and path as its provider connection.", check: checkRepositoryUrl });
    const path = textField({ name: "repository_source_path", label: "Source directory (optional)", maxlength: 512, monospace: true, placeholder: ". for the repository root", hint: "The directory inside the repository this service is built from." });
    const handle = formBlock({
      children: [url.root, path.root],
      fields: [url],
      submitLabel: "Link repository",
      busyLabel: "Linking…",
      context: { conflict: "That repository is already linked to this service.", codes: { invalid_repository: "That repository address or source directory was not accepted." } },
      onSubmit: async () => {
        await linkServiceRepository(service.id, url.control.value.trim(), path.control.value.trim(), signal);
        url.control.value = "";
        path.control.value = "";
        note("Repository linked. Launchpad has not contacted it: verify the link to check the repository and directory.", "success");
        await load();
      },
    });
    return h("div", { class: "form-panel" }, h("h4", { text: "Link a repository" }), handle.form);
  }

  mount(
    formHost,
    caps?.manageRepositoryAssociations ? linkForm() : h("p", { class: "field-hint", text: caps === null ? "The actions available to you could not be determined, so none are offered here." : "You can see these links but not change them. Owners and developers of the owning team, and administrators, can." }),
  );
  void load();
  return h("div", { class: "repositories" }, status.element, host, formHost);
}
