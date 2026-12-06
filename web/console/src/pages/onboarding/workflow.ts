import { describeError } from "../../api/errors";
import { h, mount, type Child } from "../../lib/dom";
import { buildHash, replaceHash } from "../../lib/router";
import { secretPanel, type SecretPanel } from "../../ui/secret";
import { stepper } from "../../ui/steps";
import { errorBlock, loadingBlock } from "../../ui/states";
import { isAbort, servicesHash } from "../services/shared";
import type { PlatformContext } from "../platform/shared";
import { loadOnboardingFacts, toFacts, type LoadedFacts } from "./facts";
import { onboardingProgress, type OnboardingProgress } from "./model";
import { credentialStep, destinationStep, environmentStep, firstReportFrom, grantsStep, identityStep, observationStep, reportingStep, serviceStep, type StepContext } from "./steps";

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
    const progress = onboardingProgress(toFacts(loaded, environmentId, machineId));
    const sc = stepContext(progress);
    const status = h("span", { class: "muted-text", attrs: { role: "status", "aria-live": "polite" } });
    const check = async (): Promise<void> => {
      const identityId = progress.activeIdentity?.identity.id;
      if (!environmentId || !identityId) return;
      status.textContent = "Checking…";
      try {
        const found = await firstReportFrom(serviceId, environmentId, identityId, controller.signal);
        if (disposed) return;
        if (found.fromIdentity) {
          notify("success", "A report from this identity arrived.");
          await refresh();
        } else status.textContent = `${found.fromOthers ? "Only reports from other identities so far. " : "Nothing yet. "}Checked at ${new Date().toLocaleTimeString()}.`;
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
      complete ? h("div", { class: "status-line status-success", attrs: { role: "status" } }, h("strong", { text: "Onboarding is complete for this environment." }), " Launchpad has received a report. Repeat the steps for another environment from the selector in step 2.") : null,
      stepper(progress.steps, `Onboarding progress for ${loaded.service.name}`),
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
