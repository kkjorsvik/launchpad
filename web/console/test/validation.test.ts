import { describe, expect, it } from "vitest";
import {
  checkAccountId,
  checkCredentialReference,
  checkGithubAppId,
  checkLifetimeDays,
  checkMachineName,
  checkRequired,
  checkBucket,
  checkClusterId,
  checkEcsName,
  checkNamespace,
  checkRegion,
  checkS3Prefix,
  checkWorkloadKind,
  checkWorkloadName,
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
  it("regions and ECS names follow the server's patterns", () => {
    for (const ok of ["us-east-1", "eu-west-2", "ap-southeast-2", "us-gov-west-1"]) expect(checkRegion(ok), ok).toBeNull();
    for (const bad of ["", "us-east", "US-EAST-1", "useast1", "us-east-100", "us_east_1"]) expect(checkRegion(bad), bad).not.toBeNull();
    expect(checkEcsName("prod-cluster_1", "Cluster")).toBeNull();
    expect(checkEcsName("x".repeat(255), "Cluster")).toBeNull();
    expect(checkEcsName("x".repeat(256), "Cluster")).not.toBeNull();
    expect(checkEcsName("", "Cluster")).toContain("required");
    expect(checkEcsName("a b", "Cluster")).toContain("letters, digits");
    expect(checkEcsName("arn:aws:ecs:us-east-1:123456789012:cluster/x", "Cluster")).toContain("not an ARN");
    expect(checkEcsName("https://example.com", "Cluster")).toContain("not an ARN or URL");
  });
  it("Kubernetes identities follow the DNS rules, and a cluster ID is never IP-shaped", () => {
    for (const ok of ["homelab-k3s", "prod.eu.example", "a"]) expect(checkClusterId(ok), ok).toBeNull();
    for (const bad of ["", "10.0.0.1", "Upper", "a_b", "-a", "a-", "a..b", `${"a".repeat(64)}`, `${"a.".repeat(130)}a`]) expect(checkClusterId(bad), bad).not.toBeNull();
    expect(checkNamespace("sites")).toBeNull();
    for (const bad of ["", "a.b", "A", "x".repeat(64)]) expect(checkNamespace(bad), bad).not.toBeNull();
    expect(checkWorkloadName("my-site.v2")).toBeNull();
    for (const bad of ["", "Site", "a b"]) expect(checkWorkloadName(bad), bad).not.toBeNull();
    for (const kind of ["deployment", "statefulset", "daemonset", "cronjob"]) expect(checkWorkloadKind(kind)).toBeNull();
    for (const bad of ["", "Deployment", "job", "pod"]) expect(checkWorkloadKind(bad), bad).not.toBeNull();
  });
  it("S3 buckets and prefixes follow the server's rules", () => {
    for (const ok of ["example-site", "my.bucket.name", "abc"]) expect(checkBucket(ok), ok).toBeNull();
    for (const bad of ["", "ab", "192.168.1.1", "Upper", "xn--bucket", "sthree-x", "amzn-s3-demo-x", "x-s3alias", "x--ol-s3", "x.mrap", "x--x-s3", "x--table-s3", "a".repeat(64)]) expect(checkBucket(bad), bad).not.toBeNull();
    expect(checkS3Prefix("")).toBeNull();
    for (const ok of ["www", "sites/production", "a/b.c/d_e-f"]) expect(checkS3Prefix(ok), ok).toBeNull();
    for (const bad of ["/lead", "trail/", "a//b", "a/./b", "a/../b", "a b", "a?x=1", "s3://x", "é"]) expect(checkS3Prefix(bad), bad).not.toBeNull();
    expect(checkS3Prefix("a".repeat(1022))).toBeNull();
    expect(checkS3Prefix("a".repeat(1023))).not.toBeNull();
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
