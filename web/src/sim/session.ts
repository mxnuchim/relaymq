// The one simulation for this tab, wired to the browser: the real API
// client, the page lifecycle and localStorage. Everything with logic in it
// lives in engine.ts and record.ts, which are tested without a browser.

import { api } from "../data/api";
import { clampSettings, DEFAULT_SETTINGS, SIM_QUEUE, Simulation, type SimSettings } from "./engine";
import { classify, clearRecord, HEARTBEAT_MS, readRecord, SETTINGS_KEY, STALE_MS, writeRecord, type Previous, type SimRecord } from "./record";

/** Names this tab in the shared record. Not crypto.randomUUID: that needs a secure context, and a LAN address is not one. */
const tab = Math.random().toString(36).slice(2, 10);
const storage = window.localStorage;

function loadSettings(): SimSettings {
  try {
    const raw = storage.getItem(SETTINGS_KEY);
    if (raw) return clampSettings(JSON.parse(raw) as Partial<SimSettings>);
  } catch {
    // Unreadable settings: start from the defaults.
  }
  return DEFAULT_SETTINGS;
}

export const simulation = new Simulation(
  api,
  {
    // Monotonic like performance.now(), but on the same scale as Date.now(),
    // so the UI can work out elapsed time from useNow() without calling a
    // clock during render.
    now: () => performance.timeOrigin + performance.now(),
    setTimeout: (fn, ms) => window.setTimeout(fn, ms),
    clearTimeout: (h) => window.clearTimeout(h as number),
  },
  Math.random,
  loadSettings(),
  SIM_QUEUE,
);

// ---- what an earlier or another tab left behind --------------------------------

let previous: Previous = classify(readRecord(storage), tab, Date.now());
const previousSubs = new Set<() => void>();
function setPrevious(p: Previous): void {
  if (p.kind === previous.kind && (p.kind === "none" || (previous.kind !== "none" && p.record.beatAt === previous.record.beatAt && p.record.closedAt === previous.record.closedAt))) return;
  previous = p;
  previousSubs.forEach((f) => f());
}
export const getPrevious = (): Previous => previous;
export const subscribePrevious = (fn: () => void): (() => void) => {
  previousSubs.add(fn);
  return () => previousSubs.delete(fn);
};
/** Forget a run that ended in an earlier tab. A run still going elsewhere cannot be dismissed. */
export function dismissPrevious(): void {
  if (previous.kind !== "closed") return;
  clearRecord(storage);
  setPrevious({ kind: "none" });
}
const reclassify = () => {
  if (simulation.getView().status === "idle") setPrevious(classify(readRecord(storage), tab, Date.now()));
};
// Another tab's heartbeat or goodbye arrives as a storage event; a tab that
// died without a goodbye only shows as heartbeats that stop, so look again
// now and then while one is believed to be running.
window.addEventListener("storage", (e) => {
  if (e.key === null || e.key === "relaymq.sim.run") reclassify();
});
window.setInterval(() => {
  if (previous.kind === "elsewhere") reclassify();
}, STALE_MS / 2);

// ---- this tab's own run ---------------------------------------------------------

let own: SimRecord | undefined;
let beat: number | undefined;
let leaving = false;
let savedSettings = simulation.getView().settings;
/** Set when a pagehide stopped the run, for the page coming back from the back-forward cache. */
let stoppedByLeaving: number | undefined;

simulation.subscribe(() => {
  const v = simulation.getView();
  if (v.settings !== savedSettings) {
    savedSettings = v.settings;
    try {
      storage.setItem(SETTINGS_KEY, JSON.stringify(v.settings));
    } catch {
      // Settings simply will not survive a reload.
    }
  }
  if (v.status === "running" && !own) {
    const now = Date.now();
    own = { tab, queue: v.queue, startedAt: now, beatAt: now };
    writeRecord(storage, own);
    beat = window.setInterval(() => {
      if (!own) return;
      own = { ...own, beatAt: Date.now() };
      writeRecord(storage, own);
    }, HEARTBEAT_MS);
    setPrevious({ kind: "none" });
  } else if (v.status === "idle" && own) {
    window.clearInterval(beat);
    // A run stopped by hand (or on its own) leaves nothing to explain. One
    // stopped by the page going away keeps its record: pagehide rewrites it.
    if (!leaving) clearRecord(storage);
    own = undefined;
  }
});

window.addEventListener("pagehide", () => {
  if (simulation.getView().status === "idle") return;
  leaving = true;
  const mine = own;
  const returned = simulation.pagehide();
  if (mine) writeRecord(storage, { ...mine, beatAt: Date.now(), closedAt: Date.now(), returned });
  stoppedByLeaving = returned;
});

window.addEventListener("pageshow", (e) => {
  if (!e.persisted) return;
  // Back from the back-forward cache: this page is alive again, but its
  // simulation stopped when it was hidden. Say so once, then forget it.
  leaving = false;
  if (stoppedByLeaving !== undefined) {
    clearRecord(storage);
    pageshowListeners.forEach((f) => f(stoppedByLeaving!));
    stoppedByLeaving = undefined;
  }
});
const pageshowListeners = new Set<(returned: number) => void>();
/** Called when the page returns from the back-forward cache with a run it had to stop. */
export function onResumedAfterLeaving(fn: (returned: number) => void): () => void {
  pageshowListeners.add(fn);
  return () => pageshowListeners.delete(fn);
}
