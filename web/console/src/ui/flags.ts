import { humanize } from "../lib/format";

export type Severity = "info" | "warning" | "alert";

export interface FlagInfo {
  label: string;
  severity: Severity;
  explanation: string;
}

/**
 * Flags are Launchpad's observations about a report, never reporter input. The
 * vocabulary comes from platform/observations/project.go and
 * platform/api/observation_dto.go. An unknown flag from a newer server is shown
 * as a warning rather than hidden.
 */
const catalog: Record<string, FlagInfo> = {
  missing_start: { label: "No start event", severity: "info", explanation: "A finishing event arrived without a start event, so the start time is unknown." },
  sequence_gap: { label: "Missing events", severity: "info", explanation: "Event sequence numbers are not contiguous. Some reports may be missing or still in flight." },
  duplicate_terminal: { label: "Repeated finish", severity: "info", explanation: "More than one finishing event reported the same outcome." },
  terminal_detail_differs: { label: "Finish details differ", severity: "warning", explanation: "Finishing events agree on the outcome but differ in their details." },
  rollback_failed: { label: "Rollback not verified", severity: "alert", explanation: "A rollback was attempted and the reporter did not verify it. The destination's real state is unknown." },
  result_release_mismatch: { label: "Result does not match target", severity: "warning", explanation: "The release reported as active afterwards differs from the release that was targeted." },
  release_unmatched: { label: "Release not registered", severity: "warning", explanation: "No release registered in Launchpad matches the reported artifacts." },
  release_ambiguous: { label: "Release ambiguous", severity: "warning", explanation: "More than one registered release matches the reported artifacts, so none was linked." },
  release_source_mismatch: { label: "Source differs from release", severity: "warning", explanation: "The reported source commit differs from the matched release's source revisions." },
  destination_mismatch: { label: "Destination differs from binding", severity: "alert", explanation: "The reported destination differs from the trusted destination binding for this service and environment." },
  binding_missing: { label: "No destination binding", severity: "warning", explanation: "No trusted destination binding exists for this service and environment, so the destination could not be compared." },
  binding_disabled: { label: "Binding disabled", severity: "warning", explanation: "The destination binding in force for this service and environment is disabled." },
  binding_changed_during_run: { label: "Binding changed during run", severity: "info", explanation: "The destination binding was revised between the first and the last report of this run." },
  late_report: { label: "Late report", severity: "info", explanation: "Received more than 15 minutes after the reporter says it happened." },
  source_time_in_future: { label: "Reporter clock ahead", severity: "info", explanation: "The reporter's timestamp was later than Launchpad's clock. Source times are not trusted for ordering." },
};

export function flagInfo(flag: string): FlagInfo {
  return catalog[flag] ?? { label: humanize(flag), severity: "warning", explanation: "This flag comes from a newer Launchpad version than this console knows." };
}

const rank: Record<Severity, number> = { alert: 0, warning: 1, info: 2 };

/** Most severe first, then alphabetical, so the list is stable. */
export function sortFlags(flags: readonly string[]): string[] {
  return [...flags].sort((a, b) => rank[flagInfo(a).severity] - rank[flagInfo(b).severity] || a.localeCompare(b));
}

export function worstSeverity(flags: readonly string[]): Severity | null {
  let worst: Severity | null = null;
  for (const flag of flags) {
    const severity = flagInfo(flag).severity;
    if (worst === null || rank[severity] < rank[worst]) worst = severity;
  }
  return worst;
}
