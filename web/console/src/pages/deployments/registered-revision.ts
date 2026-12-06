import type { ObservationRun } from "../../api/contract";
import { getServiceDestinationRevision } from "../../api/data";
import { ApiError } from "../../api/errors";
import { h } from "../../lib/dom";
import { time } from "../../ui/components";
import { displayLabels, statePill } from "../platform/shared";

/**
 * The registered destination exactly as it was at the revision the observation
 * recorded, from the exact-revision read. This is the only destination lookup an
 * observation page makes: it never asks for the current binding, never lists the
 * service's destinations, and never falls back to anything else when the exact
 * revision cannot be read. An observation that references no binding makes no
 * request, because "no reference" is a recorded fact, not a gap to fill.
 *
 * What it shows is registered configuration as it was then. It says nothing about
 * what the report claims, whether the infrastructure exists, or what is running.
 */
export function registeredRevision(run: ObservationRun, signal: AbortSignal): HTMLElement {
  const reference = run.derived.binding.reference;
  const host = h("div", { class: "registered-revision" });
  if (reference === null) {
    host.append(h("span", { class: "muted-text", text: "This report did not reference a registered destination, so none is shown. Launchpad did not look one up." }));
    return host;
  }
  host.append(h("span", { class: "muted-text", text: `Loading registered revision ${reference.revision}…`, attrs: { role: "status" } }));
  void getServiceDestinationRevision(run.derived.serviceId, reference.id, reference.revision, signal).then(
    (destination) => {
      if (signal.aborted) return;
      host.replaceChildren(
        h("div", { class: "revision-line" }, h("strong", { text: `Revision ${destination.revision}` }), " ", statePill(destination.enabled, "Enabled", "Disabled"), h("span", { class: "muted-text" }, " at that revision, recorded ", time(destination.revisionCreatedAt))),
        h("div", { class: "destination" }, h("span", { class: "destination-type", text: destination.destinationType }), displayLabels(destination.display)),
        h("p", { class: "field-hint", text: "Registered configuration as it was at this exact revision, not today's. These are labels only: the account, cluster and bucket are withheld, and Launchpad has not verified the infrastructure." }),
      );
    },
    (error: unknown) => {
      if (signal.aborted || (error instanceof DOMException && error.name === "AbortError")) return;
      const gone = error instanceof ApiError && error.status === 404;
      host.replaceChildren(
        h(
          "span",
          { class: "muted-text", attrs: { role: "status" } },
          gone
            ? `Revision ${reference.revision} of this destination cannot be shown: it does not exist, or you cannot see it. The current destination is deliberately not shown in its place.`
            : `Revision ${reference.revision} of this destination could not be loaded. Reload to try again. The current destination is deliberately not shown in its place.`,
        ),
      );
    },
  );
  return host;
}
