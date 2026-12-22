import { get } from "./client";
import { bool, num, optStr, parsePage, rec, str } from "./contract";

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
    id: num(d.id, "id"), evaluated: str(d.evaluated_at, "evaluated_at"), verdict: str(d.verdict, "verdict"),
    baseline: num(d.baseline_id, "baseline_id"), observation: str(d.observation_id, "observation_id"),
    revision: num(d.revision, "revision"),
    config: d.configuration_revision == null ? null : num(d.configuration_revision, "configuration_revision"),
    thresholds: thresholds(d), argo: rule(d.argo_revision), kube: rule(d.kubernetes_digest),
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
    ...parsePage(p, "policy history", decision),
    baseline: p.baseline_id == null ? null : num(p.baseline_id, "baseline_id"),
    config: c && { revision: num(c.revision, "revision"), enabled: bool(c.enabled, "enabled"), ...thresholds(c) },
  };
}
