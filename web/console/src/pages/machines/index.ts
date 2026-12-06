import type { Route } from "../../lib/router";
import type { PlatformContext } from "../platform/shared";
import { renderMachineDetail } from "./detail";
import { renderMachineList } from "./list";

/** #/machines (reporting status) and #/machines/{machineId} (grants and credential metadata). */
export function renderMachines(root: HTMLElement, context: PlatformContext, route: Route): () => void {
  const [, machineId] = route.segments;
  return machineId ? renderMachineDetail(root, context, machineId) : renderMachineList(root);
}
