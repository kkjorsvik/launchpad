// Prerequisite checks and troubleshooting for the reporter, written against the real contracts in
// platform/reporting/README.md (exit statuses, credential variables) and examples/reporting/README.md (the wrapper's
// failure contract and run keys). It states what Launchpad can establish and what it cannot: Launchpad never sees the
// secret installed in a pipeline and does not probe the pipeline's CI system.
import { h } from "../../lib/dom";

export interface IntegrationGuide {
  system: string;
  /** Provider-specific pitfalls, for the CI system the identity is registered for. */
  provider: { title: string; items: string[] };
}

/** The reporter's exit statuses, from platform/reporting/README.md. */
export const exitStatuses: readonly (readonly [string, string, string])[] = [
  ["64", "Configuration", "A required variable is unset or empty, the URL is not an HTTPS origin, or both credential variables are set. Check the pipeline's secrets and variables first."],
  ["65", "Invalid input", "The release or observation document was rejected. Read the error code the reporter prints; it never prints the credential."],
  ["73", "Conflict", "A duplicate release, or an observation with the same identity but different content. The first one stands: do not turn a conflict into success, and use a new CI attempt for a new deployment."],
  ["75", "Temporary or uncertain", "Network or server trouble, or a rate limit. The report may be missing and a release registration may have committed. Never re-run the deployment just to resend a report."],
  ["77", "Refused", "The credential is invalid, expired or revoked, or it was not issued with the grant this operation needs. The configuration check above shows which."],
  ["130", "Cancelled", "The job was cancelled before the reporter finished. History may be incomplete; that is not a failed deployment."],
];

export function integrationGuide(system: string): IntegrationGuide {
  switch (system) {
    case "github-actions":
      return {
        system,
        provider: {
          title: "GitHub Actions",
          items: [
            "Secrets are not given to workflows triggered by pull requests from forks, and the reporting step belongs only in a trusted job.",
            "LAUNCHPAD_MACHINE_CREDENTIAL is a secret and LAUNCHPAD_API_URL is a variable (vars.), not a secret. An unset variable is empty, which the reporter treats as missing configuration (64).",
            "If you stored the credential as an environment secret, the job must name that environment, or the variable is empty.",
            "Re-running a job is a new attempt ($GITHUB_RUN_ATTEMPT) and runs the deployment again. Do not re-run only to resend a report.",
            "The registered source instance must match what the report says exactly. Use the same instance label in the target file and on the identity.",
          ],
        },
      };
    case "woodpecker":
      return {
        system,
        provider: {
          title: "Woodpecker",
          items: [
            "Create the secret launchpad_machine_credential in Woodpecker and allow it for the pipeline's event and the step's image. A secret that is not exposed to the step arrives empty, which is missing configuration (64).",
            "The step's image needs Python 3, the reviewed launchpad-report binary and your deployment tool. The paths to prepare.py and observe.py are relative to your checkout.",
            "Set LAUNCHPAD_API_URL to the HTTPS origin of this Launchpad. Woodpecker passes it as a plain environment value, not a secret.",
            "The run key is the repository plus the pipeline number. A restart can repeat the same key, which Launchpad treats as a replay, not a new deployment. Start a new pipeline for a new deployment.",
            "The registered source instance must be the host of your Woodpecker server, spelled exactly as the identity's source and the target file say.",
          ],
        },
      };
    case "jenkins":
      return {
        system,
        provider: {
          title: "Jenkins",
          items: ["Store the credential as Secret Text and bind it only around the reporting step.", "The registered source instance is the controller's own label. The run key is the job name plus the build number."],
        },
      };
    default:
      return { system, provider: { title: system || "Your CI system", items: ["Inject the credential from your CI system's secret store as LAUNCHPAD_MACHINE_CREDENTIAL, and never print it or write it to a file in the repository."] } };
  }
}

/** The ordered checks to run before relying on reporting. Each says what it proves and what it does not. */
export const prerequisiteChecks: readonly { title: string; detail: string }[] = [
  { title: "The reporter runs on the runner", detail: "Run launchpad-report version in the job's image. It needs no credential and proves only that the binary is there." },
  { title: "The credential is accepted", detail: "Run launchpad-report identity in the pipeline. It authenticates and shows the machine, organization, credential ID and registered source, and changes nothing. It does not test any grant, so a credential can pass it and still be refused (77) for release registration or reporting." },
  { title: "The source matches", detail: "The source it prints must be the one in your target file. A mismatch is the most common reason a report is rejected after a credential works." },
  { title: "The grants are carried by that credential", detail: "Use the configuration check on this page. A credential holds only the grants it was issued with, so a grant added later is not on a credential issued earlier." },
  { title: "Run it, then look again", detail: "After the first real run, check again. A report appears in the historical evidence only once Launchpad has accepted it." },
];

export function integrationGuideBlock(system: string): HTMLElement {
  const guide = integrationGuide(system);
  return h(
    "details",
    { class: "config-block step-disclosure integration-guide" },
    h("summary", { text: "Prerequisite checks and troubleshooting" }),
    h("p", { class: "field-hint", text: "Launchpad cannot see the secret installed in your pipeline, reach your CI system, or tell why a report did not arrive. These checks are run in your pipeline, and the result is read there." }),
    h("h4", { text: "Before you rely on it" }),
    h("ol", { class: "plain-list" }, ...prerequisiteChecks.map((check) => h("li", null, h("strong", { text: `${check.title}. ` }), check.detail))),
    h("h4", { text: `${guide.provider.title}: common problems` }),
    h("ul", { class: "plain-list" }, ...guide.provider.items.map((item) => h("li", { text: item }))),
    h("h4", { text: "What the reporter's exit status means" }),
    h(
      "div",
      { class: "table-wrap" },
      h(
        "table",
        { class: "data-table exit-table" },
        h("caption", { class: "visually-hidden", text: "launchpad-report exit statuses" }),
        h("thead", null, h("tr", null, ...["Exit", "Meaning", "What to do"].map((c) => h("th", { text: c, attrs: { scope: "col" } })))),
        h("tbody", null, ...exitStatuses.map(([code, meaning, action]) => h("tr", null, h("th", { attrs: { scope: "row" } }, h("code", { text: code })), h("td", { text: meaning }), h("td", { text: action })))),
      ),
    ),
    h("p", { class: "field-hint", text: "With the reviewed wrapper, a reporting failure never fails the deployment: it still runs, and a missing report means incomplete history, not a failed deployment." }),
  );
}
