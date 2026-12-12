// The pure reducer: (state, actions) => state. Independent of React.
//
// It folds snapshots and events into the view state and implements the
// catch-up protocol from the README ("Live events"):
//
//   1. open the stream first; 2. then read the snapshots;
//   3. per queue, skip streamed events with seq <= the snapshot's seq;
//   4. a gap in a queue's seq means events were missed: refetch that queue;
//   5. on reconnect, do 2–4 again. There is no resume-from-cursor.
//
// Purity: the input state is never mutated. For speed it works on a *batch*
// of actions (one animation frame's worth) and copies each container it
// touches once per batch, not once per event. At 2,000 events/s that is the
// difference between ~60 copies a second and ~2,000. `reduce(s, [a])` is the
// one-action form the tests use.

import type { QueueSnapshot, WireEvent } from "./types";
import type { EndReason } from "./sse";
import {
  emptySeries,
  emptyStats,
  MAX_CONSUMERS_PER_QUEUE,
  MAX_PENDING,
  MAX_STEPS,
  MAX_TRACKS_PER_QUEUE,
  SERIES_SECONDS,
  type AppState,
  type ConsumerView,
  type MessageTrack,
  type MsgState,
  type QueueView,
  type Series,
  type Step,
} from "./state";

export type Action =
  /** A connection attempt is starting. */
  | { type: "conn/connecting"; at: number }
  /** The stream is open; events will now buffer until the snapshot. */
  | { type: "conn/open"; at: number; startedAt?: string; includeBodies: boolean }
  /** The stream ended; the client will retry at retryAt. */
  | { type: "conn/end"; at: number; reason: EndReason; detail?: string; retryAt: number }
  /** The broker's start time, read from /healthz (it may arrive after conn/open). */
  | { type: "conn/health"; at: number; startedAt: string }
  /** One streamed event. */
  | { type: "event"; event: WireEvent }
  /** Every queue's snapshot, read after the stream opened (protocol step 2). */
  | { type: "snapshot"; at: number; queues: QueueSnapshot[] }
  /** One queue's snapshot, read after a gap (protocol step 4). */
  | { type: "queue-snapshot"; at: number; queue: QueueSnapshot }
  /** A queue this tab knew about no longer exists (404 on resync). */
  | { type: "queue-gone"; at: number; name: string }
  /**
   * A queue first seen through its seq-1 event has no config yet. This sets
   * it without touching counts: a full queue-snapshot here would mistake
   * events still in flight for missed ones.
   */
  | { type: "queue-config"; name: string; config: QueueSnapshot["config"] }
  /**
   * The periodic re-read of GET /v1/queues. Creating or reconfiguring a
   * queue emits no event, so this is how those reach the UI. It never moves
   * a queue's seq: events stay the source of truth for counts.
   */
  | { type: "reconcile"; at: number; queues: QueueSnapshot[] };

export function reduce(state: AppState, actions: readonly Action[]): AppState {
  if (actions.length === 0) return state;
  const d = new Draft(state);
  for (const a of actions) d.apply(a);
  return d.finish();
}

/** Copy-on-write working copy of the state for one batch. */
class Draft {
  private s: AppState;
  // Containers already copied in this batch, so later actions mutate the copy.
  private ownQueues = false;
  private ownQueue = new Set<string>();
  private ownCounters = false;
  private ownBuffer = false;

  constructor(base: AppState) {
    this.s = { ...base };
  }

  finish(): AppState {
    return this.s;
  }

