import { describe, expect, it } from "vitest";
import { cookieHeader, formAction, parseSetCookies } from "../scripts/demo/lib/api.mjs";
import * as plan from "../scripts/demo/lib/plan.mjs";
import { buildExtendedShotSpecs, buildShotSpecs, forbiddenStrings } from "../scripts/demo/lib/shots-spec.mjs";

// The demonstration tooling (web/console/scripts/demo) is only useful, and only safe to publish, if the data it creates
// is complete, repeatable and entirely synthetic. These tests need no running installation.

const NOW = new Date("2026-12-07T12:00:00Z");
const sources = import.meta.glob("../scripts/demo/**/*.{mjs,sh,md}", { query: "?raw", import: "default", eager: true }) as Record<string, string>;

const slugPattern = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/;
const ids = {
  services: Object.fromEntries(plan.services.map((s) => [s.slug, `svc_${s.slug}`])),
  environments: Object.fromEntries(plan.environments.map((e) => [e.slug, `env_${e.slug}`])),
  bindings: Object.fromEntries(plan.onboardedServices().flatMap((s) => s.envs.map((e) => [`${s.slug}/${e}`, { id: `binding_${s.slug}_${e}`, revision: 1 }]))),
};

describe("demonstration data plan", () => {
  it("is internally consistent", () => {
    const envSlugs = new Set(plan.environments.map((e) => e.slug));
    const teamSlugs = new Set(plan.teams.map((t) => t.slug));
    const projectSlugs = new Set(plan.projects.map((p) => p.slug));
    for (const s of plan.services) {
      expect(s.slug).toMatch(slugPattern);
      expect(teamSlugs.has(s.team)).toBe(true);
      expect(projectSlugs.has(s.project)).toBe(true);
      for (const e of s.envs) expect(envSlugs.has(e)).toBe(true);
    }
    for (const t of [...plan.teams, ...plan.projects, ...plan.environments]) expect(t.slug).toMatch(slugPattern);
    expect(new Set(plan.services.map((s) => s.slug)).size).toBe(plan.services.length);
    for (const o of plan.observations) {
      const s = plan.services.find((x) => x.slug === o.service)!;
      expect(s, o.service).toBeDefined();
      expect(s.envs).toContain(o.env);
      expect(s.onboarded).not.toBe(false); // an un-onboarded service must stay un-onboarded
    }
  });

  it("covers the cases a demonstration needs", () => {
    expect(new Set(plan.observations.map((o) => o.outcome))).toEqual(new Set(plan.OUTCOMES));
    expect(plan.observations.filter((o) => o.registered === false)).toHaveLength(1); // one unmatched release
    expect(new Set(plan.services.map((s) => s.kind))).toEqual(new Set(["kubernetes", "s3"]));
    expect(new Set(plan.onboardedServices().map((s) => s.ci))).toEqual(new Set(["woodpecker", "github-actions"]));
    expect(plan.teams.length).toBeGreaterThan(1);
    expect(plan.projects.length).toBeGreaterThan(1);
    expect(new Set(Object.values(plan.clusters)).size).toBeGreaterThan(1); // more than one Kubernetes cluster
    expect(plan.services.some((s) => s.onboarded === false)).toBe(true);
    expect(plan.users.map((u) => u.role).sort()).toEqual(["admin", "member", "member"]);
    // A developer and a viewer of the same team, so capability differences can be seen with the same data.
    expect(plan.users.filter((u) => u.role === "member").map((u) => (u as { teamRole: string }).teamRole).sort()).toEqual(["developer", "viewer"]);
  });

  it("builds well-formed releases and destinations", () => {
    for (const s of plan.services) {
      for (const n of [1, 2]) {
        const r = plan.releaseFor(s, n);
        expect(r.source_commit).toMatch(/^[0-9a-f]{40}$/);
        expect(r.artifacts[0]!.digest).toMatch(/^sha256:[0-9a-f]{64}$/);
        expect(r.artifacts[0]!.type).toBe(s.kind === "s3" ? "static-bundle" : "oci-image");
        expect(plan.releaseFor(s, n)).toEqual(r); // deterministic
      }
      for (const e of s.envs) {
        const d = plan.destinationFor(s, e);
        if (d.type === "kubernetes") expect(d.locator.cluster_id).toBe(plan.clusters[e as keyof typeof plan.clusters]);
        else expect(d.locator.account_id).toBe(plan.ACCOUNT_ID);
      }
    }
  });

  it("builds observation requests the API will accept", () => {
    plan.observations.forEach((obs, index) => {
      const req = plan.observationRequest(obs, index, ids, NOW);
      expect(req.schema).toBe(1);
      expect(req.run.id).toMatch(/^[0-9a-f]{64}$/);
      expect(req.events[0]!.kind).toBe("started");
      expect(req.events[0]!.data).toEqual({});
      const finish = req.events[1];
      if (obs.outcome === "in_progress") expect(finish).toBeUndefined();
      else {
        expect(finish!.kind).toBe("finished");
        expect(Date.parse(finish!.occurred_at)).toBeGreaterThan(Date.parse(req.events[0]!.occurred_at));
      }
      if (obs.outcome === "failed" || obs.outcome === "rolled_back") expect((finish!.data as { failure?: unknown }).failure).toEqual({ code: "health" });
      if (obs.outcome === "rolled_back") expect((finish!.data as { rollback?: unknown }).rollback).toEqual({ attempted: true, verified: true });
      expect(req.destination).toEqual(plan.destinationFor(plan.services.find((s) => s.slug === obs.service)!, obs.env));
      expect(req.source).toEqual(plan.sourceFor(plan.services.find((s) => s.slug === obs.service)!));
      // never in the future, and always inside the late-report window
      for (const e of req.events) {
        const age = (NOW.getTime() - Date.parse(e.occurred_at)) / 60_000;
        expect(age).toBeGreaterThanOrEqual(0);
        expect(age).toBeLessThanOrEqual(plan.MAX_REPORT_AGE_MINUTES);
      }
      expect(plan.observationRequest(obs, index, ids, NOW)).toEqual(req); // repeatable
    });
  });

  it("reports a disputed run as two finishing events that disagree", () => {
    const index = plan.observations.findIndex((o) => o.outcome === "disputed");
    expect(index).toBeGreaterThanOrEqual(0);
    const req = plan.observationRequest(plan.observations[index]!, index, ids, NOW);
    const finishes = req.events.filter((e) => e.kind === "finished");
    expect(finishes).toHaveLength(2);
    expect(new Set(finishes.map((e) => e.event_id)).size).toBe(2);
    expect(finishes.map((e) => (e.data as { result: string }).result)).toEqual(["succeeded", "failed"]);
  });

  it("gives every run its own identity", () => {
    // A run is its ID and its attempt: a retry of the same pipeline run is a different observation.
    const runs = plan.observations.map((o) => `${plan.runIdFor(plan.services.find((s) => s.slug === o.service)!, o.run)}:${(o as { attempt?: number }).attempt ?? 1}`);
    expect(new Set(runs).size).toBe(runs.length);
  });

  it("includes pipeline links for both CI systems, runs without a reference, and a run tried more than once", () => {
    const obs = plan.observations as unknown as { service: string; run: number; reference?: boolean; attempt?: number }[];
    const requests = obs.map((o, i) => ({ o, request: plan.observationRequest(o as never, i, { services: Object.fromEntries(plan.services.map((s) => [s.slug, `svc_${s.slug}`])), environments: { dev: "e1", staging: "e2", production: "e3" }, bindings: Object.fromEntries(plan.onboardedServices().flatMap((s) => s.envs.map((e) => [`${s.slug}/${e}`, { id: `b_${s.slug}_${e}`, revision: 1 }]))) } as never, new Date("2026-12-08T10:00:00Z")) }));
    const withRef = requests.filter((r) => (r.request.run as { reference?: unknown }).reference);
    const hosts = new Set(withRef.map((r) => new URL((r.request.run as { reference: { url: string } }).reference.url).hostname));
    expect([...hosts].sort()).toEqual(["ci.example.test", "github.com"]);
    expect(requests.some((r) => !(r.request.run as { reference?: unknown }).reference)).toBe(true);
    expect(obs.some((o) => (o.attempt ?? 1) > 1)).toBe(true);
    // Every link is on the host its reporting system was registered with, which is what the server requires.
    for (const r of withRef) {
      const service = plan.services.find((s) => s.slug === r.o.service)!;
      expect(new URL((r.request.run as { reference: { url: string } }).reference.url).hostname).toBe(plan.sourceFor(service).instance);
    }
  });

  it("keeps credential lifetimes inside the platform's 90 day limit", () => {
    for (const s of plan.onboardedServices()) expect((s as { credentialDays: number }).credentialDays).toBeLessThanOrEqual(90);
    expect(plan.onboardedServices().some((s) => (s as { credentialDays: number }).credentialDays < 14)).toBe(true); // one about to expire
  });
});

