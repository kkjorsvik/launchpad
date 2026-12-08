import type { ObservationRun, RegisteredRelease } from "../../api/contract";
import { listReleasePage } from "../../api/data";
import type { Directory } from "../../api/directory";
import { h, mount, type Child } from "../../lib/dom";
import { buildHash } from "../../lib/router";
import { identifier, releaseClaimSummary, statePill, time } from "../../ui/components";
import { emptyBlock, errorBlock, loadingBlock } from "../../ui/states";
import { matchLabel } from "../deployments/labels";
import { artifactSummary } from "./artifacts";

export interface ServicesContext {
  directory: Directory;
  role: "admin" | "member";
  navigate: (hash: string) => void;
  /** Re-reads services and display names after an administrator changed the catalog. */
  refreshDirectory: () => Promise<void>;
  /** Administrators only: opens the record-a-release or source-repository panel under the page. Absent in tests of the page alone. */
  openAdminPanel?: (panel: "releases" | "repositories", service: { id: string; name: string }) => void;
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

/**
 * Release history of one service, fetched a page at a time from the server. The
 * server orders it (newest first) and hands back an opaque `next_after` cursor,
 * which is followed only while it is non-null and reused unchanged. Nothing is
 * sorted or sliced here, and a new history starts again from the first page.
 */
export function releaseHistory(serviceId: string, signal: AbortSignal): HTMLElement {
  const tbody = h("tbody");
  const footer = h("div", { class: "list-footer" });
  const tableWrap = h(
    "div",
    { class: "table-wrap" },
    h(
      "table",
      { class: "data-table releases-table" },
      h("caption", { class: "visually-hidden", text: "Registered releases, newest first" }),
      h("thead", null, h("tr", null, ...["Registered", "Release", "Source", "Artifacts", "Registered by"].map((column) => h("th", { text: column, attrs: { scope: "col" } })))),
      tbody,
    ),
  );
  // The table stays out of sight until there is a first row, so a failed first page can show its error and retry in place.
  tableWrap.hidden = true;
  const wrap = h("div", { class: "release-history" }, tableWrap, footer);
  let shown = 0;

  const fetchPage = async (after: string | null): Promise<void> => {
    footer.replaceChildren(loadingBlock(after ? "Loading more releases…" : "Loading releases…"));
    try {
      const page = await listReleasePage(serviceId, after, signal);
      if (signal.aborted) return;
      if (shown === 0 && page.items.length === 0) {
        wrap.replaceChildren(emptyBlock("No releases registered for this service", "Releases are registered by your CI/CD systems using a machine credential, or by an administrator in Delivery."));
        return;
      }
      for (const release of page.items) tbody.append(releaseRow(release, serviceId));
      shown += page.items.length;
      tableWrap.hidden = false;
      footer.replaceChildren(h("span", { class: "muted-text", text: `${shown} release${shown === 1 ? "" : "s"} shown, newest first${page.nextAfter ? "" : ". That is all of them."}` }));
      if (page.nextAfter) {
        const cursor = page.nextAfter;
        footer.append(h("button", { class: "button button-secondary", attrs: { type: "button" }, text: "Show more", on: { click: () => void fetchPage(cursor) } }));
      }
    } catch (error) {
      if (signal.aborted || isAbort(error)) return;
      footer.replaceChildren(errorBlock(error, () => void fetchPage(after)));
    }
  };
  void fetchPage(null);
  return wrap;
}

function releaseRow(release: RegisteredRelease, serviceId: string): HTMLElement {
  return h(
    "tr",
    { class: "release-row" },
    h("td", null, time(release.createdAt, { relative: true })),
    h("td", null, h("a", { class: "row-link", attrs: { href: releaseHash(serviceId, release.id), "aria-label": `Open release ${release.id}` }, text: release.id })),
    h("td", null, sourceSummary(release)),
    h("td", null, artifactSummary(release.artifacts)),
    h("td", null, registeredBy(release)),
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
