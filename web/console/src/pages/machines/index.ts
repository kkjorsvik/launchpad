import type { Route } from "../../lib/router";
import type { PlatformContext } from "../platform/shared";
import { renderMachineCreate } from "./create";
import { renderMachineDetail } from "./detail";
import { renderMachineList } from "./list";

/** #/machines (inventory), #/machines/new (create), #/machines/{id} (status and management). */
export function renderMachines(root: HTMLElement, context: PlatformContext, route: Route): () => void {
  const [, machineId] = route.segments;
  if (machineId === "new") return renderMachineCreate(root, context);
  return machineId ? renderMachineDetail(root, context, machineId, route.query) : renderMachineList(root, context);
}
