// The store: the reducer's state plus a batching inbox.
//
// Events can arrive thousands of times a second. Rendering React once per
// event would melt the tab, so every action goes into an inbox and the whole
// inbox is folded into the state once per animation frame, followed by one
// notification. A hidden tab gets no animation frames at all, so there the
// flush falls back to a 250ms timer; otherwise the inbox would grow without
// bound while the tab sits in the background.

import { reduce, type Action } from "./reducer";
import { initialState, type AppState } from "./state";
import { Ring } from "./ring";
import type { WireEvent } from "./types";

/** An event as received, with the time this tab received it. */
export interface LoggedEvent {
  event: WireEvent;
  receivedAt: number;
}

export const EVENT_LOG_CAPACITY = 10_000;

/**
 * Views (React subscribers) hear about changes at most this often. The
 * reducer still runs every frame and flush listeners (the canvas) still get
 * every frame; only re-rendering numbers is throttled. Under load every
 * count changes every frame, and re-rendering text 60 times a second costs
 * style, layout and paint for numbers nobody can read that fast (tickers
 * already snap above 10 changes a second, INTERFACE D-012). After a quiet
 * spell the first change still renders on the next frame.
 */
export const VIEW_NOTIFY_MS = 100;

/** What a flush applied, for listeners that animate individual events. */
export interface FlushInfo {
  /** Live events this flush accepted, in order (duplicates excluded). */
  events: WireEvent[];
  prev: AppState;
  next: AppState;
}

export interface Scheduler {
  /** Schedule fn soon; returns nothing. */
  schedule(fn: () => void): void;
}

/** rAF when visible, a 250ms timer when hidden. */
export const frameScheduler: Scheduler = {
  schedule(fn) {
    if (typeof document !== "undefined" && document.hidden) setTimeout(fn, 250);
    else if (typeof requestAnimationFrame === "function") requestAnimationFrame(fn);
    else setTimeout(fn, 16);
  },
};

export class Store {
  private state: AppState;
  private inbox: Action[] = [];
  private scheduled = false;
  private listeners = new Set<() => void>();
  private flushListeners = new Set<(info: FlushInfo) => void>();
  private lastNotify = -Infinity;
  private notifyTimer: ReturnType<typeof setTimeout> | null = null;
  readonly log = new Ring<LoggedEvent>(EVENT_LOG_CAPACITY);

  constructor(
    now: number,
    private readonly scheduler: Scheduler = frameScheduler,
    includeBodies = false,
    private readonly clock: () => number = () => Date.now(),
  ) {
    this.state = initialState(now, includeBodies);
  }

  getState = (): AppState => this.state;

  subscribe = (fn: () => void): (() => void) => {
    this.listeners.add(fn);
    return () => this.listeners.delete(fn);
  };

  /** Called after every flush with the events it accepted. */
  onFlush(fn: (info: FlushInfo) => void): () => void {
    this.flushListeners.add(fn);
    return () => this.flushListeners.delete(fn);
  }

  dispatch(action: Action): void {
    this.inbox.push(action);
    if (action.type === "event") this.log.push({ event: action.event, receivedAt: Date.now() });
    if (!this.scheduled) {
      this.scheduled = true;
      this.scheduler.schedule(this.flush);
    }
  }

  /** Folds the inbox into the state now. Public for tests. */
  flush = (): void => {
    this.scheduled = false;
    if (this.inbox.length === 0) return;
    const batch = this.inbox;
    this.inbox = [];
    const prev = this.state;
    const next = reduce(prev, batch);
    this.state = next;
    if (next === prev) return;

    if (this.flushListeners.size > 0) {
      const events = acceptedEvents(prev, batch);
      if (events.length > 0) for (const fn of this.flushListeners) fn({ events, prev, next });
    }
    this.notify();
  };

  /** Tells views, now or at the end of the current VIEW_NOTIFY_MS window. */
  private notify(): void {
    const wait = this.lastNotify + VIEW_NOTIFY_MS - this.clock();
    if (wait <= 0) {
      this.emit();
      return;
    }
    this.notifyTimer ??= setTimeout(() => {
      this.notifyTimer = null;
      this.emit();
    }, wait);
  }

  private emit(): void {
    this.lastNotify = this.clock();
    for (const fn of this.listeners) fn();
  }
}

/**
 * The live events in a batch that would be applied: those above their
 * queue's seq when the batch started. An approximation for animation only;
 * the reducer is the authority on what was applied.
 */
function acceptedEvents(prev: AppState, batch: readonly Action[]): WireEvent[] {
  if (prev.mode !== "live") return [];
  const seen = new Map<string, number>();
  const out: WireEvent[] = [];
  for (const a of batch) {
    if (a.type !== "event") continue;
    const e = a.event;
    const last = seen.get(e.queue) ?? prev.queues.get(e.queue)?.seq ?? 0;
    if (e.seq > last) {
      out.push(e);
      seen.set(e.queue, e.seq);
    }
  }
  return out;
}
