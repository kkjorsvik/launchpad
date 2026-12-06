import type { Route } from "../../lib/router";
import type { PlatformContext } from "../platform/shared";
import { renderProviderCreate, renderProviderEdit } from "./form";
import { renderProviderList } from "./list";

/** #/providers (inventory), #/providers/new, #/providers/{id}/edit. */
export function renderProviders(root: HTMLElement, context: PlatformContext, route: Route): () => void {
  const [, id, action] = route.segments;
  if (id === "new") return renderProviderCreate(root, context);
  if (id && action === "edit") return renderProviderEdit(root, context, id);
  return renderProviderList(root, context);
}
