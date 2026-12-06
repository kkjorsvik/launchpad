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

// ---- destination locators --------------------------------------------------------
// These mirror platform/destinations/validate.go. They are syntactic checks only:
// passing them says nothing about whether the account, cluster or bucket exists.

const region = /^[a-z]{2}(?:-[a-z0-9]+){1,3}-[0-9]{1,2}$/;
const resourceName = /^[A-Za-z0-9_-]{1,255}$/;
const dnsLabel = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/;
const prefixSegment = /^[A-Za-z0-9_.-]+$/;
const ipv4Shape = /^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$/;

export const workloadKinds = ["deployment", "statefulset", "daemonset", "cronjob"] as const;

export function checkRegion(value: string): Check {
  if (value === "") return "Region is required.";
  return region.test(value) ? null : "Region looks like us-east-1 or eu-west-2.";
}

/** An ECS cluster or service name: 1 to 255 ASCII letters, digits, underscores and hyphens. */
export function checkEcsName(value: string, label: string): Check {
  if (value === "") return `${label} is required.`;
  if (/^arn:/i.test(value) || value.includes("://")) return `${label} must be a name, not an ARN or URL.`;
  return resourceName.test(value) ? null : `${label} can use 1 to 255 letters, digits, underscores and hyphens.`;
}

function validDnsName(value: string, max: number): boolean {
  return value.length > 0 && value.length <= max && value.split(".").every((label) => dnsLabel.test(label));
}

/** A Kubernetes cluster ID: an operator-assigned, lowercase DNS-subdomain name. It is never resolved as a host. */
export function checkClusterId(value: string): Check {
  if (value === "") return "Cluster ID is required.";
  if (ipv4Shape.test(value)) return "Cluster ID cannot look like an IP address.";
  return validDnsName(value, 253) ? null : "Cluster ID uses lowercase letters, digits, hyphens and dots, up to 253 characters, with labels of at most 63.";
}

export function checkNamespace(value: string): Check {
  if (value === "") return "Namespace is required.";
  return dnsLabel.test(value) ? null : "Namespace is a lowercase DNS label: letters, digits and hyphens, up to 63 characters.";
}

export function checkWorkloadName(value: string): Check {
  if (value === "") return "Workload name is required.";
  return validDnsName(value, 253) ? null : "Workload name uses lowercase letters, digits, hyphens and dots, up to 253 characters.";
}

export function checkWorkloadKind(value: string): Check {
  return (workloadKinds as readonly string[]).includes(value) ? null : "Choose a workload kind.";
}

/** An ordinary DNS-compatible bucket name, excluding the special alias families the server rejects. */
export function checkBucket(value: string): Check {
  if (value === "") return "Bucket is required.";
  if (value.length < 3) return "Bucket names have at least 3 characters.";
  if (ipv4Shape.test(value)) return "Bucket cannot look like an IP address.";
  if (!validDnsName(value, 63)) return "Bucket uses lowercase letters, digits, hyphens and dots, up to 63 characters.";
  if (["xn--", "sthree-", "amzn-s3-demo-"].some((prefix) => value.startsWith(prefix)) || ["-s3alias", "--ol-s3", ".mrap", "--x-s3", "--table-s3"].some((suffix) => value.endsWith(suffix))) return "That bucket name is in a reserved family.";
  return null;
}

/** A website prefix is a directory path. Empty means the bucket root, which is a broader target. */
export function checkS3Prefix(value: string): Check {
  if (value === "") return null;
  if (new TextEncoder().encode(value).length > 1022) return "Prefix can be at most 1022 bytes.";
  const bad = value.split("/").some((segment) => segment === "." || segment === ".." || !prefixSegment.test(segment));
  return bad ? "Prefix is slash-separated names of letters, digits, _ . and -, with no leading or trailing slash and no . or .. parts." : null;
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
