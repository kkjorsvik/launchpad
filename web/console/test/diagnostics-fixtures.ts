// Server-shaped reporting diagnostics (GET /v1/machine-identities/{id}/reporting-diagnostics), and a derivation that
// follows platform/api/reporting-diagnostics.md so a fake backend answers the way the real one does: from grants,
// credentials, the destination and accepted reports, never from a shortcut. Synthetic values only.
type Json = Record<string, any>;

export function diagnosticsJson(overrides: Json = {}): Json {
  return {
    as_of: "2026-12-08T12:00:00Z",
    service_id: "svc_catalog",
    environment_id: "env_dev",
    associated: true,
    destination: { id: "binding_example", revision: 2, type: "kubernetes", enabled: true },
    machine: { id: "machine_example", status: "active", source: { system: "woodpecker", instance: "example-ci" }, last_authenticated_at: "2026-12-08T11:58:00Z", last_accepted_report_at: "2026-12-08T11:58:01Z" },
    release_grant: { capability: "release.register", status: "active", active_grant_id: "grant_release", revoked_count: 0 },
    observation_grant: { capability: "deployment.observation.report", status: "active", active_grant_id: "grant_report", revoked_count: 0 },
    credentials: {
      counts: { total: 1, active: 1, expired: 0, revoked: 0, authentication_eligible: 1, active_with_release_scope: 1, active_with_observation_scope: 1, active_with_both_scopes: 1 },
      items: [{ id: "credential_example", status: "active", created_at: "2026-12-07T12:00:00Z", expires_at: "2027-01-14T12:00:00Z", revoked_at: null, last_authenticated_at: "2026-12-08T11:58:00Z", release_scope: "active", observation_scope: "active", has_live_grants: true, authentication_eligible: true }],
      next_after: null,
    },
    reporting: { ever_reported: true, latest: { observation_id: "obs_example", first_received_at: "2026-12-08T11:57:00Z", last_received_at: "2026-12-08T11:58:01Z", release_id: "rel_example", release_match: "matched", binding_id: "binding_example", binding_revision: 2, binding_match: "matched" } },
    configuration_complete: true,
    issues: [],
    ...overrides,
  };
}

export interface DeriveInput {
  identity: Json;
  grants: Json[];
  credentials: Json[];
  /** The service's destination for the pair, in the administrator binding shape, or null. */
  binding: Json | null;
  associated: boolean;
  serviceId: string;
  environmentId: string;
  /** Accepted observation runs (the list shape). Only those from this identity and pair count. */
  runs: Json[];
  now?: Date;
}

