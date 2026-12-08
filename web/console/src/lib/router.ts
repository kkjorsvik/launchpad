// Hash routing. The Go file server answers only exact embedded paths under
// /console/ (no single-page-app fallback), so history-API routes would 404 on
// reload. Hash routes need no server support and keep every view linkable:
//
//   #/deployments
//   #/deployments?state=failed&service_id=svc_x
//   #/deployments/obs_abc123

export interface Route {
  /** Path segments, e.g. ["deployments", "obs_abc123"]. */
  segments: string[];
  query: URLSearchParams;
}

export function parseHash(hash: string): Route {
  const raw = hash.startsWith("#") ? hash.slice(1) : hash;
  const [path = "", search = ""] = raw.split("?", 2);
  const segments = path
    .split("/")
    .filter((segment) => segment !== "")
    .map((segment) => {
      try {
        return decodeURIComponent(segment);
      } catch {
        return segment;
      }
    });
  return { segments, query: new URLSearchParams(search) };
}

export function buildHash(segments: readonly string[], query?: Record<string, string | undefined>): string {
  const path = `#/${segments.map(encodeURIComponent).join("/")}`;
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(query ?? {})) {
    if (value !== undefined && value !== "") params.set(key, value);
  }
  const text = params.toString();
  return text ? `${path}?${text}` : path;
}

export function onRouteChange(handler: (route: Route) => void): () => void {
  const listener = () => handler(parseHash(window.location.hash));
  window.addEventListener("hashchange", listener);
  return () => window.removeEventListener("hashchange", listener);
}

/** Updates the address bar without adding a history entry or triggering a route change. */
export function replaceHash(hash: string): void {
  if (window.location.hash === hash) return;
  window.history.replaceState(null, "", `${window.location.pathname}${window.location.search}${hash}`);
}

/**
 * Adds a history entry for a change made in place (a filter, a sort), without a route change. Back and Forward then
 * move between those states: the router's hashchange handler re-reads the address and draws the page from it.
 */
export function pushHash(hash: string): void {
  if (window.location.hash === hash) return;
  window.history.pushState(null, "", `${window.location.pathname}${window.location.search}${hash}`);
}
