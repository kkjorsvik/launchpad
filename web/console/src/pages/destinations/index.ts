import type { Route } from "../../lib/router";
import type { PlatformContext } from "../platform/shared";
import { renderDestinationDetail } from "./detail";
import { renderDestinationList } from "./list";

/** #/destinations (inventory) and #/destinations/{bindingId} (settings and history). */
export function renderDestinations(root: HTMLElement, context: PlatformContext, route: Route): () => void {
  const [, bindingId] = route.segments;
  return bindingId ? renderDestinationDetail(root, context, bindingId) : renderDestinationList(root, context, route.query);
}
