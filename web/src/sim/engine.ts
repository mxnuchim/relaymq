// The failure simulator: producers and consumers that run in this tab and
// talk to the broker through its public API, exactly like any other client.
//
// Nothing here is special-cased in the broker. A simulated consumer is just a
// consumer whose id starts with "sim-"; what you see on the flow view is the
// broker's real event stream reacting to real requests. That is the point:
// a crash here is a real abandoned lease, and the redelivery you watch is the
// broker's real recovery (D-024).
//
// Pure apart from what is injected (api, clock, random), so the tests can
// drive it with fake timers and a seeded random.

import { ApiError } from "../data/api";
import type { Delivery, QueueConfig, QueueSnapshot } from "../data/types";
import { Priority, RequestPool } from "./pool";

/** Simulations only ever run here, so they never touch real work (D-024). */
export const SIM_QUEUE = "sandbox";

/**
 * Settings for the sandbox queue when the simulator creates it. Short leases
 * and short backoff so a crash or a failure plays out in seconds, not the
 * 30-second default. An existing sandbox queue is left exactly as it is.
 */
export const SANDBOX_CONFIG: Partial<QueueConfig> = {
  lease_ms: 5000,
  max_attempts: 3,
  backoff_base_ms: 1000,
  backoff_max_ms: 8000,
};

export interface SimSettings {
  /** Messages published per second, 0 to 100. */
  rate: number;
  /** Simulated consumers, 0 to 10. */
  consumers: number;
  /** How long a normal consumer works on one message, before jitter. */
  processingMs: number;
  /** The share of deliveries a consumer fails (nacks), 0 to 100. */
  failPct: number;
}

export const LIMITS = {
  rate: { min: 0, max: 100 },
  consumers: { min: 0, max: 10 },
  processingMs: { min: 50, max: 5000 },
  failPct: { min: 0, max: 100 },
} as const;

export const DEFAULT_SETTINGS: SimSettings = { rate: 20, consumers: 3, processingMs: 300, failPct: 10 };

export type ConsumerMode = "normal" | "slow" | "crashed";

/** The slice of the API client the simulator uses; tests pass a fake broker. */
export interface SimApi {
  queues(): Promise<QueueSnapshot[]>;
  putQueue(name: string, config: Partial<QueueConfig>): Promise<QueueSnapshot>;
  publish(name: string, body: unknown): Promise<{ id: number }>;
  receive(name: string, consumer: string, wait: string): Promise<Delivery | null>;
  ack(name: string, id: number, consumer: string): Promise<void>;
  nack(name: string, id: number, consumer: string, init?: RequestInit): Promise<void>;
  extend(name: string, id: number, consumer: string): Promise<{ lease_deadline: string }>;
  deleteQueue(name: string): Promise<void>;
}

export interface SimClock {
  now(): number;
  setTimeout(fn: () => void, ms: number): unknown;
  clearTimeout(handle: unknown): void;
}

export interface SimWorkerView {
  id: string;
  mode: ConsumerMode;
  /** The message it is working on, if any. */
  holding?: { id: number; attempt: number };
  /** Set while crashed: the message whose lease it abandoned. Absent if it crashed holding nothing. */
  abandoned?: number;
  acked: number;
  failed: number;
}

export interface SimView {
  status: "idle" | "starting" | "running";
  queue: string;
  settings: SimSettings;
  /** The sandbox queue's lease, once known. */
  leaseMs: number;
  /** When it started, on the injected clock. */
  startedAt?: number;
  workers: readonly SimWorkerView[];
  totals: { published: number; acked: number; nacked: number; extended: number; abandoned: number; lost: number };
  /** Achieved rates over the last second, which can fall short of the settings. */
  rates: { published: number; settled: number };
  /** Why the last start failed, or why it stopped on its own. */
  error?: string;
}

const TICK_MS = 50;
/** An idle consumer asks again after 250–500ms, so consumers do not poll in lockstep. */
const IDLE_POLL_MS = [250, 500] as const;
/** Publishes allowed to wait for a slot before the producer holds back. */
const MAX_WAITING_PUBLISHES = 10;
/** Network failures in a row before the simulation gives up. */
const MAX_NET_FAILURES = 5;
const TASKS = ["send-email", "resize-image", "charge-card", "sync-crm", "render-invoice", "notify-slack"] as const;

