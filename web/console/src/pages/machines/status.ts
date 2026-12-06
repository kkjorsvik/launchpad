import type { MachineCredential, MachineIdentity } from "../../api/contract";
import { h } from "../../lib/dom";
import { time } from "../../ui/components";

/**
 * The reporting status of a machine identity, from the two timestamps the API
 * gives. "Authenticated" and "reported" are different facts: a pipeline can
 * authenticate (for example to register a release) without ever reporting a
 * deployment, and a report says nothing about whether the deployment worked.
 */
export type ReportingState = "disabled" | "never_reported" | "reported";

export function reportingState(identity: MachineIdentity): ReportingState {
  if (identity.status !== "active") return "disabled";
  return identity.lastReportedAt ? "reported" : "never_reported";
}

export function reportingStatus(identity: MachineIdentity): HTMLElement {
  switch (reportingState(identity)) {
    case "disabled":
      return h("span", null, h("span", { class: "pill pill-sentence pill-muted", text: "Disabled" }), identity.lastReportedAt ? h("span", { class: "muted-text" }, " Last reported ", time(identity.lastReportedAt, { relative: true })) : h("span", { class: "muted-text", text: " Never reported" }));
    case "never_reported":
      return h("span", null, h("span", { class: "pill pill-sentence pill-pending", text: "Has not reported" }), h("span", { class: "muted-text", text: " No deployment event has been accepted from this identity." }));
    case "reported":
      return h("span", null, h("span", { class: "pill pill-sentence pill-active", text: "Has reported" }), h("span", { class: "muted-text" }, " Last report received ", time(identity.lastReportedAt, { relative: true })));
  }
}

export type CredentialState = "revoked" | "expired" | "active";

/** Computed from the stored timestamps and the browser's clock; the server decides on every real request. */
export function credentialState(credential: MachineCredential, now: Date = new Date()): CredentialState {
  if (credential.revokedAt) return "revoked";
  const expires = Date.parse(credential.expiresAt);
  if (Number.isFinite(expires) && expires <= now.getTime()) return "expired";
  return "active";
}
