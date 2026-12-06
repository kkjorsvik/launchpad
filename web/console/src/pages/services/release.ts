import type { RegisteredRelease, ServiceSummary } from "../../api/contract";
import { listObservations, listReleases, listServices } from "../../api/data";
import { ApiError } from "../../api/errors";
import { h, mount } from "../../lib/dom";
import { buildHash } from "../../lib/router";
import { identifier, time } from "../../ui/components";
import { facts } from "../../ui/evidence";
import { emptyBlock, errorBlock, loadingBlock } from "../../ui/states";
import { artifactCard } from "./artifacts";
import { asyncSection, deploymentsTable, isAbort, observedNote, registeredBy, section, serviceHash, servicesHash, type ServicesContext } from "./shared";

const reportedLimit = 10;

/**
 * One registered release. The API has no single-release endpoint
 * (platform/api/releases.md: "list and filter client-side"), so it is found in
 * the service's release list. Everything shown is what was recorded at
 * registration; the server never checks that an artifact exists.
 */
export function renderReleaseDetail(root: HTMLElement, context: ServicesContext, serviceId: string, releaseId: string): () => void {
  const controller = new AbortController();
  let disposed = false;
  const back = h("a", { class: "back-link", attrs: { href: serviceHash(serviceId) }, text: "← Back to service" });

  async function load(): Promise<void> {
    mount(root, back, loadingBlock("Loading release…"));
    try {
      const service = (await listServices(controller.signal)).find((item) => item.id === serviceId);
      if (disposed) return;
      if (!service) {
        mount(root, h("a", { class: "back-link", attrs: { href: servicesHash() }, text: "← All services" }), emptyBlock("Service not found", "It does not exist, or you do not have access to it."));
        return;
      }
      const release = (await listReleases(serviceId, controller.signal)).find((item) => item.id === releaseId);
      if (disposed) return;
      if (!release) {
        mount(root, back, emptyBlock("Release not found", "No release with this ID is registered for this service, or you do not have access to it."));
        return;
      }
      render(service, release);
    } catch (error) {
      if (disposed || isAbort(error)) return;
      if (error instanceof ApiError && error.status === 404) {
        mount(root, back, emptyBlock("Release not found", "The service does not exist, or you do not have access to it."));
        return;
      }
      mount(root, back, errorBlock(error, () => void load()));
    }
  }

  function render(service: ServiceSummary, release: RegisteredRelease): void {
    const deploymentsHost = h("div", { class: "section-host" });
    mount(
      root,
      back,
      h("div", { class: "detail-header" }, h("div", null, h("p", { class: "eyebrow", text: "Registered release" }), h("h2", { text: release.id }), h("p", { class: "detail-sub" }, "of ", h("a", { attrs: { href: serviceHash(service.id) }, text: service.name })))),
      h(
        "div",
        { class: "registered-banner", attrs: { role: "note" } },
        h("p", null, h("strong", { text: "Registered, not deployed." })),
        h("p", { text: "This is Launchpad's immutable record of a source snapshot and its artifacts. Registering it did not build, upload, check or deploy anything, and Launchpad has not confirmed that these artifacts exist. Deployments are run by your CI/CD systems and reported separately, below." }),
      ),
      section("Registration", "registration", null, facts([["Release ID", identifier(release.id)], ["Service", h("a", { attrs: { href: serviceHash(service.id) }, text: service.name })], ["Registered", time(release.createdAt)], ["Registered by", registeredBy(release)], ...credentialRow(release)])),
      section("Source", "source", null, sourceBlock(release)),
      section("Artifacts", "artifacts", "Immutable: there is no way to change or delete a release or its artifacts. Locations identify an artifact; they are not credentials and do not prove access.", artifactsBlock(release)),
      section("Deployments reported for this release", "deployments", observedNote(), deploymentsHost),
    );

    asyncSection(
      deploymentsHost,
      "Loading deployments…",
      () => listObservations({ service_id: service.id, release_id: release.id }, null, controller.signal, reportedLimit),
      (page) =>
        page.items.length === 0
          ? emptyBlock("No reported deployments are matched to this release", "Launchpad links a report to a release when the reported artifact digests match this one. Nothing reported so far does.")
          : h("div", null, deploymentsTable(page.items, context.directory), h("p", { class: "section-link" }, h("a", { attrs: { href: buildHash(["deployments"], { service_id: service.id, release_id: release.id }) }, text: page.nextAfter ? "View all matching deployments →" : "Open in Deployments →" }))),
      controller.signal,
    );
  }

  void load();
  return () => {
    disposed = true;
    controller.abort();
  };
}

function credentialRow(release: RegisteredRelease): [string, HTMLElement][] {
  return release.createdByCredentialId ? [["Credential", identifier(release.createdByCredentialId)]] : [];
}

function sourceBlock(release: RegisteredRelease): HTMLElement {
  if (release.sources.length > 0) {
    return h(
      "div",
      null,
      h("p", { class: "section-intro", text: "Each commit was checked against its linked repository through source control when the release was registered." }),
      ...release.sources.map((source) => facts([["Repository", h("code", { text: source.repositoryUrl })], ["Path", h("code", { text: source.sourcePath })], ["Commit", identifier(source.commit, "commit")]])),
    );
  }
  if (release.sourceCommit) {
    return h("div", null, h("p", { class: "section-intro", text: "This service has no linked repository, so Launchpad recorded the commit as the registrant stated it and did not verify it." }), facts([["Commit (claimed)", identifier(release.sourceCommit, "commit")]]));
  }
  return h("p", { class: "muted-text", text: "No source is recorded for this release." });
}

function artifactsBlock(release: RegisteredRelease): HTMLElement {
  if (release.artifacts.length === 0) return h("p", { class: "muted-text", text: "This release has no artifacts." });
  return h("div", { class: "artifact-list" }, ...release.artifacts.map((artifact) => artifactCard(artifact)));
}