interface Held {
  id: number;
  attempt: number;
  receivedAt: number;
  finishAt: number;
  leaseEnd: number;
  nextExtendAt: number;
}

interface Worker {
  id: string;
  mode: ConsumerMode;
  held: Held | null;
  /** The message whose lease it left behind when it crashed, if it held one. */
  abandoned?: number;
  /** A request for this worker is in flight; it makes at most one at a time. */
  busy: boolean;
  nextPollAt: number;
  acked: number;
  failed: number;
}

interface Abandoned {
  id: number;
  consumer: string;
  leaseEnd: number;
}

/** Rejection reason for work dropped by stop(); not a failure worth counting. */
const CLEARED = Symbol("cleared");

const clampInt = (v: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, Math.round(Number.isFinite(v) ? v : lo)));

export function clampSettings(s: Partial<SimSettings>, base: SimSettings = DEFAULT_SETTINGS): SimSettings {
  return {
    rate: clampInt(s.rate ?? base.rate, LIMITS.rate.min, LIMITS.rate.max),
    consumers: clampInt(s.consumers ?? base.consumers, LIMITS.consumers.min, LIMITS.consumers.max),
    processingMs: clampInt(s.processingMs ?? base.processingMs, LIMITS.processingMs.min, LIMITS.processingMs.max),
    failPct: clampInt(s.failPct ?? base.failPct, LIMITS.failPct.min, LIMITS.failPct.max),
  };
}

/** A network failure, as opposed to the broker answering with an error. */
const isNetworkError = (e: unknown) => !(e instanceof ApiError) && e !== CLEARED;

export class Simulation {
  private status: SimView["status"] = "idle";
  private settings: SimSettings;
  private leaseMs: number = SANDBOX_CONFIG.lease_ms!;
  private workers: Worker[] = [];
  private abandoned: Abandoned[] = [];
  private totals = { published: 0, acked: 0, nacked: 0, extended: 0, abandoned: 0, lost: 0 };
  private recent = { published: [] as number[], settled: [] as number[] };
  private error: string | undefined;
  private startedAt: number | undefined;
  private tokens = 0;
  private bodySeq = 0;
  private netFailures = 0;
  private lastTick = 0;
  private timer: unknown;
  /** Bumped by every stop, so answers to requests made before it are recognised. */
  private epoch = 0;
  private readonly pool: RequestPool;
  private view: SimView;
  private dirty = false;
  private lastEmit = 0;
  private readonly subs = new Set<() => void>();

  constructor(
    private readonly api: SimApi,
    private readonly clock: SimClock,
    private readonly random: () => number = Math.random,
    settings: Partial<SimSettings> = {},
    readonly queue: string = SIM_QUEUE,
  ) {
    this.settings = clampSettings(settings);
    this.pool = new RequestPool(3);
    this.view = this.build();
  }

  // ---- reading -------------------------------------------------------------

  getView = (): SimView => this.view;

  subscribe = (fn: () => void): (() => void) => {
    this.subs.add(fn);
    return () => this.subs.delete(fn);
  };

  /** Leases this tab holds right now, including ones a crashed consumer abandoned. */
  held(): { id: number; consumer: string }[] {
    const now = this.clock.now();
    const out: { id: number; consumer: string }[] = [];
    for (const w of this.workers) if (w.held) out.push({ id: w.held.id, consumer: w.id });
    for (const a of this.abandoned) if (a.leaseEnd > now) out.push({ id: a.id, consumer: a.consumer });
    return out;
  }

  // ---- control -------------------------------------------------------------

