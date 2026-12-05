import { ApiError, NetworkError } from "./errors";

export type Query = Record<string, string | number | boolean | undefined | null>;

export interface RequestOptions {
  query?: Query;
  body?: unknown;
  signal?: AbortSignal;
}

const csrfCookie = "launchpad_csrf";

/** Reads the double-submit CSRF token that the server sets for browser sessions. */
export function csrfToken(doc: Document = document): string {
  for (const part of doc.cookie.split(";")) {
    const item = part.trim();
    if (item.startsWith(`${csrfCookie}=`)) {
      try {
        return decodeURIComponent(item.slice(csrfCookie.length + 1));
      } catch {
        return "";
      }
    }
  }
  return "";
}

export function withQuery(path: string, query?: Query): string {
  if (!query) return path;
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(query)) {
    if (value === undefined || value === null || value === "") continue;
    params.set(key, String(value));
  }
  const text = params.toString();
  return text ? `${path}?${text}` : path;
}

/**
 * One place that talks to the Launchpad API. Session cookies are sent
 * same-origin; state-changing requests also carry the CSRF token (the browser
 * adds the Origin header). Nothing here is an authorization decision: the server
 * authorizes every request, and the UI only reflects the outcome.
 */
export async function request(method: string, path: string, options: RequestOptions = {}): Promise<unknown> {
  const headers = new Headers({ Accept: "application/json" });
  const init: RequestInit = { method, headers, credentials: "same-origin", cache: "no-store" };
  if (options.signal) init.signal = options.signal;
  if (options.body !== undefined) {
    headers.set("Content-Type", "application/json");
    init.body = JSON.stringify(options.body);
  }
  if (method !== "GET" && method !== "HEAD") headers.set("X-CSRF-Token", csrfToken());

  let response: Response;
  try {
    response = await fetch(withQuery(path, options.query), init);
  } catch (error) {
    if (error instanceof DOMException && error.name === "AbortError") throw error;
    throw new NetworkError();
  }

  const data: unknown = response.status === 204 ? null : await response.json().catch(() => null);
  if (!response.ok) {
    const code = typeof data === "object" && data !== null && "error" in data && typeof data.error === "string" ? data.error : "unknown";
    throw new ApiError(response.status, code);
  }
  return data;
}

export const get = (path: string, query?: Query, signal?: AbortSignal): Promise<unknown> => {
  const options: RequestOptions = {};
  if (query) options.query = query;
  if (signal) options.signal = signal;
  return request("GET", path, options);
};
