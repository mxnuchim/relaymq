// The live client: owns the stream connection and runs the catch-up protocol
// against the network. All the decisions about what the state *means* live in
// the pure reducer; this file only decides when to talk to the broker.

import { api, ApiError } from "./api";
import { readStream, type EndReason } from "./sse";
import { isWireEvent } from "./types";
import type { Store } from "./store";

/** The broker's own `retry:` value, used until it tells us otherwise. */
const DEFAULT_RETRY_MS = 2000;
const MAX_RETRY_MS = 15_000;
/** Reconnect delay after being dropped for falling behind: the broker is fine. */
const DROPPED_RETRY_MS = 150;
/** How often to re-read GET /v1/queues while visible (see Action "reconcile"). */
const RECONCILE_MS = 10_000;

/**
 * How long to wait before reconnecting. Exponential from the broker's retry
 * value, capped, with jitter in [d/2, d] — the same shape the broker uses for
 * retry backoff (DECISIONS "Time and retries"), so a restarting broker is not
 * met by every open tab in the same millisecond.
 */
export function reconnectDelay(reason: EndReason, attempt: number, retryMs: number, random: () => number): number {
  if (reason === "dropped") return DROPPED_RETRY_MS;
  const d = Math.min(MAX_RETRY_MS, retryMs * 2 ** Math.max(0, attempt - 1));
  return Math.round(d / 2 + random() * (d / 2));
}

export class LiveClient {
  private ctrl: AbortController | null = null;
  private stopped = true;
  private retryMs = DEFAULT_RETRY_MS;
  private wake: (() => void) | null = null;
  private resyncing = new Set<string>();
  private configFetching = new Set<string>();
  private reconcileTimer: ReturnType<typeof setInterval> | null = null;
  private unsubscribe: (() => void) | null = null;

  constructor(
    private readonly store: Store,
    private includeBodies = false,
    private readonly random: () => number = Math.random,
  ) {}

  start(): void {
    if (!this.stopped) return;
    this.stopped = false;
    this.unsubscribe = this.store.subscribe(this.afterFlush);
    this.reconcileTimer = setInterval(this.reconcile, RECONCILE_MS);
    void this.loop();
  }

  stop(): void {
    this.stopped = true;
    this.ctrl?.abort();
    this.wake?.();
    this.unsubscribe?.();
    if (this.reconcileTimer) clearInterval(this.reconcileTimer);
  }

  /** Reconnect with or without bodies. The stream cannot change its mind mid-flight. */
  setIncludeBodies(on: boolean): void {
    if (on === this.includeBodies) return;
    this.includeBodies = on;
    this.ctrl?.abort();
    this.wake?.();
  }

  /** Skip the rest of a reconnect countdown. */
  retryNow(): void {
    this.wake?.();
  }

  private async loop(): Promise<void> {
    while (!this.stopped) {
      const ctrl = new AbortController();
      this.ctrl = ctrl;
      this.store.dispatch({ type: "conn/connecting", at: Date.now() });

      // An object, not a let: TypeScript cannot see assignments made inside
      // the callback and would narrow a plain variable to null.
      const box: { end: { reason: EndReason; detail?: string } | null } = { end: null };
      const url = `/v1/events${this.includeBodies ? "?include_bodies=true" : ""}`;
      await readStream(url, ctrl.signal, {
        onOpen: () => {
          this.store.dispatch({ type: "conn/open", at: Date.now(), includeBodies: this.includeBodies });
          void this.catchUp(ctrl);
        },
        onItems: (items) => {
          for (const it of items) {
            if (it.kind === "retry") this.retryMs = it.ms;
            else if (it.kind === "data") {
              let v: unknown;
              try {
                v = JSON.parse(it.data);
              } catch {
                continue; // a malformed line is skipped, never trusted
              }
              if (isWireEvent(v)) this.store.dispatch({ type: "event", event: v });
            }
          }
        },
        onEnd: (reason, detail) => {
          box.end = { reason, detail };
        },
      });
      if (this.stopped) return;

      // Aborted on purpose (bodies toggled): reconnect at once.
      const end = box.end;
      if (!end) continue;
      const attempt = this.store.getState().conn.attempt + 1;
      const delay = reconnectDelay(end.reason, attempt, this.retryMs, this.random);
      this.store.dispatch({ type: "conn/end", at: Date.now(), reason: end.reason, detail: end.detail, retryAt: Date.now() + delay });
      await this.sleep(delay);
    }
  }

  /** Protocol step 2: once the stream is open, read where every queue is. */
  private async catchUp(ctrl: AbortController): Promise<void> {
    try {
      const [health, queues] = await Promise.all([api.health(ctrl.signal), api.queues(ctrl.signal)]);
      if (ctrl.signal.aborted) return;
      if (health.started_at) this.store.dispatch({ type: "conn/health", at: Date.now(), startedAt: health.started_at });
      this.store.dispatch({ type: "snapshot", at: Date.now(), queues });
    } catch {
      // The stream is open but the snapshot failed: the counts cannot be
      // made exact, so start over rather than show numbers we cannot vouch for.
      if (!ctrl.signal.aborted) ctrl.abort();
      this.wake?.();
    }
  }

  /** After each flush: resync any queue that saw a gap, fetch missing configs. */
  private afterFlush = (): void => {
    const s = this.store.getState();
    if (s.mode !== "live") return;
    for (const q of s.queues.values()) {
      if (q.sync === "resyncing" && !this.resyncing.has(q.name)) void this.resync(q.name);
      else if (q.config === null && q.sync === "live" && !this.configFetching.has(q.name)) void this.fetchConfig(q.name);
    }
  };

  private async resync(name: string): Promise<void> {
    this.resyncing.add(name);
    try {
      const queue = await api.queue(name);
      this.store.dispatch({ type: "queue-snapshot", at: Date.now(), queue });
    } catch (err) {
      if (err instanceof ApiError && err.status === 404) this.store.dispatch({ type: "queue-gone", at: Date.now(), name });
      else await new Promise((r) => setTimeout(r, 1000)); // then afterFlush tries again
    } finally {
      this.resyncing.delete(name);
    }
  }

  private async fetchConfig(name: string): Promise<void> {
    this.configFetching.add(name);
    try {
      const queue = await api.queue(name);
      this.store.dispatch({ type: "queue-config", name, config: queue.config });
    } catch {
      await new Promise((r) => setTimeout(r, 1000));
    } finally {
      this.configFetching.delete(name);
    }
  }

  private reconcile = async (): Promise<void> => {
    if (typeof document !== "undefined" && document.hidden) return;
    if (this.store.getState().mode !== "live") return;
    try {
      const queues = await api.queues();
      this.store.dispatch({ type: "reconcile", at: Date.now(), queues });
    } catch {
      // The stream will notice a dead broker on its own.
    }
  };

  private sleep(ms: number): Promise<void> {
    return new Promise((resolve) => {
      const t = setTimeout(done, ms);
      function done() {
        clearTimeout(t);
        resolve();
      }
      this.wake = () => {
        this.wake = null;
        done();
      };
    });
  }
}
