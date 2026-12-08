// The reporting diagnostic: what Launchpad's records say about one machine identity reporting for one service and
// environment. It has two parts that must never blur:
//
//   CURRENT CONFIGURATION  persisted records as of one instant (association, destination, identity, source, grants,
//                          credential scope and lifecycle).
//   HISTORICAL EVIDENCE    accepted reports. It records what happened, and a later change to configuration does not
//                          rewrite it.
//
// Neither says the pipeline is healthy, reachable, or holds a working secret: Launchpad cannot see the pipeline, and the
// diagnostic does not authenticate anything. Wording here must never say "healthy", "connected" or "verified".
import { ApiError, describeError, type DescribedError } from "../api/errors";
import type { DiagnosticCredential, DiagnosticGrant, LatestReportEvidence, ReportingDiagnostics } from "../api/contract";
import { h, mount, type Child } from "../lib/dom";
import { formatUtcMinute, shortRunId } from "../lib/format";
import { buildHash } from "../lib/router";
import { copyButton, time } from "./components";
import { correlationChip, evidenceChip } from "./evidence";
import { describedErrorBlock, loadingBlock } from "./states";

export interface DiagnosticsContext {
  machineId: string;
  serviceId: string;
  environmentId: string;
  /** Display names, where known. IDs are shown when a name is not available. */
  serviceName?: string;
  environmentName?: string;
}

export interface Guidance {
  code: string;
  /** "fix": configuration stands in the way of the single-credential workflow. "note": worth knowing, may be intended. */
  severity: "fix" | "note";
  title: string;
  detail: string;
  actions: { label: string; href: string }[];
}

const machinePage = (id: string): string => buildHash(["machines", id]);

/**
 * What each issue code means and what an administrator can do about it, using only operations that already exist.
 * Nothing here changes anything: every action is a link to the page where an administrator does it deliberately.
 */
