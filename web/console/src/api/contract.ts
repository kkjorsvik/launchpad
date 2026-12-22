// Types and runtime validators for the Launchpad API responses this console
// reads. They mirror the Go DTOs (platform/api/observation_dto.go,
// platform/api/management.go) and the endpoint documents
// (platform/api/deployment-observations.md). Enumerations are open strings: a
// newer server may add values, and an unknown value must render, not crash.
import { ContractError } from "./errors";

type Rec = Record<string, unknown>;

export function rec(value: unknown, path: string): Rec {
  if (typeof value !== "object" || value === null || Array.isArray(value)) throw new ContractError(path, "an object");
  return value as Rec;
}
export function str(value: unknown, path: string): string {
  if (typeof value !== "string") throw new ContractError(path, "a string");
  return value;
}
export function optStr(value: unknown, path: string): string | undefined {
  return value === undefined || value === null ? undefined : str(value, path);
}
export function num(value: unknown, path: string): number {
  if (typeof value !== "number" || !Number.isFinite(value)) throw new ContractError(path, "a number");
  return value;
}
export function bool(value: unknown, path: string): boolean {
  if (typeof value !== "boolean") throw new ContractError(path, "a boolean");
  return value;
}
export function nullableBool(value: unknown, path: string): boolean | null {
  return value === undefined || value === null ? null : bool(value, path);
}
export function arr(value: unknown, path: string): unknown[] {
  if (!Array.isArray(value)) throw new ContractError(path, "an array");
  return value;
}
/** Go omits empty slices with omitempty and may serialize nil as null. */
export function optArr(value: unknown, path: string): unknown[] {
  return value === undefined || value === null ? [] : arr(value, path);
}
export function strList(value: unknown, path: string): string[] {
  return arr(value, path).map((item, index) => str(item, `${path}[${index}]`));
}

// ---- release and destination claims ------------------------------------------

export interface ArtifactClaim {
  name: string;
  type: string;
  digest: string;
}
export interface SourceClaim {
  repositoryUrl: string | undefined;
  commit: string;
}
export interface ReleaseClaim {
  id: string | undefined;
  sources: SourceClaim[];
  artifacts: ArtifactClaim[];
}
export interface DestinationClaim {
  type: string;
  locator: Record<string, string>;
}
export interface BindingReference {
  id: string;
  revision: number;
}

export function parseRelease(value: unknown, path: string): ReleaseClaim {
  const r = rec(value, path);
  return {
    id: optStr(r.id, `${path}.id`),
    sources: optArr(r.sources, `${path}.sources`).map((item, i) => {
      const s = rec(item, `${path}.sources[${i}]`);
      return { repositoryUrl: optStr(s.repository_url, `${path}.sources[${i}].repository_url`), commit: str(s.commit, `${path}.sources[${i}].commit`) };
    }),
    artifacts: optArr(r.artifacts, `${path}.artifacts`).map((item, i) => {
      const a = rec(item, `${path}.artifacts[${i}]`);
      return { name: str(a.name, `${path}.artifacts[${i}].name`), type: str(a.type, `${path}.artifacts[${i}].type`), digest: str(a.digest, `${path}.artifacts[${i}].digest`) };
    }),
  };
}

function parseDestination(value: unknown, path: string): DestinationClaim {
  const d = rec(value, path);
  const locator: Record<string, string> = {};
  for (const [key, item] of Object.entries(rec(d.locator, `${path}.locator`))) locator[key] = str(item, `${path}.locator.${key}`);
  return { type: str(d.type, `${path}.type`), locator };
}

function parseBinding(value: unknown, path: string): BindingReference | null {
  if (value === undefined || value === null) return null;
  const b = rec(value, path);
  return { id: str(b.id, `${path}.id`), revision: num(b.revision, `${path}.revision`) };
}

// ---- observations -------------------------------------------------------------

export interface VerificationClaim {
  performed: boolean | null;
  method: string;
  passed: boolean | null;
}
export interface RollbackClaim {
  attempted: boolean | null;
  verified: boolean | null;
}
/** The data of a `finished` event, and the `reported.terminal` of a run. Everything here is a claim. */
export interface EventData {
  stage: string | undefined;
  result: string | undefined;
  destinationEffect: string | undefined;
  failureCode: string | undefined;
  resultingRelease: ReleaseClaim | undefined;
  verification: VerificationClaim | undefined;
  rollback: RollbackClaim | undefined;
}

export function parseEventData(value: unknown, path: string): EventData {
  const d = rec(value, path);
  const verification = d.verification === undefined || d.verification === null ? undefined : rec(d.verification, `${path}.verification`);
  const rollback = d.rollback === undefined || d.rollback === null ? undefined : rec(d.rollback, `${path}.rollback`);
  const failure = d.failure === undefined || d.failure === null ? undefined : rec(d.failure, `${path}.failure`);
  return {
    stage: optStr(d.stage, `${path}.stage`),
    result: optStr(d.result, `${path}.result`),
    destinationEffect: optStr(d.destination_effect, `${path}.destination_effect`),
    failureCode: failure ? str(failure.code, `${path}.failure.code`) : undefined,
    resultingRelease: d.resulting_release === undefined || d.resulting_release === null ? undefined : parseRelease(d.resulting_release, `${path}.resulting_release`),
    verification: verification
      ? { performed: nullableBool(verification.performed, `${path}.verification.performed`), method: optStr(verification.method, `${path}.verification.method`) ?? "", passed: nullableBool(verification.passed, `${path}.verification.passed`) }
      : undefined,
    rollback: rollback ? { attempted: nullableBool(rollback.attempted, `${path}.rollback.attempted`), verified: nullableBool(rollback.verified, `${path}.rollback.verified`) } : undefined,
  };
}

/**
 * What the pipeline reported about itself (`reported.run.reference`): display metadata and an optional link. It is
 * reported evidence, never checked by Launchpad, and absent on observations from before the field existed.
 */
export interface PipelineReference {
  repository: string;
  /** The run number as the CI system shows it (a string of digits). Display only: not the stable run ID. */
  number: string;
  workflow: string | undefined;
  label: string | undefined;
  url: string | undefined;
}

/**
 * Lenient on purpose: this is an optional enhancement to a record that must always render, so an unexpected shape is
 * treated as "no reference", never as an error that hides the observation.
 */
export function parsePipelineReference(value: unknown): PipelineReference | undefined {
  if (typeof value !== "object" || value === null || Array.isArray(value)) return undefined;
  const r = value as Record<string, unknown>;
  const text = (v: unknown): string | undefined => (typeof v === "string" && v !== "" ? v : undefined);
  const repository = text(r.repository);
  const number = text(r.number);
  if (!repository || !number) return undefined;
  return { repository, number, workflow: text(r.workflow), label: text(r.label), url: text(r.url) };
}

export interface BaselineResult {
  result: string;
  checkedAt: string | undefined;
  confirmedAt: string | undefined;
}