describe("source-control demonstration data", () => {
  const connections = plan.providerConnections as unknown as { key: string; type: string; configuration: Record<string, string>; references: Record<string, string> }[];
  const links = plan.repositoryLinks as unknown as { service: string; url: string; via: string | null }[];

  it("has a GitHub, a Forgejo and a Gitea connection, with reserved hosts and env: references only", () => {
    expect(connections.map((c) => c.type).sort()).toEqual(["forgejo", "gitea", "github"]);
    for (const c of connections) {
      for (const ref of Object.values(c.references)) expect(ref).toMatch(/^env:[A-Z][A-Z0-9_]*$/);
      if (c.type !== "github") expect(c.configuration.base_url).toMatch(/^https:\/\/[a-z0-9.-]+\.example\.test(:\d+)?(\/[a-z0-9-]+)*$/);
    }
    expect(JSON.stringify(connections)).not.toMatch(/ghp_|gta_|-----BEGIN|token\s*[:=]\s*[A-Za-z0-9]{16}/);
  });

  it("routes links through connections whose base URL they sit under, and leaves one on the original GitHub routing", () => {
    for (const l of links.filter((x) => x.via)) {
      const c = connections.find((x) => x.key === l.via)!;
      expect(l.url === c.configuration.base_url || l.url.startsWith(`${c.configuration.base_url}/`), l.url).toBe(true);
    }
    expect(links.some((l) => l.via === null)).toBe(true);
    expect(links.every((l) => plan.services.some((s) => s.slug === l.service))).toBe(true);
  });
});