export function guidanceFor(code: string, diagnostics: ReportingDiagnostics, ctx: DiagnosticsContext): Guidance {
  const machine = machinePage(ctx.machineId);
  const credentials = { label: "Credentials on the identity's page", href: machine };
  const grants = { label: "Grants on the identity's page", href: machine };
  const service = { label: "The service's page", href: buildHash(["services", ctx.serviceId]) };
  const destinationNew = { label: "Register a destination", href: buildHash(["destinations", "new"], { service_id: ctx.serviceId, environment_id: ctx.environmentId }) };
  const bindingId = diagnostics.destination?.id;
  const make = (severity: Guidance["severity"], title: string, detail: string, actions: Guidance["actions"] = []): Guidance => ({ code, severity, title, detail, actions });
  const scopeRule = "A credential carries only the grants it was issued with. Adding a grant later does not extend a credential that already exists, and rotating one keeps its old scope.";

  switch (code) {
    case "service_environment_not_associated":
      return make("fix", "The service is not associated with this environment", "Reports for this pair are not accepted until an administrator associates them. Associations cannot be removed.", [service, { label: "Onboarding (step 2)", href: buildHash(["onboarding", ctx.serviceId], { environment_id: ctx.environmentId, machine_id: ctx.machineId }) }]);
    case "destination_missing":
      return make("fix", "No destination is registered for this environment", "A destination says where deployments here are expected to go. It is registered configuration, and Launchpad does not check that it exists.", [destinationNew]);
    case "destination_disabled":
      return make("fix", "The registered destination is disabled", "Revise it to enable it. Reports already received are not changed.", bindingId ? [{ label: "Revise the destination", href: buildHash(["destinations", bindingId, "edit"]) }] : []);
    case "identity_disabled":
      return make("fix", "The machine identity is disabled", "A disabled identity cannot authenticate, and disabling cannot be undone. Create a new identity, grant it what is needed and issue a new credential.", [{ label: "Create a machine identity", href: buildHash(["machines", "new"]) }]);
    case "source_missing":
      return make("fix", "The identity has no registered source", "The source says which CI/CD system its reports come from. Without one it cannot be issued a credential or report. A source can never be changed once registered.", [{ label: "Register a source on the identity's page", href: machine }]);
    case "release_grant_missing":
      return make("fix", "No release-registration grant for this service", "Without it the pipeline cannot register a release. Its reports are still recorded, but they cannot be matched to a registered release and show as unmatched.", [grants]);
    case "release_grant_revoked":
      return make("fix", "The release-registration grant was revoked", `${diagnostics.releaseGrant.revokedCount} earlier grant${diagnostics.releaseGrant.revokedCount === 1 ? " was" : "s were"} revoked and none is active. Add the grant again, then issue a new credential that carries it.`, [grants]);
    case "observation_grant_missing":
      return make("fix", "No observation-reporting grant for this service and environment", "Without it the identity cannot report deployments for this pair. Grants are exact: another environment's grant does not apply.", [grants]);
    case "observation_grant_revoked":
      return make("fix", "The observation-reporting grant was revoked", `${diagnostics.observationGrant.revokedCount} earlier grant${diagnostics.observationGrant.revokedCount === 1 ? " was" : "s were"} revoked and none is active. Add the grant again, then issue a new credential that carries it.`, [grants]);
    case "credentials_missing":
      return make("fix", "No credential has been issued", "Nothing can authenticate as this identity yet. Issuing shows the secret once, so have the CI secret store ready.", [credentials]);
    case "no_active_credentials":
      return make("fix", "Every credential has expired or been revoked", "Issue a new credential, store it in the pipeline's secret store, then remove the old secret there.", [credentials]);
    case "release_scope_not_covered":
      return make("fix", "A release grant exists, but no active credential carries it", `${scopeRule} Issue a new credential that includes the release grant, update the pipeline's secret, then revoke the old credential if it is no longer needed.`, [credentials]);
    case "observation_scope_not_covered":
      return make("fix", "An observation grant exists, but no active credential carries it", `${scopeRule} Issue a new credential that includes the reporting grant, update the pipeline's secret, then revoke the old credential if it is no longer needed.`, [credentials]);
    case "combined_credential_missing":
      return make("note", "Releases and reports are covered by different credentials", "That works if your pipeline uses one credential to register releases and another to report. The reviewed wrapper uses a single credential for both, so for that workflow issue one credential that carries both grants.", [credentials]);
    default:
      return make("note", "Launchpad reported a condition this console does not recognise", `The condition code is “${code}”. The console and the server may be different versions.`);
  }
}

// ---- small pieces ---------------------------------------------------------------------------------------------

type Tone = "ok" | "fix" | "note";
const toneWord: Record<Tone, string> = { ok: "OK", fix: "Fix", note: "Note" };

function checkRow(label: string, tone: Tone, detail: Child): HTMLElement {
  return h(
    "li",
    { class: `diag-row diag-${tone}` },
    h("span", { class: `diag-mark diag-mark-${tone}` }, h("span", { class: "visually-hidden", text: `${toneWord[tone]}: ` }), toneWord[tone]),
    h("span", { class: "diag-label", text: label }),
    h("span", { class: "diag-detail" }, detail),
  );
}

function grantSummary(grant: DiagnosticGrant): { tone: Tone; text: string } {
  if (grant.status === "active") return { tone: "ok", text: `Active${grant.revokedCount ? `, and ${grant.revokedCount} earlier revoked` : ""}` };
  if (grant.status === "revoked") return { tone: "fix", text: `Revoked (${grant.revokedCount}), none active` };
  if (grant.status === "missing") return { tone: "fix", text: "None has been granted" };
  return { tone: "note", text: grant.status };
}

/** Which scopes a credential holds, as two short labelled marks that do not rely on colour. */
export function scopeMarks(credential: Pick<DiagnosticCredential, "releaseScope" | "observationScope">): HTMLElement {
  const mark = (name: string, status: string): HTMLElement => h("span", { class: `scope-mark scope-${/^[a-z]{1,16}$/.test(status) ? status : "unknown"}`, text: `${name}: ${status === "active" ? "yes" : status === "revoked" ? "revoked" : status === "missing" ? "no" : status}`, attrs: { title: status === "active" ? `Carries a live ${name.toLowerCase()} grant for this pair.` : status === "revoked" ? `Carries only a revoked ${name.toLowerCase()} grant.` : `Was not issued with a ${name.toLowerCase()} grant for this pair.` } });
  return h("span", { class: "scope-marks" }, mark("Release", credential.releaseScope), mark("Report", credential.observationScope));
}

