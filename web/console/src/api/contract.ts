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

export interface ObservationRun {
  id: string;
  provenance: string;
  authorizationAssessment: string;
  identity: { reporterId: string; source: { system: string; instance: string } };
  reported: {
    run: { id: string; attempt: number | undefined; job: string | undefined };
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
  /** Independent verification. Always empty in this Launchpad version; shown as such, never inferred. */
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
      run: { id: str(run.id, `${path}.reported.run.id`), attempt: run.attempt === undefined || run.attempt === null ? undefined : num(run.attempt, `${path}.reported.run.attempt`), job: optStr(run.job, `${path}.reported.run.job`) },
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
  slug: string;
  name: string;
  owningTeamId: string;
  environmentIds: string[];
}

export function parseServices(value: unknown): ServiceSummary[] {
  return arr(value, "services").map((item, i) => {
    const s = rec(item, `services[${i}]`);
    return {
      id: str(s.id, `services[${i}].id`),
      slug: str(s.slug, `services[${i}].slug`),
      name: str(s.name, `services[${i}].name`),
      owningTeamId: str(s.owning_team_id, `services[${i}].owning_team_id`),
      environmentIds: strList(optArr(s.environment_ids, `services[${i}].environment_ids`), `services[${i}].environment_ids`),
    };
  });
}

export interface EnvironmentSummary {
  id: string;
  slug: string;
  name: string;
  approvalPolicy: string;
}

export function parseEnvironments(value: unknown): EnvironmentSummary[] {
  return arr(value, "environments").map((item, i) => {
    const e = rec(item, `environments[${i}]`);
    return { id: str(e.id, `environments[${i}].id`), slug: str(e.slug, `environments[${i}].slug`), name: str(e.name, `environments[${i}].name`), approvalPolicy: str(e.approval_policy, `environments[${i}].approval_policy`) };
  });
}
