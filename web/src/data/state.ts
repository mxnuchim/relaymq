// View state: what this tab knows. Built only from snapshots and events, and
// honest about the difference between "the broker said so" (snapshot counts)
// and "this tab saw it happen" (message tracks, consumers).

import type { Cause, MessageEventType, QueueConfig, Stats, WireEvent } from "./types";
import type { EndReason } from "./sse";

export type MsgState = "ready" | "leased" | "acked" | "delayed" | "dead";
export const MSG_STATES: readonly MsgState[] = ["ready", "leased", "delayed", "acked", "dead"];

/** One observed step in a message's life. Times are epoch milliseconds. */
export interface Step {
  seq: number;
  type: MessageEventType;
  at: number;
  consumer?: string;
  attempt: number;
  cause?: Cause;
  availableAt?: number;
  leaseDeadline?: number;
}

/** What this tab has observed of one message. */
export interface MessageTrack {
  id: number;
  state: MsgState;
  attempt: number;
  /** Who holds the lease; set only while leased. */
  consumer?: string;
  leaseDeadline?: number;
  /** When a delayed message becomes ready; set only while delayed. */
  availableAt?: number;
  /** Why it last left a lease, or why it was requeued. */
  cause?: Cause;
  dedupeKey?: string;
  hasBody: boolean;
  body?: unknown;
  /** The newest MAX_STEPS steps; older ones are counted in droppedSteps. */
  steps: Step[];
  droppedSteps: number;
  /** False when the message existed before this tab started watching it. */
  sawPublish: boolean;
  /**
   * True when this tab missed events while it was disconnected, so this
   * message may have moved on without the tab seeing it. Cleared by the next
   * event about it.
   */
  stale: boolean;
  lastAt: number;
}

/** A consumer, inferred from events. The broker keeps no consumer registry. */
export interface ConsumerView {
  id: string;
  firstSeenAt: number;
  /** The last time this consumer *did* something: receive, ack, nack, extend. */
  lastSeenAt: number;
  /** Ids of messages it holds a lease on, as observed. */
  leases: number[];
  received: number;
  acked: number;
  nacked: number;
  expired: number;
  dead: number;
  extended: number;
}

export const SERIES_SECONDS = 60;

/** Per-second event counts for the last SERIES_SECONDS seconds, newest last. */
export interface Series {
  /** Epoch second of the newest bucket. */
  headSec: number;
  published: number[];
  delivered: number[];
  acked: number[];
  /** nacked + lease_expired: a delivery that did not succeed but will retry. */
  retried: number[];
  dead: number[];
}

export type QueueSync =
  /** Snapshot taken; events applied in seq order. */
  | "live"
  /** A gap was seen (or the queue appeared mid-stream); waiting for a fresh snapshot. */
  | "resyncing";

export interface QueueView {
  name: string;
  /** Null until a snapshot has arrived (a queue first seen through its events). */
  config: QueueConfig | null;
  /** Counts as of `seq`. Exact: snapshot plus every event after it. */
  stats: Stats;
  /** The last event folded into stats. */
  seq: number;
  sync: QueueSync;
  /** Events held while resyncing, applied once the snapshot lands. */
  pending: WireEvent[];
  /** When this tab started observing this queue's messages (ms). */
  observedSince: number;
  messages: Map<number, MessageTrack>;
  consumers: Map<string, ConsumerView>;
  series: Series;
  lastEventAt: number;
  /** The most recent run of events this tab knows it missed. */
  lastGap?: { from: number; to: number; at: number };
  /** Set when the broker's history for this queue went backwards (an in-memory broker restarted). */
  resetAt?: number;
}

export type ConnPhase =
  /** First connection attempt, nothing known yet. */
  | "connecting"
  /** Stream open, waiting for the snapshot that makes it exact. */
  | "syncing"
  | "live"
  /** Lost the stream; will retry at retryAt. */
  | "reconnecting";

export interface Connection {
  phase: ConnPhase;
  /** Consecutive failed attempts since the last good connection. */
  attempt: number;
  retryAt?: number;
  lastEnd?: { reason: EndReason; at: number; detail?: string };
  /** The broker process's start time, from /healthz. */
  startedAt?: string;
  /** When the tab noticed that the broker had restarted (startedAt changed). */
  restartedAt?: number;
  /** When the stream last became live. */
  liveSince?: number;
  /** Whether the stream was opened with include_bodies=true. */
  includeBodies: boolean;
  /**
   * What the last catch-up snapshot changed beyond the counts: queues the
   * broker no longer has, and queues whose history went backwards. Both mean
   * an in-memory broker restarted and lost everything.
   */
  lastCatchUp?: { at: number; removed: string[]; reset: string[] };
}

/** Protocol counters, for the event inspector and for tests. */
export interface Counters {
  received: number;
  applied: number;
  /** Events at or below a queue's seq, skipped. */
  duplicates: number;
  gaps: number;
  snapshots: number;
}

export interface AppState {
  conn: Connection;
  /**
   * "buffering": the stream is open but the snapshot has not landed, so
   * events wait in `buffer` (catch-up protocol step 2). "live": events apply
   * directly.
   */
  mode: "buffering" | "live";
  buffer: WireEvent[];
  queues: Map<string, QueueView>;
  counters: Counters;
  /** When this tab started (ms). */
  openedAt: number;
}

// Bounds. Each is a memory ceiling the 10-minute soak test depends on.
export const MAX_STEPS = 48;
export const MAX_TRACKS_PER_QUEUE = 5000;
export const MAX_CONSUMERS_PER_QUEUE = 500;
export const MAX_PENDING = 50_000;

export function emptySeries(headSec = 0): Series {
  const z = () => new Array<number>(SERIES_SECONDS).fill(0);
  return { headSec, published: z(), delivered: z(), acked: z(), retried: z(), dead: z() };
}

export function emptyStats(): Stats {
  return { ready: 0, leased: 0, acked: 0, dead: 0, delayed: 0 };
}

export function initialState(now: number, includeBodies = false): AppState {
  return {
    conn: { phase: "connecting", attempt: 0, includeBodies },
    mode: "buffering",
    buffer: [],
    queues: new Map(),
    counters: { received: 0, applied: 0, duplicates: 0, gaps: 0, snapshots: 0 },
    openedAt: now,
  };
}