/**
 * How long until a credential stops working, or since it did. Computed from the server's timestamps and the browser's
 * clock; the server decides on every real request.
 */
export function expiryText(credential: { expiresAt: string; revokedAt: string | null }, now: Date = new Date()): { text: string; tone: "ok" | "warn" | "danger" } {
  if (credential.revokedAt) return { text: `Revoked ${formatUtcMinute(credential.revokedAt)}`, tone: "danger" };
  const left = Date.parse(credential.expiresAt) - now.getTime();
  if (!Number.isFinite(left)) return { text: "Expiry unknown", tone: "warn" };
  const days = Math.floor(Math.abs(left) / 86_400_000);
  const hours = Math.floor(Math.abs(left) / 3_600_000);
  const span = days >= 1 ? `${days} day${days === 1 ? "" : "s"}` : `${hours} hour${hours === 1 ? "" : "s"}`;
  if (left <= 0) return { text: `Expired ${span} ago`, tone: "danger" };
  return { text: `Expires in ${span}`, tone: left < 14 * 86_400_000 ? "warn" : "ok" };
}

/** A record ID short enough for a table: the full value is the tooltip and the copy button. Detail views show the full ID. */
export function shortId(id: string): HTMLElement {
  return h("span", { class: "short-id" }, h("code", { text: shortRunId(id), attrs: { title: id } }), copyButton(id, "Copy"));
}

// ---- the credential table ---------------------------------------------------------------------------------------

function credentialTable(diagnostics: ReportingDiagnostics): HTMLElement {
  const { items, counts, nextAfter } = diagnostics.credentials;
  if (items.length === 0) return h("p", { class: "muted-text", text: "No credential has been issued for this identity." });
  const columns = ["Credential", "State", "Scopes for this pair", "Expires", "Last authenticated"];
  const rows = items.map((credential) => {
    const expiry = expiryText(credential);
    return h(
      "tr",
      { class: "diag-credential", attrs: { "data-credential-id": credential.id } },
      h("th", { attrs: { scope: "row", "data-label": "Credential" } }, shortId(credential.id)),
      h("td", { attrs: { "data-label": "State" } }, h("span", { class: `pill ${credential.status === "active" ? "pill-active" : "pill-revoked"}`, text: credential.status }), credential.authenticationEligible ? null : h("div", { class: "muted-text", text: credential.status === "active" ? "Not eligible to authenticate" : "" })),
      h("td", { attrs: { "data-label": "Scopes for this pair" } }, scopeMarks(credential)),
      h("td", { attrs: { "data-label": "Expires" } }, h("span", { class: `expiry expiry-${expiry.tone}`, text: expiry.text, attrs: { title: `${formatUtcMinute(credential.expiresAt)}` } })),
      h("td", { attrs: { "data-label": "Last authenticated" } }, time(credential.lastAuthenticatedAt, { relative: true })),
    );
  });
  return h(
    "div",
    null,
    h("div", { class: "table-wrap diag-table-wrap" }, h("table", { class: "data-table diag-credentials" }, h("caption", { class: "visually-hidden", text: "Credentials of this identity and the grants each carries for this service and environment" }), h("thead", null, h("tr", null, ...columns.map((column) => h("th", { text: column, attrs: { scope: "col" } })))), h("tbody", null, ...rows))),
    nextAfter ? h("p", { class: "field-hint", text: `Showing ${items.length} of ${counts.total} credentials. The counts above cover all of them.` }) : null,
  );
}

// ---- configuration --------------------------------------------------------------------------------------------

