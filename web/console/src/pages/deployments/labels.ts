import { humanize } from "../../lib/format";

/**
 * How Launchpad's correlation of a report with its own records is worded.
 * These describe a comparison with Launchpad's registered data, never the
 * destination itself.
 */
const matches: Record<string, string> = {
  matched: "Matches a registered release",
  artifacts_only: "Artifacts match a registered release",
  reference_only: "Release ID only; not compared",
  ambiguous: "Several registered releases match",
  unmatched: "No registered release matches",
  mismatch: "Differs from the binding",
  no_binding: "No destination binding",
};

export function matchLabel(match: string): string {
  return matches[match] ?? humanize(match);
}

const bindingMatches: Record<string, string> = {
  matched: "Matches the trusted destination binding",
  mismatch: "Differs from the trusted destination binding",
  no_binding: "No trusted destination binding to compare with",
};

export function bindingMatchLabel(match: string): string {
  return bindingMatches[match] ?? humanize(match);
}

const effects: Record<string, string> = {
  changed: "The destination was changed",
  unchanged: "The destination was left unchanged",
  unknown: "The effect on the destination is unknown",
  restored: "The previous release was restored",
};

export function effectLabel(effect: string): string {
  return effects[effect] ?? humanize(effect);
}

export function authorizationLabel(value: string): string {
  return value === "not_evaluated" ? "Not evaluated. Launchpad did not authorize or approve this deployment." : humanize(value);
}

export function provenanceLabel(value: string): string {
  return value === "externally_observed" ? "Externally observed: run and reported by an external system" : humanize(value);
}
