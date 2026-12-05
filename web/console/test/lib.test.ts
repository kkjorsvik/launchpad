import { describe, expect, it } from "vitest";
import { h, mount } from "../src/lib/dom";
import { formatDuration, humanize, localInputToUtc, parseTime, relativeTime, shortCommit, shortDigest } from "../src/lib/format";
import { buildHash, parseHash } from "../src/lib/router";
import { filtersFromQuery, hasFilters, queryFromFilters, utcToLocalInput } from "../src/pages/deployments/filters";
import { flagInfo, sortFlags, worstSeverity } from "../src/ui/flags";

describe("dom helper", () => {
  it("renders hostile strings as text, never as markup", () => {
    const hostile = '<img src=x onerror="window.pwned=1"><script>window.pwned=1</script>';
    const element = h("div", { text: hostile }, h("span", null, hostile), hostile);
    document.body.replaceChildren(element);
    expect(document.querySelectorAll("img, script")).toHaveLength(0);
    expect(element.textContent).toContain(hostile);
    expect((window as any).pwned).toBeUndefined();
  });

  it("refuses event-handler attributes, inline styles and non-local links", () => {
    expect(() => h("div", { attrs: { onclick: "x()" } })).toThrow();
    expect(() => h("div", { attrs: { style: "color:red" } })).toThrow();
    expect(() => h("a", { attrs: { href: "javascript:alert(1)" } })).toThrow();
    expect(() => h("a", { attrs: { href: "https://evil.example/" } })).toThrow();
    expect(() => h("a", { attrs: { href: "//evil.example/" } })).toThrow();
    expect(() => h("a", { attrs: { href: "#/deployments/obs_1?state=failed" } })).not.toThrow();
    expect(() => h("a", { attrs: { href: "/auth/login?return_to=%2Fconsole%2F" } })).not.toThrow();
  });

  it("skips empty children and flattens arrays; mount replaces content", () => {
    const parent = h("div", null, null, undefined, false, ["a", ["b", 3]]);
    expect(parent.textContent).toBe("ab3");
    mount(parent, "x");
    expect(parent.textContent).toBe("x");
  });

  it("wires event handlers", () => {
    let clicked = 0;
    const button = h("button", { on: { click: () => (clicked += 1) } });
    button.click();
    expect(clicked).toBe(1);
  });
});

describe("format", () => {
  it("shortens digests and commits without losing the algorithm", () => {
    expect(shortDigest("sha256:" + "ab".repeat(32))).toBe("sha256:abababab…ababab");
    expect(shortDigest("sha256:abc")).toBe("sha256:abc");
    expect(shortCommit("0123456789abcdef0123")).toBe("0123456789ab");
  });

  it("parses and rejects times", () => {
    expect(parseTime("2026-12-02T10:00:00Z")?.toISOString()).toBe("2026-12-02T10:00:00.000Z");
    expect(parseTime("not a time")).toBeNull();
    expect(parseTime(null)).toBeNull();
  });

  it("formats relative times in both directions", () => {
    const now = new Date("2026-12-02T12:00:00Z");
    expect(relativeTime("2026-12-02T11:59:50Z", now)).toBe("just now");
    expect(relativeTime("2026-12-02T11:50:00Z", now)).toBe("10 min ago");
    expect(relativeTime("2026-12-02T09:00:00Z", now)).toBe("3 h ago");
    expect(relativeTime("2026-11-30T12:00:00Z", now)).toBe("2 d ago");
    expect(relativeTime("2026-12-02T12:30:00Z", now)).toBe("30 min from now");
    expect(relativeTime(undefined, now)).toBe("—");
  });

  it("formats durations and refuses impossible ones", () => {
    expect(formatDuration("2026-12-02T10:00:00Z", "2026-12-02T10:00:42Z")).toBe("42 s");
    expect(formatDuration("2026-12-02T10:00:00Z", "2026-12-02T10:02:05Z")).toBe("2 min 5 s");
    expect(formatDuration("2026-12-02T10:00:00Z", "2026-12-02T12:15:00Z")).toBe("2 h 15 min");
    expect(formatDuration("2026-12-02T10:01:00Z", "2026-12-02T10:00:00Z")).toBe("—");
    expect(formatDuration(null, "2026-12-02T10:00:00Z")).toBe("—");
  });

  it("converts datetime-local values to UTC and back", () => {
    const utc = localInputToUtc("2026-12-02T10:30");
    expect(utc).toMatch(/^2026-12-0\dT\d\d:30:00Z$/);
    expect(utcToLocalInput(utc)).toBe("2026-12-02T10:30");
    expect(localInputToUtc("")).toBeUndefined();
    expect(localInputToUtc("garbage")).toBeUndefined();
    expect(utcToLocalInput("garbage")).toBe("");
  });

  it("humanizes tokens", () => {
    expect(humanize("rolled_back")).toBe("Rolled back");
  });
});

describe("hash router", () => {
  it("parses segments and query, decoding both", () => {
    const route = parseHash("#/deployments/obs%20x?state=failed&since=2026-12-02T10%3A00%3A00Z");
    expect(route.segments).toEqual(["deployments", "obs x"]);
    expect(route.query.get("state")).toBe("failed");
    expect(route.query.get("since")).toBe("2026-12-02T10:00:00Z");
  });
  it("handles empty and malformed hashes", () => {
    expect(parseHash("").segments).toEqual([]);
    expect(parseHash("#").segments).toEqual([]);
    expect(parseHash("#/a/%E0%A4%A").segments).toEqual(["a", "%E0%A4%A"]);
  });
  it("round-trips and omits empty query values", () => {
    const hash = buildHash(["deployments"], { state: "failed", kind: "", service_id: undefined, since: "2026-12-02T10:00:00Z" });
    expect(hash).toBe("#/deployments?state=failed&since=2026-12-02T10%3A00%3A00Z");
    expect(parseHash(hash).query.get("since")).toBe("2026-12-02T10:00:00Z");
    expect(buildHash(["deployments", "obs/1"])).toBe("#/deployments/obs%2F1");
  });
});

describe("deployment filters", () => {
  it("accepts only the filters the API supports and validates stale", () => {
    const filters = filtersFromQuery(new URLSearchParams("state=failed&evil=1&stale=maybe&service_id=%20svc%20&kind="));
    expect(filters).toEqual({ state: "failed", service_id: "svc" });
    expect(filtersFromQuery(new URLSearchParams("stale=true")).stale).toBe("true");
    expect(hasFilters({})).toBe(false);
    expect(hasFilters({ kind: "deploy" })).toBe(true);
  });
  it("serializes in a stable order", () => {
    expect(queryFromFilters({ state: "failed", service_id: "s" })).toMatchObject({ state: "failed", service_id: "s", kind: undefined });
  });
});

describe("flags", () => {
  it("knows the backend vocabulary and flags unknown values as warnings", () => {
    expect(flagInfo("rollback_failed").severity).toBe("alert");
    expect(flagInfo("destination_mismatch").severity).toBe("alert");
    expect(flagInfo("late_report").severity).toBe("info");
    expect(flagInfo("from_the_future")).toMatchObject({ severity: "warning", label: "From the future" });
  });
  it("orders alerts before warnings before info", () => {
    expect(sortFlags(["late_report", "release_unmatched", "rollback_failed", "missing_start"])).toEqual(["rollback_failed", "release_unmatched", "late_report", "missing_start"]);
    expect(worstSeverity([])).toBeNull();
    expect(worstSeverity(["late_report", "release_unmatched"])).toBe("warning");
  });
});