function configurationRows(d: ReportingDiagnostics, ctx: DiagnosticsContext): HTMLElement {
  const c = d.credentials.counts;
  const release = grantSummary(d.releaseGrant);
  const observation = grantSummary(d.observationGrant);
  const coverage: Tone = c.total === 0 || c.active === 0 ? "fix" : d.releaseGrant.status === "active" && c.activeWithReleaseScope === 0 ? "fix" : d.observationGrant.status === "active" && c.activeWithObservationScope === 0 ? "fix" : c.activeWithBothScopes === 0 ? "note" : "ok";
  const coverageText = c.active === 0 ? "No active credential." : `${c.activeWithObservationScope} active credential${c.activeWithObservationScope === 1 ? " covers" : "s cover"} reporting, ${c.activeWithReleaseScope} cover${c.activeWithReleaseScope === 1 ? "s" : ""} release registration, and ${c.activeWithBothScopes} cover${c.activeWithBothScopes === 1 ? "s" : ""} both in one credential.`;
  return h(
    "ul",
    { class: "diag-rows", attrs: { "aria-label": "Current configuration checks" } },
    checkRow("Service and environment", d.associated ? "ok" : "fix", d.associated ? `${ctx.serviceName ?? d.serviceId} is associated with ${ctx.environmentName ?? d.environmentId}.` : `${ctx.serviceName ?? d.serviceId} is not associated with ${ctx.environmentName ?? d.environmentId}.`),
    checkRow("Registered destination", d.destination ? (d.destination.enabled ? "ok" : "fix") : "fix", d.destination ? h("span", null, `${d.destination.type}, revision ${d.destination.revision}, ${d.destination.enabled ? "enabled" : "disabled"}. `, h("a", { attrs: { href: buildHash(["destinations", d.destination.id]) }, text: "Open" })) : "None is registered."),
    checkRow("Machine identity", d.machine.status === "active" ? "ok" : "fix", d.machine.status === "active" ? "Active." : `Status: ${d.machine.status}. A disabled identity cannot authenticate.`),
    checkRow("Registered source", d.machine.source ? "ok" : "fix", d.machine.source ? `${d.machine.source.system} · ${d.machine.source.instance}. A label, not a network address.` : "None is registered."),
    checkRow("Release-registration grant", release.tone, release.text),
    checkRow("Observation-reporting grant", observation.tone, observation.text),
    checkRow("Credential scope", coverage, coverageText),
    checkRow("Credential lifecycle", c.total === 0 ? "fix" : c.active === 0 ? "fix" : "ok", c.total === 0 ? "No credential issued." : `${c.active} active, ${c.expired} expired, ${c.revoked} revoked (${c.total} in all). ${c.authenticationEligible} eligible to authenticate.`),
  );
}

// ---- historical evidence --------------------------------------------------------------------------------------