function parseBaseline(value: unknown) {
  const b = rec(value, "baseline");
  const sample = (raw: unknown): BaselineResult => {
    const r = rec(raw, "baseline result");
    return { result: str(r.result, "result"), checkedAt: optStr(r.checked_at, "checked_at"), confirmedAt: optStr(r.confirmed_at, "confirmed_at") };
  };
  return {
    observationId: str(b.observation_id, "observation_id"), selectedAt: str(b.selected_at, "selected_at"),
    application: str(b.application, "application"), workload: str(b.workload, "workload"),
    destinationStatus: optStr(b.destination_status, "destination_status"),
    newerReport: bool(b.newer_report, "newer_report"), argo: sample(b.argo), kubernetes: sample(b.kubernetes),
  };
}

export interface ObservationRun {
  baseline?: ReturnType<typeof parseBaseline>;
  id: string;
  provenance: string;
  authorizationAssessment: string;
  identity: { reporterId: string; source: { system: string; instance: string } };
  reported: {
    run: { pipelineTriggerCommit?: string | undefined; expectedGitOpsCommit?: string | undefined; id: string; attempt: number | undefined; job: string | undefined; reference: PipelineReference | undefined };
    kind: string;
    release: ReleaseClaim;
    previousRelease: ReleaseClaim | undefined;
    destination: DestinationClaim;
    binding: BindingReference | null;
    startedAt: string | null;
    finishedAt: string | null;
    terminal: EventData | undefined;
  };
  derived: {
    serviceId: string;
    environmentId: string;
    state: string;
    stale: boolean;
    release: { id: string | null; match: string; artifactIds: string[]; sourceMismatch: boolean };
    binding: { reference: BindingReference | null; match: string; disabled: boolean };
    firstReceivedAt: string;
    lastReceivedAt: string;
    eventCount: number;
    flags: string[];
    terminalEventId: string | undefined;
  };
  runtimeChecks?: {
    cluster: string; namespace: string; deployment: string; container: string;
    expected: string; declared: string; result: string; reason: string; checkedAt: string;
    desired: number; active: number; running: number; terminating: number;
    replicas: { pod: string; imageID: string }[];
  }[];
  woodpeckerChecks?: {
    provider: string; repository: string; repositoryID: number; number: string;
    expected: string; commit: string; reruns: number | undefined;
    result: string; status: string; reason: string; checkedAt: string;
  }[];
  argoChecks?: {
    provider: string; application: string; expected: string; observed: string;
    sync: string; health: string; result: string; checkedAt: string;
  }[];
  verified: unknown[];
}

export function parseObservationRun(value: unknown, path = "observation"): ObservationRun {
  const o = rec(value, path);
  const identity = rec(o.identity, `${path}.identity`);
  const source = rec(identity.source, `${path}.identity.source`);
  const reported = rec(o.reported, `${path}.reported`);
  const run = rec(reported.run, `${path}.reported.run`);
  const derived = rec(o.derived, `${path}.derived`);
  const release = rec(derived.release, `${path}.derived.release`);
  const binding = rec(derived.binding, `${path}.derived.binding`);
  return {
    id: str(o.id, `${path}.id`),
    provenance: str(o.provenance, `${path}.provenance`),
    authorizationAssessment: str(o.authorization_assessment, `${path}.authorization_assessment`),
    identity: { reporterId: str(identity.reporter_id, `${path}.identity.reporter_id`), source: { system: str(source.system, `${path}.identity.source.system`), instance: str(source.instance, `${path}.identity.source.instance`) } },
    reported: {
      run: { pipelineTriggerCommit: optStr(run.pipeline_trigger_commit, "pipeline_trigger_commit"), expectedGitOpsCommit: optStr(run.expected_gitops_commit, "expected_gitops_commit"), id: str(run.id, `${path}.reported.run.id`), attempt: run.attempt === undefined || run.attempt === null ? undefined : num(run.attempt, `${path}.reported.run.attempt`), job: optStr(run.job, `${path}.reported.run.job`), reference: parsePipelineReference(run.reference) },
      kind: str(reported.kind, `${path}.reported.kind`),
      release: parseRelease(reported.release, `${path}.reported.release`),
      previousRelease: reported.previous_release === undefined || reported.previous_release === null ? undefined : parseRelease(reported.previous_release, `${path}.reported.previous_release`),
      destination: parseDestination(reported.destination, `${path}.reported.destination`),
      binding: parseBinding(reported.binding, `${path}.reported.binding`),
      startedAt: optStr(reported.started_at, `${path}.reported.started_at`) ?? null,
      finishedAt: optStr(reported.finished_at, `${path}.reported.finished_at`) ?? null,
      terminal: reported.terminal === undefined || reported.terminal === null ? undefined : parseEventData(reported.terminal, `${path}.reported.terminal`),
    },
    derived: {
      serviceId: str(derived.service_id, `${path}.derived.service_id`),
      environmentId: str(derived.environment_id, `${path}.derived.environment_id`),
      state: str(derived.state, `${path}.derived.state`),
      stale: bool(derived.stale, `${path}.derived.stale`),
      release: {
        id: optStr(release.id, `${path}.derived.release.id`) ?? null,
        match: str(release.match, `${path}.derived.release.match`),
        artifactIds: strList(optArr(release.artifact_ids, `${path}.derived.release.artifact_ids`), `${path}.derived.release.artifact_ids`),
        sourceMismatch: bool(release.source_mismatch, `${path}.derived.release.source_mismatch`),
      },
      binding: { reference: parseBinding(binding.reference, `${path}.derived.binding.reference`), match: str(binding.match, `${path}.derived.binding.match`), disabled: bool(binding.disabled, `${path}.derived.binding.disabled`) },
      firstReceivedAt: str(derived.first_received_at, `${path}.derived.first_received_at`),
      lastReceivedAt: str(derived.last_received_at, `${path}.derived.last_received_at`),
      eventCount: num(derived.event_count, `${path}.derived.event_count`),
      flags: strList(optArr(derived.flags, `${path}.derived.flags`), `${path}.derived.flags`),
      terminalEventId: optStr(derived.terminal_event_id, `${path}.derived.terminal_event_id`),
    },
    baseline: o.baseline == null ? undefined : parseBaseline(o.baseline),
    runtimeChecks: optArr(o.runtime_checks, "runtime_checks").map((item) => {
      const c = rec(item, "runtime_check");
      return {
        cluster: str(c.cluster, "cluster"), namespace: str(c.namespace, "namespace"),
        deployment: str(c.deployment, "deployment"), container: str(c.container, "container"),
        expected: str(c.expected_digest, "expected_digest"), declared: str(c.declared_image, "declared_image"),
        result: str(c.result, "result"), reason: str(c.reason, "reason"), checkedAt: str(c.checked_at, "checked_at"),
        desired: num(c.desired, "desired"), active: num(c.active, "active"),
        running: num(c.running, "running"), terminating: num(c.terminating, "terminating"),
        replicas: optArr(c.replicas, "replicas").map((row) => {
          const replica = rec(row, "replica");
          return { pod: str(replica.pod, "pod"), imageID: str(replica.image_id, "image_id") };
        }),
      };
    }),
    woodpeckerChecks: optArr(o.woodpecker_checks, "woodpecker_checks").map((item) => {
      const c = rec(item, "woodpecker_check");
      return {
        provider: str(c.provider, "provider"), repository: str(c.repository, "repository"),
        repositoryID: num(c.repository_id, "repository_id"), number: str(c.number, "number"),
        expected: str(c.expected_commit, "expected_commit"), commit: str(c.commit, "commit"),
        reruns: c.rerun_count === undefined ? undefined : num(c.rerun_count, "rerun_count"),
        result: str(c.result, "result"), status: str(c.status, "status"),
        reason: str(c.reason, "reason"), checkedAt: str(c.checked_at, "checked_at"),
      };
    }),
    argoChecks: optArr(o.argo_checks, "argo_checks").map((item) => {
      const check = rec(item, "argo_check");
      return {
        provider: str(check.provider, "provider"), application: str(check.application, "application"),
        expected: str(check.expected_revision, "expected_revision"), observed: str(check.observed_revision, "observed_revision"),
        sync: str(check.sync, "sync"), health: str(check.health, "health"),
        result: str(check.result, "result"), checkedAt: str(check.checked_at, "checked_at"),
      };
    }),
    verified: optArr(o.verified, `${path}.verified`),
  };
}