  apply(a: Action): void {
    switch (a.type) {
      case "conn/connecting":
        this.s.conn = { ...this.s.conn, phase: this.s.conn.phase === "reconnecting" ? "reconnecting" : "connecting" };
        return;
      case "conn/open": {
        const prev = this.s.conn;
        const restarted = a.startedAt !== undefined && prev.startedAt !== undefined && a.startedAt !== prev.startedAt;
        this.s.conn = {
          ...prev,
          phase: "syncing",
          retryAt: undefined,
          includeBodies: a.includeBodies,
          startedAt: a.startedAt ?? prev.startedAt,
          restartedAt: restarted ? a.at : prev.restartedAt,
        };
        // Protocol step 1→2: buffer until the snapshot lands.
        this.s.mode = "buffering";
        this.s.buffer = [];
        return;
      }
      case "conn/health": {
        const prev = this.s.conn;
        const restarted = prev.startedAt !== undefined && prev.startedAt !== a.startedAt;
        this.s.conn = { ...prev, startedAt: a.startedAt, restartedAt: restarted ? a.at : prev.restartedAt };
        return;
      }
      case "conn/end":
        this.s.conn = {
          ...this.s.conn,
          phase: "reconnecting",
          // A drop is not a failure of the broker, so it does not count
          // towards backoff; everything else does.
          attempt: a.reason === "dropped" ? 0 : this.s.conn.attempt + 1,
          retryAt: a.retryAt,
          lastEnd: { reason: a.reason, at: a.at, detail: a.detail },
        };
        this.s.mode = "buffering";
        this.s.buffer = [];
        return;
      case "event":
        this.counters().received++;
        if (this.s.mode === "buffering") {
          if (this.s.buffer.length < MAX_PENDING) {
            // Copy on first append in this batch.
            if (!this.ownBuffer) {
              this.s.buffer = [...this.s.buffer];
              this.ownBuffer = true;
            }
            this.s.buffer.push(a.event);
          }
          return;
        }
        this.onEvent(a.event);
        return;
      case "snapshot":
        this.onSnapshot(a.at, a.queues);
        return;
      case "queue-snapshot":
        this.onQueueSnapshot(a.at, a.queue);
        return;
      case "queue-gone":
        if (this.s.queues.has(a.name)) {
          this.queuesMut().delete(a.name);
        }
        return;
      case "reconcile":
        this.onReconcile(a.at, a.queues);
        return;
      case "queue-config": {
        const q = this.queue(a.name);
        if (q) q.config = a.config;
        return;
      }
    }
  }

  // --- containers -------------------------------------------------------

  private counters() {
    if (!this.ownCounters) {
      this.s.counters = { ...this.s.counters };
      this.ownCounters = true;
    }
    return this.s.counters;
  }

  private queuesMut(): Map<string, QueueView> {
    if (!this.ownQueues) {
      this.s.queues = new Map(this.s.queues);
      this.ownQueues = true;
    }
    return this.s.queues;
  }

  /** The queue, copied (with its maps, stats and series) once per batch. */
  private queue(name: string): QueueView | undefined {
    const q = this.s.queues.get(name);
    if (!q) return undefined;
    if (this.ownQueue.has(name)) return q;
    const copy: QueueView = {
      ...q,
      stats: { ...q.stats },
      pending: q.pending.length ? [...q.pending] : [],
      messages: new Map(q.messages),
      consumers: new Map(q.consumers),
      series: copySeries(q.series),
    };
    this.queuesMut().set(name, copy);
    this.ownQueue.add(name);
    return copy;
  }

  private putQueue(q: QueueView): QueueView {
    this.queuesMut().set(q.name, q);
    this.ownQueue.add(q.name);
    return q;
  }

  // --- protocol ---------------------------------------------------------

  /** Forgets a queue entirely, including its seq, so a new one by that name starts clean. */
  private dropQueue(name: string): void {
    if (!this.s.queues.has(name)) return;
    this.queuesMut().delete(name);
    this.ownQueue.delete(name);
  }

  private onEvent(e: WireEvent): void {
    if (e.type === "queue_deleted") {
      // Whatever state the queue was in (even mid-resync), it is gone now.
      // Its seq is the last one the old queue will ever have, so nothing
      // later can be mistaken for a duplicate of it.
      this.dropQueue(e.queue);
      this.counters().applied++;
      return;
    }
    let q = this.queue(e.queue);
    if (!q) {
      // A queue first seen through its events. If this is its very first
      // event the counts are exactly zero before it and nothing is missing;
      // otherwise this tab missed its start and must read its snapshot.
      q = this.putQueue(newQueue(e.queue, eventTime(e), null));
      if (e.seq !== 1) {
        q.sync = "resyncing";
        q.pending = [e];
        this.counters().gaps++;
        q.lastGap = { from: 1, to: e.seq - 1, at: eventTime(e) };
        return;
      }
    }
    if (q.sync === "resyncing") {
      if (q.pending.length < MAX_PENDING) q.pending.push(e);
      return;
    }
    if (e.seq <= q.seq) {
      this.counters().duplicates++;
      return;
    }
    if (e.seq !== q.seq + 1) {
      // Protocol step 4: a gap. Hold this and later events until a fresh
      // snapshot says where the counts really are.
      this.counters().gaps++;
      q.sync = "resyncing";
      q.pending = [e];
      q.lastGap = { from: q.seq + 1, to: e.seq - 1, at: eventTime(e) };
      return;
    }
    applyEvent(q, e);
    this.counters().applied++;
  }

