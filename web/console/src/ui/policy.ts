import { policyPage } from "../api/policy";
import { h } from "../lib/dom";
import { formatUtcMinute, humanize } from "../lib/format";
import { buildHash } from "../lib/router";
import { time } from "./components";

type Page = Awaited<ReturnType<typeof policyPage>>;
type Decision = Page["items"][number];

function duration(seconds: number): string {
  return seconds % 60 === 0 ? seconds / 60 + " min" : seconds + " s";
}

const explanations = new Map([
  ["confirmed", "The check confirmed the expected value."],
  ["mismatch", "The observed value differed from the baseline."],
  ["unchecked", "No check was recorded for this selection."],
  ["stale", "The check reached its freshness limit."],
  ["unavailable", "The latest check could not read the provider."],
  ["pending", "The latest check was still pending."],
  ["inconclusive", "The check could not establish a match."],
  ["missing_timestamp", "The check time was missing."],
  ["future_timestamp", "The check time was after this decision."],
]);

function rule(name: string, r: Decision["argo"], seconds: number) {
  return h("div", null,
    h("strong", { text: name }),
    h("p", { text: humanize(r.outcome) + " · " + humanize(r.reason) }),
    explanations.has(r.reason) ? h("p", { text: explanations.get(r.reason)! }) : null,
    h("p", { class: "muted-text" }, "Freshness limit " + duration(seconds), h("br"),
      r.evidence == null ? "No evidence recorded" : "Evidence #" + r.evidence,
      r.checked ? [" · ", time(r.checked)] : null));
}

function record(d: Decision, page: Page, latest: boolean, detail: boolean, scheduled = false) {
  const historical = d.baseline !== page.baseline || d.config !== (page.config?.revision ?? null);
  const title = [scheduled ? "Explain decision #" + d.id : latest ? "Latest decision" : "Decision #" + d.id, historical ? "Historical" : "", humanize(d.verdict)].filter(Boolean).join(" · ");
  return h("details", latest ? { attrs: { open: "" } } : null,
    h("summary", null, h("strong", { text: title }), " · ", time(d.evaluated)),
    d.slot && !scheduled ? h("p", { text: "Scheduled for " + formatUtcMinute(d.slot) }) : null,
    h("p", null, "Selection #" + d.baseline + " · Policy revision " + d.revision + " · ",
      d.config == null ? "Built-in manual evaluation" : "Configuration revision " + d.config,
      detail ? null : [h("br"), h("a", { text: d.observation, attrs: { href: buildHash(["deployments", d.observation]) } })]),
    h("div", { class: "baseline-providers" },
      rule("Argo CD revision", d.argo, d.thresholds.argo),
      rule("Kubernetes digest", d.kube, d.thresholds.kube)));
}

function scheduleSection(page: Page, schedule: NonNullable<Page["schedule"]>) {
  const last = schedule.last;
  const list = h("ol", { class: "schedule-activity" });
  for (const a of schedule.activity) {
    const label = a.status === "failed" ? "Operational failure"
      : a.status === "recorded" ? "Decision #" + a.decisionId
      : a.status === "duplicate" ? "Duplicate retry" : humanize(a.status);
    list.append(h("li", null,
      h("strong", { text: label }), a.reason && a.status !== "failed" ? " · " + humanize(a.reason) : null,
      h("div", { class: "muted-text" }, "Slot " + formatUtcMinute(a.slot),
        a.observed ? [a.status === "recorded" ? " · Evaluated " : " · Observed ", time(a.observed)] : null)));
  }
  return h("section", { class: "policy-schedule" },
    h("h4", { text: "Schedule · " + humanize(schedule.state) }),
    last ? h("p", null, h("strong", { text: "Last scheduled decision · " + humanize(last.verdict) }),
      h("br"), "Slot " + formatUtcMinute(last.slot), " · Evaluated ", time(last.evaluated),
      h("br"), "Selection #" + last.baseline + " · Configuration revision " + last.config)
      : h("p", { text: "No scheduled decisions yet" }),
    last ? record(last, page, false, false, true) : null,
    h("details", null, h("summary", { text: "Recent schedule activity (" + schedule.activity.length + ")" }),
      h("p", { class: "evidence-help", text: "Up to 20 entries. Gaps cover the last 15 minutes of known schedule state. No recorded outcome means the cause is unknown. Check worker logs for details." }),
      list.childElementCount ? list : "No recorded activity"));
}

export function policySection(service: string, environment: string, signal: AbortSignal, observation?: string) {
  const body = h("div", { attrs: { "aria-live": "polite" }, text: "Loading decisions…" });
  const cursors: (string | null)[] = [null];
  async function load(index: number) {
    const cursor = cursors[index] ?? null;
    body.querySelectorAll("button").forEach(button => button.disabled = true);
    try {
      const page = await policyPage(service, environment, observation, cursor, signal);
      if (signal.aborted) return;
      const c = page.config;
      const config = c
        ? `${c.enabled ? "Enabled" : "Disabled"} · Configuration revision ${c.revision} · Argo CD ${duration(c.argo)} · Kubernetes ${duration(c.kube)}`
        : page.baseline == null
          ? "Never configured. Select a baseline before evaluating manually. Both rules use built-in 30-minute defaults."
          : "Never configured. Manual evaluation is available with built-in 30-minute defaults for both rules.";
      const nav = h("div", { class: "form-actions" });
      if (index > 0) nav.append(button("Newer decisions", index - 1));
      if (page.nextAfter) {
        cursors[index + 1] = page.nextAfter;
        nav.append(button("Older decisions", index + 1));
      }
      body.replaceChildren(h("p", { text: config }),
        h("p", { class: "muted-text", text: page.baseline == null ? "No baseline selected" : "Current selection #" + page.baseline }),
        ...(!observation && page.schedule ? [scheduleSection(page, page.schedule)] : []),
        ...page.items.map((d, i) => record(d, page, index === 0 && i === 0, !!observation)),
        page.items.length ? nav : h("p", { text: "No decisions yet" }));
    } catch {
      if (!signal.aborted) body.replaceChildren("Policy history unavailable. ", button("Retry", index));
    }
  }
  function button(text: string, index: number) {
    return h("button", { class: "button button-secondary", text, attrs: { type: "button" }, on: { click: () => void load(index) } });
  }
  void load(0);
  return h("section", { class: "panel policy-history" },
    h("h3", { text: "Baseline convergence" }),
    h("p", { class: "evidence-help", text: "Report only. Decisions reflect evidence at evaluation time." }), body);
}
