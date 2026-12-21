import type { BaselineResult, EventData, ObservationEvent, ObservationRun, ReleaseClaim } from "../../api/contract";
import { getObservation, listObservationEvents } from "../../api/data";
import type { Directory } from "../../api/directory";
import { ApiError } from "../../api/errors";
import { h, mount, type Child } from "../../lib/dom";
import { formatDuration, humanize, parseTime } from "../../lib/format";
import { buildHash } from "../../lib/router";
import { releaseHash, serviceHash } from "../services/shared";
import { pipelineFacts } from "../../ui/pipeline";
import { destinationSummary, flagPills, identifier, statePill, time, yesNoUnknown } from "../../ui/components";
import { authorizationChip, correlationChip, disputedChip, evidenceChip, evidenceSection, externallyReportedChip, facts, staleChip, verifiedNone } from "../../ui/evidence";
import { flagInfo, sortFlags } from "../../ui/flags";
import { emptyBlock, errorBlock, loadingBlock } from "../../ui/states";
import { registeredRevision } from "./registered-revision";
import { authorizationLabel, bindingMatchLabel, effectLabel, matchLabel, provenanceLabel } from "./labels";

export interface DetailContext {
  directory: Directory;
  role: "admin" | "member";
}

export function renderDeploymentDetail(root: HTMLElement, context: DetailContext, id: string): () => void {
  const controller = new AbortController();
  let disposed = false;
  const back = h("a", { class: "back-link", attrs: { href: buildHash(["deployments"]) }, text: "← All deployments" });

  async function load(): Promise<void> {
    mount(root, back, loadingBlock("Loading deployment…"));
    try {
      const [run, events] = await Promise.all([getObservation(id, controller.signal), listObservationEvents(id, null, controller.signal)]);
      if (disposed) return;
      const eventList = [...events.items];
      const timeline = h("div", { class: "timeline-host" });
      mount(root, back, header(run, context.directory), banner(run), h("div", { class: "evidence-stack" }, baselineSection(run), identitySection(run, context.role), reportedSection(run), derivedSection(run, context.directory, context.role, controller.signal), verifiedSection(run), runtimeSection(run)), h("section", { class: "panel timeline-panel", attrs: { "aria-labelledby": "timeline-title" } }, h("h3", { text: "Event timeline", attrs: { id: "timeline-title" } }), h("p", { class: "evidence-help", text: "Each event shows two clocks: when the reporter says it happened (reported) and when Launchpad received it (derived). Only the receipt time is Launchpad's own." }), timeline));
      renderTimeline(timeline, eventList, events.nextAfter, async (cursor) => {
        const next = await listObservationEvents(id, cursor, controller.signal);
        eventList.push(...next.items);
        return next;
      });
    } catch (error) {
      if (disposed || (error instanceof DOMException && error.name === "AbortError")) return;
      if (error instanceof ApiError && error.status === 404) {
        mount(root, back, emptyBlock("Deployment not found", "It does not exist, or you do not have access to the service it belongs to."));
        return;
      }
      mount(root, back, errorBlock(error, () => void load()));
    }
  }

  void load();
  return () => {
    disposed = true;
    controller.abort();
  };
}

function header(run: ObservationRun, directory: Directory): HTMLElement {
  const service = directory.serviceName(run.derived.serviceId);
  const environment = directory.environmentName(run.derived.environmentId);
  return h(
    "div",
    { class: "detail-header" },
    h("div", null, h("p", { class: "eyebrow", text: run.reported.kind === "rollback" ? "Reported rollback" : "Reported deployment" }), h("h2", { text: `${service} → ${environment}` })),
    h("div", { class: "detail-state" }, h("span", { class: "detail-state-label", text: "Reported outcome" }), statePill(run.derived.state, run.derived.stale)),
  );
}

function banner(run: ObservationRun): HTMLElement {
  const chips = h("div", { class: "status-chips" }, externallyReportedChip(), authorizationChip(authorizationLabel(run.authorizationAssessment).split(".")[0] ?? ""));
  if (run.derived.stale) chips.append(staleChip());
  if (run.derived.state === "disputed") chips.append(disputedChip());
  if (run.derived.release.match === "unmatched") chips.append(correlationChip("unmatched", matchLabel("unmatched")));
  return h(
    "div",
    { class: "observed-banner observed-banner-detail", attrs: { role: "note" } },
    h("p", null, h("strong", { text: provenanceLabel(run.provenance) + "." }), " Launchpad did not authorize or approve this deployment."),
    chips,
    run.derived.stale ? h("p", { text: "No finishing report has arrived within 24 hours of the first report. The outcome is unknown; it is not recorded as a failure." }) : null,
    run.derived.state === "disputed" ? h("p", { text: "The reports disagree about the outcome, so Launchpad shows the evidence and does not choose a verdict. The timeline lists every report." }) : null,
  );
}

