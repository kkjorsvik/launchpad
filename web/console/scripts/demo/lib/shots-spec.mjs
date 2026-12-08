// Which console pages the screenshot tool captures, and how. Pure: given the IDs of a seeded installation it returns
// a list of specs, so the set can be tested without a browser.

// The legacy Catalog page: open the first service's releases, then bring the experimental request panel into view.
const openExperimentalPanel = (expanded) =>
  `(async () => { const b = [...document.querySelectorAll('button')].find((x) => x.textContent.trim() === 'Releases' && x.offsetParent); if (!b) return false; b.click(); await new Promise((r) => setTimeout(r, 1500)); const d = document.getElementById('deployment-requests-experimental'); if (!d) return false; ${expanded ? "d.open = true;" : ""} d.scrollIntoView({ block: 'center' }); return true; })()`;

/** @typedef {{ name: string, hash: string, w: number, h: number, scheme: "light" | "dark", as: "admin" | "member", js?: string, mobile?: boolean, full?: boolean, maxHeight?: number }} ShotSpec */

export const VIEWPORT = { width: 1280, height: 800 };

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
  const checkoutOnboarding = `#/onboarding/${ids.services["checkout-api"]}?environment_id=${ids.environments.production}&machine_id=${ids.machines["checkout-api"]}`;
  return [
    // The README set. Names are the files in docs/images.
    s("console-overview", ""),
    s("console-services", "#/services"),
    s("console-service-detail", `#/services/${ids.services["checkout-api"]}`),
    s("console-deployments", "#/deployments"),
    s("console-deployment-detail", `#/deployments/${ids.rolledBackObservation}`),
    s("console-deployment-timeline", `#/deployments/${ids.rolledBackObservation}`, { js: SCROLL_TO_TIMELINE }),
    s("console-destinations", "#/destinations"),
    s("console-onboarding-complete", checkoutOnboarding),
    s("console-deployment-detail-dark", `#/deployments/${ids.rolledBackObservation}`, { scheme: "dark" }),
    s("console-deployments-dark", "#/deployments", { scheme: "dark" }),
  ];
}

/** Extra pages that are useful for review but not part of the README gallery. */
/** @returns {ShotSpec[]} */
export function buildExtendedShotSpecs(ids, viewport = VIEWPORT) {
  const { width: w, height: h } = viewport;
  const s = (name, hash, extra = {}) => ({ name, hash, w, h, scheme: "light", as: "admin", ...extra });
  return [
    s("extra-machines", "#/machines"),
    s("extra-experimental-requests-collapsed", "#/catalog", { js: openExperimentalPanel(false) }),
    s("extra-experimental-requests-expanded", "#/catalog", { js: openExperimentalPanel(true) }),
    s("extra-onboarding-start", "#/onboarding"),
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