export interface ObservationEvent {
  eventId: string;
  sequence: number;
  kind: string;
  reported: { occurredAt: string; data: EventData };
  derived: { receivedAt: string; ingestSequence: number; flags: string[] };
  identity: { reporterId: string; credentialId: string };
}

export function parseObservationEvent(value: unknown, path: string): ObservationEvent {
  const e = rec(value, path);
  const reported = rec(e.reported, `${path}.reported`);
  const derived = rec(e.derived, `${path}.derived`);
  const identity = rec(e.identity, `${path}.identity`);
  return {
    eventId: str(e.event_id, `${path}.event_id`),
    sequence: num(e.sequence, `${path}.sequence`),
    kind: str(e.kind, `${path}.kind`),
    reported: { occurredAt: str(reported.occurred_at, `${path}.reported.occurred_at`), data: parseEventData(reported.data ?? {}, `${path}.reported.data`) },
    derived: { receivedAt: str(derived.received_at, `${path}.derived.received_at`), ingestSequence: num(derived.ingest_seq, `${path}.derived.ingest_seq`), flags: strList(optArr(derived.flags, `${path}.derived.flags`), `${path}.derived.flags`) },
    identity: { reporterId: str(identity.reporter_id, `${path}.identity.reporter_id`), credentialId: str(identity.credential_id, `${path}.identity.credential_id`) },
  };
}

export interface Page<T> {
  items: T[];
  /** Opaque cursor for the next page, or null when this is the last page. */
  nextAfter: string | null;
}

export function parsePage<T>(value: unknown, path: string, parseItem: (item: unknown, itemPath: string) => T): Page<T> {
  const p = rec(value, path);
  const next = p.next_after;
  if (next !== null && next !== undefined && typeof next !== "string") throw new ContractError(`${path}.next_after`, "a string or null");
  return { items: arr(p.items, `${path}.items`).map((item, i) => parseItem(item, `${path}.items[${i}]`)), nextAfter: typeof next === "string" && next !== "" ? next : null };
}

// ---- catalog lookups ------------------------------------------------------------

export interface ServiceSummary {
  id: string;
  /**
   * Covers the service's name and environment associations. Every edit must send the
   * revision it read, and a stale one is refused with 409 rather than overwritten.
   */
  revision: number;
  slug: string;
  name: string;
  owningTeamId: string;
  /** Absent when the service is not grouped into a project. */
  projectId: string | undefined;
  environmentIds: string[];
}

function positiveInt(value: unknown, path: string): number {
  const n = num(value, path);
  if (!Number.isInteger(n) || n < 1) throw new ContractError(path, "a positive integer");
  return n;
}

export function parseService(value: unknown, path = "service"): ServiceSummary {
  const s = rec(value, path);
  return {
    id: str(s.id, `${path}.id`),
    revision: positiveInt(s.revision, `${path}.revision`),
    slug: str(s.slug, `${path}.slug`),
    name: str(s.name, `${path}.name`),
    owningTeamId: str(s.owning_team_id, `${path}.owning_team_id`),
    projectId: optStr(s.project_id, `${path}.project_id`) || undefined,
    environmentIds: strList(optArr(s.environment_ids, `${path}.environment_ids`), `${path}.environment_ids`),
  };
}

export function parseServices(value: unknown): ServiceSummary[] {
  return arr(value, "services").map((item, i) => parseService(item, `services[${i}]`));
}

/** A team or project: the API returns just an identity and a display name. */
export interface NamedRecord {
  id: string;
  slug: string;
  name: string;
}

function parseNamed(value: unknown, path: string): NamedRecord {
  const n = rec(value, path);
  return { id: str(n.id, `${path}.id`), slug: str(n.slug, `${path}.slug`), name: str(n.name, `${path}.name`) };
}

export function parseTeams(value: unknown): NamedRecord[] {
  return arr(value, "teams").map((item, i) => parseNamed(item, `teams[${i}]`));
}

export function parseProjects(value: unknown): NamedRecord[] {
  return arr(value, "projects").map((item, i) => parseNamed(item, `projects[${i}]`));
}

/** GET /v1/catalog-metadata: labels for the teams and projects referenced by the services this caller can see. */
export function parseCatalogMetadata(value: unknown): { teams: NamedRecord[]; projects: NamedRecord[] } {
  const m = rec(value, "catalog-metadata");
  return { teams: parseTeams(m.teams), projects: parseProjects(m.projects) };
}

// ---- release registry ----------------------------------------------------------
// GET /v1/services/{id}/releases (platform/api/releases.md). A release is
// Launchpad's immutable record of "this source and these artifacts exist".
// Registering one never deploys it, and the server does not check that the
// artifacts exist. Artifact types are open strings: only `oci-image` and
// `static-bundle` exist today, but an unknown type must render.

export interface RegisteredArtifact {
  id: string;
  name: string;
  type: string;
  digest: string;
  /** Empty for releases registered before typed artifacts: it was never recorded. */
  mediaType: string;
  /** Closed per-type identity fields; empty for legacy artifacts. Never credentials. */
  locator: Record<string, string>;
}

export interface RegisteredSource {
  id: string;
  serviceRepositoryId: string;
  repositoryId: string;
  repositoryUrl: string;
  sourcePath: string;
  commit: string;
}

export interface RegisteredRelease {
  id: string;
  serviceId: string;
  /** Present for services without linked repositories: an unverified claim. */
  sourceCommit: string | undefined;
  /** Commits verified against source control at registration time. */
  sources: RegisteredSource[];
  /** Legacy projection: the single OCI image digest, or "" for other shapes. */
  imageDigest: string;
  artifacts: RegisteredArtifact[];
  /** A user ID; empty for machine-registered releases. */
  createdBy: string;
  createdByMachineId: string | undefined;
  createdByCredentialId: string | undefined;
  createdAt: string;
}

