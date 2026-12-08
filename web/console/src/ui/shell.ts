// The application shell: a grouped sidebar that collapses on desktop and becomes a drawer on narrow screens.
//
// The markup lives in index.html (the navigation links carry the router's addresses, so they work as links); this
// module only adds behaviour: remembering a collapsed sidebar, the drawer with focus management, and keeping empty
// groups out of the way. Nothing here decides what a person may see: src/app.ts hides items by role, the server enforces access.

export const NAV_STORAGE_KEY = "launchpad.console.nav";
export const DRAWER_QUERY = "(max-width: 900px)";

export interface ShellOptions {
  /** Where the collapsed state is remembered. Defaults to localStorage; pass null to disable. */
  storage?: Pick<Storage, "getItem" | "setItem"> | null;
  matchMedia?: (query: string) => MediaQueryList;
}

function required<T extends HTMLElement>(doc: Document, id: string): T {
  const found = doc.getElementById(id);
  if (!found) throw new Error(`Missing #${id} in index.html`);
  return found as T;
}

function browserStorage(): Pick<Storage, "getItem" | "setItem"> | null {
  try {
    return window.localStorage;
  } catch {
    return null; // storage can be blocked; the shell still works, it just forgets
  }
}

/** Hides a group heading when none of its links is visible, for example the administration group for a member. */
export function syncNavGroups(doc: Document = document): void {
  for (const group of doc.querySelectorAll<HTMLElement>(".nav-group")) {
    group.hidden = ![...group.querySelectorAll<HTMLElement>(".nav-item")].some((item) => !item.hidden);
  }
}

function focusable(container: HTMLElement): HTMLElement[] {
  return [...container.querySelectorAll<HTMLElement>("a[href], button")].filter((el) => !el.hidden && !el.closest("[hidden]") && getComputedStyle(el).display !== "none");
}

