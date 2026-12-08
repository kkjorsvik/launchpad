#!/usr/bin/env node
// Capture console screenshots from a running, seeded DEMONSTRATION installation with headless Chromium and real
// device emulation (fixed viewport, light or dark, narrow phone width).
//
//   node scripts/demo/shots.mjs --state <state dir> --out <directory> [--set readme|extended|all] [--audit <axe.min.js>]
//
// With --audit, each page is also checked with axe-core (the file you name; nothing is added to this repository) and for
// horizontal overflow, and the findings are written to <directory>/audit.json. No image is written in that mode.

// Normally run for you by `scripts/demo/demo.sh shots`. Before writing each image it checks the rendered page text
// for the generated passwords and issued credential secrets and refuses to save the image if one is there.
import { spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { client, loadState, signIn } from "./lib/api.mjs";
import { buildExtendedShotSpecs, buildShotSpecs, forbiddenStrings } from "./lib/shots-spec.mjs";

const args = process.argv.slice(2);
const opt = (name, fallback) => (args.includes(name) ? args[args.indexOf(name) + 1] : fallback);
const stateDir = opt("--state");
const outDir = opt("--out");
const set = opt("--set", "readme");
const axePath = opt("--audit");
const audit = [];
if (!stateDir || !outDir || !["readme", "extended", "all"].includes(set)) {
  console.error("usage: shots.mjs --state <state dir> --out <directory> [--set readme|extended|all]");
  process.exit(64);
}
const state = loadState(path.resolve(stateDir));
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

function findChromium() {
  const candidates = [process.env.CHROMIUM, "chromium", "chromium-browser", "google-chrome-stable", "google-chrome"].filter(Boolean);
  for (const name of candidates) {
    for (const dir of name.includes("/") ? [""] : (process.env.PATH ?? "").split(path.delimiter)) {
      const full = name.includes("/") ? name : path.join(dir, name);
      try { fs.accessSync(full, fs.constants.X_OK); return full; } catch { /* keep looking */ }
    }
  }
  throw new Error("no Chromium or Chrome found; install one or set CHROMIUM=/path/to/chromium");
}

// ---- gather the IDs the pages need, from the installation itself ------------------------------------------------------
const seeded = state.read("seed-ids.json", null);
if (!seeded) throw new Error("this installation has not been seeded: run `demo.sh seed` first");
const sessions = { admin: await signIn(state, "avery"), member: await signIn(state, "morgan"), viewer: await signIn(state, "riley") };
const admin = client(state.base, { session: sessions.admin });
const firstObservation = async (query) => {
  const items = await admin.items(`/v1/deployment-observations?${query}&limit=1`);
  if (!items[0]) throw new Error(`no observation for ${query}`);
  return items[0].id;
};
const allRuns = await admin.items("/v1/deployment-observations?limit=100");
const findRun = (label, predicate) => {
  const run = allRuns.find(predicate);
  if (!run) throw new Error(`no observation for ${label}`);
  return run.id;
};
const ids = {
  retriedObservation: findRun("a retried run (attempt 2)", (r) => r.reported.run.attempt === 2),
  firstAttemptObservation: findRun("the failed first attempt", (r) => r.reported.run.attempt === 1 && r.derived.state === "failed" && r.reported.run.reference),
  historicalObservation: findRun("a report without a pipeline reference", (r) => !r.reported.run.reference),
  githubObservation: findRun("a GitHub Actions report with a pipeline reference", (r) => r.identity.source.system === "github-actions" && r.reported.run.reference),

  services: seeded.ids.services,
  environments: seeded.ids.environments,
  teams: seeded.teamIds,
  machines: seeded.machineIds,
  scenarios: seeded.scenarioMachines,
  rolledBackObservation: await firstObservation("state=rolled_back"),
  failedObservation: await firstObservation("state=failed"),
  disputedObservation: await firstObservation("state=disputed"),
};
const specs = [...(set !== "extended" ? buildShotSpecs(ids) : []), ...(set !== "readme" ? buildExtendedShotSpecs(ids) : [])];
const forbidden = forbiddenStrings(state, state.read("machine-secrets.json", {}));

// ---- headless Chromium over the DevTools protocol ----------------------------------------------------------------------------
const profile = fs.mkdtempSync(path.join(os.tmpdir(), "lp-demo-shots-"));
const flags = ["--headless=new", "--disable-gpu", "--hide-scrollbars", "--remote-debugging-port=0", `--user-data-dir=${profile}`, ...(process.env.LAUNCHPAD_DEMO_CHROMIUM_FLAGS ?? "").split(" ").filter(Boolean), "about:blank"];
const chrome = spawn(findChromium(), flags, { stdio: "ignore" });
let ws;
try {
  let port;
  for (let i = 0; i < 100 && !port; i++) {
    try { port = fs.readFileSync(path.join(profile, "DevToolsActivePort"), "utf8").split("\n")[0]; } catch { await sleep(100); }
  }
  if (!port) throw new Error("Chromium did not start (in a container or as root, set LAUNCHPAD_DEMO_CHROMIUM_FLAGS=--no-sandbox)");
  const target = (await (await fetch(`http://127.0.0.1:${port}/json/list`)).json()).find((t) => t.type === "page");
  ws = new WebSocket(target.webSocketDebuggerUrl);
  await new Promise((resolve, reject) => { ws.onopen = resolve; ws.onerror = reject; });
  let nextId = 0;
  const waiting = new Map();
  ws.onmessage = (m) => {
    const d = JSON.parse(m.data);
    if (d.id && waiting.has(d.id)) { waiting.get(d.id)(d); waiting.delete(d.id); }
  };
  const send = (method, params = {}) => new Promise((resolve) => { const id = ++nextId; waiting.set(id, resolve); ws.send(JSON.stringify({ id, method, params })); });
  const KEYS = { Tab: 9, Enter: 13, Escape: 27, " ": 32 };
  const press = async (key, shift = false) => {
    const base = { key, code: key === " " ? "Space" : key, windowsVirtualKeyCode: KEYS[key], modifiers: shift ? 8 : 0 };
    await send("Input.dispatchKeyEvent", { type: "keyDown", ...base });
    await send("Input.dispatchKeyEvent", { type: "keyUp", ...base });
  };
  const evaluate = (expression) => send("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
  await send("Network.enable");
  await send("Page.enable");
  fs.mkdirSync(outDir, { recursive: true });

  for (const spec of specs) {
    const jar = sessions[spec.as];
    for (const [name, value] of Object.entries(jar)) {
      await send("Network.setCookie", { name, value, url: state.base, httpOnly: name === "launchpad_session", sameSite: name === "launchpad_session" ? "Lax" : "Strict" });
    }
    await send("Emulation.setDeviceMetricsOverride", { width: spec.w, height: spec.h, deviceScaleFactor: 1, mobile: !!spec.mobile });
    await send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: spec.scheme }] });
    // Load once to store the theme preference, then load the real page (a hash-only change would not re-read it).
    await send("Page.navigate", { url: `${state.base}/console/` });
    await sleep(700);
    await send("Runtime.evaluate", { expression: `localStorage.setItem('launchpad.console.theme','${spec.scheme}'); localStorage.removeItem('launchpad.console.nav')` });
    await send("Page.navigate", { url: "about:blank" });
    await sleep(250);
    await send("Page.navigate", { url: `${state.base}/console/${spec.hash}` });
    await sleep(2200);
    if (spec.js) { await evaluate(spec.js); await sleep(400); }
    // Scripted interaction before the capture: { key, times?, shift? }, { click: selector }, { wait: ms }.
    for (const step of spec.steps ?? []) {
      if (step.key) for (let i = 0; i < (step.times ?? 1); i += 1) await press(step.key, !!step.shift);
      else if (step.click) await evaluate(`document.querySelector(${JSON.stringify(step.click)}).click()`);
      await sleep(step.wait ?? 300);
    }
    if (spec.full) {
      const metrics = await send("Page.getLayoutMetrics");
      const height = Math.min(Math.ceil(metrics.result.cssContentSize.height), spec.maxHeight ?? 4000);
      await send("Emulation.setDeviceMetricsOverride", { width: spec.w, height, deviceScaleFactor: 1, mobile: !!spec.mobile });
      await sleep(400);
    }
    if (axePath) {
      await evaluate(fs.readFileSync(axePath, "utf8"));
      const result = await evaluate(`(async () => {
        const out = await axe.run(document, { resultTypes: ["violations"] });
        const wide = [...document.querySelectorAll("body *")].filter((el) => { const r = el.getBoundingClientRect(); return r.width > 0 && r.right > window.innerWidth + 1 && !el.closest("[hidden], .visually-hidden, #nav-backdrop") && getComputedStyle(el).position !== "fixed"; }).slice(0, 5).map((el) => el.tagName.toLowerCase() + "." + String(el.className).split(" ")[0]);
        return { violations: out.violations.map((v) => ({ id: v.id, impact: v.impact, help: v.help, nodes: v.nodes.length, sample: v.nodes.slice(0, 3).map((n) => n.target.join(" ")), contrast: v.id === "color-contrast" ? v.nodes.map((n) => { const d = n.any?.[0]?.data ?? {}; return [d.fgColor, d.bgColor, d.contrastRatio, d.expectedContrastRatio, n.target.join(" ").slice(0, 70)].join("|"); }) : undefined })), overflowX: document.documentElement.scrollWidth > window.innerWidth + 1, overflowing: wide, focus: document.activeElement ? document.activeElement.tagName.toLowerCase() : null };
      })()`);
      audit.push({ spec: spec.name, as: spec.as, scheme: spec.scheme, width: spec.w, ...result.result?.result?.value });
      continue;
    }
    const text = (await send("Runtime.evaluate", { expression: "document.body.innerText", returnByValue: true })).result?.result?.value ?? "";
    const leaked = forbidden.find((value) => text.includes(value));
    if (leaked) throw new Error(`${spec.name}: the page shows a generated secret; refusing to save it`);
    const shot = await send("Page.captureScreenshot", { format: "png" });
    fs.writeFileSync(path.join(outDir, `${spec.name}.png`), Buffer.from(shot.result.data, "base64"));
    console.log(`wrote ${path.join(outDir, `${spec.name}.png`)}`);
  }
  if (axePath) {
    fs.writeFileSync(path.join(outDir, "audit.json"), JSON.stringify(audit, null, 2));
    const bad = audit.filter((a) => a.violations?.length || a.overflowX);
    console.log(`audited ${audit.length} pages: ${bad.length} with findings`);
  }
} finally {
  try { ws?.close(); } catch { /* already closed */ }
  chrome.kill();
  await sleep(300);
  try { fs.rmSync(profile, { recursive: true, force: true, maxRetries: 5 }); } catch { /* best effort */ }
}
