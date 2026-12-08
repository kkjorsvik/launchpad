// Source-control provider vocabulary and checks, from platform/providers/SELF_HOSTED_SCM.md and the compiled registry:
// `forgejo` and `gitea` connections hold exactly one setting (`base_url`, the installation root) and exactly one
// credential reference (`access_token`, an `env:` reference). The checks here only check FORM, like the server's own
// validation on save: none of them contacts a provider, reads a token, or says a connection works.
import { humanize } from "./format";

export const selfHostedTypes = ["forgejo", "gitea"] as const;
export type SelfHostedType = (typeof selfHostedTypes)[number];
export const providerTypes = ["github", ...selfHostedTypes] as const;

export function isSelfHosted(type: string): type is SelfHostedType {
  return (selfHostedTypes as readonly string[]).includes(type);
}

export function providerLabel(type: string): string {
  return type === "github" ? "GitHub" : type === "forgejo" ? "Forgejo" : type === "gitea" ? "Gitea" : humanize(type);
}

type Check = string | null;

const dnsLabel = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;
const segment = /^[A-Za-z0-9._-]{1,200}$/;

/**
 * The installation root of a Forgejo or Gitea server, not its API address: HTTPS, a lowercase host, an optional port, an
 * optional clean subpath, and nothing else. This follows the server's own rule so a value that passes here is not
 * rejected on save for its form. It does not say the server exists.
 */
export function checkBaseUrl(value: string): Check {
  if (value === "") return "The installation base URL is required.";
  if (value !== value.trim()) return "Remove the spaces around the address.";
  if (value.length > 512) return "The address can be at most 512 characters.";
  if (/[?#%\\]/.test(value)) return "Use the plain installation address: no query, fragment, escapes or backslashes.";
  if (!value.startsWith("https://")) return "Use HTTPS. Plain HTTP and other schemes are not accepted.";
  const rest = value.slice("https://".length);
  const slash = rest.indexOf("/");
  const authority = slash === -1 ? rest : rest.slice(0, slash);
  const path = slash === -1 ? "" : rest.slice(slash);
  if (authority.includes("@")) return "The address cannot contain a user name or password.";
  if (path === "/" || path.endsWith("/")) return "Remove the trailing slash.";
  const bracketed = authority.startsWith("[");
  const portAt = bracketed ? authority.indexOf("]:") : authority.lastIndexOf(":");
  const host = portAt === -1 ? authority : authority.slice(0, bracketed ? portAt + 1 : portAt);
  const port = portAt === -1 ? "" : authority.slice(portAt + (bracketed ? 2 : 1));
  if (host === "") return "The address needs a host name.";
  if (host !== host.toLowerCase()) return "Write the host name in lowercase.";
  if (!bracketed && !/^\d+(\.\d+){3}$/.test(host) && !host.split(".").every((label) => dnsLabel.test(label))) return "The host name is not valid.";
  if (port !== "") {
    const n = Number(port);
    if (!/^\d+$/.test(port) || !Number.isInteger(n) || n < 1 || n > 65535 || String(n) !== port) return "The port must be a number from 1 to 65535.";
  }
  if (path !== "" && path.slice(1).split("/").some((part) => part === "." || part === ".." || !segment.test(part))) return "The path may contain only letters, digits and . _ - in each segment.";
  if (/\/api(\/|$)/.test(path)) return "Enter the installation root, not its API address (no /api/v1).";
  return null;
}

/** A self-hosted connection's token reference is an environment variable of the Launchpad process, never a file and never the token. */
export function checkEnvTokenReference(value: string): Check {
  if (value === "") return "A token reference is required.";
  if (/\s/.test(value)) return "A reference has no spaces. Enter env:NAME, never the token itself.";
  if (!value.startsWith("env:")) return "Use an env: reference, for example env:EXAMPLE_SCM_TOKEN. Files are not supported for Forgejo and Gitea.";
  return /^env:[A-Z][A-Z0-9_]{0,127}$/.test(value) ? null : "The variable name needs uppercase letters, digits and underscores, starting with a letter.";
}

/** True when `repositoryUrl` is under `baseUrl` (same origin, and inside its subpath): the same installation root. */
export function repositoryIsUnder(repositoryUrl: string, baseUrl: string): boolean {
  return repositoryUrl === baseUrl || repositoryUrl.startsWith(`${baseUrl}/`);
}

/** What a failed verification means for the provider the link is routed through. Nothing here guesses beyond the code. */
export function verifyProblem(code: string, providerType: string | null): string {
  const label = providerType ? providerLabel(providerType) : "The provider";
  const operator = "The operator must set the token in Launchpad's environment, pin the exact installation base URL in the credential allowlist, and restart Launchpad.";
  switch (code) {
    case "source_control_not_configured":
      return providerType && isSelfHosted(providerType)
        ? `No usable ${label} configuration was found for this link. ${operator} Registering a connection here does not do any of that.`
        : providerType === null
          ? "No source-control provider is configured for this link. If it is not routed through a connection, GitHub verification must be configured on the server."
          : `${label} verification is not configured on this server.`;
    case "unsupported_repository_host":
      return providerType && isSelfHosted(providerType) ? `This repository's address is not under the installation base URL of its ${label} connection. Link it with the same origin and path as the connection, or choose another connection.` : "This repository's host is not supported by the provider it is routed through.";
    case "repository_unavailable":
      return providerType && isSelfHosted(providerType) ? `${label} could not read this repository with the configured token. Check the account can read it (the read:repository scope) and that the repository path is right.` : "GitHub could not access this repository. Check the app installation and repository selection.";
    case "repository_source_path_unavailable":
      return "The source directory was not found on the repository's default branch.";
    case "repository_commit_unavailable":
      return "That commit could not be found in the repository.";
    case "source_control_provider_unavailable":
      return providerType && isSelfHosted(providerType) ? `${label} could not be reached, or its certificate was not trusted. For a private certificate authority the operator must add it to the process's trust store and restart Launchpad. Try again shortly otherwise.` : `${label} could not be reached. Try again shortly.`;
    case "access_denied":
      return "Your account is not allowed to verify repositories for this service.";
    case "not_found":
      return "This link no longer exists. Reload the list.";
    default:
      return "Verification did not complete.";
  }
}
