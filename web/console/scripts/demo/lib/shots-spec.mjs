// Which console pages the screenshot tool captures, and how. Pure: given the IDs of a seeded installation it returns
// a list of specs, so the set can be tested without a browser.

// The legacy Catalog page: open the first service's releases, then bring the experimental request panel into view.
const openExperimentalPanel = (expanded) =>
  `(async () => { const b = [...document.querySelectorAll('button')].find((x) => x.textContent.trim() === 'Releases' && x.offsetParent); if (!b) return false; b.click(); await new Promise((r) => setTimeout(r, 1500)); const d = document.getElementById('deployment-requests-experimental'); if (!d) return false; ${expanded ? "d.open = true;" : ""} d.scrollIntoView({ block: 'center' }); return true; })()`;

const clickDetailButton = (label) =>
  `(async () => { const b = [...document.querySelectorAll('.detail-header button')].find((x) => x.textContent.trim() === ${JSON.stringify(label)}); if (!b) return false; b.click(); await new Promise((r) => setTimeout(r, 1500)); return true; })()`;
const choose = (selectId, value) =>
  `(async () => { const el = document.getElementById(${JSON.stringify(selectId)}); await new Promise((r) => setTimeout(r, 1200)); el.value = ${JSON.stringify(value)}; el.dispatchEvent(new Event('change', { bubbles: true })); await new Promise((r) => setTimeout(r, 1500)); return el.value; })()`;

/** @typedef {{ name: string, hash: string, w: number, h: number, scheme: "light" | "dark", as: "admin" | "member" | "viewer", js?: string, steps?: { key?: string, times?: number, shift?: boolean, click?: string, wait?: number }[], mobile?: boolean, full?: boolean, maxHeight?: number }} ShotSpec */

export const VIEWPORT = { width: 1280, height: 800 };

const SCROLL_TO_DIAGNOSTICS =
  "(async () => { await new Promise((r) => setTimeout(r, 1500)); const h = document.getElementById('section-diagnostics'); if (h) { h.scrollIntoView(); window.scrollBy(0, -84); } return !!h; })()";

const scrollToSection = (id) =>
  `(async () => { await new Promise((r) => setTimeout(r, 1800)); const h = document.getElementById(${JSON.stringify(id)}); if (h) { h.scrollIntoView(); window.scrollBy(0, -84); } return !!h; })()`;

/** On the new-connection form: choose a provider and fill what a person would, with a reference and no token. */
const fillProvider = (type, baseUrl, reference, name) =>
  `(async () => { await new Promise((r) => setTimeout(r, 800)); const set = (n, v) => { const el = document.querySelector('[name="' + n + '"]'); if (!el) return; el.value = v; el.dispatchEvent(new Event('input', { bubbles: true })); el.dispatchEvent(new Event('change', { bubbles: true })); }; set('provider_type', ${JSON.stringify(type)}); set('name', ${JSON.stringify(name)}); set('base_url', ${JSON.stringify(baseUrl)}); set('token_reference', ${JSON.stringify(reference)}); await new Promise((r) => setTimeout(r, 300)); const f = document.querySelector('[name="base_url"]'); if (f) { f.scrollIntoView(); window.scrollBy(0, -140); } return true; })()`;

/** Press Verify on the repository row that mentions \`needle\`, wait for the answer, and show the section. */
const verifyRow = (needle) =>
  `(async () => { await new Promise((r) => setTimeout(r, 1800)); const row = [...document.querySelectorAll('.repository-row')].find((r) => r.textContent.includes(${JSON.stringify(needle)})); const b = row && [...row.querySelectorAll('button')].find((x) => x.textContent === 'Verify'); if (!b) return false; b.click(); await new Promise((r) => setTimeout(r, 2500)); const h = document.getElementById('section-repositories'); if (h) { h.scrollIntoView(); window.scrollBy(0, -84); } return true; })()`;

const clickShowMore =
  "(async () => { await new Promise((r) => setTimeout(r, 1500)); const b = [...document.querySelectorAll('button')].find((x) => x.textContent === 'Show more services'); if (b) { b.click(); await new Promise((r) => setTimeout(r, 1500)); } window.scrollTo(0, document.body.scrollHeight); return !!b; })()";

const scrollToSelector = (selector, delay = 1600) =>
  `(async () => { await new Promise((r) => setTimeout(r, ${delay})); const e = document.querySelector(${JSON.stringify(selector)}); if (e) { e.scrollIntoView(); window.scrollBy(0, -84); } return !!e; })()`;
