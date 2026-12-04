// Whether the OS asks for reduced motion, live: changing the setting while
// the page is open switches the topology to its reduced version at once.
import { useSyncExternalStore } from "react";

const QUERY = "(prefers-reduced-motion: reduce)";

function media(): MediaQueryList | null {
  return typeof window !== "undefined" && typeof window.matchMedia === "function" ? window.matchMedia(QUERY) : null;
}

const subscribe = (fn: () => void) => {
  const m = media();
  m?.addEventListener("change", fn);
  return () => m?.removeEventListener("change", fn);
};

const get = () => media()?.matches ?? false;

export function usePrefersReducedMotion(): boolean {
  return useSyncExternalStore(subscribe, get, () => false);
}