export function deriveDiagnostics(input: DeriveInput): Json {
  const now = input.now ?? new Date("2026-12-08T12:00:00Z");
  const { identity, serviceId, environmentId } = input;
  const releaseGrants = input.grants.filter((g) => g.capability === "release.register" && g.service_id === serviceId && (g.environment_id ?? null) === null);
  const reportGrants = input.grants.filter((g) => g.capability === "deployment.observation.report" && g.service_id === serviceId && g.environment_id === environmentId);
  const summary = (capability: string, grants: Json[]): Json => {
    const active = grants.find((g) => !g.revoked_at);
    const revoked = grants.filter((g) => g.revoked_at).length;
    return { capability, status: active ? "active" : revoked > 0 ? "revoked" : "missing", active_grant_id: active?.id ?? null, revoked_count: revoked };
  };
  const release = summary("release.register", releaseGrants);
  const observation = summary("deployment.observation.report", reportGrants);
  const exactIds = (grants: Json[]): Set<string> => new Set(grants.map((g) => g.id));
  const releaseLive = exactIds(releaseGrants.filter((g) => !g.revoked_at));
  const reportLive = exactIds(reportGrants.filter((g) => !g.revoked_at));

  const items = [...input.credentials]
    .sort((a, b) => String(b.created_at).localeCompare(String(a.created_at)) || String(a.id).localeCompare(String(b.id)))
    .map((c) => {
      const status = c.revoked_at ? "revoked" : Date.parse(c.expires_at) <= now.getTime() ? "expired" : "active";
      const ids = c.grant_ids as string[];
      const scope = (live: Set<string>, grants: Json[]): string => (ids.some((id) => live.has(id)) ? "active" : ids.some((id) => grants.some((g) => g.id === id && g.revoked_at)) ? "revoked" : "missing");
      const hasLive = ids.some((id) => input.grants.some((g) => g.id === id && !g.revoked_at));
      return { id: c.id, status, created_at: c.created_at, expires_at: c.expires_at, revoked_at: c.revoked_at ?? null, last_authenticated_at: c.last_used_at ?? null, release_scope: scope(releaseLive, releaseGrants), observation_scope: scope(reportLive, reportGrants), has_live_grants: hasLive, authentication_eligible: status === "active" && identity.status === "active" && identity.source !== null && hasLive };
    });
  const active = items.filter((c) => c.status === "active");
  const counts = {
    total: items.length,
    active: active.length,
    expired: items.filter((c) => c.status === "expired").length,
    revoked: items.filter((c) => c.status === "revoked").length,
    authentication_eligible: items.filter((c) => c.authentication_eligible).length,
    active_with_release_scope: active.filter((c) => c.release_scope === "active").length,
    active_with_observation_scope: active.filter((c) => c.observation_scope === "active").length,
    active_with_both_scopes: active.filter((c) => c.release_scope === "active" && c.observation_scope === "active").length,
  };

  const issues: string[] = [];
  if (!input.associated) issues.push("service_environment_not_associated");
  if (!input.binding) issues.push("destination_missing");
  else if (!input.binding.enabled) issues.push("destination_disabled");
  if (identity.status !== "active") issues.push("identity_disabled");
  if (!identity.source) issues.push("source_missing");
  if (release.status === "missing") issues.push("release_grant_missing");
  if (release.status === "revoked") issues.push("release_grant_revoked");
  if (observation.status === "missing") issues.push("observation_grant_missing");
  if (observation.status === "revoked") issues.push("observation_grant_revoked");
  if (counts.total === 0) issues.push("credentials_missing");
  else if (counts.active === 0) issues.push("no_active_credentials");
  else {
    if (release.status === "active" && counts.active_with_release_scope === 0) issues.push("release_scope_not_covered");
    if (observation.status === "active" && counts.active_with_observation_scope === 0) issues.push("observation_scope_not_covered");
    if (release.status === "active" && observation.status === "active" && counts.active_with_release_scope > 0 && counts.active_with_observation_scope > 0 && counts.active_with_both_scopes === 0) issues.push("combined_credential_missing");
  }

  const mine = input.runs
    .filter((run) => run.identity.reporter_id === identity.id && run.derived.service_id === serviceId && run.derived.environment_id === environmentId)
    .sort((a, b) => String(b.derived.last_received_at).localeCompare(String(a.derived.last_received_at)) || String(b.id).localeCompare(String(a.id)));
  const latest = mine[0];
  return diagnosticsJson({
    as_of: now.toISOString().replace(/\.\d{3}Z$/, "Z"),
    service_id: serviceId,
    environment_id: environmentId,
    associated: input.associated,
    destination: input.binding ? { id: input.binding.id, revision: input.binding.revision, type: input.binding.destination_type, enabled: input.binding.enabled } : null,
    machine: { id: identity.id, status: identity.status, source: identity.source ?? null, last_authenticated_at: identity.last_used_at ?? null, last_accepted_report_at: identity.last_reported_at ?? null },
    release_grant: release,
    observation_grant: observation,
    credentials: { counts, items, next_after: null },
    reporting: {
      ever_reported: mine.length > 0,
      latest: latest ? { observation_id: latest.id, first_received_at: latest.derived.first_received_at, last_received_at: latest.derived.last_received_at, release_id: latest.derived.release.id ?? null, release_match: latest.derived.release.match, binding_id: latest.derived.binding.reference?.id ?? null, binding_revision: latest.derived.binding.reference?.revision ?? null, binding_match: latest.derived.binding.match } : null,
    },
    configuration_complete: issues.length === 0,
    issues,
  });
}
