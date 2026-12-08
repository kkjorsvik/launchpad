import { describeError } from "../../api/errors";
import { h, mount, type Child } from "../../lib/dom";
import { buildHash, replaceHash } from "../../lib/router";
import { secretPanel, type SecretPanel } from "../../ui/secret";
import { stepper } from "../../ui/steps";
import { errorBlock, loadingBlock } from "../../ui/states";
import { isAbort, servicesHash } from "../services/shared";
import type { PlatformContext } from "../platform/shared";
import { diagnosticsView, guidanceFor, type DiagnosticsContext } from "../../ui/diagnostics";
import { loadEvidence, loadOnboardingFacts, toFacts, type LoadedFacts } from "./facts";
import { onboardingProgress, type EvidenceState, type OnboardingProgress } from "./model";
import { credentialStep, destinationStep, environmentStep, grantsStep, identityStep, observationStep, reportingStep, serviceStep, type StepContext } from "./steps";

const pollMilliseconds = 10_000;

const stepTitles: Record<string, string> = {
  service: "1. Service",
  environment: "2. Environment",
  destination: "3. Destination",
  identity: "4. Machine identity",
  grants: "5. Grants",
  credential: "6. Reporting credential",
  reporting: "7. Reporter configuration",
  observation: "8. First reported deployment",
};

const stateWords: Record<string, string> = { done: "Done", current: "Next", todo: "Not yet", blocked: "Blocked" };

/**
 * The guided workflow for one service. It holds almost no state of its own: the
 * chosen environment and identity live in the address, and everything else is
 * read from the server, so reloading, returning later, or opening it in another
 * browser lands on the same step. The only thing it keeps in memory is a
 * credential secret that has just been issued, in a panel that erases itself.
 */