const REPORTED = '[data-evidence="reported"]';

const SCROLL_TO_TIMELINE =
  "(() => { const h = [...document.querySelectorAll('h2,h3,h4')].find((x) => x.textContent.includes('Event timeline')); if (h) h.scrollIntoView(); return !!h; })()";

/**
 * `ids` comes from the seeder's seed-ids.json plus the installation's own lists:
 *   { services: {slug: id}, environments: {slug: id}, machines: {slug: id}, rolledBackObservation: id, failedObservation: id }
 */
/** @returns {ShotSpec[]} */
export function buildShotSpecs(ids, viewport = VIEWPORT) {
  const { width: w, height: h } = viewport;
  const s = (name, hash, extra = {}) => ({ name, hash, w, h, scheme: "light", as: "admin", ...extra });
  const pair = (service, env) => `service_id=${ids.services[service]}&environment_id=${ids.environments[env]}`;
  const scenario = (key, service, env) => `#/machines/${ids.scenarios?.[key] ?? ""}?${pair(service, env)}`;
  const checkoutOnboarding = `#/onboarding/${ids.services["checkout-api"]}?environment_id=${ids.environments.production}&machine_id=${ids.machines["checkout-api"]}`;
  return [
    // The README set. Names are the files in docs/images.
    s("console-overview", ""),
    s("console-overview-dark", "#/overview", { scheme: "dark" }),
    s("console-services", "#/services"),
    s("console-services-filtered", `#/services?team=${ids.teams?.storefront ?? ""}&reporting=reported&sort=received`),
    s("console-service-detail", `#/services/${ids.services["checkout-api"]}`),
    s("console-deployments", "#/deployments"),
    s("console-deployment-detail", `#/deployments/${ids.rolledBackObservation}`),
    s("console-deployment-timeline", `#/deployments/${ids.rolledBackObservation}`, { js: SCROLL_TO_TIMELINE }),
    s("console-destinations", "#/destinations"),
    s("console-onboarding-complete", checkoutOnboarding),
    s("console-deployment-detail-dark", `#/deployments/${ids.rolledBackObservation}`, { scheme: "dark" }),
    s("console-deployment-disputed", `#/deployments/${ids.disputedObservation}`),
    // Reporting diagnostics: a complete configuration with its history, and a credential that lacks a grant added later.
    s("console-machine-diagnostics", `#/machines/${ids.machines["checkout-api"]}?${pair("checkout-api", "production")}`, { js: SCROLL_TO_DIAGNOSTICS }),
    s("console-diagnostics-scope", scenario("grant-added-later", "catalog-service", "dev"), { js: SCROLL_TO_DIAGNOSTICS }),
    // Source control: the repositories of a service (routed through GitHub, Forgejo and Gitea) and the provider connections.
    s("console-repositories", `#/services/${ids.services["checkout-api"]}`, { js: scrollToSection("section-repositories") }),
    s("console-providers", "#/providers"),
    s("console-provider-forgejo", "#/providers/new", { js: fillProvider("forgejo", "https://scm.example.test:8443/git", "env:EXAMPLE_SCM_TOKEN", "Team Forgejo") }),
    // Pipeline links: a retried Woodpecker run (attempt 2) in detail, and the list on a phone.
    s("console-deployment-pipeline", `#/deployments/${ids.retriedObservation}`, { js: scrollToSelector(REPORTED) }),
    s("console-mobile-pipelines", "#/deployments", { w: 390, h: 844, mobile: true, js: scrollToSelector(".pipeline-cell", 1600) }),
    s("console-sidebar-collapsed", "#/services", { steps: [{ click: "#nav-collapse" }] }),
    // A phone: the sidebar is a drawer, and the deployment list becomes cards that keep every column.
    s("console-mobile-navigation", "#/services", { w: 390, h: 844, mobile: true, steps: [{ click: "#nav-toggle", wait: 600 }] }),
    s("console-mobile-overview", "#/overview", { w: 390, h: 844, mobile: true, full: true, maxHeight: 2600 }),
    s("console-mobile-deployments", "#/deployments", { w: 390, h: 844, mobile: true, js: "(() => { document.querySelector('.obs-table').scrollIntoView(); return true; })()" }),
  ];
}