describe("reporting diagnostic scenarios", () => {
  const scenarios = plan.diagnosticScenarios as unknown as { key: string; name: string; service: string; env: string; ci: string; steps: Record<string, unknown>[]; expect: string[] }[];

  it("covers missing, late, revoked, split, other-identity and disabled configurations, plus a complete one", () => {
    const issues = new Set(scenarios.flatMap((x) => x.expect));
    for (const code of ["release_grant_missing", "release_scope_not_covered", "no_active_credentials", "observation_grant_revoked", "combined_credential_missing", "identity_disabled"]) expect(issues.has(code), code).toBe(true);
    expect(scenarios.some((x) => x.expect.length === 0)).toBe(true);
    expect(new Set(scenarios.map((x) => x.key)).size).toBe(scenarios.length);
    expect(new Set(scenarios.map((x) => x.name)).size).toBe(scenarios.length);
  });

  it("only refers to services, environments and CI systems the plan has, and an environment the service has", () => {
    for (const x of scenarios) {
      const service = plan.services.find((s) => s.slug === x.service);
      expect(service, x.key).toBeDefined();
      expect(service!.envs, x.key).toContain(x.env);
      expect(Object.keys(plan.CI_HOSTS), x.key).toContain(x.ci);
    }
  });

  it("builds each identity in an order the API accepts: grants before the credentials and revocations that use them", () => {
    for (const x of scenarios) {
      const have = new Set<string>();
      let credentials = 0;
      for (const step of x.steps) {
        if (typeof step.grant === "string") have.add(step.grant);
        if (Array.isArray(step.credential)) {
          for (const name of step.credential as string[]) expect(have.has(name), `${x.key}: credential before its ${name} grant`).toBe(true);
          credentials += 1;
        }
        if (typeof step.revokeCredential === "number") expect(step.revokeCredential, x.key).toBeLessThan(credentials);
        if (typeof step.revokeGrant === "string") expect(have.has(step.revokeGrant), `${x.key}: revoking a grant that was not made`).toBe(true);
      }
    }
  });

  it("never asks for an expired credential, which the API cannot create", () => {
    expect(JSON.stringify(scenarios)).not.toMatch(/expired|expires_at/);
  });

  it("leaves the un-onboarded service alone, so the first-time onboarding can still be walked by hand", () => {
    expect(scenarios.some((x) => x.service === "notifications-service")).toBe(false);
  });
});