export function renderWorkflow(root: HTMLElement, context: PlatformContext, serviceId: string, query: URLSearchParams): () => void {
  const controller = new AbortController();
  let disposed = false;
  let loaded: LoadedFacts | null = null;
  let environmentId: string | null = query.get("environment_id");
  let machineId: string | null = query.get("machine_id");
  let panel: SecretPanel | null = null;
  let awaitingStore = false;
  let pollTimer: ReturnType<typeof setInterval> | null = null;
  // The reporting diagnostics for the identity and environment in play. Keyed, so a read for one pair is never used for another.
  let evidence: EvidenceState = { status: "none" };
  let evidenceKey: string | null = null;

  const back = h("a", { class: "back-link", attrs: { href: servicesHash() }, text: "← All services" });
  const notice = h("div", { class: "onboarding-notice", attrs: { role: "status", "aria-live": "polite" } });
  notice.hidden = true;
  const secretHost = h("div", { class: "secret-host" });
  const stepsHost = h("div", { class: "onboarding-steps" });

  const notify = (kind: "success" | "error", message: string): void => {
    notice.hidden = false;
    notice.className = `onboarding-notice status-line ${kind === "success" ? "status-success" : "status-error"}`;
    notice.setAttribute("role", kind === "error" ? "alert" : "status");
    notice.textContent = message;
  };

  const syncAddress = (): void => {
    const next: Record<string, string | undefined> = {};
    if (environmentId) next.environment_id = environmentId;
    if (machineId) next.machine_id = machineId;
    replaceHash(buildHash(["onboarding", serviceId], next));
  };

  async function load(initial: boolean): Promise<void> {
    if (initial) mount(root, back, loadingBlock("Reading Launchpad's records…"));
    try {
      // Reload the diagnostics too: whatever the person just did may have changed them.
      evidenceKey = null;
      loaded = await loadOnboardingFacts(serviceId, controller.signal);
      if (disposed) return;
      // A service with one environment needs no choice: continue with it. The address is updated so a reload agrees.
      if (!environmentId && loaded.service.environmentIds.length === 1) {
        environmentId = loaded.service.environmentIds[0]!;
        syncAddress();
      }
      if (initial) frame();
      draw();
    } catch (error) {
      if (disposed || isAbort(error)) return;
      // Nothing is offered after a failed read: a failure must never look like "nothing exists yet", which would invite duplicates.
      const retry = (): void => void load(initial);
      if (initial) mount(root, back, errorBlock(error, retry));
      else notify("error", `Progress could not be reloaded (${describeError(error).title}). What is shown may be out of date, so do not create anything until it reloads.`);
    }
  }

  async function refresh(): Promise<void> {
    await load(false);
  }

  function frame(): void {
    const reload = h("button", { class: "button button-secondary", attrs: { type: "button" }, text: "Reload progress", on: { click: () => void refresh() } });
    mount(
      root,
      back,
      h("div", { class: "detail-header" }, h("div", null, h("p", { class: "eyebrow", text: "Guided onboarding" }), h("h2", { text: `Onboard ${loaded!.service.name} into observed mode` }))),
      h(
        "div",
        { class: "registered-banner", attrs: { role: "note" } },
        h("p", null, h("strong", { text: "Observed mode means Launchpad records what your pipeline reports." }), " It does not build, deploy, approve or verify anything, and your existing deployment keeps working exactly as it does today. What you register here is configuration. It is not checked against the real infrastructure."),
      ),
      h("p", { class: "page-intro", text: "Progress is read from Launchpad's records every time, so you can stop at any step and come back, from any browser, without creating anything twice." }),
      notice,
      secretHost,
      h("div", { class: "page-actions" }, reload),
      stepsHost,
    );
  }

  const stepContext = (progress: OnboardingProgress): StepContext => ({
    context,
    signal: controller.signal,
    loaded: loaded!,
    progress,
    environmentId,
    refresh,
    choose: (change) => {
      if (change.environmentId !== undefined) environmentId = change.environmentId;
      if (change.machineId !== undefined) machineId = change.machineId;
      syncAddress();
      draw();
    },
    notify,
    showSecret: (heading, secret) => {
      panel?.dispose();
      awaitingStore = true;
      panel = secretPanel({
        heading,
        secret,
        onDismiss: () => {
          awaitingStore = false;
          panel = null;
          draw();
        },
      });
      secretHost.replaceChildren(panel.element);
      panel.element.querySelector<HTMLElement>("code")?.focus();
    },
  });

  function draw(): void {
    if (!loaded) return;
    stopPolling();
    const progress = onboardingProgress(toFacts(loaded, environmentId, machineId, evidence));
    // Read the diagnostics once an identity and an environment are settled, and again whenever either changes.
    const pairKey = environmentId && progress.activeIdentity ? `${progress.activeIdentity.identity.id}|${environmentId}` : null;
    if (pairKey !== evidenceKey) {
      evidenceKey = pairKey;
      if (pairKey === null) evidence = { status: "none" };
      else {
        evidence = { status: "pending" };
        const [machine] = pairKey.split("|") as [string];
        void loadEvidence(machine, serviceId, environmentId!, controller.signal).then(
          (state) => {
            if (disposed || evidenceKey !== pairKey) return;
            evidence = state;
            draw();
          },
          () => undefined,
        );
      }
    }
    const sc = stepContext(progress);
    const status = h("span", { class: "muted-text", attrs: { role: "status", "aria-live": "polite" } });
    const check = async (): Promise<void> => {
      const identityId = progress.activeIdentity?.identity.id;
      if (!environmentId || !identityId) return;
      status.textContent = "Checking…";
      try {
        const found = await loadEvidence(identityId, serviceId, environmentId, controller.signal);
        if (disposed) return;
        if (found.status === "ready" && found.diagnostics.reporting.everReported) {
          notify("success", "A report from this identity arrived.");
          await refresh();
        } else if (found.status === "ready") status.textContent = `${found.otherReport ? "Only reports from other identities so far. " : "Nothing yet. "}Checked at ${new Date().toLocaleTimeString()}.`;
        else status.textContent = `Could not check (${found.problem.title}). Trying again shortly.`;
      } catch (error) {
        if (disposed || isAbort(error)) return;
        status.textContent = `Could not check (${describeError(error).title}). Trying again shortly.`;
      }
    };
    const bodies: Record<string, () => Child> = {
      service: () => serviceStep(sc),
      environment: () => environmentStep(sc),
      destination: () => destinationStep(sc),
      identity: () => identityStep(sc),
      grants: () => grantsStep(sc),
      credential: () => credentialStep(sc),
      reporting: () => reportingStep(sc),
      observation: () => observationStep(sc, { status, check }),
    };

    const complete = progress.steps.every((step) => step.state === "done");
    const diagCtx: DiagnosticsContext | null = progress.activeIdentity && environmentId ? { machineId: progress.activeIdentity.identity.id, serviceId, environmentId, serviceName: loaded.service.name, environmentName: context.directory.environmentName(environmentId) } : null;
    const diag = progress.diagnostics;
    const failure = progress.evidence.status === "error" ? progress.evidence.problem : null;
    const open = diag && diagCtx ? diag.issues.filter((code) => guidanceFor(code, diag, diagCtx).severity === "fix") : [];
    // Complete means a report arrived AND Launchpad's records show the configuration is complete. A report from a
    // half-configured setup (for example without a release grant) is progress, not completion.
    const configured = complete && diag !== null && diag.configurationComplete;
    const banner = !complete
      ? null
      : configured
        ? h("div", { class: "status-line status-success", attrs: { role: "status" } }, h("strong", { text: "Onboarding is complete for this environment." }), " Launchpad has accepted a report, and its records show the configuration is complete. That says nothing about whether the deployment succeeded or the pipeline is healthy. Repeat the steps for another environment from the selector in step 2.")
        : h(
            "div",
            { class: "status-line status-warning", attrs: { role: "status" } },
            h("strong", { text: diag ? "A report has arrived, but the configuration is not complete." : "A report has arrived, but the configuration check could not be read." }),
            diag
              ? ` ${open.length > 0 ? `${open.length} item${open.length === 1 ? "" : "s"} below need fixing before this is the full release-and-report setup.` : "The remaining items below are notes."} An observation-only setup is valid, but its reports will show as unmatched.`
              : " Reload progress to try again.",
          );
    const checkSection =
      diag && diagCtx
        ? h("section", { class: "onboarding-step diagnostics-step", attrs: { "aria-labelledby": "onboarding-config-check" } }, h("h3", { attrs: { id: "onboarding-config-check" } }, "Configuration check"), h("p", { class: "section-intro", text: "Read from Launchpad's records for this identity, service and environment. It is guidance only: nothing is created or changed from here." }), diagnosticsView(diag, diagCtx))
        : failure
          ? h("section", { class: "onboarding-step", attrs: { "aria-labelledby": "onboarding-config-check" } }, h("h3", { attrs: { id: "onboarding-config-check" } }, "Configuration check"), h("p", { class: "muted-text", text: `${failure.title}. ${failure.detail}` }))
          : null;
    const panels = progress.steps.map((step, index) => {
      // Configuring the pipeline (7) and waiting for its first report (8) happen together: the report is the proof that 7 worked, so 8 opens as soon as everything before 7 is done.
      const gate = step.id === "observation" ? index - 1 : index;
      const earlierBlocked = progress.steps.slice(0, gate).some((other) => other.state === "current" || other.state === "blocked");
      // After a secret is issued, nothing past the credential opens until the person says it is stored.
      const holdForSecret = awaitingStore && index > progress.steps.findIndex((other) => other.id === "credential");
      const waiting = (step.state === "todo" && earlierBlocked) || holdForSecret;
      const heading = `onboarding-step-${step.id}`;
      return h(
        "section",
        { class: `onboarding-step step-panel-${step.state}`, attrs: { "aria-labelledby": heading, "data-step": step.id } },
        h("h3", { attrs: { id: heading } }, stepTitles[step.id] ?? step.label, " ", h("span", { class: `pill pill-sentence ${step.state === "done" ? "pill-active" : step.state === "blocked" ? "pill-revoked" : "pill-muted"}`, text: stateWords[step.state] })),
        waiting ? h("p", { class: "muted-text", text: holdForSecret ? "Waiting: copy the credential's secret and press “I have stored it” first." : "Waiting for the steps before it." }) : bodies[step.id]!(),
      );
    });
    mount(
      stepsHost,
      banner,
      stepper(progress.steps, `Onboarding progress for ${loaded.service.name}`),
      checkSection,
      ...panels,
    );
    if (progress.currentStepId === "reporting" && environmentId && !awaitingStore) {
      pollTimer = setInterval(() => void check(), pollMilliseconds);
    }
  }

  function stopPolling(): void {
    if (pollTimer) clearInterval(pollTimer);
    pollTimer = null;
  }

  void load(true);
  return () => {
    disposed = true;
    stopPolling();
    // Leaving the page erases an unhidden secret along with everything else.
    panel?.dispose();
    controller.abort();
  };
}