/** Wires the shell. Returns a function that removes its listeners (used by tests). */
export function initShell(doc: Document = document, options: ShellOptions = {}): () => void {
  const storage = options.storage === undefined ? browserStorage() : options.storage;
  const media = (options.matchMedia ?? window.matchMedia.bind(window))(DRAWER_QUERY);
  const layout = required(doc, "app-layout");
  const sidebar = required(doc, "sidebar");
  const nav = required(doc, "console-navigation");
  const toggle = required<HTMLButtonElement>(doc, "nav-toggle");
  const close = required<HTMLButtonElement>(doc, "nav-close");
  const collapse = required<HTMLButtonElement>(doc, "nav-collapse");
  const backdrop = required(doc, "nav-backdrop");
  const inertTargets = [required(doc, "console-main"), doc.querySelector<HTMLElement>(".topbar"), doc.querySelector<HTMLElement>(".page-footer")].filter((el): el is HTMLElement => el !== null);

  let collapsed = false;
  try {
    collapsed = storage?.getItem(NAV_STORAGE_KEY) === "collapsed";
  } catch {
    collapsed = false;
  }
  let drawerOpen = false;

  const applyCollapsed = (): void => {
    // The collapsed rail is a desktop idea; the drawer always shows labels.
    const rail = collapsed && !media.matches;
    layout.classList.toggle("nav-collapsed", rail);
    collapse.setAttribute("aria-expanded", String(!rail));
    collapse.setAttribute("aria-label", rail ? "Expand navigation" : "Collapse navigation");
    const label = collapse.querySelector(".nav-label");
    if (label) label.textContent = rail ? "Expand" : "Collapse";
    // A collapsed link has no visible label, so give it a tooltip. The accessible name is already its label.
    for (const link of nav.querySelectorAll<HTMLElement>(".nav-item")) {
      const text = link.querySelector(".nav-label")?.textContent?.trim() ?? "";
      if (rail) link.title = text;
      else link.removeAttribute("title");
    }
  };

  const setDrawer = (open: boolean, restoreFocus = true): void => {
    if (open === drawerOpen) return;
    drawerOpen = open;
    sidebar.classList.toggle("is-open", open);
    backdrop.hidden = !open;
    toggle.setAttribute("aria-expanded", String(open));
    toggle.setAttribute("aria-label", open ? "Close navigation" : "Open navigation");
    // While the drawer is open the page behind it cannot be reached by keyboard, pointer or assistive technology.
    for (const el of inertTargets) el.inert = open;
    if (open) {
      const current = nav.querySelector<HTMLElement>(".nav-item.is-active:not([hidden])") ?? focusable(sidebar)[0];
      current?.focus();
    } else if (restoreFocus) {
      toggle.focus();
    }
  };

  const syncVisibility = (): void => {
    const hidden = nav.hidden === true;
    layout.classList.toggle("no-nav", hidden);
    toggle.hidden = hidden;
    collapse.hidden = hidden;
    if (hidden) setDrawer(false, false);
  };

  const onToggle = (): void => setDrawer(!drawerOpen);
  const onKey = (event: KeyboardEvent): void => {
    if (!drawerOpen) return;
    if (event.key === "Escape") {
      event.preventDefault();
      setDrawer(false);
      return;
    }
    if (event.key !== "Tab") return;
    const items = focusable(sidebar);
    const first = items[0];
    const last = items[items.length - 1];
    if (!first || !last) return;
    const active = doc.activeElement;
    if (event.shiftKey && (active === first || !sidebar.contains(active))) {
      event.preventDefault();
      last.focus();
    } else if (!event.shiftKey && (active === last || !sidebar.contains(active))) {
      event.preventDefault();
      first.focus();
    }
  };
  const onNavClick = (event: Event): void => {
    const mouse = event as MouseEvent;
    const link = (event.target as HTMLElement).closest(".nav-item");
    // A link to another page closes the drawer; a modified click opens the page elsewhere and leaves it alone.
    if (link && !(mouse.ctrlKey || mouse.metaKey || mouse.shiftKey || mouse.altKey)) setDrawer(false, false);
  };
  const onCollapse = (): void => {
    collapsed = !collapsed;
    try {
      storage?.setItem(NAV_STORAGE_KEY, collapsed ? "collapsed" : "expanded");
    } catch {
      /* the choice still applies for this visit */
    }
    applyCollapsed();
  };
  const onMedia = (): void => {
    applyCollapsed();
    if (!media.matches) setDrawer(false, false);
  };

  const observer = new MutationObserver(syncVisibility);
  observer.observe(nav, { attributes: true, attributeFilter: ["hidden"] });
  toggle.addEventListener("click", onToggle);
  close.addEventListener("click", onToggle);
  backdrop.addEventListener("click", onToggle);
  collapse.addEventListener("click", onCollapse);
  nav.addEventListener("click", onNavClick);
  doc.addEventListener("keydown", onKey);
  media.addEventListener("change", onMedia);
  applyCollapsed();
  syncVisibility();
  syncNavGroups(doc);

  return () => {
    observer.disconnect();
    toggle.removeEventListener("click", onToggle);
    close.removeEventListener("click", onToggle);
    backdrop.removeEventListener("click", onToggle);
    collapse.removeEventListener("click", onCollapse);
    nav.removeEventListener("click", onNavClick);
    doc.removeEventListener("keydown", onKey);
    media.removeEventListener("change", onMedia);
    for (const el of inertTargets) el.inert = false;
  };
}

/**
 * A table wider than its container scrolls sideways inside `.table-wrap`. A scrolling region a keyboard cannot reach is an
 * accessibility defect, so any wrap that actually overflows is made a focusable, named region (so arrow keys scroll it), and
 * the marks are removed again when it stops overflowing. Wraps that fit are left alone: no extra tab stops.
 */
export function initScrollRegions(doc: Document = document): () => void {
  const view = doc.defaultView ?? window;
  let queued = false;
  const sync = (): void => {
    queued = false;
    for (const wrap of doc.querySelectorAll<HTMLElement>(".table-wrap")) {
      const overflowing = wrap.scrollWidth > wrap.clientWidth + 1;
      const marked = wrap.dataset.scrollRegion === "true";
      if (overflowing && !marked) {
        wrap.dataset.scrollRegion = "true";
        wrap.tabIndex = 0;
        wrap.setAttribute("role", "region");
        wrap.setAttribute("aria-label", `${wrap.querySelector("caption")?.textContent?.trim() || "Table"} (scrolls sideways)`);
      } else if (!overflowing && marked) {
        delete wrap.dataset.scrollRegion;
        wrap.removeAttribute("tabindex");
        wrap.removeAttribute("role");
        wrap.removeAttribute("aria-label");
      }
    }
  };
  const schedule = (): void => {
    if (queued) return;
    queued = true;
    view.requestAnimationFrame(sync);
  };
  const observer = new MutationObserver(schedule);
  observer.observe(doc.body, { childList: true, subtree: true });
  view.addEventListener("resize", schedule);
  schedule();
  return () => {
    observer.disconnect();
    view.removeEventListener("resize", schedule);
  };
}
