import type { Directory } from "../../api/directory";
import type { Route } from "../../lib/router";
import { renderDeploymentDetail } from "./detail";
import { renderDeploymentList } from "./list";

export interface DeploymentsContext {
  directory: Directory;
  role: "admin" | "member";
  navigate: (hash: string) => void;
}

/**
 * Renders the Deployments area for a route like `#/deployments` or
 * `#/deployments/<id>`. Returns a disposer that cancels in-flight requests.
 */
export function renderDeployments(root: HTMLElement, context: DeploymentsContext, route: Route): () => void {
  const id = route.segments[1];
  if (id) return renderDeploymentDetail(root, { directory: context.directory, role: context.role }, id);
  return renderDeploymentList(root, context, route.query);
}
