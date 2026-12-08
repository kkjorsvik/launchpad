#!/usr/bin/env node
// Fill a running DEMONSTRATION installation with the synthetic data in lib/plan.mjs, through Launchpad's public API.
//
//   node scripts/demo/seed.mjs --state <state dir>
//
// Normally run for you by `scripts/demo/demo.sh seed`. It refuses to run against an installation that already has
// services, so it can never mix demonstration data into something real.
import path from "node:path";
import { client, ensureKeycloakUser, loadState, signIn } from "./lib/api.mjs";
import * as plan from "./lib/plan.mjs";
import { randomBytes } from "node:crypto";

const args = process.argv.slice(2);
const stateDir = args[args.indexOf("--state") + 1];
if (!stateDir || args.indexOf("--state") < 0) {
  console.error("usage: seed.mjs --state <state dir>");
  process.exit(64);
}
const state = loadState(path.resolve(stateDir));
const now = new Date();
const log = (m) => console.log(m);

const adminSession = await signIn(state, "avery");
const admin = client(state.base, { session: adminSession });

// Never seed anything that already holds data.
if ((await admin.items("/v1/services")).length > 0) {
  console.error("seed: this installation already has services. Run `demo.sh reseed` to start from an empty database.");
  process.exit(3);
}

const created = async (route, body) => (await admin.post(route, body)).id;

// ---- catalog -----------------------------------------------------------------------------------------------------
const teamIds = {};
for (const t of plan.teams) teamIds[t.slug] = await created("/v1/teams", t);
const projectIds = {};
for (const p of plan.projects) projectIds[p.slug] = await created("/v1/projects", p);
const environmentIds = {};
for (const e of plan.environments) environmentIds[e.slug] = await created("/v1/environments", { ...e, approval_policy: "not_required" });
const serviceIds = {};
for (const s of plan.services) {
  serviceIds[s.slug] = await created("/v1/services", {
    slug: s.slug, name: s.name, owning_team_id: teamIds[s.team], project_id: projectIds[s.project], environment_ids: s.envs.map((e) => environmentIds[e]),
  });
}
const filler = plan.fillerServices(process.env.LAUNCHPAD_DEMO_FILLER_SERVICES);
for (const f of filler) await created("/v1/services", { slug: f.slug, name: f.name, owning_team_id: teamIds[f.team], environment_ids: f.envs.map((e) => environmentIds[e]) });
log(`catalog: ${plan.teams.length} teams, ${plan.projects.length} projects, ${plan.environments.length} environments, ${plan.services.length} services${filler.length ? ` and ${filler.length} filler services (to page the catalog)` : ""}`);

// ---- source-control provider connections and repository links ---------------------------------------------------------------
const connectionIds = {};
for (const c of plan.providerConnections) {
  connectionIds[c.key] = await created("/v1/provider-connections", { name: c.name, provider_type: c.type, enabled: true, configuration: c.configuration, credential_references: c.references });
}
log(`source control: ${plan.providerConnections.length} provider connections (GitHub, Forgejo, Gitea; their tokens are deliberately not configured)`);

// ---- trusted destinations ------------------------------------------------------------------------------------------
const bindings = {};
for (const s of plan.onboardedServices()) {
  for (const env of s.envs) {
    const dest = plan.destinationFor(s, env);
    const binding = await admin.post("/v1/destination-bindings", {
      service_id: serviceIds[s.slug], environment_id: environmentIds[env], destination_type: dest.type, locator: dest.locator, enabled: true,
    });
    bindings[`${s.slug}/${env}`] = { id: binding.id, revision: binding.revision ?? 1 };
  }
}
log(`destinations: ${Object.keys(bindings).length} registered (Kubernetes and S3)`);

// ---- reporting identities ---------------------------------------------------------------------------------------------
const secrets = {};
const machineIds = {};
for (const s of plan.onboardedServices()) {
  const source = plan.sourceFor(s);
  const machine = await admin.post("/v1/machine-identities", { name: `${s.name} reporter` });
  machineIds[s.slug] = machine.id;
  await admin.put(`/v1/machine-identities/${machine.id}/source`, source);
  const grantIds = [(await admin.post(`/v1/machine-identities/${machine.id}/grants`, { capability: "release.register", service_id: serviceIds[s.slug] })).id];
  for (const env of s.envs) {
    grantIds.push((await admin.post(`/v1/machine-identities/${machine.id}/grants`, {
      capability: "deployment.observation.report", service_id: serviceIds[s.slug], environment_id: environmentIds[env],
    })).id);
  }
  const expires = new Date(now.getTime() + s.credentialDays * 86_400_000).toISOString().replace(/\.\d{3}Z$/, "Z");
  const credential = await admin.post(`/v1/machine-identities/${machine.id}/credentials`, { grant_ids: grantIds, expires_at: expires });
  if (!credential.secret) throw new Error("the credential response carried no one-time secret");
  secrets[s.slug] = credential.secret;
}
log(`reporting identities: ${Object.keys(machineIds).length} (${[...new Set(plan.onboardedServices().map((s) => plan.sourceFor(s).system))].join(" and ")})`);

