import type { ObservationRun, RegisteredRelease } from "../../api/contract";
import type { Directory } from "../../api/directory";
import { h, mount, type Child } from "../../lib/dom";
import { buildHash } from "../../lib/router";
import { identifier, releaseClaimSummary, statePill, time } from "../../ui/components";
import { errorBlock, loadingBlock } from "../../ui/states";
import { matchLabel } from "../deployments/labels";
import { artifactSummary } from "./artifacts";

export interface ServicesContext {
  directory: Directory;
  role: "admin" | "member";
  navigate: (hash: string) => void;
}

export const servicesHash = (query?: Record<string, string | undefined>): string => buildHash(["services"], query);
export const serviceHash = (serviceId: string): string => buildHash(["services", serviceId]);
export const releaseHash = (serviceId: string, releaseId: string): string => buildHash(["services", serviceId, "releases", releaseId]);

export function isAbort(error: unknown): boolean {
  return error instanceof DOMException && error.name === "AbortError";
}

/**
 * Loads one region of a page independently, so a failure in one list (for
 * example releases, which the caller may not be allowed to read) never hides
 * the rest of the page. Shows loading and error-with-retry states itself.
 */
export function asyncSection<T>(host: HTMLElement, loadingLabel: string, fetchData: () => Promise<T>, render: (data: T) => Child, signal: AbortSignal): void {
  const run = async (): Promise<void> => {
    mount(host, loadingBlock(loadingLabel));
    try {
      const data = await fetchData();
      if (signal.aborted) return;
      mount(host, render(data));
    } catch (error) {
      if (signal.aborted || isAbort(error)) return;
      mount(host, errorBlock(error, () => void run()));
    }
  };
  void run();
}

/** A titled region of a page. */
export function section(title: string, id: string, intro: Child, body: Child): HTMLElement {
  const headingId = `section-${id}`;
  return h("section", { class: "catalog-section", attrs: { "aria-labelledby": headingId } }, h("h3", { text: title, attrs: { id: headingId } }), intro ? h("div", { class: "section-intro" }, intro) : null, body);
}

/** Who registered a release. A registration is not a deployment: this is never "deployed by". */
export function registeredBy(release: RegisteredRelease): HTMLElement {
  if (release.createdByMachineId) {
    return h("span", { class: "registered-by" }, h("span", { text: "Machine identity " }), identifier(release.createdByMachineId));
  }
  if (release.createdBy) return h("span", { class: "registered-by" }, h("span", { text: "User " }), identifier(release.createdBy));
  return h("span", { class: "muted-text", text: "—" });
}

/** The source of a release: commits verified at registration, or an unverified claim. */
export function sourceSummary(release: RegisteredRelease): HTMLElement {
  if (release.sources.length > 0) {
    const wrap = h("span", { class: "release-claim" });
    for (const source of release.sources) wrap.append(h("span", { class: "claim-line" }, identifier(source.commit, "commit")));
    return wrap;
  }
  if (release.sourceCommit) return h("span", { class: "release-claim" }, h("span", { class: "claim-line" }, identifier(release.sourceCommit, "commit"), h("span", { class: "muted-text", text: " unverified" })));
  return h("span", { class: "muted-text", text: "—" });
}

/** Newest first; releases are immutable so the registration time is a stable key. */
export function newestFirst(releases: readonly RegisteredRelease[]): RegisteredRelease[] {
  return [...releases].sort((a, b) => (a.createdAt < b.createdAt ? 1 : a.createdAt > b.createdAt ? -1 : a.id < b.id ? 1 : -1));
}

const releasePage = 10;

/** Registered releases of one service, with the first few shown and the rest a click away. */
export function releaseTable(releases: readonly RegisteredRelease[], serviceId: string): HTMLElement {
  const sorted = newestFirst(releases);
  const tbody = h("tbody");
  const footer = h("div", { class: "list-footer" });
  let shown = 0;
  const showMore = (): void => {
    for (const release of sorted.slice(shown, shown + releasePage)) {
      tbody.append(
        h(
          "tr",
          { class: "release-row" },
          h("td", null, time(release.createdAt, { relative: true })),
          h("td", null, h("a", { class: "row-link", attrs: { href: releaseHash(serviceId, release.id), "aria-label": `Open release ${release.id}` }, text: release.id })),
          h("td", null, sourceSummary(release)),
          h("td", null, artifactSummary(release.artifacts)),
          h("td", null, registeredBy(release)),
        ),
      );
    }
    shown = Math.min(sorted.length, shown + releasePage);
    footer.replaceChildren(h("span", { class: "muted-text", text: `${shown} of ${sorted.length} release${sorted.length === 1 ? "" : "s"} shown, newest first` }));
    if (shown < sorted.length) {
      footer.append(h("button", { class: "button button-secondary", attrs: { type: "button" }, text: "Show more", on: { click: showMore } }));
    }
  };
  showMore();
  const columns = ["Registered", "Release", "Source", "Artifacts", "Registered by"];
  return h(
    "div",
    null,
    h(
      "div",
      { class: "table-wrap" },
      h(
        "table",
        { class: "data-table releases-table" },
        h("caption", { class: "visually-hidden", text: "Registered releases, newest first" }),
        h("thead", null, h("tr", null, ...columns.map((column) => h("th", { text: column, attrs: { scope: "col" } })))),
        tbody,
      ),
    ),
    footer,
  );
}

/** Reported deployments, compact. Every outcome here is a claim by an external system. */
export function deploymentsTable(runs: readonly ObservationRun[], directory: Directory): HTMLElement {
  const columns = ["Reported outcome", "Environment", "Release (as reported)", "Reported by", "First received"];
  return h(
    "div",
    { class: "table-wrap" },
    h(
      "table",
      { class: "data-table observations-table" },
      h("caption", { class: "visually-hidden", text: "Reported deployments, newest first" }),
      h("thead", null, h("tr", null, ...columns.map((column) => h("th", { text: column, attrs: { scope: "col" } })))),
      h(
        "tbody",
        null,
        ...runs.map((run) =>
          h(
            "tr",
            { class: "observation-row" },
            h("td", null, h("a", { class: "row-link", attrs: { href: buildHash(["deployments", run.id]), "aria-label": `Open deployment ${run.id}` } }, statePill(run.derived.state, run.derived.stale)), run.reported.kind === "rollback" ? h("span", { class: "kind-tag", text: "rollback" }) : null),
            h("td", null, h("span", { text: directory.environmentName(run.derived.environmentId), attrs: { title: run.derived.environmentId } })),
            h("td", null, releaseClaimSummary(run.reported.release), h("span", { class: `match match-${/^[a-z_]{1,32}$/.test(run.derived.release.match) ? run.derived.release.match : "unknown"}`, text: matchLabel(run.derived.release.match) })),
            h("td", null, h("span", { text: run.identity.source.system }), h("span", { class: "muted-text", text: ` · run ${run.reported.run.id}` })),
            h("td", null, time(run.derived.firstReceivedAt, { relative: true })),
          ),
        ),
      ),
    ),
  );
}

/** The honest framing for any list of deployments on a catalog page. */
export function observedNote(): HTMLElement {
  return h("span", null, "Reported by your CI/CD systems. Launchpad did not run or approve these deployments, and the outcomes are claims it has not independently verified.");
}
