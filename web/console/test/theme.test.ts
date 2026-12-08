import { afterEach, describe, expect, it, vi } from "vitest";
import { THEME_STORAGE_KEY, applyPreference, initTheme, nextPreference, readPreference, writePreference } from "../src/lib/theme";

function memoryStorage(initial: Record<string, string> = {}) {
  const data = new Map(Object.entries(initial));
  return {
    getItem: (key: string) => data.get(key) ?? null,
    setItem: (key: string, value: string) => void data.set(key, value),
    removeItem: (key: string) => void data.delete(key),
    data,
  };
}

function fakeMedia(dark: boolean) {
  const listeners = new Set<() => void>();
  const list = {
    matches: dark,
    addEventListener: (_: string, fn: () => void) => listeners.add(fn),
    removeEventListener: (_: string, fn: () => void) => listeners.delete(fn),
  };
  return {
    matchMedia: ((query: string) => (query.includes("dark") ? list : { matches: false })) as unknown as (q: string) => MediaQueryList,
    flip(next: boolean) {
      list.matches = next;
      listeners.forEach((fn) => fn());
    },
    listeners,
  };
}

function page(): HTMLButtonElement {
  document.head.innerHTML = '<meta name="theme-color" content="#f4f6f8">';
  document.body.innerHTML = '<button id="theme-toggle" type="button">Theme: Auto</button>';
  document.documentElement.removeAttribute("data-theme");
  return document.getElementById("theme-toggle") as HTMLButtonElement;
}

afterEach(() => document.documentElement.removeAttribute("data-theme"));

describe("theme preference", () => {
  it("only trusts light or dark from storage and falls back to following the system", () => {
    expect(readPreference(null)).toBe("system");
    expect(readPreference(memoryStorage())).toBe("system");
    expect(readPreference(memoryStorage({ [THEME_STORAGE_KEY]: "dark" }))).toBe("dark");
    expect(readPreference(memoryStorage({ [THEME_STORAGE_KEY]: "light" }))).toBe("light");
    expect(readPreference(memoryStorage({ [THEME_STORAGE_KEY]: "<script>" }))).toBe("system");
    expect(readPreference({ getItem: () => { throw new Error("blocked"); } })).toBe("system");
  });

  it("stores a choice, and clears storage when returning to the system setting", () => {
    const storage = memoryStorage();
    writePreference(storage, "dark");
    expect(storage.data.get(THEME_STORAGE_KEY)).toBe("dark");
    writePreference(storage, "system");
    expect(storage.data.has(THEME_STORAGE_KEY)).toBe(false);
    expect(() => writePreference({ setItem: () => { throw new Error("full"); }, removeItem: () => undefined }, "light")).not.toThrow();
  });

  it("cycles auto, light, dark and back", () => {
    expect(nextPreference("system")).toBe("light");
    expect(nextPreference("light")).toBe("dark");
    expect(nextPreference("dark")).toBe("system");
  });

  it("pins the scheme with data-theme and removes it for the system setting", () => {
    applyPreference(document.documentElement, "dark");
    expect(document.documentElement.dataset.theme).toBe("dark");
    applyPreference(document.documentElement, "system");
    expect(document.documentElement.hasAttribute("data-theme")).toBe(false);
  });
});

