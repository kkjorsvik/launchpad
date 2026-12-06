import { describe, expect, it } from "vitest";
import {
  checkAccountId,
  checkCredentialReference,
  checkGithubAppId,
  checkLifetimeDays,
  checkMachineName,
  checkRequired,
  checkResourceName,
  checkSlug,
  checkSourcePart,
  expiryFromDays,
  suggestSlug,
} from "../src/lib/validation";

describe("slug rules mirror the server's", () => {
  it("accepts lowercase letters, digits and inner hyphens", () => {
    for (const ok of ["a", "9", "checkout", "checkout-api", "a1-b2", "x".repeat(63)]) expect(checkSlug(ok), ok).toBeNull();
  });
  it("rejects what the server rejects, with a reason", () => {
    for (const bad of ["", "Checkout", "-a", "a-", "a_b", "a b", "x".repeat(64), "é"]) expect(checkSlug(bad), bad).not.toBeNull();
    expect(checkSlug("")).toContain("required");
    expect(checkSlug("a-")).toContain("hyphen");
  });
  it("suggests a valid slug from a name", () => {
    expect(suggestSlug("Checkout API")).toBe("checkout-api");
    expect(suggestSlug("  --Web  storefront!! ")).toBe("web-storefront");
    expect(suggestSlug("Ünïcode ✓ name")).toBe("n-code-name");
    expect(suggestSlug("x".repeat(80))).toHaveLength(63);
    for (const name of ["Checkout API", "a", "9 lives", "Web—app", "x".repeat(70) + "-"]) {
      const slug = suggestSlug(name);
      if (slug) expect(checkSlug(slug), name).toBeNull();
    }
    expect(suggestSlug("!!!")).toBe("");
  });
});

describe("other field checks", () => {
  it("requires text", () => {
    expect(checkRequired("  ", "Name")).toBe("Name is required.");
    expect(checkRequired("x", "Name")).toBeNull();
  });
  it("machine names: 1 to 120 characters, no edge spaces, no control characters", () => {
    expect(checkMachineName("GitHub Actions")).toBeNull();
    expect(checkMachineName("")).toContain("required");
    expect(checkMachineName(" x")).toContain("space");
    expect(checkMachineName("x ")).toContain("space");
    expect(checkMachineName("a\u0007b")).toContain("control");
    expect(checkMachineName("x".repeat(120))).toBeNull();
    expect(checkMachineName("x".repeat(121))).toContain("120");
  });
  it("source parts", () => {
    for (const ok of ["github-actions", "github.com", "gitlab_ci", "a"]) expect(checkSourcePart(ok, "System"), ok).toBeNull();
    for (const bad of ["", "GitHub", "-x", ".x", "a b", "x".repeat(129)]) expect(checkSourcePart(bad, "System"), bad).not.toBeNull();
  });
  it("AWS account IDs are exactly 12 digits", () => {
    expect(checkAccountId("123456789012")).toBeNull();
    for (const bad of ["", "12345678901", "1234567890123", "12345678901a", "arn:aws:iam::123456789012:root"]) expect(checkAccountId(bad), bad).not.toBeNull();
  });
  it("resource names are names, not ARNs, URLs or text with spaces", () => {
    expect(checkResourceName("prod-cluster_1", "Cluster")).toBeNull();
    expect(checkResourceName("", "Cluster")).toContain("required");
    expect(checkResourceName("a b", "Cluster")).toContain("spaces");
    expect(checkResourceName("arn:aws:ecs:us-east-1:123456789012:cluster/x", "Cluster")).toContain("not an ARN");
    expect(checkResourceName("https://example.com", "Cluster")).toContain("not an ARN or URL");
  });
  it("GitHub App IDs are positive 64-bit decimals", () => {
    expect(checkGithubAppId("12345")).toBeNull();
    expect(checkGithubAppId("9223372036854775807")).toBeNull();
    for (const bad of ["", "0", "012", "-1", "1.5", "abc", "9223372036854775808", "99999999999999999999"]) expect(checkGithubAppId(bad), bad).not.toBeNull();
  });
  it("lifetimes are whole days within the margin the form leaves", () => {
    expect(checkLifetimeDays("30")).toBeNull();
    expect(checkLifetimeDays("89")).toBeNull();
    for (const bad of ["", "0", "90", "1.5", "-3", "ten"]) expect(checkLifetimeDays(bad), bad).not.toBeNull();
  });
  it("computes an RFC 3339 expiry without milliseconds", () => {
    expect(expiryFromDays(30, new Date("2026-12-01T10:00:00.123Z"))).toBe("2026-12-31T10:00:00Z");
    expect(expiryFromDays(1, new Date("2026-12-31T23:30:00Z"))).toBe("2027-01-01T23:30:00Z");
  });
});

describe("credential references locate a secret and are never the secret", () => {
  it("accepts env: and clean file: references", () => {
    for (const ok of ["env:GITHUB_APP_KEY", "env:_X1", "file:/run/secrets/github-app.pem", "file:/a/b-c_d.e/f"]) expect(checkCredentialReference(ok), ok).toBeNull();
  });
  it("rejects a pasted key and anything with spaces, before anything is sent", () => {
    const key = "-----BEGIN RSA PRIVATE KEY-----\nMIIE...\n-----END RSA PRIVATE KEY-----";
    expect(checkCredentialReference(key)).toContain("never the key");
    expect(checkCredentialReference("env:A B")).toContain("never the key");
    expect(checkCredentialReference("hunter2 is my password")).toContain("never the key");
  });
  it("rejects malformed and unsupported references", () => {
    for (const bad of ["", "env:lowercase", "env:", "file:relative/path", "file:/", "file:/trailing/", "file:/a//b", "file:/a/../b", "file:/a/./b", "file:/with space", "file:/semi;colon", "vault:secret/x", "aws-sm:x", "plain"]) expect(checkCredentialReference(bad), bad).not.toBeNull();
    expect(checkCredentialReference("file:/" + "a".repeat(1100))).not.toBeNull();
  });
});
