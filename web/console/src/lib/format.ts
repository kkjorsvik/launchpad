export function parseTime(value: string | null | undefined): Date | null {
  if (!value) return null;
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? null : date;
}

/** Local, human-readable timestamp; "—" when absent or unparseable. */
export function formatTimestamp(value: string | null | undefined): string {
  const date = parseTime(value);
  return date ? new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "medium" }).format(date) : "—";
}

/** The exact instant in UTC, for tooltips and copying. */
export function formatUtc(value: string | null | undefined): string {
  const date = parseTime(value);
  return date ? date.toISOString() : "—";
}

/** "2026-12-08 06:13 UTC": an instant to the minute, for a window that is not worth a millisecond. */
export function formatUtcMinute(value: string | null | undefined): string {
  const date = parseTime(value);
  return date ? `${date.toISOString().slice(0, 16).replace("T", " ")} UTC` : "—";
}

export function relativeTime(value: string | null | undefined, now: Date = new Date()): string {
  const date = parseTime(value);
  if (!date) return "—";
  const seconds = Math.round((now.getTime() - date.getTime()) / 1000);
  const abs = Math.abs(seconds);
  const suffix = seconds >= 0 ? "ago" : "from now";
  if (abs < 45) return seconds >= 0 ? "just now" : "in a moment";
  const units: [number, string][] = [[60 * 60 * 24 * 30, "mo"], [60 * 60 * 24, "d"], [60 * 60, "h"], [60, "min"]];
  for (const [size, label] of units) {
    if (abs >= size) return `${Math.round(abs / size)} ${label} ${suffix}`;
  }
  return `${abs} s ${suffix}`;
}

/** "2 min 5 s" between two instants; "—" when either is missing or the order is invalid. */
export function formatDuration(start: string | null | undefined, end: string | null | undefined): string {
  const a = parseTime(start);
  const b = parseTime(end);
  if (!a || !b || b < a) return "—";
  const total = Math.round((b.getTime() - a.getTime()) / 1000);
  if (total < 60) return `${total} s`;
  const minutes = Math.floor(total / 60);
  const seconds = total % 60;
  if (minutes < 60) return seconds ? `${minutes} min ${seconds} s` : `${minutes} min`;
  const hours = Math.floor(minutes / 60);
  return `${hours} h ${minutes % 60} min`;
}

/** `sha256:3a7bd3e2…c0ffee` — enough to recognize, never to replace the full value. */
export function shortDigest(digest: string): string {
  const colon = digest.indexOf(":");
  const algorithm = colon > 0 ? digest.slice(0, colon + 1) : "";
  const hex = colon > 0 ? digest.slice(colon + 1) : digest;
  return hex.length > 16 ? `${algorithm}${hex.slice(0, 8)}…${hex.slice(-6)}` : digest;
}

export function shortCommit(commit: string): string {
  return commit.slice(0, 12);
}

/** Converts a `datetime-local` value (local wall time) to an RFC 3339 UTC instant. */
export function localInputToUtc(value: string): string | undefined {
  if (!value) return undefined;
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? undefined : date.toISOString().replace(/\.\d{3}Z$/, "Z");
}

export function capitalize(text: string): string {
  return text ? text[0]!.toUpperCase() + text.slice(1) : text;
}

export function humanize(token: string): string {
  return capitalize(token.replaceAll("_", " "));
}

/**
 * A reporter's run identifier, short enough for a table. Real reporters send a 64-character hash; the full value is
 * always one click away on the deployment page, with a copy control.
 */
export function shortRunId(id: string): string {
  if (/^[0-9a-f]{32,}$/.test(id)) return `${id.slice(0, 8)}…`;
  return id.length > 18 ? `${id.slice(0, 16)}…` : id;
}
