// The app's single store and live client, and the hooks components use to
// read them.
import { useRef, useSyncExternalStore } from "react";
import { Store } from "../data/store";
import { LiveClient } from "../data/client";
import type { AppState } from "../data/state";

const PAYLOADS_KEY = "relaymq.showPayloads";

function readPref(key: string): boolean {
  try {
    return localStorage.getItem(key) === "1";
  } catch {
    return false;
  }
}

export const store = new Store(Date.now(), undefined, readPref(PAYLOADS_KEY));
export const client = new LiveClient(store, readPref(PAYLOADS_KEY));

let started = false;
export function startLive(): void {
  if (started) return;
  started = true;
  client.start();
}

export function setShowPayloads(on: boolean): void {
  try {
    localStorage.setItem(PAYLOADS_KEY, on ? "1" : "0");
  } catch {
    // private mode: the choice lasts for this tab only
  }
  client.setIncludeBodies(on);
}

/**
 * Reads a slice of the state. The selector runs only when the state object
 * changes, and its result is reused until then, so a selector that builds a
 * new array does not re-render on every unrelated flush as long as `isEqual`
 * says the result is the same.
 */
export function useStore<T>(select: (s: AppState) => T, deps: readonly unknown[], isEqual: (a: T, b: T) => boolean = Object.is): T {
  // `deps` lists everything the selector reads besides the state (a prop, the
  // time), as with useMemo: a change re-runs it even if the state is the
  // same. Leaving one out shows the previous value: a page for one queue
  // would keep showing another's (LEARNINGS 2026-12-04). It comes second so
  // react-hooks/exhaustive-deps checks it (eslint.config.js, additionalHooks).
  const cache = useRef<{ state: AppState; deps: readonly unknown[]; value: T } | null>(null);
  const get = () => {
    const state = store.getState();
    const c = cache.current;
    if (c && c.state === state && sameDeps(c.deps, deps)) return c.value;
    const value = select(state);
    if (c && isEqual(c.value, value)) {
      cache.current = { state, deps, value: c.value };
      return c.value;
    }
    cache.current = { state, deps, value };
    return value;
  };
  return useSyncExternalStore(store.subscribe, get, get);
}

const sameDeps = (a: readonly unknown[], b: readonly unknown[]) => a.length === b.length && a.every((v, i) => Object.is(v, b[i]));

export const shallowArrayEqual = <T,>(a: readonly T[], b: readonly T[]) =>
  a.length === b.length && a.every((x, i) => Object.is(x, b[i]));

// --- one shared clock ------------------------------------------------------
//
// Countdowns ("retrying in 4s") need the time. One interval per clock rate,
// shared by every subscriber, rather than one timer per countdown on screen.

class Clock {
  now = Date.now();
  private subs = new Set<() => void>();
  private timer: ReturnType<typeof setInterval> | null = null;
  constructor(private readonly period: number) {}

  // The timer runs only while someone is listening, and restarts when a
  // listener comes back. (StrictMode subscribes, unsubscribes and
  // subscribes again, so a clock must survive dropping to zero.)
  subscribe = (fn: () => void) => {
    this.subs.add(fn);
    if (this.timer === null) {
      this.now = Date.now();
      this.timer = setInterval(() => {
        this.now = Date.now();
        for (const f of this.subs) f();
      }, this.period);
    }
    return () => {
      this.subs.delete(fn);
      if (this.subs.size === 0 && this.timer !== null) {
        clearInterval(this.timer);
        this.timer = null;
      }
    };
  };
  get = () => this.now;
}

const clocks = new Map<number, Clock>();

/** The current time, updated every `period` ms (default 1s). */
export function useNow(period = 1000): number {
  let c = clocks.get(period);
  if (!c) clocks.set(period, (c = new Clock(period)));
  return useSyncExternalStore(c.subscribe, c.get, c.get);
}
