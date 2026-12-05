import { observationFilterKeys, type ObservationFilters } from "../../api/data";

/** Reads only the filters the API accepts; anything else in the URL is ignored. */
export function filtersFromQuery(query: URLSearchParams): ObservationFilters {
  const filters: Record<string, string> = {};
  for (const key of observationFilterKeys) {
    const value = query.get(key)?.trim();
    if (value) filters[key] = value;
  }
  if (filters.stale && filters.stale !== "true" && filters.stale !== "false") delete filters.stale;
  return filters as ObservationFilters;
}

export function queryFromFilters(filters: ObservationFilters): Record<string, string | undefined> {
  const out: Record<string, string | undefined> = {};
  for (const key of observationFilterKeys) out[key] = filters[key];
  return out;
}

export function describeFilters(filters: ObservationFilters): string[] {
  return observationFilterKeys.filter((key) => filters[key]).map((key) => `${key.replace("_id", "").replace("_", " ")}: ${filters[key]}`);
}

export function hasFilters(filters: ObservationFilters): boolean {
  return observationFilterKeys.some((key) => Boolean(filters[key]));
}

/** RFC 3339 UTC instant to the local wall time a `datetime-local` input expects. */
export function utcToLocalInput(iso: string | undefined): string {
  if (!iso) return "";
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return "";
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
}