  private onSnapshot(at: number, snaps: QueueSnapshot[]): void {
    this.counters().snapshots++;
    const seen = new Set<string>();
    // Each queue's buffered events, in arrival order.
    const byQueue = new Map<string, WireEvent[]>();
    for (const e of this.s.buffer) {
      let list = byQueue.get(e.queue);
      if (!list) byQueue.set(e.queue, (list = []));
      list.push(e);
    }
    const reset: string[] = [];
    for (const snap of snaps) {
      seen.add(snap.name);
      if (this.baseline(at, snap, byQueue.get(snap.name) ?? [])) reset.push(snap.name);
      byQueue.delete(snap.name);
    }
    // A queue this tab knew that the broker no longer has: its history is
    // gone (an in-memory broker restarted). Drop it.
    const removed: string[] = [];
    for (const name of [...this.s.queues.keys()]) {
      if (!seen.has(name)) {
        this.queuesMut().delete(name);
        removed.push(name);
      }
    }
    this.s.mode = "live";
    this.s.buffer = [];
    this.s.conn = { ...this.s.conn, phase: "live", attempt: 0, liveSince: at, lastCatchUp: { at, removed, reset } };
    // Queues created after the snapshot was taken: their events are all
    // in the buffer, so feed them through the normal path.
    for (const events of byQueue.values()) for (const e of events) this.onEvent(e);
  }

  private onQueueSnapshot(at: number, snap: QueueSnapshot): void {
    this.counters().snapshots++;
    const q = this.s.queues.get(snap.name);
    const pending = q ? q.pending : [];
    this.baseline(at, snap, pending);
  }

  /**
   * Makes `snap` the queue's baseline, then applies `events` (protocol step
   * 3: skipping any at or below the snapshot's seq). Returns true if the
   * queue's history went backwards and was reset.
   */
  private baseline(at: number, snap: QueueSnapshot, events: readonly WireEvent[]): boolean {
    let wasReset = false;
    let q = this.queue(snap.name);
    if (!q) {
      q = this.putQueue(newQueue(snap.name, at, snap.config));
    } else if (snap.seq < q.seq) {
      // The broker's history went backwards: an in-memory broker restarted
      // and numbering began again. Nothing this tab saw still exists.
      const fresh = newQueue(snap.name, at, snap.config);
      fresh.resetAt = at;
      q = this.putQueue(fresh);
      wasReset = true;
    } else if (snap.seq > q.seq && q.seq > 0) {
      // Events between q.seq and snap.seq were missed. The counts will be
      // right (they come from the snapshot), but any message this tab was
      // following may have moved on unseen.
      markStale(q);
      q.lastGap ??= { from: q.seq + 1, to: snap.seq, at };
    }
    q.config = snap.config;
    q.stats = { ...snap.stats };
    q.seq = snap.seq;
    q.sync = "live";
    q.pending = [];
    if (q.messages.size === 0 && q.consumers.size === 0) q.observedSince = at;

    const later = events.filter((e) => e.seq > snap.seq).sort((x, y) => x.seq - y.seq);
    let skipped = events.length - later.length;
    for (const e of later) {
      if (e.type === "queue_deleted") {
        // Deleted after the snapshot was read. Anything after it in arrival
        // order belongs to a new queue with the same name; the sort above put
        // that queue's low seqs first, so replay from the buffer as it came.
        this.dropQueue(snap.name);
        this.counters().applied++;
        const after = events.indexOf(e);
        for (const next of events.slice(after + 1)) this.onEvent(next);
        this.counters().duplicates += skipped;
        return wasReset;
      }
      if (q.sync === "resyncing") {
        q.pending.push(e);
        continue;
      }
      if (e.seq <= q.seq) {
        skipped++;
        continue;
      }
      if (e.seq !== q.seq + 1) {
        this.counters().gaps++;
        q.sync = "resyncing";
        q.pending = [e];
        q.lastGap = { from: q.seq + 1, to: e.seq - 1, at };
        continue;
      }
      applyEvent(q, e);
      this.counters().applied++;
    }
    this.counters().duplicates += skipped;
    return wasReset;
  }

