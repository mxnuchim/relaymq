// The dead-letters tab's model (INTERFACE D-023): pages read from the broker,
// kept current by live events, with optimistic requeue. Pure: the view owns
// the fetching and feeds the answers in as actions.
//
// Why it is not part of the main store: the main reducer knows only what the
// event stream says, and the stream never lists dead letters that died before
// the tab opened. This list starts from the broker's own listing and is only
// ever needed while the tab is open.
import type { Cause, DeadMessage, DeadPage, WireEvent } from "./types";

export interface DeadRow {
  id: number;
  attempts: number;
  cause: Cause | "none";
  deadSince: number;
  dedupeKey?: string;
}

export interface DeadList {
  /** What to show, by ID, oldest first: the broker's own order. */
  rows: DeadRow[];
  /** The `after` for the next page; undefined once every page is loaded. */
  nextAfter?: number;
  /** True once the first page has arrived. */
  loaded: boolean;
  loading: boolean;
  error?: string;
  /** Rows taken out optimistically while their requeue is in flight, kept to put back on failure. */
  requeuing: Map<number, DeadRow>;
  /**
   * IDs requeued (by anyone) since the list was last reset. A page read
   * before the requeue happened may still list them; they are skipped.
   */
  gone: Set<number>;
  /** Bodies fetched so far. A key with an undefined value: fetched, and the broker had none. */
  bodies: Map<number, unknown>;
  /** IDs whose bodies are being fetched. */
  bodiesLoading: Set<number>;
}

export type DeadAction =
  /** Start over, from the first page (on open, and after a reconnect). */
  | { type: "reset" }
  | { type: "loading" }
  | { type: "page"; page: DeadPage }
  | { type: "failed"; message: string }
  | { type: "bodies-loading"; ids: number[] }
  | { type: "bodies"; messages: DeadMessage[]; asked: number[] }
  | { type: "bodies-failed"; ids: number[] }
  | { type: "requeue"; id: number }
  /** The broker refused for a reason that means the message is still dead. */
  | { type: "requeue-failed"; id: number }
  /** The broker accepted, or said the message was no longer dead anyway. */
  | { type: "requeue-done"; id: number }
  | { type: "event"; event: WireEvent };

export const emptyDeadList = (): DeadList => ({
  rows: [],
  loaded: false,
  loading: false,
  requeuing: new Map(),
  gone: new Set(),
  bodies: new Map(),
  bodiesLoading: new Set(),
});

export const DEAD_PAGE_SIZE = 50;

export function rowOf(m: DeadMessage): DeadRow {
  return { id: m.id, attempts: m.attempts, cause: m.cause, deadSince: Date.parse(m.dead_since), dedupeKey: m.dedupe_key };
}

/** Inserts or replaces rows, keeping ID order. */
function merge(rows: DeadRow[], add: DeadRow[]): DeadRow[] {
  if (add.length === 0) return rows;
  const byId = new Map(rows.map((r) => [r.id, r]));
  for (const r of add) byId.set(r.id, r);
  return [...byId.values()].sort((a, b) => a.id - b.id);
}

const without = <T,>(s: ReadonlySet<T>, v: T) => {
  const n = new Set(s);
  n.delete(v);
  return n;
};

export function deadReducer(s: DeadList, a: DeadAction): DeadList {
  switch (a.type) {
    case "reset":
      // Bodies never change, so the cache survives a reset.
      return { ...emptyDeadList(), bodies: s.bodies };
    case "loading":
      return { ...s, loading: true, error: undefined };
    case "page": {
      const fresh = a.page.messages.filter((m) => !s.gone.has(m.id) && !s.requeuing.has(m.id)).map(rowOf);
      let bodies = s.bodies;
      for (const m of a.page.messages)
        if (m.body !== undefined) {
          if (bodies === s.bodies) bodies = new Map(bodies);
          bodies.set(m.id, m.body);
        }
      return { ...s, rows: merge(s.rows, fresh), nextAfter: a.page.next_after, loaded: true, loading: false, error: undefined, bodies };
    }
    case "failed":
      return { ...s, loading: false, error: a.message };
    case "bodies-loading": {
      const bodiesLoading = new Set(s.bodiesLoading);
      for (const id of a.ids) bodiesLoading.add(id);
      return { ...s, bodiesLoading };
    }
    case "bodies": {
      const bodies = new Map(s.bodies);
      const bodiesLoading = new Set(s.bodiesLoading);
      // Every ID asked about is settled, even one the page no longer
      // listed (requeued meanwhile), so nothing spins forever.
      for (const id of a.asked) bodiesLoading.delete(id);
      for (const m of a.messages) {
        bodies.set(m.id, m.body);
        bodiesLoading.delete(m.id);
      }
      return { ...s, bodies, bodiesLoading };
    }
    case "bodies-failed": {
      const bodiesLoading = new Set(s.bodiesLoading);
      for (const id of a.ids) bodiesLoading.delete(id);
      return { ...s, bodiesLoading };
    }
    case "requeue": {
      const row = s.rows.find((r) => r.id === a.id);
      if (!row) return s;
      const requeuing = new Map(s.requeuing).set(a.id, row);
      return { ...s, rows: s.rows.filter((r) => r.id !== a.id), requeuing };
    }
    case "requeue-failed": {
      const row = s.requeuing.get(a.id);
      if (!row) return s;
      const requeuing = new Map(s.requeuing);
      requeuing.delete(a.id);
      // If the requeued event already arrived, someone else's requeue won:
      // the row stays gone.
      return { ...s, requeuing, rows: s.gone.has(a.id) ? s.rows : merge(s.rows, [row]) };
    }
    case "requeue-done": {
      if (!s.requeuing.has(a.id)) return s;
      const requeuing = new Map(s.requeuing);
      requeuing.delete(a.id);
      return { ...s, requeuing, gone: new Set(s.gone).add(a.id) };
    }
    case "event": {
      const e = a.event;
      if (e.type === "dead_lettered") {
        // It may have been requeued and died again: it is back.
        const row: DeadRow = { id: e.message_id, attempts: e.attempt, cause: e.cause ?? "none", deadSince: Date.parse(e.at), dedupeKey: e.dedupe_key };
        return { ...s, gone: without(s.gone, e.message_id), rows: merge(s.rows, [row]) };
      }
      if (e.type === "requeued") {
        const requeuing = s.requeuing.has(e.message_id) ? new Map(s.requeuing) : s.requeuing;
        if (requeuing !== s.requeuing) requeuing.delete(e.message_id);
        return { ...s, gone: new Set(s.gone).add(e.message_id), requeuing, rows: s.rows.filter((r) => r.id !== e.message_id) };
      }
      return s;
    }
  }
}

/** Which IDs to ask the broker for bodies when one row is opened: its page, from it onward. */
export function bodyQueryFor(id: number): { after: number; limit: number } {
  return { after: id - 1, limit: DEAD_PAGE_SIZE };
}

/** Why a message died, in a few words. */
export function causeLabel(c: DeadRow["cause"]): string {
  switch (c) {
    case "nack":
      return "nacked on its last attempt";
    case "lease_expired":
      return "lease ran out on its last attempt";
    case "manual":
      return "dead-lettered by hand";
    case "none":
      return "cause not recorded";
  }
}
