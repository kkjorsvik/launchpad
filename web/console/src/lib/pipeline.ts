// External pipeline references: how a reported pipeline is named and when its link may be offered. Everything here is
// REPORTED evidence. Launchpad never fetches, previews or embeds the address, never checks that the run exists or what
// state it is in, and a link is offered only when the address is a plain HTTPS address on the very host the reporting
// system was registered with, so a report cannot point a person at another site under the pipeline's name.
import type { PipelineReference } from "../api/contract";

/** "Pipeline #42", or "team/website #42" when the pipeline gave no label. */
export function pipelineTitle(reference: PipelineReference): string {
  return reference.label ?? `${reference.repository} #${reference.number}`;
}

/** The parts of a pipeline description beyond its title, in reading order: the repository (when the title is a label), workflow and attempt. */
export function pipelineParts(reference: PipelineReference, attempt: number | undefined): string[] {
  const parts: string[] = [];
  if (reference.label) parts.push(reference.repository);
  if (reference.workflow) parts.push(`workflow ${reference.workflow}`);
  if (attempt !== undefined && attempt > 0) parts.push(`attempt ${attempt}`);
  return parts;
}

export interface SafePipelineLink {
  /** The address, normalized, HTTPS only. */
  href: string;
  /** The host the link opens, shown to the person before they follow it. */
  host: string;
}

/**
 * The address to offer, or why not. `instance` is the registered reporting installation (a host name); the address must be
 * HTTPS, carry no credentials, query or fragment, use the default port, and be on exactly that host. Anything else is shown
 * as text and never as a link.
 */
export function pipelineLink(reference: PipelineReference, instance: string): { link: SafePipelineLink } | { link: null; reason: "none" | "unsafe" | "other_host" } {
  const raw = reference.url;
  if (raw === undefined) return { link: null, reason: "none" };
  // Checked on the text as sent: parsing would quietly resolve dot segments and doubled slashes into something that looks clean.
  if (raw.length > 768 || /[\\\s]/.test(raw) || !raw.startsWith("https://") || /\/\/.*\/\/|\/\.\.?(\/|$)/.test(raw.slice("https://".length - 2))) return { link: null, reason: "unsafe" };
  let url: URL;
  try {
    url = new URL(raw);
  } catch {
    return { link: null, reason: "unsafe" };
  }
  if (url.protocol !== "https:" || url.username !== "" || url.password !== "" || url.search !== "" || url.hash !== "" || url.port !== "" || /\/\/|\/\.\.?(\/|$)|%/.test(url.pathname) || url.pathname.endsWith("/")) return { link: null, reason: "unsafe" };
  const registered = instance.trim().toLowerCase().replace(/:443$/, "");
  if (url.hostname !== registered) return { link: null, reason: "other_host" };
  return { link: { href: url.href, host: url.hostname } };
}
