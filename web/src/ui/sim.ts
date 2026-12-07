// React bindings for the simulation, and the open state of its panel, which
// several places open: the top bar, the empty state, the leftover notice.
import { useSyncExternalStore } from "react";
import type { ConsumerMode, SimView } from "../sim/engine";
import { getPrevious, simulation, subscribePrevious } from "../sim/session";
import type { Previous } from "../sim/record";

export const useSimView = (): SimView => useSyncExternalStore(simulation.subscribe, simulation.getView);

/** This tab's mode for a simulated consumer, or undefined if this tab does not run it. */
export function useSimMode(queue: string, id: string): ConsumerMode | undefined {
  return useSyncExternalStore(simulation.subscribe, () => {
    const v = simulation.getView();
    return v.queue === queue ? v.workers.find((w) => w.id === id)?.mode : undefined;
  });
}

export const usePrevious = (): Previous => useSyncExternalStore(subscribePrevious, getPrevious);

let open = false;
const subs = new Set<() => void>();
const subscribe = (fn: () => void) => {
  subs.add(fn);
  return () => subs.delete(fn);
};
export function setSimPanel(next: boolean): void {
  if (open === next) return;
  open = next;
  subs.forEach((f) => f());
}
export const useSimPanelOpen = (): boolean => useSyncExternalStore(subscribe, () => open);