  private onReconcile(at: number, snaps: QueueSnapshot[]): void {
    for (const snap of snaps) {
      const q = this.s.queues.get(snap.name);
      if (!q) {
        // Created by PUT, which emits no event, or created since the last read.
        if (this.s.mode === "live") this.baseline(at, snap, []);
        continue;
      }
      if (!sameConfig(q.config, snap.config)) {
        const m = this.queue(snap.name)!;
        m.config = snap.config;
      }
      // A queue known only through events gets its config here at the latest.
    }
  }
}

// --- folding one event ----------------------------------------------------

function newQueue(name: string, at: number, config: QueueView["config"]): QueueView {
  return {
    name,
    config,
    stats: emptyStats(),
    seq: 0,
    sync: "live",
    pending: [],
    observedSince: at,
    messages: new Map(),
    consumers: new Map(),
    series: emptySeries(Math.floor(at / 1000)),
    lastEventAt: 0,
  };
}

function copySeries(s: Series): Series {
  return {
    headSec: s.headSec,
    published: [...s.published],
    delivered: [...s.delivered],
    acked: [...s.acked],
    retried: [...s.retried],
    dead: [...s.dead],
  };
}

function sameConfig(a: QueueView["config"], b: QueueView["config"]): boolean {
  if (a === b) return true;
  if (!a || !b) return false;
  return (
    a.lease_ms === b.lease_ms &&
    a.max_attempts === b.max_attempts &&
    a.backoff_base_ms === b.backoff_base_ms &&
    a.backoff_max_ms === b.backoff_max_ms &&
    a.dedupe_window_ms === b.dedupe_window_ms &&
    a.retention_ms === b.retention_ms
  );
}

function markStale(q: QueueView): void {
  for (const [id, t] of q.messages) {
    if (t.state !== "acked" && t.state !== "dead" && !t.stale) q.messages.set(id, { ...t, stale: true });
  }
  // Observed leases are no longer trustworthy either.
  for (const [id, c] of q.consumers) if (c.leases.length) q.consumers.set(id, { ...c, leases: [] });
}

const parseTime = (s: string | undefined): number | undefined => (s === undefined ? undefined : Date.parse(s));
const eventTime = (e: WireEvent): number => Date.parse(e.at);

/** Folds one in-order event into a queue this batch owns. */
export function applyEvent(q: QueueView, e: WireEvent): void {
  // A deletion removes the queue (Draft.dropQueue) and never reaches here.
  if (e.type === "queue_deleted") return;
  const at = eventTime(e);
  const availableAt = parseTime(e.available_at);
  const leaseDeadline = parseTime(e.lease_deadline);
  const s = q.stats;
  const series = q.series;
  advanceSeries(series, Math.floor(at / 1000));
  const bump = (arr: number[]) => {
    arr[SERIES_SECONDS - 1]! += 1;
  };

  // Stats: each event is exactly one transition (CONCEPTS §4, "Why events").
  switch (e.type) {
    case "published":
      if (availableAt !== undefined) s.delayed++;
      else s.ready++;
      bump(series.published);
      break;
    case "received":
      s.ready--;
      s.leased++;
      bump(series.delivered);
      break;
    case "acked":
      s.leased--;
      s.acked++;
      bump(series.acked);
      break;
    case "nacked":
    case "lease_expired":
      s.leased--;
      if (availableAt !== undefined) s.delayed++;
      else s.ready++;
      bump(series.retried);
      break;
    case "dead_lettered":
      s.leased--;
      s.dead++;
      bump(series.dead);
      break;
    case "promoted":
      s.delayed--;
      s.ready++;
      break;
    case "requeued":
      s.dead--;
      s.ready++;
      break;
    case "lease_extended":
      break;
  }

  // The message's own track.
  const prev = q.messages.get(e.message_id);
  const step: Step = { seq: e.seq, type: e.type, at, attempt: e.attempt };
  if (e.consumer !== undefined) step.consumer = e.consumer;
  if (e.cause !== undefined) step.cause = e.cause;
  if (availableAt !== undefined) step.availableAt = availableAt;
  if (leaseDeadline !== undefined) step.leaseDeadline = leaseDeadline;

  const base: MessageTrack = prev ?? {
    id: e.message_id,
    state: "ready",
    attempt: 0,
    hasBody: false,
    steps: [],
    droppedSteps: 0,
    sawPublish: false,
    stale: false,
    lastAt: at,
  };
  const t: MessageTrack = { ...base, stale: false, lastAt: at, attempt: e.attempt };
  const steps = base.steps.length >= MAX_STEPS ? base.steps.slice(1) : base.steps.slice();
  if (base.steps.length >= MAX_STEPS) t.droppedSteps = base.droppedSteps + 1;
  steps.push(step);
  t.steps = steps;

  const toState = (st: MsgState) => {
    t.state = st;
    if (st !== "leased") {
      delete t.consumer;
      delete t.leaseDeadline;
    }
    if (st !== "delayed") delete t.availableAt;
  };

  switch (e.type) {
    case "published":
      t.sawPublish = true;
      if (e.dedupe_key !== undefined) t.dedupeKey = e.dedupe_key;
      if ("body" in e) {
        t.hasBody = true;
        t.body = e.body;
      }
      if (availableAt !== undefined) {
        toState("delayed");
        t.availableAt = availableAt;
      } else toState("ready");
      break;
    case "received":
      toState("leased");
      t.consumer = e.consumer;
      t.leaseDeadline = leaseDeadline;
      break;
    case "lease_extended":
      toState("leased");
      t.consumer = e.consumer;
      t.leaseDeadline = leaseDeadline;
      break;
    case "acked":
      toState("acked");
      break;
    case "nacked":
    case "lease_expired":
      t.cause = e.cause;
      if (availableAt !== undefined) {
        toState("delayed");
        t.availableAt = availableAt;
      } else toState("ready");
      break;
    case "dead_lettered":
      t.cause = e.cause;
      toState("dead");
      break;
    case "promoted":
      toState("ready");
      break;
    case "requeued":
      t.cause = e.cause;
      toState("ready");
      break;
  }
  // Map order is the LRU order: most recently touched last.
  q.messages.delete(e.message_id);
  q.messages.set(e.message_id, t);
  if (q.messages.size > MAX_TRACKS_PER_QUEUE) {
    const oldest = q.messages.keys().next().value;
    if (oldest !== undefined) q.messages.delete(oldest);
  }

  // The consumer, if one was involved.
  if (e.consumer !== undefined) updateConsumer(q, e, at);

  q.seq = e.seq;
  q.lastEventAt = at;
}

