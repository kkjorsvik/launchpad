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