  /**
   * Starts the simulation. Creates the sandbox queue with short leases if it
   * does not exist yet, and reads its lease if it does.
   */
  async start(settings: Partial<SimSettings> = {}): Promise<void> {
    if (this.status !== "idle") return;
    this.settings = clampSettings(settings, this.settings);
    this.status = "starting";
    this.error = undefined;
    this.emit();
    const epoch = this.epoch;
    try {
      // Look the queue up in the list rather than GET it: a 404 for a queue
      // that does not exist yet is expected here, but the browser would log
      // it as a console error all the same.
      const snap = (await this.api.queues()).find((q) => q.name === this.queue) ?? (await this.api.putQueue(this.queue, SANDBOX_CONFIG));
      if (epoch !== this.epoch) return; // stopped while starting
      this.leaseMs = snap.config.lease_ms;
    } catch (e) {
      if (epoch !== this.epoch) return;
      this.status = "idle";
      this.error = isNetworkError(e)
        ? "The broker did not answer, so the simulation could not start."
        : `The broker refused to set up the ${this.queue} queue: ${(e as Error).message}`;
      this.emit();
      return;
    }
    this.status = "running";
    this.startedAt = this.clock.now();
    this.netFailures = 0;
    this.tokens = 0;
    this.lastTick = this.clock.now();
    this.resize();
    this.emit();
    this.timer = this.clock.setTimeout(this.tick, TICK_MS);
  }

  /**
   * Stops everything and gives back every lease this tab holds with a nack,
   * so the queue settles at once instead of waiting for leases to expire.
   */
  async stop(reason?: string): Promise<void> {
    if (this.status === "idle") return;
    const held = this.held();
    this.halt(reason);
    await Promise.allSettled(held.map((h) => this.pool.run(Priority.settle, () => this.api.nack(this.queue, h.id, h.consumer))));
  }

  /**
   * The tab is going away. Nacks every held lease with fetch keepalive, which
   * the browser finishes even after the page is gone, so nothing this tab
   * held sits leased until its lease runs out. Must stay synchronous: a
   * request started after pagehide returns is not guaranteed to be sent.
   */
  pagehide(): number {
    if (this.status === "idle") return 0;
    const held = this.held();
    for (const h of held) this.api.nack(this.queue, h.id, h.consumer, { keepalive: true }).catch(() => {});
    this.halt();
    return held.length;
  }

  /**
   * Deletes the sandbox queue with everything in it, so the broker is as it
   * was before the first simulation. Only while stopped: a running simulation
   * would publish a new sandbox into being at once. A sandbox that is already
   * gone counts as removed. The totals start again from zero.
   */
  async removeQueue(): Promise<void> {
    if (this.status !== "idle") throw new Error("Stop the simulation before removing its queue.");
    try {
      await this.api.deleteQueue(this.queue);
    } catch (e) {
      if (!(e instanceof ApiError && e.status === 404)) throw e;
    }
    this.totals = { published: 0, acked: 0, nacked: 0, extended: 0, abandoned: 0, lost: 0 };
    this.abandoned = [];
    this.error = undefined;
    this.emit();
  }

  /** Changes settings, live if running. Fewer consumers give back what the removed ones held. */
  set(settings: Partial<SimSettings>): void {
    this.settings = clampSettings(settings, this.settings);
    if (this.status === "running") {
      this.resize();
      // Work in progress picks up a new processing time from its next message.
    }
    this.emit();
  }

  /**
   * Crash: the consumer stops dead and abandons its lease, like a process
   * killed mid-job. The broker redelivers the message when the lease runs out.
   * Slow: it keeps working well past its lease and extends the lease to keep
   * the message, like a worker on a long job. Normal: back to its usual pace,
   * or restarted after a crash.
   */
  setMode(id: string, mode: ConsumerMode): void {
    const w = this.workers.find((x) => x.id === id);
    if (!w || w.mode === mode) return;
    const now = this.clock.now();
    const was = w.mode;
    w.mode = mode;
    if (mode === "crashed") {
      if (w.held) {
        this.abandoned.push({ id: w.held.id, consumer: w.id, leaseEnd: w.held.leaseEnd });
        this.totals.abandoned++;
        w.abandoned = w.held.id;
        w.held = null;
      }
    } else if (was === "crashed") {
      w.abandoned = undefined;
      w.nextPollAt = now;
    }
    if (w.held && mode === "slow") {
      w.held.finishAt = w.held.receivedAt + this.slowMs();
      w.held.nextExtendAt = now;
    }
    if (w.held && mode === "normal") w.held.finishAt = Math.min(w.held.finishAt, now + this.workMs());
    this.emit();
  }

  // ---- the loop --------------------------------------------------------------

