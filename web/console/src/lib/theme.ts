// Light/dark theme: follows the operating system until the person picks one,
// then remembers the choice. The palette itself lives in styles/theme.css as
// light-dark() tokens; this module only decides which color-scheme applies.
//
// Preference is the one thing stored in the browser: "light" or "dark". "system"
// is the absence of a choice, so clearing it restores OS-following behaviour.

export type ThemePreference = "system" | "light" | "dark";

export const THEME_STORAGE_KEY = "launchpad.console.theme";

const ORDER: readonly ThemePreference[] = ["system", "light", "dark"];
const LABELS: Record<ThemePreference, string> = { system: "Auto", light: "Light", dark: "Dark" };
const THEME_COLORS = { light: "#f4f6f8", dark: "#0b1220" } as const;

type ReadableStorage = Pick<Storage, "getItem">;
type WritableStorage = Pick<Storage, "setItem" | "removeItem">;

/** localStorage can throw (blocked cookies, private modes); treat that as "no preference". */
export function browserStorage(): (ReadableStorage & WritableStorage) | null {
  try {
    return window.localStorage;
  } catch {
    return null;
  }
}

export function readPreference(storage: ReadableStorage | null): ThemePreference {
  try {
    const value = storage?.getItem(THEME_STORAGE_KEY);
    return value === "light" || value === "dark" ? value : "system";
  } catch {
    return "system";
  }
}

export function writePreference(storage: WritableStorage | null, preference: ThemePreference): void {
  try {
    if (preference === "system") storage?.removeItem(THEME_STORAGE_KEY);
    else storage?.setItem(THEME_STORAGE_KEY, preference);
  } catch {
    // The choice still applies for this page view; it just will not persist.
  }
}

export function nextPreference(current: ThemePreference): ThemePreference {
  return ORDER[(ORDER.indexOf(current) + 1) % ORDER.length]!;
}

export function preferenceLabel(preference: ThemePreference): string {
  return LABELS[preference];
}

/** "system" removes the override so the OS decides; otherwise the scheme is pinned. */
export function applyPreference(root: HTMLElement, preference: ThemePreference): void {
  if (preference === "system") root.removeAttribute("data-theme");
  else root.setAttribute("data-theme", preference);
}

function prefersDark(media: ((query: string) => MediaQueryList) | null): boolean {
  return media?.("(prefers-color-scheme: dark)").matches ?? false;
}

export interface ThemeOptions {
  document?: Document;
  storage?: (ReadableStorage & WritableStorage) | null;
  matchMedia?: ((query: string) => MediaQueryList) | null;
}

/**
 * Applies the stored preference immediately, then wires the toggle button (if the
 * page has one) and keeps the browser chrome color in step. Returns a cleanup.
 */
export function initTheme(options: ThemeOptions = {}): () => void {
  const doc = options.document ?? document;
  const storage = options.storage === undefined ? browserStorage() : options.storage;
  const media = options.matchMedia === undefined ? (typeof window.matchMedia === "function" ? window.matchMedia.bind(window) : null) : options.matchMedia;
  const root = doc.documentElement;
  const button = doc.getElementById("theme-toggle");
  const meta = doc.querySelector<HTMLMetaElement>('meta[name="theme-color"]');
  let preference = readPreference(storage);

  const render = (): void => {
    applyPreference(root, preference);
    const dark = preference === "dark" || (preference === "system" && prefersDark(media));
    meta?.setAttribute("content", dark ? THEME_COLORS.dark : THEME_COLORS.light);
    if (!button) return;
    const label = preferenceLabel(preference);
    const upcoming = preferenceLabel(nextPreference(preference));
    button.textContent = `Theme: ${label}`;
    button.setAttribute("aria-label", `Color theme: ${label}${preference === "system" ? " (follows your device)" : ""}. Switch to ${upcoming}.`);
    button.setAttribute("title", `Switch to ${upcoming}`);
  };

  const onClick = (): void => {
    preference = nextPreference(preference);
    writePreference(storage, preference);
    render();
  };
  const onSystemChange = (): void => {
    if (preference === "system") render();
  };
  const query = media?.("(prefers-color-scheme: dark)") ?? null;

  render();
  button?.addEventListener("click", onClick);
  query?.addEventListener?.("change", onSystemChange);
  return () => {
    button?.removeEventListener("click", onClick);
    query?.removeEventListener?.("change", onSystemChange);
  };
}
