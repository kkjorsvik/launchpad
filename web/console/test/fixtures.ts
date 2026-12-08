// Server-shaped JSON, built from platform/api/observation_dto.go and the example
// in platform/api/deployment-observations.md. Tests mutate copies of these.
const digest = "sha256:" + "a".repeat(64);
const otherDigest = "sha256:" + "b".repeat(64);

export function runJson(overrides: Record<string, unknown> = {}): Record<string, any> {
  const base: Record<string, any> = {
    id: "obs_example",
    provenance: "externally_observed",
    authorization_assessment: "not_evaluated",
    identity: { reporter_id: "machine_example", source: { system: "github-actions", instance: "github.com" } },
    reported: {
      run: { id: "repo-example:987", attempt: 1, job: "deploy" },
      kind: "deploy",
      release: { artifacts: [{ name: "image", type: "oci-image", digest }], sources: [{ commit: "0123456789abcdef0123456789abcdef01234567" }] },
      destination: { type: "aws-ecs", locator: { account_id: "123456789012", region: "us-east-1", cluster: "example", service: "catalog" } },
      started_at: "2026-12-02T10:00:00Z",
      finished_at: "2026-12-02T10:01:00Z",
      terminal: { result: "succeeded", destination_effect: "changed" },
    },
    derived: {
      service_id: "svc_catalog",
      environment_id: "env_dev",
      state: "succeeded",
      stale: false,
      release: { id: "rel_example", match: "matched", artifact_ids: ["art_1"], source_mismatch: false },
      binding: { reference: { id: "binding_example", revision: 2 }, match: "matched", disabled: false },
      first_received_at: "2026-12-02T10:01:01Z",
      last_received_at: "2026-12-02T10:01:01Z",
      event_count: 2,
      flags: [],
      terminal_event_id: "finish",
    },
    verified: [],
  };
  return deepMerge(base, overrides);
}

export function eventJson(overrides: Record<string, unknown> = {}): Record<string, any> {
  const base: Record<string, any> = {
    event_id: "start",
    sequence: 1,
    kind: "started",
    reported: { occurred_at: "2026-12-02T10:00:00Z", data: {} },
    derived: { received_at: "2026-12-02T10:01:01Z", ingest_seq: 1, flags: [] },
    identity: { reporter_id: "machine_example", credential_id: "credential_example" },
  };
  return deepMerge(base, overrides);
}

export function finishEventJson(overrides: Record<string, unknown> = {}): Record<string, any> {
  return eventJson({
    event_id: "finish",
    sequence: 2,
    kind: "finished",
    reported: { occurred_at: "2026-12-02T10:01:00Z", data: { result: "succeeded", destination_effect: "changed" } },
    derived: { ingest_seq: 2 },
    ...overrides,
  });
}

export function page<T>(items: T[], next: string | null = null): { items: T[]; next_after: string | null } {
  return { items, next_after: next };
}

export const services = [
  { id: "svc_catalog", revision: 1, slug: "catalog", name: "Catalog API", owning_team_id: "team_a", environment_ids: ["env_dev", "env_prod"], requestable_environment_ids: [] },
  { id: "svc_web", revision: 1, slug: "web", name: "Web frontend", owning_team_id: "team_a", environment_ids: ["env_dev"], requestable_environment_ids: [] },
];

export const environments = [
  { id: "env_dev", slug: "dev", name: "Development", approval_policy: "not_required" },
  { id: "env_prod", slug: "prod", name: "Production", approval_policy: "required" },
];

export const teams = [{ id: "team_a", slug: "platform", name: "Platform" }];
export const projects = [{ id: "proj_a", slug: "storefront", name: "Storefront" }];

/** A typed OCI artifact exactly as GET /v1/services/{id}/releases returns it. */
export function ociArtifactJson(overrides: Record<string, unknown> = {}): Record<string, any> {
  return deepMerge(
    { id: "art_oci", name: "app", type: "oci-image", digest, media_type: "application/vnd.oci.image.manifest.v1+json", locator: { registry: "registry.example.com", repository: "acme/catalog" } },
    overrides,
  );
}

export function staticArtifactJson(overrides: Record<string, unknown> = {}): Record<string, any> {
  return deepMerge(
    { id: "art_site", name: "site", type: "static-bundle", digest: otherDigest, media_type: "application/zip", locator: { bucket: "acme-artifacts", key: "site/1.2.3/site.zip", version_id: "3sL4kqtJlcpXroDTDmJ" } },
    overrides,
  );
}

/** A human-registered release for a service without linked repositories (unverified source claim). */
export function releaseJson(overrides: Record<string, unknown> = {}): Record<string, any> {
  return deepMerge(
    {
      id: "rel_example",
      service_id: "svc_catalog",
      source_commit: "0123456789abcdef0123456789abcdef01234567",
      sources: [],
      image_digest: digest,
      artifacts: [ociArtifactJson()],
      created_by: "usr_human",
      created_at: "2026-12-02T09:00:00Z",
    },
    overrides,
  );
}

export { digest, otherDigest };

function deepMerge(base: Record<string, any>, extra: Record<string, any>): Record<string, any> {
  const out: Record<string, any> = Array.isArray(base) ? [...base] : { ...base };
  for (const [key, value] of Object.entries(extra)) {
    const current = out[key];
    out[key] = value && typeof value === "object" && !Array.isArray(value) && current && typeof current === "object" && !Array.isArray(current) ? deepMerge(current, value) : value;
  }
  return out;
}