export function parseRegisteredRelease(item: unknown, path = "release"): RegisteredRelease {
  const r = rec(item, path);
  return {
    id: str(r.id, `${path}.id`),
    serviceId: str(r.service_id, `${path}.service_id`),
    sourceCommit: optStr(r.source_commit, `${path}.source_commit`) || undefined,
    sources: optArr(r.sources, `${path}.sources`).map((source, j) => {
      const sp = `${path}.sources[${j}]`;
      const s = rec(source, sp);
      return {
        id: str(s.id, `${sp}.id`),
        serviceRepositoryId: str(s.service_repository_id, `${sp}.service_repository_id`),
        repositoryId: str(s.repository_id, `${sp}.repository_id`),
        repositoryUrl: str(s.repository_url, `${sp}.repository_url`),
        sourcePath: str(s.source_path, `${sp}.source_path`),
        commit: str(s.commit, `${sp}.commit`),
      };
    }),
    imageDigest: optStr(r.image_digest, `${path}.image_digest`) ?? "",
    artifacts: optArr(r.artifacts, `${path}.artifacts`).map((artifact, j) => {
      const ap = `${path}.artifacts[${j}]`;
      const a = rec(artifact, ap);
      const locator: Record<string, string> = {};
      for (const [key, entry] of Object.entries(a.locator === undefined || a.locator === null ? {} : rec(a.locator, `${ap}.locator`))) locator[key] = str(entry, `${ap}.locator.${key}`);
      return { id: str(a.id, `${ap}.id`), name: str(a.name, `${ap}.name`), type: str(a.type, `${ap}.type`), digest: str(a.digest, `${ap}.digest`), mediaType: optStr(a.media_type, `${ap}.media_type`) ?? "", locator };
    }),
    createdBy: optStr(r.created_by, `${path}.created_by`) ?? "",
    createdByMachineId: optStr(r.created_by_machine_id, `${path}.created_by_machine_id`) || undefined,
    createdByCredentialId: optStr(r.created_by_credential_id, `${path}.created_by_credential_id`) || undefined,
    createdAt: str(r.created_at, `${path}.created_at`),
  };
}

// ---- console context (GET /v1/me, GET /v1/environment-metadata) -------------------

export interface CurrentUser {
  userId: string;
  organization: { id: string; slug: string; name: string };
  /** Authoritative organization role. A navigation hint only: the server authorizes every request. */
  role: "admin" | "member";
}

export function parseMe(value: unknown): CurrentUser {
  const m = rec(value, "me");
  const organization = rec(m.organization, "me.organization");
  const role = str(m.organization_role, "me.organization_role");
  // Fail closed: a role this console does not know must not be treated as either known role.
  if (role !== "admin" && role !== "member") throw new ContractError("me.organization_role", 'one of "admin" or "member"');
  return {
    userId: str(m.user_id, "me.user_id"),
    organization: { id: str(organization.id, "me.organization.id"), slug: str(organization.slug, "me.organization.slug"), name: str(organization.name, "me.organization.name") },
    role,
  };
}

/** Display metadata only: no approval policy, grants, destinations or credentials. */
export interface EnvironmentLabel {
  id: string;
  slug: string;
  name: string;
}

export function parseEnvironmentMetadata(value: unknown): EnvironmentLabel[] {
  return arr(value, "environment-metadata").map((item, i) => {
    const e = rec(item, `environment-metadata[${i}]`);
    return { id: str(e.id, `environment-metadata[${i}].id`), slug: str(e.slug, `environment-metadata[${i}].slug`), name: str(e.name, `environment-metadata[${i}].name`) };
  });
}

// ---- destination bindings (administrator-only) -----------------------------------

export interface DestinationSettings {
  destinationType: string;
  /** Identity of the registered target, e.g. account/region/cluster/service. Never a credential. */
  locator: Record<string, string>;
  executionConnectionId: string | null;
  enabled: boolean;
}

export interface DestinationBinding extends DestinationSettings {
  id: string;
  serviceId: string;
  environmentId: string;
  revision: number;
  createdBy: string;
  createdAt: string;
  updatedBy: string;
  updatedAt: string;
}

export interface BindingRevision extends DestinationSettings {
  bindingId: string;
  revision: number;
  createdBy: string;
  createdAt: string;
}

function parseLocator(value: unknown, path: string): Record<string, string> {
  const locator = value === undefined || value === null ? {} : rec(value, path);
  const out: Record<string, string> = {};
  for (const [key, item] of Object.entries(locator)) {
    // Locators are open: a future destination type may add keys. Scalars are shown as text; anything nested is not a locator.
    if (typeof item === "string") out[key] = item;
    else if (typeof item === "number" || typeof item === "boolean") out[key] = String(item);
    else throw new ContractError(`${path}.${key}`, "a string");
  }
  return out;
}

function parseSettings(r: Rec, path: string): DestinationSettings {
  const connection = optStr(r.execution_connection_id, `${path}.execution_connection_id`);
  return {
    destinationType: str(r.destination_type, `${path}.destination_type`),
    locator: parseLocator(r.locator, `${path}.locator`),
    executionConnectionId: connection ? connection : null,
    enabled: bool(r.enabled, `${path}.enabled`),
  };
}

export function parseDestinationBinding(value: unknown, path = "destination-binding"): DestinationBinding {
  const r = rec(value, path);
  return {
    ...parseSettings(r, path),
    id: str(r.id, `${path}.id`),
    serviceId: str(r.service_id, `${path}.service_id`),
    environmentId: str(r.environment_id, `${path}.environment_id`),
    revision: num(r.revision, `${path}.revision`),
    createdBy: optStr(r.created_by, `${path}.created_by`) ?? "",
    createdAt: str(r.created_at, `${path}.created_at`),
    updatedBy: optStr(r.updated_by, `${path}.updated_by`) ?? "",
    updatedAt: str(r.updated_at, `${path}.updated_at`),
  };
}

/**
 * What a service's destination looks like to anyone who can view the service
 * (GET /v1/services/{id}/destination-bindings and its exact-revision twin).
 * `display` is a closed, deliberately incomplete set of workload labels: the
 * account, cluster and bucket are withheld, so it is never an exact locator and
 * never evidence that infrastructure matches.
 */
export interface ServiceDestination {
  id: string;
  serviceId: string;
  environmentId: string;
  revision: number;
  destinationType: string;
  /** The registered state of this one revision. Not health, and not authorization. */
  enabled: boolean;
  display: Record<string, string>;
  revisionCreatedAt: string;
}

export function parseServiceDestination(value: unknown, path = "service-destination"): ServiceDestination {
  const r = rec(value, path);
  const display: Record<string, string> = {};
  for (const [key, item] of Object.entries(rec(r.display, `${path}.display`))) display[key] = str(item, `${path}.display.${key}`);
  return {
    id: str(r.id, `${path}.id`),
    serviceId: str(r.service_id, `${path}.service_id`),
    environmentId: str(r.environment_id, `${path}.environment_id`),
    revision: num(r.revision, `${path}.revision`),
    destinationType: str(r.destination_type, `${path}.destination_type`),
    enabled: bool(r.enabled, `${path}.enabled`),
    display,
    revisionCreatedAt: str(r.revision_created_at, `${path}.revision_created_at`),
  };
}

export function parseServiceDestinations(value: unknown): ServiceDestination[] {
  return arr(value, "service-destinations").map((item, i) => parseServiceDestination(item, `service-destinations[${i}]`));
}

