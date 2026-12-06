// Client-side checks that mirror documented server rules, so a form can say what
// is wrong before it is sent. The server stays the authority: it re-validates
// everything, and a value that passes here can still be refused. Each function
// returns an explanation to show next to the field, or null when the value is acceptable.

export type Check = string | null;

const slugPattern = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/;

/** Service, environment and project slugs: 1 to 63 of a-z, 0-9 and "-", not starting or ending with "-". */
export function checkSlug(value: string, label = "Slug"): Check {
  if (value === "") return `${label} is required.`;
  if (value.length > 63) return `${label} can be at most 63 characters.`;
  if (!slugPattern.test(value)) return `${label} can use lowercase letters, digits and hyphens, and cannot start or end with a hyphen.`;
  return null;
}

/** Suggests a slug from a display name; the person can edit it. */
export function suggestSlug(name: string): string {
  return name
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 63)
    .replace(/-+$/g, "");
}

export function checkRequired(value: string, label: string): Check {
  return value.trim() === "" ? `${label} is required.` : null;
}

/** A machine identity name: 1 to 120 characters, no surrounding whitespace, no control characters. */
export function checkMachineName(value: string): Check {
  if (value === "") return "Name is required.";
  if (value.length > 120) return "Name can be at most 120 characters.";
  if (value.trim() !== value) return "Name cannot start or end with a space.";
  // eslint-disable-next-line no-control-regex
  if (/[\u0000-\u001f\u007f-\u009f]/.test(value)) return "Name cannot contain control characters.";
  return null;
}

const sourcePart = /^[a-z0-9][a-z0-9._-]{0,127}$/;

/** A machine source's system or instance, e.g. "github-actions" and "github.com". */
export function checkSourcePart(value: string, label: string): Check {
  if (value === "") return `${label} is required.`;
  if (!sourcePart.test(value)) return `${label} can use lowercase letters, digits, ".", "_" and "-", must start with a letter or digit, and can be at most 128 characters.`;
  return null;
}

/** An AWS account ID is exactly twelve digits. */
export function checkAccountId(value: string): Check {
  if (value === "") return "Account ID is required.";
  return /^[0-9]{12}$/.test(value) ? null : "Account ID must be exactly 12 digits.";
}

/** Destination locators hold resource names, never ARNs or URLs, and never credentials. */
export function checkResourceName(value: string, label: string): Check {
  if (value === "") return `${label} is required.`;
  if (/\s/.test(value)) return `${label} cannot contain spaces.`;
  if (/^arn:/i.test(value) || value.includes("://")) return `${label} must be a resource name, not an ARN or URL.`;
  return null;
}

/** GitHub App IDs are positive decimal integers that fit a signed 64-bit value. */
export function checkGithubAppId(value: string): Check {
  if (value === "") return "App ID is required.";
  if (!/^[1-9][0-9]*$/.test(value)) return "App ID must be a positive whole number without leading zeros.";
  if (value.length > 19 || (value.length === 19 && value > "9223372036854775807")) return "App ID is too large.";
  return null;
}

const environmentReference = /^env:[A-Z_][A-Z0-9_]{0,127}$/;
const filePathCharacters = /^[A-Za-z0-9_./-]+$/;

/**
 * A credential reference: where the server reads a secret from, never the secret.
 * Accepts `env:NAME` or `file:/absolute/path`, the two forms the server supports.
 */
export function checkCredentialReference(value: string): Check {
  if (value === "") return "A credential reference is required.";
  if (/-----BEGIN|\s/.test(value)) return "This looks like the secret itself or contains spaces. Enter a reference such as env:NAME or file:/path, never the key.";
  if (value.length > 1024) return "A reference can be at most 1024 characters.";
  if (value.startsWith("env:")) return environmentReference.test(value) ? null : "An env: reference needs an uppercase variable name, such as env:GITHUB_APP_KEY.";
  if (value.startsWith("file:")) {
    const path = value.slice("file:".length);
    if (!path.startsWith("/") || path === "/" || path.endsWith("/") || path.includes("//") || path.split("/").some((part) => part === "." || part === "..") || !filePathCharacters.test(path)) {
      return "A file: reference needs a clean absolute path with letters, digits and _ . / - only, such as file:/run/secrets/key.";
    }
    return null;
  }
  return "Use an env: or file: reference. Other kinds are not supported yet.";
}

/** Whole days between 1 and `max`. Credentials can live at most 90 days; the form leaves a margin for clock differences. */
export function checkLifetimeDays(value: string, max = 89): Check {
  if (value === "") return "Enter how many days the credential should be valid.";
  if (!/^[0-9]+$/.test(value)) return "Enter a whole number of days.";
  const days = Number(value);
  if (days < 1 || days > max) return `Enter between 1 and ${max} days.`;
  return null;
}

export function expiryFromDays(days: number, now: Date = new Date()): string {
  return new Date(now.getTime() + days * 24 * 60 * 60 * 1000).toISOString().replace(/\.\d{3}Z$/, "Z");
}