// ---- operational summaries (GET /v1/dashboard/summary, /v1/service-summaries) -------------------------------------

export function outcomesJson(overrides: Record<string, unknown> = {}): Record<string, number> {
  return { total: 0, succeeded: 0, failed: 0, rolled_back: 0, disputed: 0, in_progress: 0, cancelled: 0, no_change: 0, refused: 0, stale: 0, ...(overrides as Record<string, number>) };
}

export function correlationJson(overrides: Record<string, unknown> = {}): Record<string, number> {
  return { matched: 0, not_matched: 0, artifacts_only: 0, reference_only: 0, ambiguous: 0, unmatched: 0, ...(overrides as Record<string, number>) };
}

export function activityJson(overrides: Record<string, unknown> = {}): Record<string, any> {
  return {
    id: "obs_example", service_id: "svc_catalog", environment_id: "env_dev",
    first_received_at: "2026-12-08T09:00:00Z", last_received_at: "2026-12-08T09:02:00Z", state: "succeeded", stale: false,
    source_system: "woodpecker", destination_type: "kubernetes", release_id: "rel_example", release_match: "matched",
    binding_id: "bind_dev", binding_revision: 1, binding_match: "matched",
    ...overrides,
  };
}

export function dashboardJson(overrides: Record<string, unknown> = {}): Record<string, any> {
  return {
    window: { range: "7d", since: "2026-12-01T10:00:00Z", as_of: "2026-12-08T10:00:00Z" },
    visible_services: 2, associated_environments: 2, registered_destinations: 1, never_reported_services: 1,
    observations: outcomesJson({ total: 6, succeeded: 3, failed: 1, rolled_back: 1, in_progress: 1, stale: 1 }),
    release_correlation: correlationJson({ matched: 4, not_matched: 2, artifacts_only: 1, unmatched: 1 }),
    recent_activity: [activityJson(), activityJson({ id: "obs_failed", state: "failed", release_match: "unmatched", release_id: null, first_received_at: "2026-12-08T08:00:00Z" })],
    by_day: [{ day: "2026-12-01", count: 0 }, { day: "2026-12-07", count: 2 }, { day: "2026-12-08", count: 4 }],
    by_source_system: [{ key: "woodpecker", count: 5 }, { key: "github-actions", count: 1 }],
    other_source_system_count: 0,
    by_destination_type: [{ key: "kubernetes", count: 6 }],
    ...overrides,
  };
}

export function envSummaryJson(overrides: Record<string, unknown> = {}): Record<string, any> {
  return {
    id: "env_dev", name: "Development", slug: "dev",
    destination: { id: "bind_dev", revision: 2, type: "kubernetes", enabled: true },
    latest_reported_deployment: activityJson(),
    ...overrides,
  };
}

/** What the server's capability projection says for an administrator, an owning-team developer, and a viewer. */
export const adminCapabilities = { rename: true, associate_environment: true, manage_repository_associations: true, manage_repository_provider_connection: true, register_release: true, manage_trusted_destinations: true };
export const developerCapabilities = { rename: true, associate_environment: false, manage_repository_associations: true, manage_repository_provider_connection: false, register_release: true, manage_trusted_destinations: false };
export const viewerCapabilities = { rename: false, associate_environment: false, manage_repository_associations: false, manage_repository_provider_connection: false, register_release: false, manage_trusted_destinations: false };

export function serviceSummaryJson(overrides: Record<string, unknown> = {}): Record<string, any> {
  return {
    capabilities: { ...adminCapabilities },
    service: { id: "svc_catalog", name: "Catalog API", slug: "catalog", owning_team_id: "team_a", project_id: "proj_a", revision: 1 },
    environments: [envSummaryJson(), envSummaryJson({ id: "env_prod", name: "Production", slug: "prod", destination: null, latest_reported_deployment: null })],
    latest_registered_release: { id: "rel_new", created_at: "2026-12-08T09:30:00Z", source_commit: "0123456789abcdef0123456789abcdef01234567" },
    observations: outcomesJson({ total: 1, succeeded: 1 }),
    release_correlation: correlationJson({ matched: 1 }),
    last_received_at: "2026-12-08T09:02:00Z",
    never_reported: false,
    ...overrides,
  };
}

/** Two services as the summary API returns them: one with reports, one that never reported. */
export function serviceSummaries(): Record<string, any>[] {
  return [
    serviceSummaryJson(),
    serviceSummaryJson({
      service: { id: "svc_web", name: "Web frontend", slug: "web", owning_team_id: "team_a", project_id: null, revision: 1 },
      environments: [envSummaryJson({ latest_reported_deployment: null, destination: null })],
      latest_registered_release: null, observations: outcomesJson(), release_correlation: correlationJson(), last_received_at: null, never_reported: true,
    }),
  ];
}

export function summaryPage(items: unknown[], next: string | null = null, range = "7d", total: number = items.length): Record<string, any> {
  return { window: { range, since: "2026-12-01T10:00:00Z", as_of: "2026-12-08T10:00:00Z" }, total, items, next_after: next };
}