  private tick = (): void => {
    this.timer = undefined;
    if (this.status !== "running") return;
    const now = this.clock.now();
    // A hidden tab runs timers at most once a second. Never make up more
    // than a second of publishing in one go when it comes back.
    const dt = Math.min(now - this.lastTick, 1000);
    this.lastTick = now;
    this.produce(dt);
    for (const w of this.workers) this.step(w, now);
    this.abandoned = this.abandoned.filter((a) => a.leaseEnd > now);
    // Rebuild the view at most every 100ms (the same pace as the rest of the
    // UI, D-019), and at least every 500ms so the achieved rates decay to
    // zero when nothing is happening.
    const age = now - this.lastEmit;
    if ((this.dirty && age >= 100) || age >= 500) this.emit();
    this.timer = this.clock.setTimeout(this.tick, TICK_MS);
  };

  private produce(dt: number): void {
    const rate = this.settings.rate;
    if (rate <= 0) {
      this.tokens = 0;
      return;
    }
    // A token bucket holding at most a quarter second of messages: when the
    // pool cannot keep up, the shortfall shows as a lower achieved rate
    // instead of a burst later.
    this.tokens = Math.min(this.tokens + (rate * dt) / 1000, Math.max(1, rate / 4));
    while (this.tokens >= 1 && this.pool.waiting(Priority.publish) < MAX_WAITING_PUBLISHES) {
      this.tokens -= 1;
      this.publishOne();
    }
  }

  private publishOne(): void {
    const n = ++this.bodySeq;
    const body = { simulated: true, task: TASKS[n % TASKS.length], n };
    this.pool
      .run(Priority.publish, () => this.api.publish(this.queue, body))
      .then(
        () => {
          this.answered();
          this.totals.published++;
          this.recent.published.push(this.clock.now());
          this.dirty = true;
        },
        (e) => this.failed(e),
      );
  }

  private step(w: Worker, now: number): void {
    if (w.mode === "crashed" || w.busy) return;
    const h = w.held;
    if (h) {
      if (now >= h.finishAt) this.settle(w, h);
      else if (w.mode === "slow" && now >= h.nextExtendAt) this.extendLease(w, h);
      return;
    }
    if (now >= w.nextPollAt) this.receive(w);
  }

  private receive(w: Worker): void {
    w.busy = true;
    const epoch = this.epoch;
    this.pool.run(Priority.receive, () => this.api.receive(this.queue, w.id, "0s")).then(
      (d) => {
        w.busy = false;
        this.answered();
        const now = this.clock.now();
        if (!d) {
          w.nextPollAt = now + this.jitter(IDLE_POLL_MS);
          return;
        }
        this.dirty = true;
        if (epoch !== this.epoch || !this.workers.includes(w)) {
          // Stopped, or this consumer was removed, while the receive was in
          // flight: give the message straight back.
          this.api.nack(this.queue, d.id, w.id).catch(() => {});
          return;
        }
        const leaseEnd = now + this.leaseMs;
        if (w.mode === "crashed") {
          // It crashed with a receive in flight: the lease is abandoned.
          this.abandoned.push({ id: d.id, consumer: w.id, leaseEnd });
          this.totals.abandoned++;
          return;
        }
        w.held = {
          id: d.id,
          attempt: d.attempt,
          receivedAt: now,
          finishAt: now + (w.mode === "slow" ? this.slowMs() : this.workMs()),
          leaseEnd,
          nextExtendAt: now + this.leaseMs / 2,
        };
      },
      (e) => {
        w.busy = false;
        w.nextPollAt = this.clock.now() + this.jitter(IDLE_POLL_MS);
        // A missing queue (deleted by a memory-mode restart) is just empty.
        if (e instanceof ApiError && e.status === 404) return this.answered();
        this.failed(e);
      },
    );
  }

  private settle(w: Worker, h: Held): void {
    w.busy = true;
    const fail = this.random() * 100 < this.settings.failPct;
    const call = () => (fail ? this.api.nack(this.queue, h.id, w.id) : this.api.ack(this.queue, h.id, w.id));
    this.pool.run(Priority.settle, call).then(
      () => {
        w.busy = false;
        this.answered();
        if (w.held === h) w.held = null;
        this.abandoned = this.abandoned.filter((a) => a.id !== h.id);
        if (fail) {
          this.totals.nacked++;
          w.failed++;
        } else {
          this.totals.acked++;
          w.acked++;
        }
        this.recent.settled.push(this.clock.now());
        w.nextPollAt = this.clock.now(); // a busy worker asks for the next one at once
        this.dirty = true;
      },
      (e) => {
        w.busy = false;
        if (e === CLEARED) return;
        // The lease is gone (it expired, or the broker restarted). Retrying
        // cannot win it back, so let it go and count it.
        if (w.held === h) w.held = null;
        this.totals.lost++;
        this.dirty = true;
        w.nextPollAt = this.clock.now();
        if (isNetworkError(e)) this.failed(e);
        else this.answered();
      },
    );
  }

