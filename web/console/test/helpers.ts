import { vi } from "vitest";

export interface Recorded {
  method: string;
  url: URL;
  headers: Headers;
  body: string | null;
  credentials: RequestCredentials | undefined;
}

export type Handler = (request: Recorded) => unknown | Response | Promise<unknown | Response>;

/**
 * Replaces fetch with a router keyed by `METHOD /path`. Handlers return a value
 * (sent as 200 JSON), a Response, or throw to simulate a network failure.
 */
export function stubFetch(routes: Record<string, Handler>): Recorded[] {
  const calls: Recorded[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init: RequestInit = {}) => {
      const url = new URL(String(input), "http://launchpad.test");
      const request: Recorded = { method: (init.method ?? "GET").toUpperCase(), url, headers: new Headers(init.headers), body: typeof init.body === "string" ? init.body : null, credentials: init.credentials };
      calls.push(request);
      const handler = routes[`${request.method} ${url.pathname}`];
      if (!handler) return jsonResponse(404, { error: "not_found" });
      const result = await handler(request);
      return result instanceof Response ? result : jsonResponse(200, result);
    }),
  );
  return calls;
}

export function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

export const apiError = (status: number, code: string): Response => jsonResponse(status, { error: code });

/** Lets queued microtasks and macrotasks run so async rendering settles. */
export async function settle(times = 6): Promise<void> {
  for (let i = 0; i < times; i += 1) await new Promise((resolve) => setTimeout(resolve, 0));
}

export function resetDom(): void {
  document.head.replaceChildren();
  document.body.replaceChildren();
  document.cookie = "launchpad_csrf=; expires=Thu, 01 Jan 1970 00:00:00 GMT; path=/";
  window.location.hash = "";
}
