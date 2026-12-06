import type { Route } from "../../lib/router";
import { renderServiceCreate } from "./create";
import { renderServiceDetail } from "./detail";
import { renderServiceList } from "./list";
import { renderReleaseDetail } from "./release";
import type { ServicesContext } from "./shared";

export type { ServicesContext };

/**
 * Renders the Services area:
 *   #/services                                  the catalog
 *   #/services/new                              register a service (administrators)
 *   #/services/{id}                             one service
 *   #/services/{id}/releases/{releaseId}        one registered release
 * Returns a disposer that cancels in-flight requests.
 */
export function renderServices(root: HTMLElement, context: ServicesContext, route: Route): () => void {
  const [, serviceId, third, releaseId] = route.segments;
  if (serviceId && third === "releases" && releaseId) return renderReleaseDetail(root, context, serviceId, releaseId);
  if (serviceId === "new") return renderServiceCreate(root, context);
  if (serviceId) return renderServiceDetail(root, context, serviceId);
  return renderServiceList(root, context, route.query);
}
