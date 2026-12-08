// The Launchpad console shell. It decides what to show after sign-in
// using only endpoints that exist, wires hash routing, and hosts the
// Overview, Services and Deployments areas. The previous administrator console (src/legacy) is kept
// unchanged and still drives the Projects, Environments, Organization
// and access, and Experimental delivery pages for organization administrators.
import { detectSession, type SessionState } from "./api/data";
import { loadDirectory, reloadDirectory } from "./api/directory";
import { describeError, type DescribedError } from "./api/errors";
import * as legacy from "./legacy/console.js";
import { buildHash, parseHash, replaceHash, type Route } from "./lib/router";
import { renderDeployments } from "./pages/deployments";
import { renderDestinations } from "./pages/destinations";
import { renderMachines } from "./pages/machines";
import { renderOnboarding } from "./pages/onboarding";
import { renderOverview } from "./pages/overview";
import { renderProviders } from "./pages/providers";
import { renderServices } from "./pages/services";
import { syncNavGroups } from "./ui/shell";

type Ready = Extract<SessionState, { kind: "ready" }>;

// Administrator pages still driven by src/legacy: projects, environments, organization and access, and the experimental
// delivery configuration. The overview is shared: the server scopes its numbers to what the account may view.
const legacyPages = new Set(["projects", "environments", "organization", "experimental"]);
// Addresses from the v0.1 console. "catalog" held services and projects, "delivery" held environments and release
// requests; both now redirect to where that functionality lives.
const pageAliases: Record<string, string> = { catalog: "services", delivery: "environments" };
// Pages every signed-in user can open: the server decides what each of them contains.
const sharedPages = new Set(["overview", "deployments", "services"]);
// Platform engineering pages. Their endpoints are administrator-only on the server; hiding them for
// members only avoids offering a page that would answer 403.
const adminPages = new Set(["destinations", "providers", "machines", "onboarding"]);
const defaultBrandContext = "Platform";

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
  // A skip link must not be a hash link: the address is the router's.
  const onSkip = (): void => element("console-main").focus();
  element("skip-link").addEventListener("click", onSkip);
  const onSessionChanged = (event: Event): void => {
    const notice = (event as CustomEvent<{ notice?: string }>).detail?.notice;
    stopCurrent();
    stopCurrent = noop;
    void boot(notice).then((stop) => {
      stopCurrent = stop;
    });
  };
  const onRetry = (): void => onSessionChanged(new CustomEvent("launchpad:session-changed"));
  document.addEventListener("launchpad:session-changed", onSessionChanged);
  element("problem-retry").addEventListener("click", onRetry);
  stopCurrent = await boot();
  return () => {
    element("skip-link").removeEventListener("click", onSkip);
    document.removeEventListener("launchpad:session-changed", onSessionChanged);
    element("problem-retry").removeEventListener("click", onRetry);
    stopCurrent();
  };
}

async function boot(successNotice?: string): Promise<() => void> {
  legacy.showView(null);
  element("account-actions").hidden = true;
  element("role-badge").hidden = true;
  brandContext().textContent = defaultBrandContext;
  legacy.showNotice("Checking your sign-in…");
  let session: SessionState;
  try {
    session = await detectSession();
  } catch (error) {
    // Neither "signed out" nor "no access": the server could not answer. Offer a retry.
    legacy.showNotice("");
    showProblem(describeError(error), true);
    return noop;
  }
  legacy.showNotice(successNotice ?? "", successNotice ? "success" : "");

  if (session.kind === "signed_out") {
    show("login-view");
    return noop;
  }
  element("account-actions").hidden = false;
  if (session.kind === "no_membership") {
    // Authenticated at the identity provider, but /v1/me found no active membership. The server does
    // not say why, so the page offers the invitation flow without claiming that is the cause.
    show("access-view");
    return noop;
  }
  if (session.kind === "denied") {
    showProblem({ kind: "forbidden", title: "Access to this organization is denied", detail: "Your sign-in is valid, but Launchpad refused access for this account. Ask an organization administrator." }, false);
    return noop;
  }
  return enter(session);
}

function brandContext(): HTMLElement {
  const found = document.querySelector<HTMLElement>(".brand-context");
  if (!found) throw new Error("Missing .brand-context in index.html");
  return found;
}

function showProblem(problem: DescribedError, retryable: boolean): void {
  element("problem-title").textContent = problem.title;
  element("problem-detail").textContent = problem.detail;
  element("problem-retry").hidden = !retryable;
  show("problem-view");
  element("problem-title").focus();
}

const noop = (): void => undefined;

