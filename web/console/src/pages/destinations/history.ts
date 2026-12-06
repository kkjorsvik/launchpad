import type { DestinationSettings } from "../../api/contract";

/**
 * What differs between two consecutive revisions, as short human labels.
 * Computed here from the two stored revisions; the server does not provide a diff.
 */
export function changedFields(previous: DestinationSettings | null, current: DestinationSettings): string[] {
  if (previous === null) return [];
  const changes: string[] = [];
  if (previous.destinationType !== current.destinationType) changes.push(`type: ${previous.destinationType} → ${current.destinationType}`);
  const keys = [...new Set([...Object.keys(previous.locator), ...Object.keys(current.locator)])].sort();
  for (const key of keys) {
    const before = previous.locator[key];
    const after = current.locator[key];
    if (before === after) continue;
    if (before === undefined) changes.push(`${key} added: ${after}`);
    else if (after === undefined) changes.push(`${key} removed`);
    else changes.push(`${key}: ${before} → ${after}`);
  }
  if (previous.executionConnectionId !== current.executionConnectionId) {
    changes.push(`execution connection: ${previous.executionConnectionId ?? "none"} → ${current.executionConnectionId ?? "none"}`);
  }
  if (previous.enabled !== current.enabled) changes.push(current.enabled ? "enabled" : "disabled");
  return changes;
}
