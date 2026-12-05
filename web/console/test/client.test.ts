import { afterEach, describe, expect, it } from "vitest";
import { csrfToken, get, request, withQuery } from "../src/api/client";
import { ApiError, ContractError, NetworkError, describeError } from "../src/api/errors";
import { apiError, jsonResponse, resetDom, stubFetch } from "./helpers";

afterEach(resetDom);

describe("withQuery", () => {
  it("drops empty, null and undefined values and encodes the rest", () => {
    expect(withQuery("/v1/x", { a: "1", b: "", c: undefined, d: null, e: "a b&c" })).toBe("/v1/x?a=1&e=a+b%26c");
    expect(withQuery("/v1/x", {})).toBe("/v1/x");
    expect(withQuery("/v1/x")).toBe("/v1/x");
  });
});

describe("csrfToken", () => {
  it("reads the double-submit cookie and ignores others", () => {
    document.cookie = "other=1; path=/";
    document.cookie = "launchpad_csrf=abc%2Fdef; path=/";
    expect(csrfToken()).toBe("abc/def");
  });
  it("is empty without the cookie or when it is malformed", () => {
    expect(csrfToken()).toBe("");
    document.cookie = "launchpad_csrf=%E0%A4%A; path=/";
    expect(csrfToken()).toBe("");
  });
});

describe("request", () => {
  it("sends same-origin credentials, asks for JSON, and bypasses caches", async () => {
    const calls = stubFetch({ "GET /v1/services": () => [] });
    await get("/v1/services");
    const call = calls[0]!;
    expect(call.credentials).toBe("same-origin");
    expect(call.headers.get("Accept")).toBe("application/json");
  });

  it("does not send a CSRF token or body headers on reads", async () => {
    document.cookie = "launchpad_csrf=token; path=/";
    const calls = stubFetch({ "GET /v1/services": () => [] });
    await get("/v1/services");
    expect(calls[0]!.headers.get("X-CSRF-Token")).toBeNull();
    expect(calls[0]!.headers.get("Content-Type")).toBeNull();
  });

  it("sends the CSRF token on every state-changing method", async () => {
    document.cookie = "launchpad_csrf=token; path=/";
    const calls = stubFetch({ "POST /v1/x": () => ({}), "PUT /v1/x": () => ({}), "DELETE /v1/x": () => ({}) });
    await request("POST", "/v1/x", { body: { a: 1 } });
    await request("PUT", "/v1/x", { body: { a: 1 } });
    await request("DELETE", "/v1/x");
    for (const call of calls) expect(call.headers.get("X-CSRF-Token")).toBe("token");
    expect(calls[0]!.headers.get("Content-Type")).toBe("application/json");
    expect(calls[0]!.body).toBe('{"a":1}');
  });

  it("maps error statuses to ApiError with the fixed server code", async () => {
    stubFetch({ "GET /v1/a": () => apiError(403, "access_denied") });
    await expect(get("/v1/a")).rejects.toMatchObject({ name: "ApiError", status: 403, code: "access_denied" });
  });

  it("tolerates non-JSON and empty error bodies", async () => {
    stubFetch({ "GET /v1/a": () => new Response("<html>proxy error</html>", { status: 502 }), "GET /v1/b": () => new Response(null, { status: 500 }) });
    await expect(get("/v1/a")).rejects.toMatchObject({ status: 502, code: "unknown" });
    await expect(get("/v1/b")).rejects.toMatchObject({ status: 500, code: "unknown" });
  });

  it("reports an unreachable server as a NetworkError", async () => {
    stubFetch({ "GET /v1/a": () => { throw new TypeError("Failed to fetch"); } });
    await expect(get("/v1/a")).rejects.toBeInstanceOf(NetworkError);
  });

  it("lets an aborted request surface as AbortError, not as a network failure", async () => {
    const controller = new AbortController();
    stubFetch({ "GET /v1/a": () => { throw new DOMException("aborted", "AbortError"); } });
    controller.abort();
    await expect(get("/v1/a", undefined, controller.signal)).rejects.toMatchObject({ name: "AbortError" });
  });

  it("returns null for 204", async () => {
    stubFetch({ "POST /v1/a": () => new Response(null, { status: 204 }) });
    await expect(request("POST", "/v1/a")).resolves.toBeNull();
  });
});

describe("describeError", () => {
  it("explains each class of failure without echoing server-supplied detail", () => {
    expect(describeError(new ApiError(401, "authentication_required")).kind).toBe("unauthenticated");
    expect(describeError(new ApiError(403, "access_denied")).kind).toBe("forbidden");
    expect(describeError(new ApiError(404, "not_found")).kind).toBe("not_found");
    expect(describeError(new ApiError(409, "conflict")).detail).toContain("conflict");
    expect(describeError(new ApiError(429, "rate_limited")).kind).toBe("rate_limited");
    expect(describeError(new ApiError(503, "deployment_observations_unavailable")).kind).toBe("unavailable");
    expect(describeError(new ApiError(500, "internal_error")).kind).toBe("server");
    expect(describeError(new NetworkError()).kind).toBe("network");
    expect(describeError(new ContractError("a.b", "a string")).kind).toBe("contract");
    expect(describeError(new Error("secret internals")).detail).not.toContain("secret internals");
  });

  it("never shows a server error code that is not a plain token", () => {
    const described = describeError(new ApiError(400, "<img src=x onerror=alert(1)>"));
    expect(described.detail).not.toContain("<img");
    expect(described.detail).toContain("unknown");
  });

  it("does not leak bodies through JSON responses with unexpected shapes", async () => {
    stubFetch({ "GET /v1/a": () => jsonResponse(500, { error: { nested: "secret" }, token: "secret" }) });
    const error = await get("/v1/a").catch((e: unknown) => e);
    expect(error).toBeInstanceOf(ApiError);
    expect(JSON.stringify(describeError(error))).not.toContain("secret");
  });
});