function evidenceSection(d: ReportingDiagnostics): HTMLElement {
  const latest: LatestReportEvidence | null = d.reporting.latest;
  const body: Child[] = [];
  if (!d.reporting.everReported || !latest) {
    body.push(h("p", null, h("strong", { text: "Never reported for this service and environment." }), " Launchpad has accepted no report from this identity for this pair. That does not say why: it can be missing permission, an unconfigured pipeline, or a pipeline that has not run."));
  } else {
    const release = latest.releaseId ? h("a", { attrs: { href: buildHash(["services", d.serviceId, "releases", latest.releaseId]) }, text: shortRunId(latest.releaseId) }) : null;
    body.push(
      h(
        "dl",
        { class: "facts diag-evidence" },
        h("dt", { text: "Latest accepted report" }),
        h("dd", null, h("a", { attrs: { href: buildHash(["deployments", latest.observationId]) }, text: shortRunId(latest.observationId) }), " ", h("span", { class: "muted-text" }, "first received ", time(latest.firstReceivedAt, { relative: true }), ", last event ", time(latest.lastReceivedAt, { relative: true }))),
        h("dt", { text: "Release correlation (then)" }),
        h("dd", null, correlationChip(latest.releaseMatch, latest.releaseMatch === "matched" ? "Matched a registered release when it arrived" : "Did not exactly match a registered release when it arrived"), release ? h("span", null, " ", release) : null),
        h("dt", { text: "Destination reference (then)" }),
        h("dd", null, `${latest.bindingMatch === "matched" ? "Matched" : latest.bindingMatch === "mismatch" ? "Differed from" : "No binding to compare with"}${latest.bindingId ? ` the registered destination, revision ${latest.bindingRevision ?? "?"}` : ""}.`, d.destination && latest.bindingId === d.destination.id && latest.bindingRevision !== d.destination.revision ? h("span", { class: "muted-text", text: ` The current registration is revision ${d.destination.revision}.` }) : null),
      ),
    );
  }
  body.push(
    h(
      "dl",
      { class: "facts diag-evidence" },
      h("dt", { text: "Last authenticated" }),
      h("dd", null, time(d.machine.lastAuthenticatedAt, { relative: true }), h("span", { class: "muted-text", text: " Any credential of this identity, for any operation. Authenticating is not reporting." })),
      h("dt", { text: "Last accepted report (any pair)" }),
      h("dd", null, time(d.machine.lastAcceptedReportAt, { relative: true }), h("span", { class: "muted-text", text: " Across every service and environment this identity reports for." })),
    ),
  );
  return h(
    "section",
    { class: "diag-section diag-history", attrs: { "aria-labelledby": "diag-history-title" } },
    h("h4", { attrs: { id: "diag-history-title" } }, "Historical reporting evidence ", evidenceChip("reported")),
    h("p", { class: "diag-note", text: "What was accepted in the past. A later change to a grant, credential or destination does not rewrite it, and it is not a statement about the pipeline now." }),
    ...body,
  );
}

// ---- the whole diagnostic ---------------------------------------------------------------------------------------

export interface DiagnosticsViewOptions {
  /** Leave out the credential table, for a place that shows credentials itself. */
  hideCredentials?: boolean;
}

export function issuesList(diagnostics: ReportingDiagnostics, ctx: DiagnosticsContext): HTMLElement | null {
  if (diagnostics.issues.length === 0) return null;
  const list = h("ul", { class: "diag-issues", attrs: { "aria-label": "What to fix" } });
  for (const code of diagnostics.issues) {
    const g = guidanceFor(code, diagnostics, ctx);
    list.append(
      h(
        "li",
        { class: `diag-issue diag-issue-${g.severity}` },
        h("p", { class: "diag-issue-title" }, h("span", { class: `diag-mark diag-mark-${g.severity}`, text: g.severity === "fix" ? "Fix" : "Note" }), " ", g.title),
        h("p", { class: "diag-issue-detail", text: g.detail }),
        g.actions.length ? h("p", { class: "diag-actions" }, ...g.actions.map((a) => h("a", { attrs: { href: a.href }, text: a.label }))) : null,
      ),
    );
  }
  return list;
}

/** The credential-scope warning for a place that already shows its own credential list (onboarding step 6). */
export function scopeWarnings(diagnostics: ReportingDiagnostics, ctx: DiagnosticsContext): HTMLElement[] {
  const codes = diagnostics.issues.filter((code) => ["release_scope_not_covered", "observation_scope_not_covered", "combined_credential_missing", "no_active_credentials", "credentials_missing"].includes(code));
  return codes.map((code) => {
    const g = guidanceFor(code, diagnostics, ctx);
    return h("div", { class: `limitation diag-scope-${g.severity}`, attrs: { role: "note" } }, h("p", null, h("strong", { text: g.title })), h("p", { text: g.detail }), g.actions.length ? h("p", { class: "diag-actions" }, ...g.actions.map((a) => h("a", { attrs: { href: a.href }, text: a.label }))) : null);
  });
}