// ---- evidence sections -------------------------------------------------------

function identitySection(run: ObservationRun, role: "admin" | "member"): HTMLElement {
  return evidenceSection(
    "identity",
    "Who reported this",
    facts([
      ["Machine identity", h("span", null, identifier(run.identity.reporterId), role === "admin" ? h("span", null, " ", h("a", { attrs: { href: buildHash(["machines", run.identity.reporterId]) }, text: "View machine identity" })) : null)],
      ["Reporting system", `${run.identity.source.system} (${run.identity.source.instance})`],
    ]),
  );
}

function reportedSection(run: ObservationRun): HTMLElement {
  const r = run.reported;
  const terminal = r.terminal;
  return evidenceSection(
    "reported",
    "What the pipeline reported",
    facts([
      ...pipelineFacts(run),
      ["GitOps result", r.run.job === "gitops-landed" && r.run.expectedGitOpsCommit && terminal?.result === "succeeded" &&
        r.release.artifacts.some((a) => a.type === "oci-image")
        ? "The pipeline reported that the GitOps change landed with the image digest shown below." : null],
      ["Expected GitOps commit", r.run.expectedGitOpsCommit ? identifier(r.run.expectedGitOpsCommit) : "Not reported"],
      ["Run ID (opaque)", h("span", null, identifier(r.run.id), h("span", { class: "muted-text", text: " The identity of this run in Launchpad. A report that repeats it with a different attempt is a different run." }))],
      ["Kind", humanize(r.kind)],
      ["Release", releaseDetail(r.release)],
      ["Previous release", r.previousRelease ? releaseDetail(r.previousRelease) : null],
      ["Destination", h("div", null, destinationSummary(r.destination))],
      ["Binding it referenced", r.binding ? `${r.binding.id} revision ${r.binding.revision}` : null],
      ["Started (reporter's clock)", time(r.startedAt)],
      ["Finished (reporter's clock)", time(r.finishedAt)],
      ["Reported duration", formatDuration(r.startedAt, r.finishedAt)],
    ]),
    terminal ? terminalClaim(terminal) : h("p", { class: "muted-text", text: "No finishing report has been received yet." }),
  );
}

function terminalClaim(data: EventData): HTMLElement {
  return h(
    "div",
    { class: "claim-block" },
    h("h4", { text: "Reported result" }),
    facts([
      ["Result", data.result ? humanize(data.result) : null],
      ["Effect on the destination", data.destinationEffect ? effectLabel(data.destinationEffect) : null],
      ["Failure code", data.failureCode ?? null],
      ["Release reported active afterwards", data.resultingRelease ? releaseDetail(data.resultingRelease) : null],
      ["Verification the pipeline ran", data.verification ? `Performed: ${yesNoUnknown(data.verification.performed)}${data.verification.method ? ` · ${data.verification.method}` : ""}${data.verification.performed ? ` · passed: ${yesNoUnknown(data.verification.passed)}` : ""}` : null],
      ["Rollback", data.rollback ? `Attempted: ${yesNoUnknown(data.rollback.attempted)}${data.rollback.attempted ? ` · verified: ${yesNoUnknown(data.rollback.verified)}` : ""}` : null],
    ]),
  );
}

export function releaseDetail(release: ReleaseClaim): HTMLElement {
  const wrap = h("div", { class: "release-detail" });
  if (release.id) wrap.append(h("div", null, h("span", { class: "muted-text", text: "Release ID " }), identifier(release.id)));
  for (const artifact of release.artifacts) {
    wrap.append(h("div", { class: "artifact-row" }, h("strong", { text: artifact.name }), h("span", { class: "muted-text", text: ` ${artifact.type} ` }), identifier(artifact.digest, "digest")));
  }
  for (const source of release.sources) {
    wrap.append(h("div", { class: "source-row" }, h("span", { class: "muted-text", text: "Commit " }), identifier(source.commit, "commit"), source.repositoryUrl ? h("span", { class: "muted-text", text: ` ${source.repositoryUrl}` }) : null));
  }
  if (!release.id && release.artifacts.length === 0 && release.sources.length === 0) wrap.append(h("span", { class: "muted-text", text: "—" }));
  return wrap;
}

