import type { Route } from "../../lib/router";
import type { PlatformContext } from "../platform/shared";
import { renderDestinationDetail } from "./detail";
import { renderDestinationCreate, renderDestinationRevise } from "./form";
import { renderDestinationList } from "./list";

/**
 * #/destinations                  inventory
 * #/destinations/new              register one (administrators; ?service_id= and ?environment_id= preselect)
 * #/destinations/{id}             settings and history
 * #/destinations/{id}/edit        revise it
 */
export function renderDestinations(root: HTMLElement, context: PlatformContext, route: Route): () => void {
  const [, bindingId, action] = route.segments;
  if (bindingId === "new") return renderDestinationCreate(root, context, route.query);
  if (bindingId && action === "edit") return renderDestinationRevise(root, context, bindingId);
  return bindingId ? renderDestinationDetail(root, context, bindingId) : renderDestinationList(root, context, route.query);
}
