// A hash router: #/, #/q/emails, #/q/emails/m/42, #/q/emails/dead.
//
// Hash routes need nothing from the server: the binary serves index.html at
// "/" and never has to guess whether an unknown path is an app route or a
// missing file.
import { useSyncExternalStore } from "react";

export type Route =
  | { name: "overview" }
  | { name: "queue"; queue: string; tab: "messages" | "dead"; message?: number };

export function parseRoute(hash: string): Route {
  const parts = hash.replace(/^#\/?/, "").split("/").filter(Boolean).map(decodeURIComponent);
  if (parts[0] === "q" && parts[1]) {
    const queue = parts[1];
    if (parts[2] === "dead") return { name: "queue", queue, tab: "dead" };
    if (parts[2] === "m" && parts[3] && /^\d+$/.test(parts[3])) return { name: "queue", queue, tab: "messages", message: Number(parts[3]) };
    return { name: "queue", queue, tab: "messages" };
  }
  return { name: "overview" };
}

export function href(r: Route): string {
  if (r.name === "overview") return "#/";
  const q = `#/q/${encodeURIComponent(r.queue)}`;
  if (r.tab === "dead") return `${q}/dead`;
  if (r.message !== undefined) return `${q}/m/${r.message}`;
  return q;
}

export function navigate(r: Route): void {
  const h = href(r);
  if (location.hash !== h) location.hash = h;
}

const subscribe = (fn: () => void) => {
  window.addEventListener("hashchange", fn);
  return () => window.removeEventListener("hashchange", fn);
};

let lastHash = "";
let lastRoute: Route = { name: "overview" };
function snapshot(): Route {
  if (location.hash !== lastHash) {
    lastHash = location.hash;
    lastRoute = parseRoute(lastHash);
  }
  return lastRoute;
}

export function useRoute(): Route {
  return useSyncExternalStore(subscribe, snapshot, () => lastRoute);
}
