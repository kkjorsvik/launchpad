import type { DestinationSettings } from "../../api/contract";
import type { Directory } from "../../api/directory";
import { h, type Child } from "../../lib/dom";
import { buildHash } from "../../lib/router";
import { serviceHash, type ServicesContext } from "../services/shared";

export type PlatformContext = ServicesContext;

export const destinationsHash = (query?: Record<string, string | undefined>): string => buildHash(["destinations"], query);
export const destinationHash = (id: string): string => buildHash(["destinations", id]);
export const providersHash = (): string => buildHash(["providers"]);
export const machinesHash = (): string => buildHash(["machines"]);
export const machineHash = (id: string): string => buildHash(["machines", id]);

/** The kinds of platform record this console shows. Each has a different thing it must not imply. */
export type RegisteredKind = "destination" | "provider" | "machine";

const bannerCopy: Record<RegisteredKind, [string, string]> = {
  destination: [
    "Registered configuration, not discovered infrastructure.",
    "A destination here is a record an administrator registered: where a deployment for this service and environment is expected to go. Launchpad has not looked at the account, cluster or service, does not know whether it exists or is reachable, and shows no health for it. Nothing on this page came from the infrastructure itself.",
  ],
  provider: [
    "Registered configuration, not a connection test.",
    "A provider connection is settings an administrator registered. Launchpad checked their form when they were saved. It has not contacted the provider here, read the credential references, or confirmed that the connection works.",
  ],
  machine: [
    "What Launchpad has received, not the health of the pipeline.",
    "A machine identity is a credential holder that reports deployments. “Last reported” is when Launchpad last accepted an event from it. It says nothing about whether the deployments succeeded or whether the pipeline is healthy.",
  ],
};

/** Deliberately the same blue family as the registered-release banner, and unlike the purple "observed" one. */
export function registeredBanner(kind: RegisteredKind): HTMLElement {
  const [lead, rest] = bannerCopy[kind];
  return h("div", { class: "registered-banner", attrs: { role: "note" } }, h("p", null, h("strong", { text: lead }), ` ${rest}`));
}

export function statePill(on: boolean, onLabel: string, offLabel: string): HTMLElement {
  return h("span", { class: `pill ${on ? "pill-active" : "pill-muted"}`, text: on ? onLabel : offLabel });
}

/** A destination locator as stable, readable text. It identifies a target; it is not a credential and not a link. */
export function locatorText(locator: Record<string, string>): HTMLElement {
  const entries = Object.entries(locator).sort(([a], [b]) => a.localeCompare(b));
  if (entries.length === 0) return h("span", { class: "muted-text", text: "No locator recorded" });
  return h("span", { class: "locator-list" }, ...entries.map(([key, value]) => h("span", { class: "locator-entry" }, h("span", { class: "muted-text", text: `${key} ` }), h("code", { class: "locator-value", text: value }))));
}

/** The server's reduced workload labels. Never the exact locator: the account, cluster and bucket are withheld. */
export function displayLabels(display: Record<string, string>): HTMLElement {
  const entries = Object.entries(display).sort(([a], [b]) => a.localeCompare(b));
  if (entries.length === 0) return h("span", { class: "muted-text", text: "No labels" });
  return h("span", { class: "locator-list" }, ...entries.map(([key, value]) => h("span", { class: "locator-entry" }, h("span", { class: "muted-text", text: `${key} ` }), value === "" ? h("span", { class: "muted-text", text: "(bucket root)" }) : h("code", { class: "locator-value", text: value }))));
}

export function destinationSummary(settings: DestinationSettings): HTMLElement {
  return h("span", { class: "destination" }, h("span", { class: "destination-type", text: settings.destinationType }), locatorText(settings.locator));
}

export function serviceLink(directory: Directory, serviceId: string): HTMLElement {
  const known = directory.service(serviceId) !== undefined;
  return h("a", { class: "row-link", attrs: { href: serviceHash(serviceId), title: serviceId }, text: known ? directory.serviceName(serviceId) : serviceId });
}

/** The environment's name where the server told us it, with a link to what was reported there. */
export function environmentLabel(directory: Directory, environmentId: string): HTMLElement {
  const known = directory.hasEnvironmentName(environmentId);
  return h("span", { text: directory.environmentName(environmentId), attrs: { title: known ? environmentId : "Not in the environment names Launchpad returned; showing the ID" } });
}

export function pageIntro(text: Child): HTMLElement {
  return h("p", { class: "page-intro" }, text);
}