function derivedSection(run: ObservationRun, directory: Directory, role: "admin" | "member", signal: AbortSignal): HTMLElement {
  const d = run.derived;
  const flags = sortFlags(d.flags);
  return evidenceSection(
    "derived",
    "What Launchpad worked out",
    facts([
      ["Service", h("span", null, directory.service(d.serviceId) ? h("a", { attrs: { href: serviceHash(d.serviceId) }, text: directory.serviceName(d.serviceId) }) : directory.serviceName(d.serviceId), h("span", { class: "muted-text", text: ` · ${d.serviceId}` }))],
      ["Environment", h("span", null, directory.environmentName(d.environmentId), h("span", { class: "muted-text", text: ` · ${d.environmentId}` }))],
      ["Outcome", h("span", null, statePill(d.state, d.stale), h("span", { class: "muted-text", text: ` computed from ${d.eventCount} reported event${d.eventCount === 1 ? "" : "s"}; arrival order does not change it` }))],
      ["Registered release", releaseMatch(run)],
      ["Destination binding", bindingMatch(run, role)],
      ["Registered destination at that revision", h("div", null, evidenceChip("registered"), registeredRevision(run, signal))],
      ["First report received", time(d.firstReceivedAt)],
      ["Latest report received", time(d.lastReceivedAt)],
    ]),
    h("div", { class: "claim-block" }, h("h4", { text: "Flags" }), flags.length === 0 ? h("p", { class: "muted-text", text: "No flags. Launchpad found nothing to qualify in this report." }) : h("ul", { class: "flag-list" }, ...flags.map((flag) => h("li", null, flagPills([flag]), h("span", { class: "flag-explanation", text: flagInfo(flag).explanation }))))),
  );
}

function releaseMatch(run: ObservationRun): HTMLElement {
  const release = run.derived.release;
  return h(
    "div",
    null,
    h("div", { text: matchLabel(release.match) }),
    release.id ? h("div", { class: "muted-text" }, "Release ", identifier(release.id), " ", h("a", { attrs: { href: releaseHash(run.derived.serviceId, release.id) }, text: "View registered release" })) : null,
    release.artifactIds.length ? h("div", { class: "muted-text", text: `${release.artifactIds.length} registered artifact${release.artifactIds.length === 1 ? "" : "s"} linked` }) : null,
    release.sourceMismatch ? h("div", { class: "match-warning", text: "The reported source commit differs from the registered release." }) : null,
  );
}

function bindingMatch(run: ObservationRun, role: "admin" | "member"): HTMLElement {
  const binding = run.derived.binding;
  return h(
    "div",
    null,
    h("div", { text: bindingMatchLabel(binding.match) }),
    binding.reference ? h("div", { class: "muted-text" }, `Binding ${binding.reference.id} revision ${binding.reference.revision}${binding.disabled ? " (disabled)" : ""}`, role === "admin" ? h("span", null, " ", h("a", { attrs: { href: buildHash(["destinations", binding.reference.id]) }, text: "View registered destination" })) : null) : null,
  );
}

function baselineSection(run: ObservationRun): HTMLElement | null {
  const b = run.baseline;
  if (!b) return null;
  const here = b.observationId === run.id;
  // Older APIs omit the destination status. Never infer it from provider results.
  const warning = b.destinationStatus === "disabled"
    ? "The destination binding is disabled. Select an observation that matches an enabled destination."
    : b.destinationStatus === "revision_changed"
      ? "The destination binding changed. Select an observation that matches the current destination."
      : b.destinationStatus && b.destinationStatus !== "eligible"
        ? "The destination binding is unavailable. Review the registered destination before selecting a baseline."
        : null;
  function sample(name: string, target: string, check: BaselineResult): HTMLElement {
    const result = check.result === "mixed_digests" ? "Mixed runtime digests" : humanize(check.result);
    return h("div", null,
      h("h4", { text: name }),
      h("p", { class: "evidence-help", text: target }),
      facts([
        [warning ? "Historical result" : "Latest result", h("strong", { text: result })],
        ["Last checked", check.checkedAt ? time(check.checkedAt) : "Not checked"],
        ["Last confirmed", check.confirmedAt ? time(check.confirmedAt) : "No confirmation"],
      ]),
    );
  }
  return h("section", { class: "evidence evidence-verified", attrs: { "data-evidence": "baseline", "aria-labelledby": "baseline-title" } },
    h("h3", { text: "Verification baseline", attrs: { id: "baseline-title" } }),
    facts([
      ["Selected observation", here ? h("span", null, "This deployment · ", identifier(run.id))
        : h("a", { text: b.observationId, attrs: { href: buildHash(["deployments", b.observationId]) } })],
      ["Selected", time(b.selectedAt)],
      ["Destination binding", warning ? "Needs review" : b.destinationStatus === "eligible" ? "Eligible" : "Status not reported"],
    ]),
    warning ? h("div", { class: "baseline-invalid" },
      h("strong", { text: "Baseline needs review. " }), warning,
      h("p", { text: "This selection cannot be checked again. The results and times below are historical." }),
    ) : null,
    b.newerReport ? h("p", { class: "baseline-review", text: "A newer report is available for this destination. Review the baseline before changing it." }) : null,
    h("div", { class: "baseline-providers" },
      sample("Argo CD revision", b.application, b.argo),
      sample("Kubernetes runtime", b.workload, b.kubernetes)),
    h("p", { class: "evidence-help", text: here
      ? "Only checks for this selection appear here. Deployment history below includes earlier and individual checks."
      : "These checks belong to the selected observation. The evidence below belongs to the deployment you opened." }),
  );
}