function updateConsumer(q: QueueView, e: WireEvent, at: number): void {
  const id = e.consumer!;
  const prev = q.consumers.get(id);
  const c: ConsumerView = prev
    ? { ...prev }
    : { id, firstSeenAt: at, lastSeenAt: at, leases: [], received: 0, acked: 0, nacked: 0, expired: 0, dead: 0, extended: 0 };
  const drop = () => {
    if (c.leases.includes(e.message_id)) c.leases = c.leases.filter((m) => m !== e.message_id);
  };
  // A lease expiring is the consumer going *silent*, so it is the one event
  // that does not count as the consumer being seen.
  const acted = !(e.type === "lease_expired" || (e.type === "dead_lettered" && e.cause === "lease_expired"));
  if (acted) c.lastSeenAt = at;

  switch (e.type) {
    case "received":
      c.received++;
      if (!c.leases.includes(e.message_id)) c.leases = [...c.leases, e.message_id];
      break;
    case "lease_extended":
      c.extended++;
      break;
    case "acked":
      c.acked++;
      drop();
      break;
    case "nacked":
      c.nacked++;
      drop();
      break;
    case "lease_expired":
      c.expired++;
      drop();
      break;
    case "dead_lettered":
      c.dead++;
      if (e.cause === "lease_expired") c.expired++;
      else c.nacked++;
      drop();
      break;
    default:
      break;
  }
  q.consumers.delete(id);
  q.consumers.set(id, c);
  if (q.consumers.size > MAX_CONSUMERS_PER_QUEUE) {
    // Evict the least recently active consumer that holds nothing.
    for (const [cid, cv] of q.consumers) {
      if (cv.leases.length === 0) {
        q.consumers.delete(cid);
        break;
      }
    }
  }
}

/** Moves the series window forward so its newest bucket is `sec`. */
function advanceSeries(s: Series, sec: number): void {
  if (sec <= s.headSec) return;
  const shift = Math.min(sec - s.headSec, SERIES_SECONDS);
  for (const arr of [s.published, s.delivered, s.acked, s.retried, s.dead]) {
    arr.splice(0, shift);
    for (let i = 0; i < shift; i++) arr.push(0);
  }
  s.headSec = sec;
}

/** The series as of `nowSec`, with buckets after the last event zeroed. Pure. */
export function seriesAt(s: Series, nowSec: number): Series {
  if (nowSec <= s.headSec) return s;
  const c = copySeries(s);
  advanceSeries(c, nowSec);
  return c;
}
