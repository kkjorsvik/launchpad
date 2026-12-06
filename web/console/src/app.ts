// The Launchpad console shell. It decides what to show after sign-in
// using only endpoints that exist, wires hash routing, and hosts the
// Deployments area. The previous administrator console (src/legacy) is kept
// unchanged and still drives the Overview, Catalog, Delivery and Organization
// pages for organization administrators.
import { detectSession, type SessionState } from "./api/data";
import { loadDirectory } from "./api/directory";
import { describeError } from "./api/errors";
import * as legacy from "./legacy/console.js";
import { buildHash, parseHash, type Route } from "./lib/router";
import { renderDeployments } from "./pages/deployments";
import { renderServices } from "./pages/services";

type Ready = Extract<SessionState, { kind: "ready" }>;

const legacyPages = new Set(["overview", "catalog", "delivery", "organization"]);
// Pages every signed-in user can open: the server decides what each of them contains.
const sharedPages = new Set(["deployments", "services"]);

function element(id: string): HTMLElement {
  const found = document.getElementById(id);
  if (!found) throw new Error(`Missing #${id} in index.html`);
  return found;
}

function show(id: string): void {
  legacy.showView(id);
}

/**
 * Boots the console and returns a function that detaches its global listeners
 * (used by tests). The shell re-runs its sign-in detection when the account
 * changes, e.g. after an invitation is accepted.
 */
export async function start(): Promise<() => void> {
  let stopCurrent: () => void = noop;
  const onSessionChanged = (event: Event): void => {
    const notice = (event as CustomEvent<{ notice?: string }>).detail?.notice;
    stopCurrent();
    stopCurrent = noop;
    void boot(notice).then((stop) => {
      stopCurrent = stop;
    });
  };
  document.addEventListener("launchpad:session-changed", onSessionChanged);
  stopCurrent = await boot();
  return () => {
    document.removeEventListener("launchpad:session-changed", onSessionChanged);
    stopCurrent();
  };
}

async function boot(successNotice?: string): Promise<() => void> {
  legacy.showView(null);
  element("account-actions").hidden = true;
  legacy.showNotice("Checking your sign-in…");
  let session: SessionState;
  try {
    session = await detectSession();
  } catch (error) {
    const described = describeError(error);
    legacy.showNotice(`${described.title}. ${described.detail}`, "error");
    return noop;
  }
  legacy.showNotice(successNotice ?? "", successNotice ? "success" : "");

  if (session.kind === "signed_out") {
    show("login-view");
    return noop;
  }
  element("account-actions").hidden = false;
  if (session.kind === "unlinked") {
    // Authenticated at the identity provider but not (yet) a Launchpad user:
    // the existing flow asks for an invitation token.
    show("access-view");
    return noop;
  }
  return enter(session);
}

const noop = (): void => undefined;

async function enter(session: Ready): Promise<() => void> {
  const { role } = session;
  const badge = element("role-badge");
  badge.hidden = false;
  badge.textContent = role === "admin" ? "Administrator" : "Member";
  badge.title = "Inferred from which API calls Launchpad allows you to make. The server enforces access on every request.";

  for (const button of document.querySelectorAll<HTMLElement>("[data-legacy-page]")) button.hidden = role !== "admin";

  const directoryPromise = loadDirectory(role, session.services);
  if (role === "admin") {
    // Existing administrator experience: people, teams, catalog, delivery.
    await legacy.loadAdminView();
  } else {
    show("admin-view");
    element("console-navigation").hidden = false;
  }
  const directory = await directoryPromise;

  const deploymentsHost = element("deployments-root");
  const servicesHost = element("services-root");
  let dispose: () => void = () => undefined;
  let suppressNavigationEvent = false;

  const navigate = (hash: string): void => {
    if (window.location.hash === hash) route();
    else window.location.hash = hash;
  };

  function route(): void {
    dispose();
    dispose = () => undefined;
    const requested = parseHash(window.location.hash);
    let page = requested.segments[0] ?? (role === "admin" ? "overview" : "deployments");
    if (!sharedPages.has(page) && !(role === "admin" && legacyPages.has(page))) page = role === "admin" ? "overview" : "deployments";

    suppressNavigationEvent = true;
    try {
      legacy.showConsolePage(page);
    } finally {
      suppressNavigationEvent = false;
    }
    if (page === "deployments") {
      const deploymentsRoute: Route = requested.segments[0] === "deployments" ? requested : parseHash(buildHash(["deployments"]));
      dispose = renderDeployments(deploymentsHost, { directory, role, navigate }, deploymentsRoute);
    } else if (page === "services") {
      dispose = renderServices(servicesHost, { directory, role, navigate }, requested);
    }
  }

  // A click on the page navigation (handled by the legacy code) becomes a route change.
  const onPage = (event: Event): void => {
    if (suppressNavigationEvent) return;
    const page = (event as CustomEvent<string>).detail;
    const target = buildHash([page]);
    if (window.location.hash !== target) window.location.hash = target;
    else route();
  };
  document.addEventListener("launchpad:page", onPage);
  window.addEventListener("hashchange", route);
  route();
  return () => {
    dispose();
    document.removeEventListener("launchpad:page", onPage);
    window.removeEventListener("hashchange", route);
  };
}