function runtimeSection(run: ObservationRun): HTMLElement | null {
  if (!run.runtimeChecks?.length) return null;
  return h("section", { class: "evidence evidence-verified", attrs: { "data-evidence": "runtime" } },
    h("h3", { text: "Kubernetes runtime images" }),
    ...run.runtimeChecks.map((check, index) => {
      // Historical mixed samples also carry the broad API result "rollout".
      const result = check.reason === "mixed_digests"
        ? "Mixed runtime digests. The sampled replicas reported different image digests."
        : check.reason === "replicas_transitioning"
          ? "Deployment replicas transitioning"
          : humanize(check.result) + " · " + humanize(check.reason);
      const ids = [...new Set(check.replicas.map((r) => r.imageID))];
      return h("div", null,
        h("h4", { text: index === 0 ? "Latest runtime check" : "Earlier runtime confirmation" }),
        facts([
          ["Checked", time(check.checkedAt)],
          ["Cluster / namespace / Deployment / container", [check.cluster, check.namespace, check.deployment, check.container].join(" / ")],
          ["Runtime result", result],
          ["Registered digest", check.expected ? identifier(check.expected, "digest") : "Unresolved"],
          ["Declared image", check.declared ? identifier(check.declared) : "Unavailable"],
          ["Replicas", check.declared ? `${check.running} running · ${check.active} active · ${check.desired} desired · ${check.terminating} terminating (excluded)` : "Unavailable"],
          ["Runtime image IDs", ids.length ? h("div", null, ...ids.map((id) => h("div", null, identifier(id)))) : "No supported identity"],
        ]),
      );
    }),
  );
}

function verifiedSection(run: ObservationRun): HTMLElement {
  const checks = run.argoChecks ?? [];
  if (checks.length) {
    const reasons: Record<string, string> = {
      confirmed: "Expected revision confirmed at check time.",
      pending: "Argo CD is comparing the expected revision, but it is out of sync.",
      mismatch: "A different revision is synchronized. This check cannot establish whether the expected revision was ever synchronized.",
      unavailable: "Provider unavailable",
      denied: "Access denied",
      incomplete: "Incomplete or inconsistent comparison",
      ambiguous: "Ambiguous or multiple sources",
    };
    return h("section", { class: "evidence evidence-verified", attrs: { "data-evidence": "verified" } },
      h("h3", { text: "Independent Argo CD checks" }),
      h("p", { class: "evidence-help", text: "Synchronization compares Git revisions. Health describes the Application. Neither establishes the running image." }),
      ...checks.map((check, index) => h("div", null,
        h("h4", { text: index === 0 ? "Latest check" : "Earlier confirmation" }),
        facts([
          ["Checked", time(check.checkedAt)],
          ["Argo CD", check.provider],
          ["Application (namespace/project/name)", check.application],
          // Older records called every OutOfSync comparison pending.
          ["Revision check", check.sync === "OutOfSync" && (check.result === "pending" || check.result === "mismatch") && check.observed !== check.expected
            ? "Argo CD is out of sync and comparing a different revision."
            : reasons[check.result] ?? "Unrecognized result"],
          ["Expected GitOps commit", identifier(check.expected)],
          ["Compared GitOps commit", check.observed ? identifier(check.observed) : "Unavailable"],
          ["Argo CD synchronization", check.sync || "Unavailable"],
          ["Argo CD Application health", check.health || "Unavailable"],
        ]),
      )),
    );
  }
  return evidenceSection(
    "verified",
    "What Launchpad verified",
    h("p", { text: run.reported.run.expectedGitOpsCommit ? "No Argo CD check recorded." : "Exact revision verification unavailable. The pipeline did not report an expected GitOps commit." }),
    run.runtimeChecks?.length ? null : verifiedNone(),
  );
}