export function parseBindingRevision(value: unknown, path: string): BindingRevision {
  const r = rec(value, path);
  return { ...parseSettings(r, path), bindingId: str(r.binding_id, `${path}.binding_id`), revision: num(r.revision, `${path}.revision`), createdBy: optStr(r.created_by, `${path}.created_by`) ?? "", createdAt: str(r.created_at, `${path}.created_at`) };
}

export interface RevisionPage {
  revisions: BindingRevision[];
  /** Last revision of this page when more exist, else null. */
  nextAfterRevision: number | null;
}

export function parseRevisionPage(value: unknown): RevisionPage {
  const p = rec(value, "revisions-page");
  const next = p.next_after_revision;
  if (next !== null && next !== undefined && (typeof next !== "number" || !Number.isFinite(next))) throw new ContractError("revisions-page.next_after_revision", "a number or null");
  return { revisions: arr(p.revisions, "revisions-page.revisions").map((item, i) => parseBindingRevision(item, `revisions[${i}]`)), nextAfterRevision: typeof next === "number" ? next : null };
}

// ---- provider connections (administrator-only) -----------------------------------

/**
 * A registered provider connection. Credential references are deliberately
 * reduced to *which slots are configured and what kind of reference each is*:
 * the reference text (a file path or environment-variable name) is operational
 * detail the console has no need to show, and secret material is never in this API.
 */
export interface ProviderConnection {
  id: string;
  organizationId: string;
  name: string;
  providerType: string;
  enabled: boolean;
  capabilities: string[];
  configuration: Record<string, string>;
  credentialSlots: { slot: string; referenceKind: string }[];
  createdBy: string;
  createdAt: string;
  updatedBy: string;
  updatedAt: string;
}

function referenceKind(reference: string): string {
  const colon = reference.indexOf(":");
  return colon > 0 ? reference.slice(0, colon) : "unknown";
}

export function parseProviderConnection(item: unknown, path = "provider-connection"): ProviderConnection {
  const r = rec(item, path);
  const configuration: Record<string, string> = {};
  for (const [key, v] of Object.entries(r.configuration === undefined || r.configuration === null ? {} : rec(r.configuration, `${path}.configuration`))) configuration[key] = str(v, `${path}.configuration.${key}`);
  const references = r.credential_references === undefined || r.credential_references === null ? {} : rec(r.credential_references, `${path}.credential_references`);
  return {
    id: str(r.id, `${path}.id`),
    organizationId: optStr(r.organization_id, `${path}.organization_id`) ?? "",
    name: str(r.name, `${path}.name`),
    providerType: str(r.provider_type, `${path}.provider_type`),
    enabled: bool(r.enabled, `${path}.enabled`),
    capabilities: strList(optArr(r.capabilities, `${path}.capabilities`), `${path}.capabilities`),
    configuration,
    credentialSlots: Object.keys(references)
      .sort()
      .map((slot) => ({ slot, referenceKind: referenceKind(str(references[slot], `${path}.credential_references.${slot}`)) })),
    createdBy: optStr(r.created_by, `${path}.created_by`) ?? "",
    createdAt: str(r.created_at, `${path}.created_at`),
    updatedBy: optStr(r.updated_by, `${path}.updated_by`) ?? "",
    updatedAt: str(r.updated_at, `${path}.updated_at`),
  };
}

export function parseProviderConnections(value: unknown): ProviderConnection[] {
  return arr(value, "provider-connections").map((item, i) => parseProviderConnection(item, `provider-connections[${i}]`));
}

// ---- machine identities (administrator-only) -------------------------------------

export interface MachineIdentity {
  id: string;
  name: string;
  status: string;
  source: { system: string; instance: string } | null;
  createdBy: string;
  createdAt: string;
  /** Last successful authentication with any credential. Not a report. */
  lastUsedAt: string | null;
  /** Receipt time of the last accepted observation event. Null until the identity has reported. */
  lastReportedAt: string | null;
}

export function parseMachineIdentity(value: unknown, path = "machine-identity"): MachineIdentity {
  const r = rec(value, path);
  const source = r.source === undefined || r.source === null ? null : rec(r.source, `${path}.source`);
  return {
    id: str(r.id, `${path}.id`),
    name: str(r.name, `${path}.name`),
    status: str(r.status, `${path}.status`),
    source: source ? { system: str(source.system, `${path}.source.system`), instance: str(source.instance, `${path}.source.instance`) } : null,
    createdBy: optStr(r.created_by, `${path}.created_by`) ?? "",
    createdAt: str(r.created_at, `${path}.created_at`),
    lastUsedAt: optStr(r.last_used_at, `${path}.last_used_at`) ?? null,
    lastReportedAt: optStr(r.last_reported_at, `${path}.last_reported_at`) ?? null,
  };
}

export function parseMachineIdentities(value: unknown): MachineIdentity[] {
  return arr(value, "machine-identities").map((item, i) => parseMachineIdentity(item, `machine-identities[${i}]`));
}

export interface MachineGrant {
  id: string;
  capability: string;
  serviceId: string;
  environmentId: string | null;
  grantedAt: string;
  revokedAt: string | null;
}

export function parseMachineGrant(item: unknown, path = "machine-grant"): MachineGrant {
  const r = rec(item, path);
  return { id: str(r.id, `${path}.id`), capability: str(r.capability, `${path}.capability`), serviceId: str(r.service_id, `${path}.service_id`), environmentId: optStr(r.environment_id, `${path}.environment_id`) ?? null, grantedAt: str(r.granted_at, `${path}.granted_at`), revokedAt: optStr(r.revoked_at, `${path}.revoked_at`) ?? null };
}

export function parseMachineGrants(value: unknown): MachineGrant[] {
  return arr(value, "machine-grants").map((item, i) => parseMachineGrant(item, `machine-grants[${i}]`));
}

/**
 * Credential *metadata*. The parser copies only the listed fields, so even if a
 * response were ever to carry a `secret` or verifier it could not reach the page.
 */
export interface MachineCredential {
  id: string;
  grantIds: string[];
  createdAt: string;
  expiresAt: string;
  lastUsedAt: string | null;
  revokedAt: string | null;
  rotatedFrom: string | null;
}

export function parseMachineCredential(item: unknown, path = "machine-credential"): MachineCredential {
  const r = rec(item, path);
  return {
    id: str(r.id, `${path}.id`),
    grantIds: strList(optArr(r.grant_ids, `${path}.grant_ids`), `${path}.grant_ids`),
    createdAt: str(r.created_at, `${path}.created_at`),
    expiresAt: str(r.expires_at, `${path}.expires_at`),
    lastUsedAt: optStr(r.last_used_at, `${path}.last_used_at`) ?? null,
    revokedAt: optStr(r.revoked_at, `${path}.revoked_at`) ?? null,
    rotatedFrom: optStr(r.rotated_from, `${path}.rotated_from`) ?? null,
  };
}

export function parseMachineCredentials(value: unknown): MachineCredential[] {
  return arr(value, "machine-credentials").map((item, i) => parseMachineCredential(item, `machine-credentials[${i}]`));
}

/**
 * The response to issuing or rotating a credential: its metadata and, this one
 * time, the secret. Callers must hand `secret` straight to the one-time display
 * and keep it nowhere else.
 */
