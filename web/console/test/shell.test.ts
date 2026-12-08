import { afterEach, beforeEach, describe, expect, it } from "vitest";
import indexHtml from "../index.html?raw";
import { DRAWER_QUERY, initScrollRegions, initShell, NAV_STORAGE_KEY, syncNavGroups } from "../src/ui/shell";

// The shell is exercised against the real index.html, so the markup and the behaviour cannot drift apart.

interface FakeMedia extends MediaQueryList {
  set(matches: boolean): void;
}

function fakeMedia(initial: boolean): FakeMedia {
  const listeners = new Set<(event: MediaQueryListEvent) => void>();
  const media = {
    matches: initial,
    media: DRAWER_QUERY,
    addEventListener: (_: string, fn: (event: MediaQueryListEvent) => void) => listeners.add(fn),
    removeEventListener: (_: string, fn: (event: MediaQueryListEvent) => void) => listeners.delete(fn),
    set(matches: boolean) {
      media.matches = matches;
      for (const fn of listeners) fn({ matches } as MediaQueryListEvent);
    },
  };
  return media as unknown as FakeMedia;
}

const memory = (initial: Record<string, string> = {}) => {
  const data = { ...initial };
  return { data, getItem: (k: string) => data[k] ?? null, setItem: (k: string, v: string) => void (data[k] = v) };
};

const $ = <T extends HTMLElement>(id: string): T => document.getElementById(id) as T;
const key = (name: string, init: KeyboardEventInit = {}) => document.dispatchEvent(new KeyboardEvent("keydown", { key: name, bubbles: true, ...init }));
const nextTick = () => new Promise((resolve) => setTimeout(resolve, 0));

let stop: () => void = () => undefined;

beforeEach(() => {
  document.documentElement.innerHTML = new DOMParser().parseFromString(indexHtml, "text/html").documentElement.innerHTML;
});
afterEach(() => stop());

describe("collapsed sidebar", () => {
  it("starts expanded and is collapsed and expanded again by its button, remembering the choice", () => {
    const storage = memory();
    stop = initShell(document, { storage, matchMedia: () => fakeMedia(false) });
    const layout = $("app-layout");
    const button = $<HTMLButtonElement>("nav-collapse");
    expect(layout.classList.contains("nav-collapsed")).toBe(false);
    expect(button.getAttribute("aria-expanded")).toBe("true");
    button.click();
    expect(layout.classList.contains("nav-collapsed")).toBe(true);
    expect(button.getAttribute("aria-expanded")).toBe("false");
    expect(button.getAttribute("aria-label")).toBe("Expand navigation");
    expect(storage.data[NAV_STORAGE_KEY]).toBe("collapsed");
    button.click();
    expect(layout.classList.contains("nav-collapsed")).toBe(false);
    expect(storage.data[NAV_STORAGE_KEY]).toBe("expanded");
  });

  it("restores a remembered collapsed state and gives each icon a tooltip", () => {
    stop = initShell(document, { storage: memory({ [NAV_STORAGE_KEY]: "collapsed" }), matchMedia: () => fakeMedia(false) });
    expect($("app-layout").classList.contains("nav-collapsed")).toBe(true);
    const services = document.querySelector<HTMLElement>('.nav-item[data-page="services"]')!;
    expect(services.title).toBe("Services");
    expect(services.querySelector(".nav-label")!.textContent).toBe("Services"); // the visible-to-AT name is unchanged
    $("nav-collapse").click();
    expect(services.hasAttribute("title")).toBe(false);
  });

  it("never collapses the drawer on a narrow screen, and survives blocked storage", () => {
    const blocked = { getItem: () => { throw new Error("blocked"); }, setItem: () => { throw new Error("blocked"); } };
    stop = initShell(document, { storage: blocked, matchMedia: () => fakeMedia(true) });
    expect($("app-layout").classList.contains("nav-collapsed")).toBe(false);
    expect(() => $("nav-collapse").click()).not.toThrow();
  });

  it("follows the viewport: a remembered rail is not applied to the drawer and returns on a wide screen", () => {
    const media = fakeMedia(true);
    stop = initShell(document, { storage: memory({ [NAV_STORAGE_KEY]: "collapsed" }), matchMedia: () => media });
    expect($("app-layout").classList.contains("nav-collapsed")).toBe(false);
    media.set(false);
    expect($("app-layout").classList.contains("nav-collapsed")).toBe(true);
  });
});