// ---- timeline ------------------------------------------------------------------

function eventTitle(event: ObservationEvent): string {
  const data: EventData = event.reported.data;
  if (event.kind === "started") return "Started";
  if (event.kind === "progress") return data.stage ? `Progress: ${data.stage}` : "Progress";
  if (event.kind === "finished") return `Finished: ${data.result ? humanize(data.result) : "no result stated"}`;
  return humanize(event.kind);
}

function lag(event: ObservationEvent): string {
  const reported = parseTime(event.reported.occurredAt);
  const received = parseTime(event.derived.receivedAt);
  if (!reported || !received) return "";
  const seconds = Math.round((received.getTime() - reported.getTime()) / 1000);
  if (seconds < -5) return "Reporter clock was ahead of Launchpad's";
  return seconds <= 5 ? "Received about when reported" : `Received ${formatDuration(event.reported.occurredAt, event.derived.receivedAt)} after it was reported`;
}

function renderTimeline(host: HTMLElement, events: ObservationEvent[], nextAfter: string | null, more: (cursor: string) => Promise<{ items: ObservationEvent[]; nextAfter: string | null }>): void {
  const list = h("ol", { class: "timeline" });
  const footer = h("div", { class: "list-footer" });
  mount(host, list, footer);
  const render = (items: readonly ObservationEvent[]): void => {
    for (const event of items) list.append(timelineItem(event));
  };
  const renderFooter = (cursor: string | null): void => {
    footer.replaceChildren();
    if (!cursor) return;
    const button = h("button", { class: "button button-secondary", attrs: { type: "button" }, text: "Load more events" });
    button.addEventListener("click", async () => {
      button.disabled = true;
      try {
        const next = await more(cursor);
        render(next.items);
        renderFooter(next.nextAfter);
      } catch {
        button.disabled = false;
        footer.append(h("span", { class: "inline-error", text: "Could not load more events", attrs: { role: "alert" } }));
      }
    });
    footer.append(button);
  };
  if (events.length === 0) {
    list.append(h("li", { class: "muted-text", text: "No events." }));
    return;
  }
  render(events);
  renderFooter(nextAfter);
}

function timelineItem(event: ObservationEvent): HTMLElement {
  const data = event.reported.data;
  const details: Child[] = [];
  if (data.destinationEffect) details.push(h("div", { text: effectLabel(data.destinationEffect) }));
  if (data.failureCode) details.push(h("div", { text: `Failure code: ${data.failureCode}` }));
  if (data.verification) details.push(h("div", { text: `Verification ${data.verification.performed ? "performed" : "not performed"}${data.verification.method ? ` (${data.verification.method})` : ""}${data.verification.performed ? `, passed: ${yesNoUnknown(data.verification.passed)}` : ""}` }));
  if (data.rollback) details.push(h("div", { text: `Rollback attempted: ${yesNoUnknown(data.rollback.attempted)}${data.rollback.attempted ? `, verified: ${yesNoUnknown(data.rollback.verified)}` : ""}` }));
  return h(
    "li",
    { class: `timeline-item timeline-${/^[a-z_]{1,16}$/.test(event.kind) ? event.kind : "other"}` },
    h("div", { class: "timeline-marker", attrs: { "aria-hidden": "true" } }),
    h(
      "div",
      { class: "timeline-body" },
      h("div", { class: "timeline-title" }, h("strong", { text: eventTitle(event) }), h("span", { class: "muted-text", text: ` · event ${event.sequence}` })),
      h("div", { class: "timeline-times" }, h("span", { class: "time-label evidence-label-reported", text: "Reported" }), time(event.reported.occurredAt), h("span", { class: "time-label evidence-label-derived", text: "Received" }), time(event.derived.receivedAt)),
      lag(event) ? h("div", { class: "muted-text", text: lag(event) }) : null,
      ...details,
      event.derived.flags.length ? h("div", { class: "timeline-flags" }, flagPills(event.derived.flags)) : null,
      h("div", { class: "timeline-ids muted-text" }, "Event ID ", h("code", { text: event.eventId })),
    ),
  );
}