export function diagnosticsView(diagnostics: ReportingDiagnostics, ctx: DiagnosticsContext, options: DiagnosticsViewOptions = {}): HTMLElement {
  const issues = issuesList(diagnostics, ctx);
  const fixes = diagnostics.issues.filter((code) => guidanceFor(code, diagnostics, ctx).severity === "fix").length;
  const summary = diagnostics.configurationComplete
    ? h("div", { class: "status-line status-success", attrs: { role: "status" } }, h("strong", { text: "The stored configuration is complete for a single-credential release-and-report workflow." }), " That describes records in Launchpad. It does not show that the pipeline holds this credential, can reach Launchpad, or has run.")
    : h("div", { class: `status-line ${fixes > 0 ? "status-warning" : "status-note"}`, attrs: { role: "status" } }, h("strong", { text: fixes > 0 ? `${fixes} configuration item${fixes === 1 ? "" : "s"} to fix.` : "Nothing is blocking, but the configuration is not the single-credential workflow." }), " Split or observation-only setups can be intentional; this is guidance, not a failure.");
  return h(
    "div",
    { class: "diagnostics" },
    h("p", { class: "diag-asof muted-text" }, `Read ${formatUtcMinute(diagnostics.asOf)} for ${ctx.serviceName ?? diagnostics.serviceId} in ${ctx.environmentName ?? diagnostics.environmentId}. `, h("span", { text: "Read-only: nothing here changes a grant, credential or setting." })),
    summary,
    issues,
    h(
      "section",
      { class: "diag-section diag-config", attrs: { "aria-labelledby": "diag-config-title" } },
      h("h4", { attrs: { id: "diag-config-title" } }, "Current configuration ", evidenceChip("registered")),
      h("p", { class: "diag-note", text: "Persisted records at the time above. It can change at any moment." }),
      configurationRows(diagnostics, ctx),
      options.hideCredentials ? null : credentialTable(diagnostics),
    ),
    evidenceSection(diagnostics),
    h("details", { class: "step-disclosure diag-limits" }, h("summary", { text: "What this cannot tell you" }), h("p", { text: "Launchpad cannot see which secret is installed in your pipeline, whether its runner can reach Launchpad, whether it tried and was refused, or why a particular report did not arrive. A latest report that is unmatched does not show that a missing permission caused it. Run the pipeline, or the credential check, and read the result there." })),
  );
}

// ---- loading ---------------------------------------------------------------------------------------------------

/** What a failed diagnostic request means. The diagnostic is for administrators and needs the server to implement it. */
export function diagnosticsProblem(error: unknown): DescribedError {
  if (error instanceof ApiError && error.status === 403) return { kind: "forbidden", title: "Diagnostics are for organization administrators", detail: "Launchpad refused this account. Reporting diagnostics need an active administrator." };
  if (error instanceof ApiError && error.status === 404) return { kind: "not_found", title: "That machine identity, service or environment was not found", detail: "One of them does not exist in this organization." };
  if (error instanceof ApiError && error.status === 503) return { kind: "unavailable", title: "Diagnostics are not available on this installation", detail: "The server reports its storage does not implement reporting diagnostics. Grants, credentials and reports can still be read on their own pages." };
  return describeError(error);
}

/**
 * Fills `host` with the diagnostic for one pair: loading, the result, or an error with a retry. Returns a disposer that
 * cancels the request. `load` is injected so pages and tests choose the transport.
 */
export function diagnosticsPanel(host: HTMLElement, ctx: DiagnosticsContext, load: (signal: AbortSignal) => Promise<ReportingDiagnostics>, options: DiagnosticsViewOptions = {}): () => void {
  let controller = new AbortController();
  let disposed = false;
  const run = async (): Promise<void> => {
    controller.abort();
    controller = new AbortController();
    host.setAttribute("aria-busy", "true");
    mount(host, loadingBlock("Reading Launchpad's records…"));
    try {
      const data = await load(controller.signal);
      if (disposed) return;
      mount(host, diagnosticsView(data, ctx, options), h("p", { class: "form-actions" }, h("button", { class: "button button-secondary", attrs: { type: "button" }, text: "Check again", on: { click: () => void run() } })));
    } catch (error) {
      if (disposed || (error instanceof DOMException && error.name === "AbortError")) return;
      mount(host, describedErrorBlock(diagnosticsProblem(error), () => void run()));
    } finally {
      if (!disposed) host.removeAttribute("aria-busy");
    }
  };
  void run();
  return () => {
    disposed = true;
    controller.abort();
  };
}
