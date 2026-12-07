// What a simulation leaves behind in localStorage, so the next visit can
// explain the sandbox instead of making it look stuck (D-024).
//
// A running simulation writes a heartbeat every two seconds. When its tab
// closes it writes closedAt and how many leases it gave back. From that, a
// later page load can tell three cases apart:
//   - nothing ran, or it was stopped by hand: nothing to say;
//   - it is still running in another tab: say so, and do not start a second
//     one with the same consumer names;
//   - its tab went away mid-run: explain what is left in the sandbox.
// Pure: storage and the clock are passed in.

export const RECORD_KEY = "relaymq.sim.run";
export const SETTINGS_KEY = "relaymq.sim.settings";
export const HEARTBEAT_MS = 2000;
/** Three missed heartbeats and the other tab is taken to be gone. */
export const STALE_MS = 6000;

export interface SimRecord {
  /** Which tab wrote it, so a tab never mistakes its own run for another's. */
  tab: string;
  queue: string;
  startedAt: number;
  beatAt: number;
  /** Set on pagehide. Missing on a stale record means the tab died without one (a crash, a kill). */
  closedAt?: number;
  /** Leases the tab gave back with a keepalive nack as it closed. */
  returned?: number;
}

export type Previous =
  | { kind: "none" }
  | { kind: "elsewhere"; record: SimRecord }
  | { kind: "closed"; record: SimRecord };

type Storage = Pick<globalThis.Storage, "getItem" | "setItem" | "removeItem">;

export function readRecord(storage: Storage): SimRecord | undefined {
  try {
    const raw = storage.getItem(RECORD_KEY);
    if (!raw) return undefined;
    const r = JSON.parse(raw) as Partial<SimRecord>;
    if (typeof r.tab !== "string" || typeof r.queue !== "string" || typeof r.startedAt !== "number" || typeof r.beatAt !== "number") return undefined;
    return r as SimRecord;
  } catch {
    // Private mode, a full quota or a hand-edited value: there is simply no record.
    return undefined;
  }
}

export function writeRecord(storage: Storage, r: SimRecord): void {
  try {
    storage.setItem(RECORD_KEY, JSON.stringify(r));
  } catch {
    // Not being able to remember a run is no reason to stop it.
  }
}

export function clearRecord(storage: Storage): void {
  try {
    storage.removeItem(RECORD_KEY);
  } catch {
    // As above.
  }
}

export function classify(r: SimRecord | undefined, tab: string, now: number): Previous {
  if (!r || r.tab === tab) return { kind: "none" };
  if (r.closedAt === undefined && now - r.beatAt < STALE_MS) return { kind: "elsewhere", record: r };
  return { kind: "closed", record: r };
}