describe("demonstration data is synthetic", () => {
  const allText = Object.entries(sources).filter(([name]) => !name.endsWith("README.md") || true);

  it("uses only reserved or documentation identifiers", () => {
    expect(allText.length).toBeGreaterThan(5);
    for (const [name, text] of allText) {
      for (const m of text.matchAll(/\b\d{12}\b/g)) if (!/^0+$/.test(m[0])) expect(m[0], `${name}: 12-digit number`).toBe(plan.ACCOUNT_ID);
      for (const m of text.matchAll(/\b(\d{1,3}\.){3}\d{1,3}\b/g)) expect(m[0], `${name}: IP address`).toBe("127.0.0.1");
      for (const m of text.matchAll(/[\w.+-]+@([\w-]+\.[\w.-]+)/g)) expect(m[1], `${name}: e-mail domain`).toBe("example.test");
      for (const m of text.matchAll(/https?:\/\/([a-z0-9.-]+)/gi)) {
        expect(["127.0.0.1", "localhost", "example.test", "github.com", "docs.aws.amazon.com", "quay.io"].some((h) => m[1] === h || m[1]!.endsWith(`.${h}`)), `${name}: host ${m[1]}`).toBe(true);
      }
      expect(text, name).not.toMatch(/AKIA[0-9A-Z]{16}|-----BEGIN [A-Z ]*PRIVATE KEY|ghp_[A-Za-z0-9]{20,}/);
      expect(text, name).not.toMatch(/kkjorsvik|stenvik|\.k8s\./i);
    }
  });

  it("names only reserved example domains for CI and registry hosts", () => {
    expect(plan.CI_HOSTS.woodpecker.endsWith(".example.test")).toBe(true);
    expect(plan.REGISTRY.endsWith(".example.test")).toBe(true);
    for (const u of plan.users) expect(u.email.endsWith("@example.test")).toBe(true);
  });
});

describe("demo.sh safety", () => {
  const script = sources["../scripts/demo/demo.sh"]!;

  it("scrubs real Launchpad settings but keeps its own LAUNCHPAD_DEMO_* settings", () => {
    const keep = script.indexOf("LAUNCHPAD_DEMO_*) ;;");
    const scrub = script.indexOf("LAUNCHPAD_*|WORKOS_*|KC_INTEROP_*) unset");
    expect(keep).toBeGreaterThan(-1);
    expect(scrub).toBeGreaterThan(keep); // the exemption must come first, or selftest would not be isolated
  });

  it("only ever talks to loopback and its own compose project", () => {
    expect(script).toContain("set -euo pipefail");
    const code = script.split("\n").filter((line) => !line.trimStart().startsWith("#")).join("\n"); // comments may name the files it avoids
    expect(code).not.toMatch(/production\.env|local\.env/);
    expect(script).toContain('docker compose -p "$project"');
  });
});