// ---- reporting diagnostics scenarios: identities left in complete and incomplete states ---------------------------------------
const scenarioMachines = {};
for (const scenario of plan.diagnosticScenarios) {
  const service = plan.services.find((x) => x.slug === scenario.service);
  const machine = await admin.post("/v1/machine-identities", { name: scenario.name });
  scenarioMachines[scenario.key] = machine.id;
  await admin.put(`/v1/machine-identities/${machine.id}/source`, { system: scenario.ci, instance: plan.CI_HOSTS[scenario.ci] });
  const grants = {};
  const credentials = [];
  const expires = new Date(now.getTime() + 30 * 86_400_000).toISOString().replace(/\.\d{3}Z$/, "Z");
  for (const step of scenario.steps) {
    if (step.grant === "report") grants.report = (await admin.post(`/v1/machine-identities/${machine.id}/grants`, { capability: "deployment.observation.report", service_id: serviceIds[service.slug], environment_id: environmentIds[scenario.env] })).id;
    else if (step.grant === "release") grants.release = (await admin.post(`/v1/machine-identities/${machine.id}/grants`, { capability: "release.register", service_id: serviceIds[service.slug] })).id;
    // The one-time secret in the response is dropped: these identities exist to be diagnosed, never to report.
    else if (step.credential) credentials.push((await admin.post(`/v1/machine-identities/${machine.id}/credentials`, { grant_ids: step.credential.map((name) => grants[name]), expires_at: expires })).credential.id);
    else if (step.revokeCredential !== undefined) await admin.post(`/v1/machine-identities/${machine.id}/credentials/${credentials[step.revokeCredential]}/revoke`);
    else if (step.revokeGrant) await admin.post(`/v1/machine-identities/${machine.id}/grants/${grants[step.revokeGrant]}/revoke`);
    else if (step.disable) await admin.post(`/v1/machine-identities/${machine.id}/disable`);
  }
}
log(`reporting diagnostics scenarios: ${plan.diagnosticScenarios.length} identities (missing and revoked grants, scope added late, revoked credential, separate credentials, disabled)`);

// ---- releases and observations, reported as the machine identities --------------------------------------------------------
const ids = { services: serviceIds, environments: environmentIds, bindings };
const outcomes = {};
for (const [index, obs] of plan.observations.entries()) {
  const s = plan.services.find((x) => x.slug === obs.service);
  const reporter = client(state.base, { bearer: secrets[obs.service] });
  if (obs.registered !== false) {
    await reporter.post(`/v1/machine/services/${serviceIds[s.slug]}/releases`, plan.releaseFor(s, obs.build), [200, 201, 409]);
  }
  const result = await reporter.post("/v1/deployment-observations", plan.observationRequest(obs, index, ids, now), [200, 201]);
  const derived = result.observation.derived;
  outcomes[obs.outcome] = (outcomes[obs.outcome] ?? 0) + 1;
  if (obs.registered === false) outcomes.unmatched = (outcomes.unmatched ?? 0) + (derived.release.match === "unmatched" ? 1 : 0);
}
log(`observations: ${plan.observations.length} reported (${Object.entries(outcomes).map(([k, v]) => `${v} ${k}`).join(", ")})`);

// ---- repository links, after the releases: once a service has a linked repository, a release must name it as a source ------------------
let linked = 0;
for (const l of plan.repositoryLinks) {
  const link = await admin.post(`/v1/services/${serviceIds[l.service]}/repositories`, { repository_url: l.url, source_path: l.path });
  if (l.via) await admin.put(`/v1/services/${serviceIds[l.service]}/repositories/${link.id}/provider-connection`, { provider_connection_id: connectionIds[l.via] }, [204]);
  linked += 1;
}
log(`source control: ${linked} repository links, routed through GitHub (original), Forgejo and Gitea connections`);

// ---- a team member, invited and accepted through the real invitation flow ----------------------------------------------------
const people = plan.users.filter((u) => u.role === "member");
const passwords = { ...state.passwords };
for (const member of people) {
  const memberPassword = randomBytes(12).toString("hex");
  await ensureKeycloakUser(state, member, memberPassword);
  const invitation = await admin.post("/v1/invitations", { email: member.email, organization_role: "member", team_id: teamIds[member.team], team_role: member.teamRole });
  const memberSession = await signIn({ ...state, passwords: { ...passwords, [member.username]: memberPassword } }, member.username);
  await client(state.base, { session: memberSession }).post("/v1/invitations/accept", { token: invitation.acceptance_token });
  passwords[member.username] = memberPassword;
  state.write("passwords.json", passwords);
}
log(`people: ${1 + people.length} (an administrator, ${people.map((m) => `${m.name}, a ${m.teamRole} of the ${m.team} team`).join(" and ")})`);

// ---- what later steps need ------------------------------------------------------------------------------------------------------
state.write("seed-ids.json", { ids, machineIds, scenarioMachines, connectionIds, teamIds, projectIds, seededAt: now.toISOString() });
state.write("machine-secrets.json", secrets);
log("seeded. Throwaway reporting credentials are kept (mode 0600) in the state directory and are never printed.");
