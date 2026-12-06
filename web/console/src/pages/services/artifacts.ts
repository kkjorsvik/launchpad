import type { RegisteredArtifact } from "../../api/contract";
import { h } from "../../lib/dom";
import { humanize, shortDigest } from "../../lib/format";
import { identifier } from "../../ui/components";
import { facts } from "../../ui/evidence";

const typeLabels: Record<string, string> = { "oci-image": "OCI image", "static-bundle": "Static bundle" };

/** Known types get a friendly name; a type added by a newer server still renders as-is. */
export function artifactTypeLabel(type: string): string {
  return typeLabels[type] ?? type;
}

/** Locator fields the API defines per type (platform/api/releases.md), in display order. */
const locatorFields: Record<string, readonly (readonly [string, string])[]> = {
  "oci-image": [["registry", "Registry"], ["repository", "Repository"]],
  "static-bundle": [["bucket", "Bucket"], ["key", "Object key"], ["version_id", "Object version"]],
};

/**
 * registry/repository@digest, assembled only from recorded identity fields.
 * It names the artifact precisely; it is not a statement that the artifact exists
 * or that Launchpad can reach it.
 */
export function pinnedReference(artifact: RegisteredArtifact): string | null {
  if (artifact.type !== "oci-image") return null;
  const { registry, repository } = artifact.locator;
  return registry && repository ? `${registry}/${repository}@${artifact.digest}` : null;
}

function locatorRows(artifact: RegisteredArtifact): [string, HTMLElement | string][] {
  const known = locatorFields[artifact.type] ?? [];
  const rows: [string, HTMLElement | string][] = [];
  const seen = new Set<string>();
  for (const [key, label] of known) {
    const value = artifact.locator[key];
    seen.add(key);
    if (value !== undefined) rows.push([label, h("code", { class: "locator-value", text: value })]);
  }
  // Fields outside the known set are shown, not hidden, so nothing a server returns is silently dropped.
  for (const key of Object.keys(artifact.locator).sort()) {
    if (!seen.has(key)) rows.push([humanize(key), h("code", { class: "locator-value", text: artifact.locator[key] ?? "" })]);
  }
  return rows;
}

/** One immutable artifact of a release. Everything shown was recorded at registration. */
export function artifactCard(artifact: RegisteredArtifact, headingLevel: "h4" | "h3" = "h4"): HTMLElement {
  const locator = locatorRows(artifact);
  const reference = pinnedReference(artifact);
  const rows: [string, HTMLElement | string | null][] = [
    ["Artifact ID", identifier(artifact.id)],
    ["Digest", identifier(artifact.digest, "digest")],
    ["Media type", artifact.mediaType ? h("code", { text: artifact.mediaType }) : h("span", { class: "muted-text", text: "Not recorded" })],
  ];
  if (locator.length === 0) {
    rows.push(["Location", h("span", { class: "muted-text", text: "Not recorded. This artifact was registered before locations were stored, and Launchpad does not guess one." })]);
  } else {
    rows.push(...locator);
  }
  if (reference) rows.push(["Pinned reference", h("span", { class: "identifier" }, h("code", { class: "locator-value", text: reference }))]);

  return h(
    "article",
    { class: "artifact-card", attrs: { "data-artifact-type": artifact.type } },
    h("header", { class: "artifact-card-header" }, h(headingLevel, { class: "artifact-card-title", text: artifact.name }), h("span", { class: "artifact-type-tag", text: artifactTypeLabel(artifact.type) })),
    facts(rows),
  );
}

/** A compact one-line-per-artifact summary for tables. */
export function artifactSummary(artifacts: readonly RegisteredArtifact[]): HTMLElement {
  if (artifacts.length === 0) return h("span", { class: "muted-text", text: "None" });
  const wrap = h("span", { class: "release-claim" });
  for (const artifact of artifacts) {
    wrap.append(
      h("span", { class: "claim-line" }, h("span", { class: "artifact-name", text: artifact.name }), h("span", { class: "muted-text", text: ` ${artifactTypeLabel(artifact.type)} ` }), h("code", { text: shortDigest(artifact.digest), attrs: { title: artifact.digest } })),
    );
  }
  return wrap;
}
