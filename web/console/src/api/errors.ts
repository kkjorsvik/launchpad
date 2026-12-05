/** The server answered with an error status. `code` is the fixed `{"error": code}` token. */
export class ApiError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(status: number, code: string) {
    super(code);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
  }
}

/** The request never produced an HTTP response (offline, DNS, TLS, aborted by the network). */
export class NetworkError extends Error {
  constructor() {
    super("network_error");
    this.name = "NetworkError";
  }
}

/** The response was successful but not shaped as the documented contract says. */
export class ContractError extends Error {
  readonly path: string;

  constructor(path: string, expectation: string) {
    super(`Unexpected response at ${path}: expected ${expectation}`);
    this.name = "ContractError";
    this.path = path;
  }
}

export type ErrorKind = "unauthenticated" | "forbidden" | "not_found" | "conflict" | "invalid" | "rate_limited" | "unavailable" | "network" | "contract" | "server";

export interface DescribedError {
  kind: ErrorKind;
  title: string;
  detail: string;
}

/**
 * Turns any thrown value into text that is safe to show. Only the fixed server
 * error code (validated as a short token) is ever echoed; response bodies and
 * messages from unknown errors are not.
 */
export function describeError(error: unknown): DescribedError {
  if (error instanceof ApiError) {
    const code = /^[a-z0-9_]{1,64}$/.test(error.code) ? error.code : "unknown";
    switch (error.status) {
      case 401:
        return { kind: "unauthenticated", title: "Your session has ended", detail: "Sign in again to continue." };
      case 403:
        return { kind: "forbidden", title: "You don't have access to this", detail: "Your role does not allow this view. Ask an organization administrator if you need access." };
      case 404:
        return { kind: "not_found", title: "Not found", detail: "It does not exist, or you are not allowed to see it." };
      case 409:
        return { kind: "conflict", title: "Conflict", detail: `The request conflicts with the current state (${code}).` };
      case 400:
      case 422:
        return { kind: "invalid", title: "The request was not accepted", detail: `Launchpad rejected the request (${code}).` };
      case 429:
        return { kind: "rate_limited", title: "Too many requests", detail: "Wait a moment and try again." };
      case 503:
        return { kind: "unavailable", title: "This feature is not available", detail: `The server reports it is unavailable (${code}).` };
      default:
        return { kind: "server", title: "Launchpad could not complete the request", detail: `The server returned an error (${error.status}, ${code}).` };
    }
  }
  if (error instanceof NetworkError) {
    return { kind: "network", title: "Could not reach Launchpad", detail: "Check your connection and try again." };
  }
  if (error instanceof ContractError) {
    return { kind: "contract", title: "Unexpected response from Launchpad", detail: `This console and the server may be different versions. ${error.message}` };
  }
  return { kind: "server", title: "Something went wrong", detail: "An unexpected error occurred." };
}
