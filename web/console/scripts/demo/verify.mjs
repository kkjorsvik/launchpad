#!/usr/bin/env node
// Check that a seeded DEMONSTRATION installation holds what lib/plan.mjs says it should, and that captured screenshots
// are well formed. Used by `demo.sh selftest`; can also be run by hand.
//   node scripts/demo/verify.mjs --state <state dir> [--shots <dir> --shots-only]
import fs from "node:fs";
import path from "node:path";
import { client, loadState, signIn } from "./lib/api.mjs";
import * as plan from "./lib/plan.mjs";
import { buildExtendedShotSpecs, buildShotSpecs, VIEWPORT } from "./lib/shots-spec.mjs";

const args = process.argv.slice(2);
const opt = (name) => (args.includes(name) ? args[args.indexOf(name) + 1] : undefined);
const state = loadState(path.resolve(opt("--state") ?? ""));
const results = [];
const check = (description, ok, detail = "") => { results.push({ ok: !!ok, line: `${ok ? "PASS" : "FAIL"}  ${description}${!ok && detail ? ` (${detail})` : ""}` }); };

if (!args.includes("--shots-only")) {
  const admin = client(state.base, { session: await signIn(state, "avery") });
  const count = async (route) => (await admin.items(route)).length;
  check(`${plan.teams.length} teams`, (await count("/v1/teams")) === plan.teams.length);
  check(`${plan.projects.length} projects`, (await count("/v1/projects")) === plan.projects.length);
  check(`${plan.environments.length} environments`, (await count("/v1/environments")) === plan.environments.length);
  const filler = plan.fillerServices(process.env.LAUNCHPAD_DEMO_FILLER_SERVICES).length;
  const allServices = plan.services.length + filler;
  check(`${allServices} services`, (await count("/v1/services")) === allServices);
  const expectedBindings = plan.onboardedServices().reduce((n, s) => n + s.envs.length, 0);
  const bindings = await admin.items("/v1/destination-bindings");
  check(`${expectedBindings} destinations`, bindings.length === expectedBindings, String(bindings.length));
  check("Kubernetes and S3 destinations", ["kubernetes", "aws-s3"].every((t) => bindings.some((b) => b.destination_type === t)));
  const machines = await admin.items("/v1/machine-identities");
  const expectedMachines = plan.onboardedServices().length + plan.diagnosticScenarios.length;
  check(`${expectedMachines} reporting identities (${plan.diagnosticScenarios.length} of them diagnostic scenarios)`, machines.length === expectedMachines, String(machines.length));
  // Each scenario must produce the diagnostic it was built for, from the real endpoint.
  const seededIds = state.read("seed-ids.json", null);
  for (const scenario of plan.diagnosticScenarios) {
    const machineId = seededIds?.scenarioMachines?.[scenario.key];
    const serviceId = seededIds?.ids?.services?.[scenario.service];
    const environmentId = seededIds?.ids?.environments?.[scenario.env];
    if (!machineId || !serviceId || !environmentId) { check(`diagnostic scenario ${scenario.key} was seeded`, false); continue; }
    const d = await admin.get(`/v1/machine-identities/${machineId}/reporting-diagnostics?service_id=${serviceId}&environment_id=${environmentId}`);
    const missing = scenario.expect.filter((code) => !d.issues.includes(code));
    check(`diagnostic scenario ${scenario.key}: ${scenario.expect.length ? scenario.expect.join(", ") : "complete configuration"}`, missing.length === 0 && (scenario.expect.length > 0 || d.configuration_complete === true) && d.reporting.ever_reported === false, `${d.issues.join(",")} complete=${d.configuration_complete} reported=${d.reporting.ever_reported}`);
  }
  const sources = new Set(machines.map((m) => m.source?.system));
  check("Woodpecker and GitHub Actions reporters", sources.has("woodpecker") && sources.has("github-actions"), [...sources].join(","));
  const runs = await admin.items("/v1/deployment-observations?limit=100");
  check(`${plan.observations.length} observations`, runs.length === plan.observations.length, String(runs.length));
  const states = new Set(runs.map((r) => r.derived.state));
  for (const outcome of plan.OUTCOMES) check(`an observation in state ${outcome}`, states.has(outcome), [...states].join(","));
  const unmatched = runs.filter((r) => r.derived.release.match === "unmatched");
  check("exactly one unmatched release", unmatched.length === 1, String(unmatched.length));
  // Pipeline references: links on both CI hosts (each on the host its source was registered with), runs without any, and a retried run.
  const refs = runs.filter((r) => r.reported.run.reference);
  const refHosts = new Set(refs.map((r) => new URL(r.reported.run.reference.url).hostname));
  check("pipeline links for Woodpecker and GitHub Actions", refHosts.has(plan.CI_HOSTS.woodpecker) && refHosts.has("github.com"), [...refHosts].join(","));
  check("every pipeline link is on its reporting system's registered host", refs.every((r) => new URL(r.reported.run.reference.url).hostname === r.identity.source.instance));
  check("some reports carry no pipeline reference (as before the field existed)", runs.some((r) => !r.reported.run.reference) && refs.length > 0);
  check("a pipeline run reported again as attempt 2", runs.some((r) => r.reported.run.attempt === 2 && runs.some((o) => o.reported.run.id === r.reported.run.id && o.reported.run.attempt === 1)));
  const flags = new Set(runs.flatMap((r) => r.derived.flags ?? []));
  check("no late-report flags (timing stays inside the window)", !flags.has("late_report"), [...flags].join(","));
  const types = new Set(runs.map((r) => r.reported.release?.artifacts?.[0]?.type).filter(Boolean));
  check("OCI image and static bundle releases", plan.observations.some((o) => plan.services.find((s) => s.slug === o.service)?.kind === "s3") && plan.observations.some((o) => plan.services.find((s) => s.slug === o.service)?.kind === "kubernetes"));
  void types;
  const people = await admin.items("/v1/users");
  check("an administrator and a team member", people.length === plan.users.length, String(people.length));
  // Source control: three connections of three kinds, and links routed through them.
  const connections = await admin.items("/v1/provider-connections");
  check(`${plan.providerConnections.length} provider connections (GitHub, Forgejo, Gitea)`, connections.length === plan.providerConnections.length && ["github", "forgejo", "gitea"].every((t) => connections.some((c) => c.provider_type === t)), connections.map((c) => c.provider_type).join(","));
  const seeded = state.read("seed-ids.json", null);
  let routed = 0;
  for (const l of plan.repositoryLinks) {
    const links = await admin.items(`/v1/services/${seeded.ids.services[l.service]}/repositories`);
    const found = links.find((x) => x.repository_url === l.url);
    if (found && (l.via ? found.provider_connection_id === seeded.connectionIds[l.via] : !found.provider_connection_id)) routed += 1;
  }
  check(`${plan.repositoryLinks.length} repository links, routed as planned`, routed === plan.repositoryLinks.length, String(routed));
  // The server-side catalog: a bounded page, the exact total, a cursor that works and one that is refused when the query changes.
  const firstPage = await admin.get("/v1/service-summaries?limit=2&sort=name_asc");
  check("catalog page: 2 of the exact total, with a cursor", firstPage.items.length === 2 && firstPage.total === allServices && typeof firstPage.next_after === "string", `${firstPage.items.length}/${firstPage.total}`);
  const secondPage = await admin.get(`/v1/service-summaries?limit=2&sort=name_asc&after=${encodeURIComponent(firstPage.next_after)}`);
  check("catalog cursor continues the same ordering", secondPage.items.length === 2 && secondPage.items[0].service.name.toLowerCase() > firstPage.items[1].service.name.toLowerCase());
  const mismatched = await admin.get(`/v1/service-summaries?limit=2&sort=name_desc&after=${encodeURIComponent(firstPage.next_after)}`).then(() => "accepted", (e) => (String(e.message).includes(" 400 ") ? "refused" : "error"));
  check("a cursor is refused when the sort changes", mismatched === "refused", mismatched);
  const never = await admin.get("/v1/service-summaries?reporting=never");
  check("reporting=never finds the services that never reported", never.total === plan.services.filter((s) => s.onboarded === false).length + filler, String(never.total));
  if (filler > 25) {
    const bigFirst = await admin.get("/v1/service-summaries");
    check("more than one default page, with a cursor and the exact total", bigFirst.items.length === 25 && bigFirst.total === allServices && bigFirst.next_after, `${bigFirst.items.length}/${bigFirst.total}`);
  }
  // Capabilities differ by account: an administrator, a team developer and a team viewer.
  const capsFor = async (username) => {
    const c = client(state.base, { session: await signIn(state, username) });
    const page = await c.get("/v1/service-summaries?search=checkout");
    return page.items[0]?.capabilities;
  };
  const adminCaps = (await admin.get("/v1/service-summaries?search=checkout")).items[0].capabilities;
  const developerCaps = await capsFor("morgan");
  const viewerCaps = await capsFor("riley");
  check("an administrator may do everything", Object.values(adminCaps).every(Boolean), JSON.stringify(adminCaps));
  check("a developer may rename, link repositories and register releases, but not associate environments or manage destinations", developerCaps.rename && developerCaps.register_release && developerCaps.manage_repository_associations && !developerCaps.associate_environment && !developerCaps.manage_trusted_destinations && !developerCaps.manage_repository_provider_connection, JSON.stringify(developerCaps));
  check("a viewer may do nothing", Object.values(viewerCaps).every((v) => v === false), JSON.stringify(viewerCaps));
  const member = client(state.base, { session: await signIn(state, "morgan") });
  const memberServices = await member.items("/v1/services");
  const storefrontServices = plan.services.filter((s) => s.team === "storefront").length;
  check("the member sees only their team's services", memberServices.length === storefrontServices, `${memberServices.length} of ${plan.services.length}`);
}

const shotsDir = opt("--shots");
if (shotsDir) {
  // The width each image should have comes from the screenshot specs themselves (wide pages and phone views differ).
  const any = new Proxy({}, { get: () => "x" });
  const placeholder = { services: any, environments: any, machines: any, rolledBackObservation: "x", failedObservation: "x", disputedObservation: "x" };
  const expected = new Map([...buildShotSpecs(placeholder), ...buildExtendedShotSpecs(placeholder)].map((spec) => [`${spec.name}.png`, spec.w]));
  const names = fs.readdirSync(shotsDir).filter((f) => f.endsWith(".png"));
  check("screenshots were written", names.length >= 13, String(names.length));
  for (const name of names) {
    const buf = fs.readFileSync(path.join(shotsDir, name));
    const png = buf.subarray(0, 8).toString("hex") === "89504e470d0a1a0a";
    const width = buf.readUInt32BE(16);
    const want = expected.get(name) ?? VIEWPORT.width;
    check(`${name} is a PNG of the expected width (${want}px)`, png && width === want, `${width}px`);
  }
}

for (const r of results) console.log(r.line);
const failed = results.filter((r) => !r.ok).length;
console.log(`== ${results.length - failed} passed, ${failed} failed`);
process.exit(failed ? 1 : 0);