export interface IssuedCredential {
  credential: MachineCredential;
  secret: string;
}

export function parseIssuedCredential(value: unknown): IssuedCredential {
  const r = rec(value, "issued-credential");
  const secret = str(r.secret, "issued-credential.secret");
  if (secret === "") throw new ContractError("issued-credential.secret", "a non-empty string");
  return { credential: parseMachineCredential(r.credential, "issued-credential.credential"), secret };
}

// ---- operational summaries (GET /v1/dashboard/summary, GET /v1/service-summaries) ------------------------------
// See platform/api/operational-summaries.md. Counts are by immutable observation run, by the run's first server
// receipt inside the window; `stale` is a subset of `in_progress`, never a ninth outcome.

export const summaryRanges = ["24h", "7d", "30d"] as const;
export type SummaryRange = (typeof summaryRanges)[number];

export interface SummaryWindow {
  range: string;
  since: string;
  asOf: string;
}

export interface OutcomeCounts {
  total: number;
  succeeded: number;
  failed: number;
  rolledBack: number;
  disputed: number;
  inProgress: number;
  cancelled: number;
  noChange: number;
  refused: number;
  /** A subset of inProgress: runs whose first receipt is at least 24 hours before the window ends. */
  stale: number;
}

export interface CorrelationCounts {
  matched: number;
  /** artifactsOnly + referenceOnly + ambiguous + unmatched. */
  notMatched: number;
  artifactsOnly: number;
  referenceOnly: number;
  ambiguous: number;
  /** Only the literal "unmatched" category. */
  unmatched: number;
}

/** One run as the summaries describe it: reported values and the stored correlation, no event bodies. */
export interface ActivityRun {
  id: string;
  serviceId: string;
  environmentId: string;
  firstReceivedAt: string;
  lastReceivedAt: string;
  state: string;
  stale: boolean;
  sourceSystem: string;
  destinationType: string;
  releaseId: string | null;
  releaseMatch: string;
  bindingId: string | null;
  bindingRevision: number | null;
  bindingMatch: string;
}

export interface Keyed {
  key: string;
  count: number;
}

export interface DashboardSummary {
  window: SummaryWindow;
  visibleServices: number;
  associatedEnvironments: number;
  registeredDestinations: number;
  neverReportedServices: number;
  observations: OutcomeCounts;
  releaseCorrelation: CorrelationCounts;
  recentActivity: ActivityRun[];
  byDay: { day: string; count: number }[];
  bySourceSystem: Keyed[];
  otherSourceSystemCount: number;
  byDestinationType: Keyed[];
}

export interface EnvironmentSummary {
  baseline?: ReturnType<typeof parseBaseline> | undefined;
  id: string;
  name: string;
  slug: string;
  /** The current destination registration, not what the latest report referred to. */
  destination: { id: string; revision: number; type: string; enabled: boolean } | null;
  latestReportedDeployment: ActivityRun | null;
}

/**
 * What this account may do with one service, evaluated by the server from the same snapshot as the summary. These are
 * permissions at that instant, not promises: a write can still be refused when a permission or a resource changed.
 */
export interface ServiceCapabilities {
  rename: boolean;
  associateEnvironment: boolean;
  manageRepositoryAssociations: boolean;
  manageRepositoryProviderConnection: boolean;
  registerRelease: boolean;
  manageTrustedDestinations: boolean;
}

export interface ServiceOperationalSummary {
  service: { id: string; name: string; slug: string; owningTeamId: string; projectId: string | null; revision: number };
  /** Null when the server sent no projection: then no management control is offered. */
  capabilities: ServiceCapabilities | null;
  environments: EnvironmentSummary[];
  latestRegisteredRelease: { id: string; createdAt: string; sourceCommit: string } | null;
  observations: OutcomeCounts;
  releaseCorrelation: CorrelationCounts;
  lastReceivedAt: string | null;
  neverReported: boolean;
}

export interface ServiceSummaryPage {
  window: SummaryWindow;
  /** The exact number of visible services matching every filter, before the cursor. Absent on a server without catalog queries. */
  total: number | null;
  items: ServiceOperationalSummary[];
  nextAfter: string | null;
}

function count(r: Rec, key: string, path: string): number {
  const value = num(r[key], `${path}.${key}`);
  if (!Number.isInteger(value) || value < 0) throw new ContractError(`${path}.${key}`, "a non-negative integer");
  return value;
}
function nullStr(value: unknown, path: string): string | null {
  return value === undefined || value === null ? null : str(value, path);
}

function parseWindow(value: unknown, path: string): SummaryWindow {
  const w = rec(value, path);
  return { range: str(w.range, `${path}.range`), since: str(w.since, `${path}.since`), asOf: str(w.as_of, `${path}.as_of`) };
}

export function parseOutcomeCounts(value: unknown, path: string): OutcomeCounts {
  const r = rec(value, path);
  return {
    total: count(r, "total", path),
    succeeded: count(r, "succeeded", path),
    failed: count(r, "failed", path),
    rolledBack: count(r, "rolled_back", path),
    disputed: count(r, "disputed", path),
    inProgress: count(r, "in_progress", path),
    cancelled: count(r, "cancelled", path),
    noChange: count(r, "no_change", path),
    refused: count(r, "refused", path),
    stale: count(r, "stale", path),
  };
}

export function parseCorrelationCounts(value: unknown, path: string): CorrelationCounts {
  const r = rec(value, path);
  return {
    matched: count(r, "matched", path),
    notMatched: count(r, "not_matched", path),
    artifactsOnly: count(r, "artifacts_only", path),
    referenceOnly: count(r, "reference_only", path),
    ambiguous: count(r, "ambiguous", path),
    unmatched: count(r, "unmatched", path),
  };
}

export function parseActivityRun(value: unknown, path: string): ActivityRun {
  const r = rec(value, path);
  return {
    id: str(r.id, `${path}.id`),
    serviceId: str(r.service_id, `${path}.service_id`),
    environmentId: str(r.environment_id, `${path}.environment_id`),
    firstReceivedAt: str(r.first_received_at, `${path}.first_received_at`),
    lastReceivedAt: str(r.last_received_at, `${path}.last_received_at`),
    state: str(r.state, `${path}.state`),
    stale: bool(r.stale, `${path}.stale`),
    sourceSystem: str(r.source_system, `${path}.source_system`),
    destinationType: str(r.destination_type, `${path}.destination_type`),
    releaseId: nullStr(r.release_id, `${path}.release_id`),
    releaseMatch: str(r.release_match, `${path}.release_match`),
    bindingId: nullStr(r.binding_id, `${path}.binding_id`),
    bindingRevision: r.binding_revision === undefined || r.binding_revision === null ? null : num(r.binding_revision, `${path}.binding_revision`),
    bindingMatch: str(r.binding_match, `${path}.binding_match`),
  };
}

function parseKeyed(value: unknown, path: string): Keyed[] {
  return optArr(value, path).map((item, i) => {
    const k = rec(item, `${path}[${i}]`);
    return { key: str(k.key, `${path}[${i}].key`), count: count(k, "count", `${path}[${i}]`) };
  });
}

