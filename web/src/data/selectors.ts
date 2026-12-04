// Derived views of the state. Pure; components memoise them through useStore.
import type { AppState, ConsumerView, MessageTrack, MsgState, QueueView } from "./state";
import { SERIES_SECONDS } from "./state";
import type { Stats } from "./types";

export const queueNames = (s: AppState): string[] => [...s.queues.keys()].sort((a, b) => a.localeCompare(b));

export function totals(s: AppState): Stats {
  const t: Stats = { ready: 0, leased: 0, acked: 0, dead: 0, delayed: 0 };
  for (const q of s.queues.values()) {
    t.ready += q.stats.ready;
    t.leased += q.stats.leased;
    t.acked += q.stats.acked;
    t.dead += q.stats.dead;
    t.delayed += q.stats.delayed;
  }
  return t;
}

/** Bucket index for `nowSec` in a series whose newest bucket is headSec, or -1 if outside the window. */
function sumLast(arr: readonly number[], headSec: number, nowSec: number, seconds: number): number {
  // Buckets are for whole seconds; the newest complete one is nowSec - 1.
  let total = 0;
  for (let k = 1; k <= seconds; k++) {
    const sec = nowSec - k;
    const idx = SERIES_SECONDS - 1 - (headSec - sec);
    if (idx >= 0 && idx < SERIES_SECONDS) total += arr[idx] ?? 0;
  }
  return total;
}

/** Events per second across every queue, averaged over the last `seconds` complete seconds. */
export function eventRate(s: AppState, nowMs: number, seconds = 3): number {
  const nowSec = Math.floor(nowMs / 1000);
  let n = 0;
  for (const q of s.queues.values()) {
    const sr = q.series;
    for (const arr of [sr.published, sr.delivered, sr.acked, sr.retried, sr.dead]) n += sumLast(arr, sr.headSec, nowSec, seconds);
  }
  return n / seconds;
}

export interface QueueRates {
  published: number;
  delivered: number;
  acked: number;
  retried: number;
  dead: number;
}

export function queueRates(q: QueueView, nowMs: number, seconds = 5): QueueRates {
  const nowSec = Math.floor(nowMs / 1000);
  const sr = q.series;
  const f = (arr: number[]) => sumLast(arr, sr.headSec, nowSec, seconds) / seconds;
  return { published: f(sr.published), delivered: f(sr.delivered), acked: f(sr.acked), retried: f(sr.retried), dead: f(sr.dead) };
}

/** The last 60 seconds of one series, aligned to now, oldest first. */
export function seriesWindow(arr: readonly number[], headSec: number, nowMs: number): number[] {
  const nowSec = Math.floor(nowMs / 1000);
  const out: number[] = [];
  for (let k = SERIES_SECONDS - 1; k >= 0; k--) {
    const sec = nowSec - 1 - k;
    const idx = SERIES_SECONDS - 1 - (headSec - sec);
    out.push(idx >= 0 && idx < SERIES_SECONDS ? (arr[idx] ?? 0) : 0);
  }
  return out;
}

/**
 * Leases the broker reports that this tab has not seen being taken: they
 * were taken before the tab opened, or while it was disconnected. The UI
 * shows them as a count and never invents messages for them.
 */
export function unobservedLeases(q: QueueView): number {
  let seen = 0;
  for (const t of q.messages.values()) if (t.state === "leased" && !t.stale) seen++;
  return Math.max(0, q.stats.leased - seen);
}

/** How long without activity before a consumer is shown as quiet. */
export function quietAfterMs(q: QueueView): number {
  const lease = q.config?.lease_ms ?? 30_000;
  return Math.max(2 * lease, 30_000);
}

export type ConsumerStatus = "working" | "idle" | "quiet";

/**
 * The only liveness signal there is: what a consumer was last seen doing.
 * "working" holds a lease; "idle" acted recently; "quiet" has not been seen
 * for a while, which may mean it stopped or simply has nothing to do.
 */
export function consumerStatus(c: ConsumerView, q: QueueView, nowMs: number): ConsumerStatus {
  if (c.leases.length > 0) return "working";
  return nowMs - c.lastSeenAt < quietAfterMs(q) ? "idle" : "quiet";
}

export function tracksByState(q: QueueView, filter: MsgState | "all"): MessageTrack[] {
  const out: MessageTrack[] = [];
  for (const t of q.messages.values()) if (filter === "all" || t.state === filter) out.push(t);
  // Newest activity first.
  out.reverse();
  return out;
}

export const isSimulated = (consumer: string) => consumer.startsWith("sim-");

/** How many tracked messages are in each state. */
export function trackedCounts(q: QueueView): Record<MsgState | "all", number> {
  const out = { all: 0, ready: 0, leased: 0, delayed: 0, acked: 0, dead: 0 };
  for (const t of q.messages.values()) {
    out.all++;
    out[t.state]++;
  }
  return out;
}

/** Tracked messages in one state (or all), newest message first. Stable as messages move. */
export function messagesByIdDesc(q: QueueView, filter: MsgState | "all"): MessageTrack[] {
  const out: MessageTrack[] = [];
  for (const t of q.messages.values()) if (filter === "all" || t.state === filter) out.push(t);
  return out.sort((a, b) => b.id - a.id);
}

/**
 * Messages the broker counts but this tab has never seen move: they were
 * last touched before the tab opened (or before it reconnected). Acked
 * messages are left out, since the broker forgets them on its own schedule.
 */
export function unseenMessages(q: QueueView): number {
  const c = trackedCounts(q);
  const s = q.stats;
  return Math.max(0, s.ready - c.ready) + Math.max(0, s.leased - c.leased) + Math.max(0, s.delayed - c.delayed) + Math.max(0, s.dead - c.dead);
}

/** "just now", "4s ago", "3m ago". */
export function ago(ms: number, now: number): string {
  const d = now - ms;
  if (d < 1000) return "just now";
  if (d < 60_000) return `${Math.floor(d / 1000)}s ago`;
  if (d < 3_600_000) return `${Math.floor(d / 60_000)}m ago`;
  return `${Math.floor(d / 3_600_000)}h ago`;
}