  private extendLease(w: Worker, h: Held): void {
    w.busy = true;
    this.pool.run(Priority.settle, () => this.api.extend(this.queue, h.id, w.id)).then(
      () => {
        w.busy = false;
        this.answered();
        const now = this.clock.now();
        h.leaseEnd = now + this.leaseMs;
        h.nextExtendAt = now + this.leaseMs / 2;
        this.totals.extended++;
        this.dirty = true;
      },
      (e) => {
        w.busy = false;
        if (e === CLEARED) return;
        if (w.held === h) w.held = null;
        this.totals.lost++;
        this.dirty = true;
        if (isNetworkError(e)) this.failed(e);
        else this.answered();
      },
    );
  }

  // ---- helpers ---------------------------------------------------------------

  /** Adds or removes consumers to match the setting. Removed ones nack what they hold. */
  private resize(): void {
    const want = this.settings.consumers;
    const now = this.clock.now();
    while (this.workers.length < want) {
      this.workers.push({
        id: `sim-${this.workers.length + 1}`,
        mode: "normal",
        held: null,
        busy: false,
        nextPollAt: now + this.jitter([0, 200]),
        acked: 0,
        failed: 0,
      });
    }
    for (const w of this.workers.splice(want)) {
      if (w.held) {
        const h = w.held;
        this.pool.run(Priority.settle, () => this.api.nack(this.queue, h.id, w.id)).catch(() => {});
      }
    }
  }

  private halt(reason?: string): void {
    this.epoch++;
    this.status = "idle";
    this.startedAt = undefined;
    this.error = reason;
    if (this.timer !== undefined) this.clock.clearTimeout(this.timer);
    this.timer = undefined;
    this.pool.clear(CLEARED);
    this.workers = [];
    this.abandoned = [];
    this.emit();
  }

  private workMs(): number {
    // ±25% jitter so consumers drift apart instead of finishing in step.
    return this.settings.processingMs * (0.75 + 0.5 * this.random());
  }

  /** A slow consumer outlasts its lease several times over, extending as it goes. */
  private slowMs(): number {
    return Math.max(this.settings.processingMs * 4, this.leaseMs * 2.5);
  }

  private jitter([lo, hi]: readonly [number, number]): number {
    return lo + (hi - lo) * this.random();
  }

  private answered(): void {
    this.netFailures = 0;
  }

  private failed(e: unknown): void {
    if (e === CLEARED) return;
    this.dirty = true;
    if (!isNetworkError(e)) return this.answered();
    if (++this.netFailures >= MAX_NET_FAILURES && this.status === "running") {
      this.halt("The broker stopped answering, so the simulation stopped. Nothing is lost: what it held comes back when the leases run out.");
    }
  }

  private emit(): void {
    this.dirty = false;
    this.lastEmit = this.clock.now();
    this.view = this.build();
    for (const fn of this.subs) fn();
  }

  private build(): SimView {
    const now = this.clock.now();
    const since = now - 1000;
    this.recent.published = this.recent.published.filter((t) => t > since);
    this.recent.settled = this.recent.settled.filter((t) => t > since);
    return {
      status: this.status,
      queue: this.queue,
      settings: this.settings,
      leaseMs: this.leaseMs,
      startedAt: this.startedAt,
      workers: this.workers.map((w) => ({
        id: w.id,
        mode: w.mode,
        holding: w.held ? { id: w.held.id, attempt: w.held.attempt } : undefined,
        abandoned: w.mode === "crashed" ? w.abandoned : undefined,
        acked: w.acked,
        failed: w.failed,
      })),
      totals: { ...this.totals },
      rates: { published: this.recent.published.length, settled: this.recent.settled.length },
      error: this.error,
    };
  }
}