export function parseDashboardSummary(value: unknown): DashboardSummary {
  const r = rec(value, "dashboard");
  return {
    window: parseWindow(r.window, "dashboard.window"),
    visibleServices: count(r, "visible_services", "dashboard"),
    associatedEnvironments: count(r, "associated_environments", "dashboard"),
    registeredDestinations: count(r, "registered_destinations", "dashboard"),
    neverReportedServices: count(r, "never_reported_services", "dashboard"),
    observations: parseOutcomeCounts(r.observations, "dashboard.observations"),
    releaseCorrelation: parseCorrelationCounts(r.release_correlation, "dashboard.release_correlation"),
    recentActivity: optArr(r.recent_activity, "dashboard.recent_activity").map((item, i) => parseActivityRun(item, `dashboard.recent_activity[${i}]`)),
    byDay: optArr(r.by_day, "dashboard.by_day").map((item, i) => {
      const d = rec(item, `dashboard.by_day[${i}]`);
      return { day: str(d.day, `dashboard.by_day[${i}].day`), count: count(d, "count", `dashboard.by_day[${i}]`) };
    }),
    bySourceSystem: parseKeyed(r.by_source_system, "dashboard.by_source_system"),
    otherSourceSystemCount: count(r, "other_source_system_count", "dashboard"),
    byDestinationType: parseKeyed(r.by_destination_type, "dashboard.by_destination_type"),
  };
}

function parseEnvironmentSummary(value: unknown, path: string): EnvironmentSummary {
  const e = rec(value, path);
  const d = e.destination === undefined || e.destination === null ? null : rec(e.destination, `${path}.destination`);
  return {
    id: str(e.id, `${path}.id`),
    name: str(e.name, `${path}.name`),
    slug: str(e.slug, `${path}.slug`),
    baseline: e.baseline == null ? undefined : parseBaseline(e.baseline),
    destination: d ? { id: str(d.id, `${path}.destination.id`), revision: num(d.revision, `${path}.destination.revision`), type: str(d.type, `${path}.destination.type`), enabled: bool(d.enabled, `${path}.destination.enabled`) } : null,
    latestReportedDeployment: e.latest_reported_deployment === undefined || e.latest_reported_deployment === null ? null : parseActivityRun(e.latest_reported_deployment, `${path}.latest_reported_deployment`),
  };
}

function parseServiceOperationalSummary(value: unknown, path: string): ServiceOperationalSummary {
  const i = rec(value, path);
  const s = rec(i.service, `${path}.service`);
  const release = i.latest_registered_release === undefined || i.latest_registered_release === null ? null : rec(i.latest_registered_release, `${path}.latest_registered_release`);
  const caps = i.capabilities === undefined || i.capabilities === null ? null : rec(i.capabilities, `${path}.capabilities`);
  return {
    capabilities: caps
      ? {
          rename: bool(caps.rename, `${path}.capabilities.rename`),
          associateEnvironment: bool(caps.associate_environment, `${path}.capabilities.associate_environment`),
          manageRepositoryAssociations: bool(caps.manage_repository_associations, `${path}.capabilities.manage_repository_associations`),
          manageRepositoryProviderConnection: bool(caps.manage_repository_provider_connection, `${path}.capabilities.manage_repository_provider_connection`),
          registerRelease: bool(caps.register_release, `${path}.capabilities.register_release`),
          manageTrustedDestinations: bool(caps.manage_trusted_destinations, `${path}.capabilities.manage_trusted_destinations`),
        }
      : null,
    service: {
      id: str(s.id, `${path}.service.id`),
      name: str(s.name, `${path}.service.name`),
      slug: str(s.slug, `${path}.service.slug`),
      owningTeamId: str(s.owning_team_id, `${path}.service.owning_team_id`),
      projectId: nullStr(s.project_id, `${path}.service.project_id`),
      revision: num(s.revision, `${path}.service.revision`),
    },
    environments: optArr(i.environments, `${path}.environments`).map((item, n) => parseEnvironmentSummary(item, `${path}.environments[${n}]`)),
    latestRegisteredRelease: release ? { id: str(release.id, `${path}.latest_registered_release.id`), createdAt: str(release.created_at, `${path}.latest_registered_release.created_at`), sourceCommit: optStr(release.source_commit, `${path}.latest_registered_release.source_commit`) ?? "" } : null,
    observations: parseOutcomeCounts(i.observations, `${path}.observations`),
    releaseCorrelation: parseCorrelationCounts(i.release_correlation, `${path}.release_correlation`),
    lastReceivedAt: nullStr(i.last_received_at, `${path}.last_received_at`),
    neverReported: bool(i.never_reported, `${path}.never_reported`),
  };
}

export function parseServiceSummaryPage(value: unknown): ServiceSummaryPage {
  const r = rec(value, "service-summaries");
  const page = parsePage(value, "service-summaries", parseServiceOperationalSummary);
  return { window: parseWindow(r.window, "service-summaries.window"), total: r.total === undefined || r.total === null ? null : count(r, "total", "service-summaries"), items: page.items, nextAfter: page.nextAfter };
}

// ---- reporting diagnostics (GET /v1/machine-identities/{id}/reporting-diagnostics) ---------------------------------
// See platform/api/reporting-diagnostics.md. The first half is PERSISTED CONFIGURATION at `asOf`; `reporting` is
// HISTORICAL evidence of accepted reports. Neither says the pipeline is healthy or can reach Launchpad.

export interface DiagnosticGrant {
  capability: string;
  /** active, revoked or missing. Open string: an unknown value renders as text. */
  status: string;
  activeGrantId: string | null;
  revokedCount: number;
}

export interface DiagnosticCredential {
  id: string;
  /** Credential lifecycle (active, expired, revoked), not identity state. */
  status: string;
  createdAt: string;
  expiresAt: string;
  revokedAt: string | null;
  lastAuthenticatedAt: string | null;
  /** active, revoked or missing, from the grant IDs fixed when the credential was issued. */
  releaseScope: string;
  observationScope: string;
  hasLiveGrants: boolean;
  authenticationEligible: boolean;
}

export interface CredentialCounts {
  total: number;
  active: number;
  expired: number;
  revoked: number;
  authenticationEligible: number;
  activeWithReleaseScope: number;
  activeWithObservationScope: number;
  /** One credential holding both; two credentials covering one each do not count. */
  activeWithBothScopes: number;
}

export interface LatestReportEvidence {
  observationId: string;
  firstReceivedAt: string;
  lastReceivedAt: string;
  releaseId: string | null;
  releaseMatch: string;
  bindingId: string | null;
  bindingRevision: number | null;
  bindingMatch: string;
}

export interface ReportingDiagnostics {
  asOf: string;
  serviceId: string;
  environmentId: string;
  associated: boolean;
  destination: { id: string; revision: number; type: string; enabled: boolean } | null;
  machine: { id: string; status: string; source: { system: string; instance: string } | null; lastAuthenticatedAt: string | null; lastAcceptedReportAt: string | null };
  releaseGrant: DiagnosticGrant;
  observationGrant: DiagnosticGrant;
  credentials: { counts: CredentialCounts; items: DiagnosticCredential[]; nextAfter: string | null };
  reporting: { everReported: boolean; latest: LatestReportEvidence | null };
  configurationComplete: boolean;
  /** Stable codes, in the server's order. Unknown codes are kept and shown generically. */
  issues: string[];
}