async function enter(session: Ready): Promise<() => void> {
  const { role } = session;
  const badge = element("role-badge");
  badge.hidden = false;
  badge.textContent = role === "admin" ? "Administrator" : "Member";
  badge.title = "Your organization role, as reported by Launchpad. The server still enforces access on every request.";
  brandContext().textContent = session.me.organization.name;

  for (const button of document.querySelectorAll<HTMLElement>("[data-legacy-page], [data-admin-page], [data-admin-only]")) button.hidden = role !== "admin";
  syncNavGroups();

  const directoryPromise = loadDirectory(session.services, session.environments);
  if (role === "admin") {
    // Existing administrator experience: people, teams, catalog, delivery.
    await legacy.loadAdminView();
  } else {
    show("admin-view");
    element("console-navigation").hidden = false;
  }
  const directory = await directoryPromise;

  const refreshDirectory = (): Promise<void> => reloadDirectory(directory);
  const openAdminPanel = (panel: "releases" | "repositories", service: { id: string; name: string }): void => void legacy.openServiceAdminPanel(panel, service);
  let lastLocation: string | null = null;
  const deploymentsHost = element("deployments-root");
  const servicesHost = element("services-root");
  const destinationsHost = element("destinations-root");
  const providersHost = element("providers-root");
  const machinesHost = element("machines-root");
  const onboardingHost = element("onboarding-root");
  const overviewRecentHost = element("overview-recent-root");
  let dispose: () => void = () => undefined;
  let suppressNavigationEvent = false;

  const navigate = (hash: string): void => {
    if (window.location.hash === hash) route(true);
    else window.location.hash = hash;
  };

  function route(announce = false): void {
    dispose();
    dispose = () => undefined;
    let requested = parseHash(window.location.hash);
    let page = requested.segments[0] ?? "overview";
    const alias = pageAliases[page];
    if (alias) {
      // An old address: show the page that replaced it and put the new address in the bar without a history entry.
      requested = { segments: [alias, ...requested.segments.slice(1)], query: requested.query };
      page = alias;
      replaceHash(buildHash(requested.segments, Object.fromEntries(requested.query)));
    }
    if (!sharedPages.has(page) && !(role === "admin" && (legacyPages.has(page) || adminPages.has(page)))) page = "overview";

    suppressNavigationEvent = true;
    try {
      legacy.showConsolePage(page);
    } finally {
      suppressNavigationEvent = false;
    }
    // Tell assistive technology the screen changed: a title that names it, and focus on its heading when the
    // person moved to another page or another record (not when only a filter in the address changed).
    const location = [page, requested.segments[1] ?? ""].join("/");
    document.title = `${element("workspace-title").textContent ?? "Console"} · Launchpad`;
    if (announce && lastLocation !== null && lastLocation !== location) element("workspace-title").focus();
    // Panels opened under a service belong to that service: close them when the person goes elsewhere.
    if (role === "admin" && lastLocation !== null && lastLocation !== location) legacy.closeServicePanels();
    lastLocation = location;
    if (page === "deployments") {
      const deploymentsRoute: Route = requested.segments[0] === "deployments" ? requested : parseHash(buildHash(["deployments"]));
      dispose = renderDeployments(deploymentsHost, { directory, role, navigate }, deploymentsRoute);
    } else if (page === "services") {
      dispose = renderServices(servicesHost, { directory, role, navigate, refreshDirectory, ...(role === "admin" ? { openAdminPanel } : {}) }, requested);
    } else if (page === "destinations") {
      dispose = renderDestinations(destinationsHost, { directory, role, navigate, refreshDirectory }, requested);
    } else if (page === "providers") {
      dispose = renderProviders(providersHost, { directory, role, navigate, refreshDirectory }, requested);
    } else if (page === "onboarding") {
      dispose = renderOnboarding(onboardingHost, { directory, role, navigate, refreshDirectory }, requested);
    } else if (page === "machines") {
      dispose = renderMachines(machinesHost, { directory, role, navigate, refreshDirectory }, requested);
    } else if (page === "overview") {
      dispose = renderOverview(overviewRecentHost, { directory, role }, requested);
    }
  }

  // A click on the page navigation (handled by the legacy code) becomes a route change.
  const onPage = (event: Event): void => {
    if (suppressNavigationEvent) return;
    const page = (event as CustomEvent<string>).detail;
    const target = buildHash([page]);
    if (window.location.hash !== target) window.location.hash = target;
    else route(true);
  };
  document.addEventListener("launchpad:page", onPage);
  const onHashChange = (): void => route(true);
  window.addEventListener("hashchange", onHashChange);
  route();
  return () => {
    dispose();
    document.removeEventListener("launchpad:page", onPage);
    window.removeEventListener("hashchange", onHashChange);
  };
}