/** Extra pages that are useful for review but not part of the README gallery. */
/** @returns {ShotSpec[]} */
export function buildExtendedShotSpecs(ids, viewport = VIEWPORT) {
  const { width: w, height: h } = viewport;
  const s = (name, hash, extra = {}) => ({ name, hash, w, h, scheme: "light", as: "admin", ...extra });
  const pair = (service, env) => `service_id=${ids.services[service]}&environment_id=${ids.environments[env]}`;
  const scenario = (key, service, env) => `#/machines/${ids.scenarios?.[key] ?? ""}?${pair(service, env)}`;
  return [
    s("extra-pipeline-github-detail", `#/deployments/${ids.githubObservation}`, { js: scrollToSelector(REPORTED) }),
    s("extra-pipeline-historical-detail", `#/deployments/${ids.historicalObservation}`, { js: scrollToSelector(REPORTED) }),
    s("extra-pipeline-first-attempt-detail", `#/deployments/${ids.firstAttemptObservation}`, { js: scrollToSelector(REPORTED) }),
    s("extra-pipeline-detail-narrow", `#/deployments/${ids.retriedObservation}`, { w: 390, h: 844, mobile: true, full: true, maxHeight: 3600 }),
    s("extra-pipeline-detail-dark", `#/deployments/${ids.retriedObservation}`, { scheme: "dark", js: scrollToSelector(REPORTED) }),
    s("extra-pipeline-list-attempts", `#/deployments?service_id=${ids.services["checkout-api"]}&environment_id=${ids.environments.staging}`, { h: 900 }),
    s("extra-pipeline-service-environments", `#/services/${ids.services["checkout-api"]}`, { js: scrollToSection("section-environments"), h: 1000 }),
    s("extra-pipeline-service-viewer", `#/services/${ids.services["checkout-api"]}`, { as: "viewer", js: scrollToSection("section-environments"), h: 1000 }),
    s("extra-pipeline-overview-activity", "#/overview", { js: scrollToSelector(".recent-host") }),
    s("extra-service-jump-navigation", `#/services/${ids.services["checkout-api"]}`, { steps: [{ key: "Tab", times: 14 }] }),
    s("extra-repositories-verify-missing-setup", `#/services/${ids.services["checkout-api"]}`, { js: verifyRow("/git/storefront/checkout-api"), h: 1000 }),
    s("extra-repositories-verify-github", `#/services/${ids.services["checkout-api"]}`, { js: verifyRow("github.com/example"), h: 1000 }),
    s("extra-repositories-developer", `#/services/${ids.services["checkout-api"]}`, { as: "member", js: scrollToSection("section-repositories"), h: 1000 }),
    s("extra-repositories-viewer", `#/services/${ids.services["checkout-api"]}`, { as: "viewer", js: scrollToSection("section-repositories"), h: 1000 }),
    s("extra-capabilities-administrator", `#/services/${ids.services["checkout-api"]}`, { js: scrollToSection("section-manage"), h: 900 }),
    s("extra-capabilities-developer", `#/services/${ids.services["checkout-api"]}`, { as: "member", js: scrollToSection("section-manage"), h: 900 }),
    s("extra-capabilities-viewer", `#/services/${ids.services["checkout-api"]}`, { as: "viewer", js: scrollToSection("section-manage"), h: 900 }),
    s("extra-services-viewer", "#/services", { as: "viewer" }),
    s("extra-provider-gitea-form", "#/providers/new", { js: fillProvider("gitea", "https://gitea.example.test", "env:EXAMPLE_GITEA_TOKEN", "Lab Gitea"), h: 1000 }),
    s("extra-provider-form-mistakes", "#/providers/new", { js: fillProvider("gitea", "http://Gitea.example.test/", "file:/run/secrets/token", "Lab Gitea") + ".then(async () => { document.querySelector('#providers-root form').dispatchEvent(new Event('submit', { cancelable: true })); await new Promise((r) => setTimeout(r, 400)); window.scrollTo(0, 0); return true; })", h: 1200 }),
    s("extra-provider-form-dark", "#/providers/new", { scheme: "dark", js: fillProvider("forgejo", "https://scm.example.test:8443/git", "env:EXAMPLE_SCM_TOKEN", "Team Forgejo"), h: 1000 }),
    s("extra-providers-narrow", "#/providers", { w: 390, h: 844, mobile: true, full: true, maxHeight: 3200 }),
    s("extra-services-paged", "#/services", { js: clickShowMore, h: 900 }),
    s("extra-services-combined-filters", `#/services?team=${ids.teams?.storefront ?? ""}&reporting=ever&sort=failed_desc&range=30d`),
    s("extra-overview-drilldown-unmatched", "#/overview", { js: "(async () => { await new Promise((r) => setTimeout(r, 1800)); const a = document.querySelector('.attention-link[href*=\"release_match=not_matched\"]'); if (!a) return false; a.click(); await new Promise((r) => setTimeout(r, 1800)); return true; })()" }),
    s("extra-diagnostics-no-release-grant", scenario("no-release-grant", "payments-gateway", "staging"), { js: SCROLL_TO_DIAGNOSTICS }),
    s("extra-diagnostics-credential-revoked", scenario("credential-revoked", "web-storefront", "staging"), { js: SCROLL_TO_DIAGNOSTICS }),
    s("extra-diagnostics-grant-revoked", scenario("grant-revoked", "payments-gateway", "production"), { js: SCROLL_TO_DIAGNOSTICS }),
    s("extra-diagnostics-split-credentials", scenario("split-credentials", "checkout-api", "dev"), { js: SCROLL_TO_DIAGNOSTICS }),
    s("extra-diagnostics-second-identity", scenario("second-identity", "orders-worker", "dev"), { js: SCROLL_TO_DIAGNOSTICS }),
    s("extra-diagnostics-disabled", scenario("disabled", "checkout-api", "staging"), { js: SCROLL_TO_DIAGNOSTICS }),
    s("extra-diagnostics-dark", scenario("grant-added-later", "catalog-service", "dev"), { scheme: "dark", js: SCROLL_TO_DIAGNOSTICS }),
    s("extra-diagnostics-narrow", scenario("grant-added-later", "catalog-service", "dev"), { w: 390, h: 844, mobile: true, js: SCROLL_TO_DIAGNOSTICS }),
    s("extra-diagnostics-member", `#/machines/${ids.machines["checkout-api"]}`, { as: "member" }),
    s("extra-diagnostics-picker", `#/machines/${ids.scenarios?.["second-identity"] ?? ""}`, { js: SCROLL_TO_DIAGNOSTICS }),
    s("extra-machines-list", "#/machines", { full: true, maxHeight: 2000 }),
    s("extra-onboarding-incomplete-release-grant", `#/onboarding/${ids.services["payments-gateway"]}?environment_id=${ids.environments.staging}&machine_id=${ids.scenarios?.["no-release-grant"] ?? ""}`, { full: true, maxHeight: 4200 }),
    s("extra-onboarding-scope-not-covered", `#/onboarding/${ids.services["catalog-service"]}?environment_id=${ids.environments.dev}&machine_id=${ids.scenarios?.["grant-added-later"] ?? ""}`, { full: true, maxHeight: 4200 }),
    s("extra-onboarding-credential-revoked", `#/onboarding/${ids.services["web-storefront"]}?environment_id=${ids.environments.staging}&machine_id=${ids.scenarios?.["credential-revoked"] ?? ""}`, { full: true, maxHeight: 4200 }),
    s("extra-onboarding-grant-revoked", `#/onboarding/${ids.services["payments-gateway"]}?environment_id=${ids.environments.production}&machine_id=${ids.scenarios?.["grant-revoked"] ?? ""}`, { full: true, maxHeight: 4200 }),
    s("extra-onboarding-other-identity-reported", `#/onboarding/${ids.services["orders-worker"]}?environment_id=${ids.environments.dev}&machine_id=${ids.scenarios?.["second-identity"] ?? ""}`, { full: true, maxHeight: 4200 }),
    s("extra-onboarding-reporter-guide", `#/onboarding/${ids.services["checkout-api"]}?environment_id=${ids.environments.production}&machine_id=${ids.machines["checkout-api"]}`, { js: "(async () => { await new Promise((r) => setTimeout(r, 1500)); const d = document.querySelector('.integration-guide'); if (!d) return false; d.open = true; d.scrollIntoView(); return true; })()", h: 1000 }),
    s("extra-overview-24h", "#/overview?range=24h", { full: true, maxHeight: 2200 }),
    s("extra-overview-30d", "#/overview?range=30d", { full: true, maxHeight: 2200 }),
    s("extra-overview-full", "#/overview", { full: true, maxHeight: 2200 }),
    s("extra-overview-member", "#/overview", { as: "member", full: true, maxHeight: 2200 }),
    s("extra-overview-tablet", "#/overview", { w: 820, h: 1000, full: true, maxHeight: 2600 }),
    s("extra-overview-keyboard-range", "#/overview", { steps: [{ key: "Tab", times: 12 }] }),
    s("extra-services-never-reported", "#/services?reporting=never"),
    s("extra-services-sorted-failures", "#/services?sort=failed"),
    s("extra-services-member", "#/services", { as: "member" }),
    s("extra-services-narrow", "#/services", { w: 390, h: 844, mobile: true, full: true, maxHeight: 2600 }),
    s("extra-services-tablet", "#/services", { w: 820, h: 1000 }),
    s("extra-service-detail-full", `#/services/${ids.services["checkout-api"]}`, { full: true, maxHeight: 2600 }),
    s("extra-service-detail-never-reported", `#/services/${ids.services["notifications-service"]}`, { full: true, maxHeight: 2200 }),
    s("extra-service-detail-member", `#/services/${ids.services["checkout-api"]}`, { as: "member", full: true, maxHeight: 2600 }),
    s("extra-service-detail-narrow", `#/services/${ids.services["checkout-api"]}`, { w: 390, h: 844, mobile: true, full: true, maxHeight: 3200 }),
    s("extra-service-detail-dark", `#/services/${ids.services["checkout-api"]}`, { scheme: "dark", full: true, maxHeight: 2600 }),
    s("extra-sidebar-collapsed-dark", "#/deployments", { scheme: "dark", steps: [{ click: "#nav-collapse" }] }),
    s("extra-keyboard-focus-in-navigation", "#/services", { steps: [{ key: "Tab", times: 6 }] }),
    s("extra-mobile-closed", "#/overview", { w: 390, h: 844, mobile: true }),
    s("extra-mobile-drawer-escape", "#/services", { w: 390, h: 844, mobile: true, steps: [{ click: "#nav-toggle", wait: 500 }, { key: "Tab", times: 2 }, { key: "Escape", wait: 500 }] }),
    s("extra-tablet-deployments", "#/deployments", { w: 820, h: 1000 }),
    s("extra-deployments-filtered-failed", "#/deployments?state=failed"),
    s("extra-service-record-release", `#/services/${ids.services["checkout-api"]}`, { js: clickDetailButton("Record a release"), h: 1100 }),
    s("extra-service-source-repositories", `#/services/${ids.services["checkout-api"]}`, { js: clickDetailButton("Source repositories"), h: 1100 }),
    s("extra-experimental-request-picker", "#/experimental", { js: choose("experimental-service", ids.services["checkout-api"]), h: 1100 }),
    s("extra-experimental-environment-access", "#/experimental", { js: choose("experimental-environment", ids.environments.production), h: 1100 }),
    s("extra-projects", "#/projects"),
    s("extra-environments", "#/environments"),
    s("extra-organization", "#/organization"),
    s("extra-experimental", "#/experimental"),
    s("extra-old-catalog-address", "#/catalog"),
    s("extra-machines", "#/machines"),
    s("extra-experimental-requests-collapsed", "#/catalog", { js: openExperimentalPanel(false) }),
    s("extra-experimental-requests-expanded", "#/catalog", { js: openExperimentalPanel(true) }),
    s("extra-onboarding-start", "#/onboarding"),
    s("extra-onboarding-in-progress", `#/onboarding/${ids.services["notifications-service"]}?environment_id=${ids.environments.dev}`),
    s("extra-service-not-onboarded", `#/services/${ids.services["notifications-service"]}`),
    s("extra-deployment-failed", `#/deployments/${ids.failedObservation}`),
    s("extra-deployments-empty-filter", "#/deployments?state=cancelled"),
    s("extra-deployment-not-found", "#/deployments/obs_00000000-0000-0000-0000-000000000000"),
    s("extra-member-deployments", "#/deployments", { as: "member" }),
    s("extra-narrow-deployments", "#/deployments", { w: 390, h: 844, mobile: true, full: true, maxHeight: 2400 }),
  ];
}

/** Strings that must never appear in a captured page: generated passwords and issued credential secrets. */
export function forbiddenStrings(state, secrets) {
  const values = [
    ...Object.values(state.passwords ?? {}),
    ...Object.values(secrets ?? {}),
    state.env?.LAUNCHPAD_OIDC_CLIENT_SECRET,
    state.env?.LAUNCHPAD_SESSION_SECRET,
    state.env?.KC_INTEROP_ADMIN_PASSWORD,
    state.env?.LAUNCHPAD_POSTGRES_PASSWORD,
  ];
  return values.filter((v) => typeof v === "string" && v.length >= 8);
}