describe("navigation drawer", () => {
  function open(): { media: FakeMedia; toggle: HTMLButtonElement } {
    const media = fakeMedia(true);
    stop = initShell(document, { storage: memory(), matchMedia: () => media });
    $("console-navigation").hidden = false;
    const toggle = $<HTMLButtonElement>("nav-toggle");
    return { media, toggle };
  }

  it("opens from the menu button, moves focus in, and makes the page behind inert", async () => {
    const { toggle } = open();
    await nextTick();
    expect(toggle.hidden).toBe(false);
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    toggle.click();
    expect($("sidebar").classList.contains("is-open")).toBe(true);
    expect($("nav-backdrop").hidden).toBe(false);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    expect(($("console-main") as HTMLElement).inert).toBe(true);
    expect(document.querySelector<HTMLElement>(".topbar")!.inert).toBe(true);
    expect($("sidebar").contains(document.activeElement)).toBe(true);
  });

  it("closes on Escape, on the close button and on the backdrop, and returns focus to the menu button", async () => {
    const { toggle } = open();
    await nextTick(); // the menu button is revealed once the navigation is shown
    for (const closer of [() => key("Escape"), () => $("nav-close").click(), () => $("nav-backdrop").click()]) {
      toggle.click();
      expect($("sidebar").classList.contains("is-open")).toBe(true);
      closer();
      expect($("sidebar").classList.contains("is-open")).toBe(false);
      expect(($("console-main") as HTMLElement).inert).toBe(false);
      expect(document.activeElement).toBe(toggle);
    }
  });

  it("keeps Tab inside the open drawer, in both directions", () => {
    const { toggle } = open();
    toggle.click();
    const items = [...$("sidebar").querySelectorAll<HTMLElement>("a[href], button")].filter((el) => !el.hidden && !el.closest("[hidden]"));
    const first = items[0]!;
    const last = items[items.length - 1]!;
    last.focus();
    key("Tab");
    expect(document.activeElement).toBe(first);
    first.focus();
    key("Tab", { shiftKey: true });
    expect(document.activeElement).toBe(last);
  });

  it("closes when a page is chosen, but not for a modified click that opens it elsewhere", () => {
    const { toggle } = open();
    toggle.click();
    const link = document.querySelector<HTMLElement>('.nav-item[data-page="services"]')!;
    link.dispatchEvent(new MouseEvent("click", { bubbles: true, ctrlKey: true }));
    expect($("sidebar").classList.contains("is-open")).toBe(true);
    link.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }));
    expect($("sidebar").classList.contains("is-open")).toBe(false);
  });

  it("closes when the window becomes wide, and when the navigation is hidden (signed out)", () => {
    const { media, toggle } = open();
    toggle.click();
    media.set(false);
    expect($("sidebar").classList.contains("is-open")).toBe(false);
    media.set(true);
    toggle.click();
    $("console-navigation").hidden = true;
    return nextTick().then(() => {
      expect($("sidebar").classList.contains("is-open")).toBe(false);
      expect($("app-layout").classList.contains("no-nav")).toBe(true);
      expect(toggle.hidden).toBe(true);
    });
  });

  it("removes every listener and the inert state when stopped", () => {
    const { toggle } = open();
    toggle.click();
    stop();
    expect(($("console-main") as HTMLElement).inert).toBe(false);
    toggle.click();
    expect($("sidebar").classList.contains("is-open")).toBe(true); // unchanged by a stopped shell
  });
});

describe("navigation groups", () => {
  it("hides a group heading when none of its entries is visible", () => {
    for (const item of document.querySelectorAll<HTMLElement>("[data-legacy-page], [data-admin-page]")) item.hidden = true; // a member
    syncNavGroups();
    const visible = [...document.querySelectorAll<HTMLElement>(".nav-group")].filter((g) => !g.hidden).map((g) => g.querySelector(".nav-group-label")!.textContent);
    expect(visible).toEqual(["Workspace"]);
    for (const item of document.querySelectorAll<HTMLElement>("[data-legacy-page], [data-admin-page]")) item.hidden = false; // an administrator
    syncNavGroups();
    expect([...document.querySelectorAll<HTMLElement>(".nav-group")].every((g) => !g.hidden)).toBe(true);
  });
});

describe("scrolling tables are reachable by keyboard", () => {
  const wrapWith = (scroll: number, client: number, caption = "Releases"): HTMLElement => {
    const wrap = document.createElement("div");
    wrap.className = "table-wrap";
    wrap.innerHTML = `<table><caption>${caption}</caption><tbody><tr><td>x</td></tr></tbody></table>`;
    Object.defineProperty(wrap, "scrollWidth", { configurable: true, value: scroll });
    Object.defineProperty(wrap, "clientWidth", { configurable: true, value: client });
    document.body.append(wrap);
    return wrap;
  };
  const frame = () => new Promise((resolve) => requestAnimationFrame(() => resolve(null)));

  afterEach(() => document.body.replaceChildren());

  it("makes a table that overflows a named, focusable region, and leaves one that fits alone", async () => {
    const wide = wrapWith(900, 400);
    const fits = wrapWith(400, 400, "Small");
    const stop = initScrollRegions(document);
    await frame();
    expect(wide.tabIndex).toBe(0);
    expect(wide.getAttribute("role")).toBe("region");
    expect(wide.getAttribute("aria-label")).toBe("Releases (scrolls sideways)");
    expect(fits.hasAttribute("tabindex")).toBe(false);
    expect(fits.hasAttribute("role")).toBe(false);
    stop();
  });

  it("removes the marks again when the table stops overflowing, and notices tables added later", async () => {
    const wrap = wrapWith(900, 400);
    const stop = initScrollRegions(document);
    await frame();
    expect(wrap.getAttribute("role")).toBe("region");
    Object.defineProperty(wrap, "scrollWidth", { configurable: true, value: 300 });
    window.dispatchEvent(new Event("resize"));
    await frame();
    expect(wrap.hasAttribute("tabindex")).toBe(false);
    expect(wrap.hasAttribute("aria-label")).toBe(false);
    const later = wrapWith(800, 300, "Later");
    await frame();
    await frame();
    expect(later.getAttribute("aria-label")).toBe("Later (scrolls sideways)");
    stop();
  });
});
