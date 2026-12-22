import { get } from "./client";
import { arr, bool, num, optStr, parsePage, rec, str } from "./contract";

function thresholds(row: Record<string, unknown>) {
  return { argo: num(row.argo_seconds, "argo_seconds"), kube: num(row.kubernetes_seconds, "kubernetes_seconds") };
}

function rule(value: unknown) {
  const r = rec(value, "policy rule");
  return {
    outcome: str(r.outcome, "outcome"), reason: str(r.reason, "reason"),
    evidence: r.evidence_id == null ? null : num(r.evidence_id, "evidence_id"),
    checked: optStr(r.checked_at, "checked_at"),
  };
}

function decision(value: unknown) {
  const d = rec(value, "decision");
  return {
    slot: optStr(d.scheduled_for, "scheduled_for"), id: num(d.id, "id"), evaluated: str(d.evaluated_at, "evaluated_at"), verdict: str(d.verdict, "verdict"),
    baseline: num(d.baseline_id, "baseline_id"), observation: str(d.observation_id, "observation_id"),
    revision: num(d.revision, "revision"),
    config: d.configuration_revision == null ? null : num(d.configuration_revision, "configuration_revision"),
    thresholds: thresholds(d), argo: rule(d.argo_revision), kube: rule(d.kubernetes_digest),
  };
}

function schedule(value: unknown) {
  const s = rec(value, "schedule");
  return {
    state: str(s.state, "schedule.state"),
    last: s.last_decision == null ? null : decision(s.last_decision),
    activity: arr(s.activity, "schedule.activity").map(item => {
      const a = rec(item, "schedule activity");
      return {
        status: str(a.status, "status"), slot: str(a.scheduled_for, "scheduled_for"),
        observed: optStr(a.observed_at, "observed_at"), reason: optStr(a.reason, "reason"),
        decisionId: a.decision_id == null ? null : num(a.decision_id, "decision_id"),
      };
    }),
  };
}

export async function policyPage(service: string, environment: string, observation: string | undefined, after: string | null, signal: AbortSignal) {
  return parsePolicyPage(await get("/v1/policy-decisions", {
    service_id: service, environment_id: environment, observation_id: observation, limit: 5, after,
  }, signal));
}

export function parsePolicyPage(value: unknown) {
  const p = rec(value, "policy history");
  const c = p.configuration == null ? null : rec(p.configuration, "configuration");
  return {
    schedule: p.schedule == null ? null : schedule(p.schedule),
    ...parsePage(p, "policy history", decision),
    baseline: p.baseline_id == null ? null : num(p.baseline_id, "baseline_id"),
    config: c && { revision: num(c.revision, "revision"), enabled: bool(c.enabled, "enabled"), ...thresholds(c) },
  };
}