describe("screenshot specs", () => {
  const shotIds = {
    services: ids.services,
    environments: ids.environments,
    teams: Object.fromEntries(plan.teams.map((t) => [t.slug, `team_${t.slug}`])),
    scenarios: Object.fromEntries(plan.diagnosticScenarios.map((x) => [x.key, `machine_${x.key}`])),
    machines: Object.fromEntries(plan.onboardedServices().map((s) => [s.slug, `machine_${s.slug}`])),
    retriedObservation: "obs_retried",
    firstAttemptObservation: "obs_first",
    historicalObservation: "obs_historical",
    githubObservation: "obs_github",
    rolledBackObservation: "obs_rolled",
    failedObservation: "obs_failed",
    disputedObservation: "obs_disputed",
  };

  it("produces the README gallery with stable names at one viewport", () => {
    const specs = buildShotSpecs(shotIds);
    expect(specs.map((s) => s.name)).toEqual([
      "console-overview", "console-overview-dark", "console-services", "console-services-filtered", "console-service-detail", "console-deployments",
      "console-deployment-detail", "console-deployment-timeline", "console-destinations", "console-onboarding-complete", "console-deployment-detail-dark",
      "console-deployment-disputed", "console-machine-diagnostics", "console-diagnostics-scope", "console-repositories", "console-providers", "console-provider-forgejo", "console-deployment-pipeline", "console-mobile-pipelines", "console-sidebar-collapsed", "console-mobile-navigation", "console-mobile-overview", "console-mobile-deployments",
    ]);
    // One desktop viewport for the gallery, and one phone viewport for the phone images.
    expect(new Set(specs.filter((s) => !s.mobile).map((s) => `${s.w}x${s.h}`))).toEqual(new Set(["1280x800"]));
    expect(new Set(specs.filter((s) => s.mobile).map((s) => `${s.w}x${s.h}`))).toEqual(new Set(["390x844"]));
    expect(specs.filter((s) => s.scheme === "dark").map((s) => s.name)).toEqual(["console-overview-dark", "console-deployment-detail-dark"]);
    expect(specs.find((s) => s.name === "console-services-filtered")!.hash).toContain("team=team_storefront");
    expect(specs.find((s) => s.name === "console-deployment-timeline")!.js).toContain("Event timeline");
  });

  it("produces extra review pages, including a narrow viewport and a member session", () => {
    const specs = buildExtendedShotSpecs(shotIds);
    expect(specs.some((s) => s.as === "member")).toBe(true);
    expect(specs.some((s) => s.as === "viewer")).toBe(true);
    const narrow = specs.find((s) => s.name === "extra-narrow-deployments")!;
    expect(narrow.w).toBe(390);
    expect(narrow.mobile).toBe(true);
  });

  it("lists generated secrets so a page that shows one is refused", () => {
    const state = { passwords: { avery: "p4ssw0rd-avery" }, env: { LAUNCHPAD_SESSION_SECRET: "s".repeat(32), KC_INTEROP_ADMIN_PASSWORD: "short" } };
    const secrets = { "checkout-api": "lpm_secret_value_123" };
    const list = forbiddenStrings(state, secrets);
    expect(list).toContain("p4ssw0rd-avery");
    expect(list).toContain("lpm_secret_value_123");
    expect(list).toContain("s".repeat(32));
    expect(list).not.toContain("short"); // too short to match safely
  });
});

describe("HTTP helpers", () => {
  it("parses Set-Cookie values and rebuilds a Cookie header", () => {
    const jar = parseSetCookies(["launchpad_session=abc.def; Path=/; HttpOnly; SameSite=Lax", "launchpad_csrf=xyz; Path=/; SameSite=Strict", "bad"]);
    expect(jar).toEqual({ launchpad_session: "abc.def", launchpad_csrf: "xyz" });
    expect(cookieHeader(jar)).toBe("launchpad_session=abc.def; launchpad_csrf=xyz");
  });

  it("finds the login form action and decodes escaped ampersands", () => {
    const html = '<html><form id="kc-form-login" onsubmit="x" method="post" action="http://127.0.0.1:1/realms/x/login-actions/authenticate?session_code=a&amp;execution=b">';
    expect(formAction(html)).toBe("http://127.0.0.1:1/realms/x/login-actions/authenticate?session_code=a&execution=b");
    expect(() => formAction("<html>no form</html>")).toThrow(/no login form/);
  });
});