describe("theme toggle", () => {
  it("applies the remembered choice before anyone clicks", () => {
    page();
    initTheme({ storage: memoryStorage({ [THEME_STORAGE_KEY]: "dark" }), matchMedia: fakeMedia(false).matchMedia });
    expect(document.documentElement.dataset.theme).toBe("dark");
    expect(document.getElementById("theme-toggle")!.textContent).toBe("Theme: Dark");
    expect(document.querySelector('meta[name="theme-color"]')!.getAttribute("content")).toBe("#0b1220");
  });

  it("follows the OS when nothing is stored, including when the OS changes", () => {
    page();
    const media = fakeMedia(true);
    initTheme({ storage: memoryStorage(), matchMedia: media.matchMedia });
    expect(document.documentElement.hasAttribute("data-theme")).toBe(false);
    expect(document.querySelector('meta[name="theme-color"]')!.getAttribute("content")).toBe("#0b1220");
    media.flip(false);
    expect(document.querySelector('meta[name="theme-color"]')!.getAttribute("content")).toBe("#f4f6f8");
  });

  it("cycles on click, persists each choice and describes the next step to assistive technology", () => {
    const button = page();
    const storage = memoryStorage();
    initTheme({ storage, matchMedia: fakeMedia(false).matchMedia });
    expect(button.getAttribute("aria-label")).toContain("follows your device");
    button.click();
    expect(document.documentElement.dataset.theme).toBe("light");
    expect(storage.data.get(THEME_STORAGE_KEY)).toBe("light");
    expect(button.getAttribute("aria-label")).toContain("Switch to Dark");
    button.click();
    expect(document.documentElement.dataset.theme).toBe("dark");
    expect(storage.data.get(THEME_STORAGE_KEY)).toBe("dark");
    button.click();
    expect(document.documentElement.hasAttribute("data-theme")).toBe(false);
    expect(storage.data.has(THEME_STORAGE_KEY)).toBe(false);
    expect(button.textContent).toBe("Theme: Auto");
  });

  it("still works when storage is unavailable and removes its listeners on cleanup", () => {
    const button = page();
    const media = fakeMedia(false);
    const stop = initTheme({ storage: null, matchMedia: media.matchMedia });
    button.click();
    expect(document.documentElement.dataset.theme).toBe("light");
    stop();
    button.click();
    expect(document.documentElement.dataset.theme).toBe("light");
    expect(media.listeners.size).toBe(0);
  });

  it("is harmless on a page without the button", () => {
    document.body.innerHTML = "";
    vi.spyOn(console, "error");
    expect(() => initTheme({ storage: memoryStorage(), matchMedia: null })()).not.toThrow();
  });
});

describe("theme tokens", () => {
  it("defines every custom property the stylesheets use, with a light and a dark value", () => {
    const sheets = import.meta.glob("../src/styles/*.css", { query: "?raw", import: "default", eager: true }) as Record<string, string>;
    const css = Object.values(sheets).join("\n");
    const used = new Set([...css.matchAll(/var\(--([\w-]+)/g)].map((m) => m[1]));
    const defined = new Set([...css.matchAll(/^\s*--([\w-]+)\s*:/gm)].map((m) => m[1]));
    expect([...used].filter((name) => !defined.has(name))).toEqual([]);

    const theme = sheets["../src/styles/theme.css"] ?? "";
    const colors = [...theme.matchAll(/^\s*--([\w-]+):\s*(.+);$/gm)].filter((m) => /^#|rgb|light-dark/.test(m[2]!));
    expect(colors.length).toBeGreaterThan(40);
    // Every palette token must carry both schemes; a bare color would silently stay light in dark mode.
    expect(colors.filter((m) => !m[2]!.startsWith("light-dark(")).map((m) => m[1])).toEqual(["ink-on-accent"]);
  });
});

describe("secondary text meets WCAG AA contrast on the surfaces it sits on", () => {
  const sheets = import.meta.glob("../src/styles/*.css", { query: "?raw", import: "default", eager: true }) as Record<string, string>;
  const theme = sheets["../src/styles/theme.css"] ?? "";
  const token = (name: string): [string, string] => {
    const match = new RegExp(`--${name}:\\s*light-dark\\((#[0-9a-fA-F]{6}),\\s*(#[0-9a-fA-F]{6})\\)`).exec(theme);
    if (!match) throw new Error(`token --${name} not found`);
    return [match[1]!, match[2]!];
  };
  const luminance = (hex: string): number => {
    const [r, g, b] = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255).map((c) => (c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4));
    return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
  };
  const contrast = (a: string, b: string): number => {
    const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
    return (hi! + 0.05) / (lo! + 0.05);
  };

  it.each(["muted", "faint", "eyebrow", "text-3", "nav-text"])("--%s is at least 4.5:1 on the page and card backgrounds, in light and dark", (name) => {
    const [fgLight, fgDark] = token(name);
    for (const surface of ["page-bg", "surface", "surface-2", "chip"]) {
      const [bgLight, bgDark] = token(surface);
      expect(contrast(fgLight, bgLight), `${name} on ${surface} (light)`).toBeGreaterThanOrEqual(4.5);
      expect(contrast(fgDark, bgDark), `${name} on ${surface} (dark)`).toBeGreaterThanOrEqual(4.5);
    }
  });
});