function parseDiagnosticGrant(value: unknown, path: string): DiagnosticGrant {
  const g = rec(value, path);
  return { capability: str(g.capability, `${path}.capability`), status: str(g.status, `${path}.status`), activeGrantId: nullStr(g.active_grant_id, `${path}.active_grant_id`), revokedCount: count(g, "revoked_count", path) };
}

function parseDiagnosticCredential(value: unknown, path: string): DiagnosticCredential {
  const c = rec(value, path);
  return {
    id: str(c.id, `${path}.id`),
    status: str(c.status, `${path}.status`),
    createdAt: str(c.created_at, `${path}.created_at`),
    expiresAt: str(c.expires_at, `${path}.expires_at`),
    revokedAt: nullStr(c.revoked_at, `${path}.revoked_at`),
    lastAuthenticatedAt: nullStr(c.last_authenticated_at, `${path}.last_authenticated_at`),
    releaseScope: str(c.release_scope, `${path}.release_scope`),
    observationScope: str(c.observation_scope, `${path}.observation_scope`),
    hasLiveGrants: bool(c.has_live_grants, `${path}.has_live_grants`),
    authenticationEligible: bool(c.authentication_eligible, `${path}.authentication_eligible`),
  };
}

export function parseReportingDiagnostics(value: unknown): ReportingDiagnostics {
  const r = rec(value, "reporting-diagnostics");
  const p = "reporting-diagnostics";
  const d = r.destination === undefined || r.destination === null ? null : rec(r.destination, `${p}.destination`);
  const m = rec(r.machine, `${p}.machine`);
  const source = m.source === undefined || m.source === null ? null : rec(m.source, `${p}.machine.source`);
  const creds = rec(r.credentials, `${p}.credentials`);
  const counts = rec(creds.counts, `${p}.credentials.counts`);
  const reporting = rec(r.reporting, `${p}.reporting`);
  const latest = reporting.latest === undefined || reporting.latest === null ? null : rec(reporting.latest, `${p}.reporting.latest`);
  const lp = `${p}.reporting.latest`;
  return {
    asOf: str(r.as_of, `${p}.as_of`),
    serviceId: str(r.service_id, `${p}.service_id`),
    environmentId: str(r.environment_id, `${p}.environment_id`),
    associated: bool(r.associated, `${p}.associated`),
    destination: d ? { id: str(d.id, `${p}.destination.id`), revision: num(d.revision, `${p}.destination.revision`), type: str(d.type, `${p}.destination.type`), enabled: bool(d.enabled, `${p}.destination.enabled`) } : null,
    machine: {
      id: str(m.id, `${p}.machine.id`),
      status: str(m.status, `${p}.machine.status`),
      source: source ? { system: str(source.system, `${p}.machine.source.system`), instance: str(source.instance, `${p}.machine.source.instance`) } : null,
      lastAuthenticatedAt: nullStr(m.last_authenticated_at, `${p}.machine.last_authenticated_at`),
      lastAcceptedReportAt: nullStr(m.last_accepted_report_at, `${p}.machine.last_accepted_report_at`),
    },
    releaseGrant: parseDiagnosticGrant(r.release_grant, `${p}.release_grant`),
    observationGrant: parseDiagnosticGrant(r.observation_grant, `${p}.observation_grant`),
    credentials: {
      counts: {
        total: count(counts, "total", `${p}.credentials.counts`),
        active: count(counts, "active", `${p}.credentials.counts`),
        expired: count(counts, "expired", `${p}.credentials.counts`),
        revoked: count(counts, "revoked", `${p}.credentials.counts`),
        authenticationEligible: count(counts, "authentication_eligible", `${p}.credentials.counts`),
        activeWithReleaseScope: count(counts, "active_with_release_scope", `${p}.credentials.counts`),
        activeWithObservationScope: count(counts, "active_with_observation_scope", `${p}.credentials.counts`),
        activeWithBothScopes: count(counts, "active_with_both_scopes", `${p}.credentials.counts`),
      },
      items: optArr(creds.items, `${p}.credentials.items`).map((item, i) => parseDiagnosticCredential(item, `${p}.credentials.items[${i}]`)),
      nextAfter: nullStr(creds.next_after, `${p}.credentials.next_after`) || null,
    },
    reporting: {
      everReported: bool(reporting.ever_reported, `${p}.reporting.ever_reported`),
      latest: latest
        ? {
            observationId: str(latest.observation_id, `${lp}.observation_id`),
            firstReceivedAt: str(latest.first_received_at, `${lp}.first_received_at`),
            lastReceivedAt: str(latest.last_received_at, `${lp}.last_received_at`),
            releaseId: nullStr(latest.release_id, `${lp}.release_id`),
            releaseMatch: str(latest.release_match, `${lp}.release_match`),
            bindingId: nullStr(latest.binding_id, `${lp}.binding_id`),
            bindingRevision: latest.binding_revision === undefined || latest.binding_revision === null ? null : num(latest.binding_revision, `${lp}.binding_revision`),
            bindingMatch: str(latest.binding_match, `${lp}.binding_match`),
          }
        : null,
    },
    configurationComplete: bool(r.configuration_complete, `${p}.configuration_complete`),
    issues: optArr(r.issues, `${p}.issues`).map((item, i) => str(item, `${p}.issues[${i}]`)),
  };
}

// ---- repository links (GET /v1/services/{id}/repositories) ---------------------------------------------------------

export interface RepositoryLink {
  id: string;
  repositoryUrl: string;
  sourcePath: string;
  /** The provider the last verification identified (github, forgejo, gitea), or "" if never verified. */
  provider: string;
  defaultBranch: string;
  verifiedAt: string | null;
  /** The provider connection this link is routed through, or "" for the original GitHub routing. */
  providerConnectionId: string;
  routingRevision: number;
  linkedAt: string;
}

export function parseRepositoryLink(value: unknown, path = "repository"): RepositoryLink {
  const r = rec(value, path);
  return {
    id: str(r.id, `${path}.id`),
    repositoryUrl: str(r.repository_url, `${path}.repository_url`),
    sourcePath: optStr(r.source_path, `${path}.source_path`) ?? "",
    provider: optStr(r.provider, `${path}.provider`) ?? "",
    defaultBranch: optStr(r.default_branch, `${path}.default_branch`) ?? "",
    verifiedAt: nullStr(r.verified_at, `${path}.verified_at`),
    providerConnectionId: optStr(r.provider_connection_id, `${path}.provider_connection_id`) ?? "",
    routingRevision: r.routing_revision === undefined || r.routing_revision === null ? 0 : num(r.routing_revision, `${path}.routing_revision`),
    linkedAt: optStr(r.linked_at, `${path}.linked_at`) ?? "",
  };
}

export function parseRepositoryLinks(value: unknown): RepositoryLink[] {
  return optArr(value, "repositories").map((item, i) => parseRepositoryLink(item, `repositories[${i}]`));
}
