// A tiny in-memory broker with the same lease rules as the real one, enough
// to drive the simulator under fake timers. Every call goes through
// setTimeout(latency), so concurrency is observable.

import { ApiError } from "../data/api";
import type { Delivery, QueueConfig, QueueSnapshot } from "../data/types";
import type { SimApi } from "./engine";

export interface Call {
  op: "queues" | "putQueue" | "publish" | "receive" | "ack" | "nack" | "extend" | "deleteQueue";
  id?: number;
  consumer?: string;
  keepalive?: boolean;
  at: number;
}

interface Lease {
  consumer: string;
  attempt: number;
  until: number;
}

const DEFAULT_CONFIG: QueueConfig = {
  lease_ms: 30000,
  max_attempts: 5,
  backoff_base_ms: 1000,
  backoff_max_ms: 60000,
  dedupe_window_ms: 0,
  retention_ms: 0,
};

export class FakeBroker implements SimApi {
  config: QueueConfig | null = null;
  ready: { id: number; attempt: number }[] = [];
  leases = new Map<number, Lease>();
  calls: Call[] = [];
  inFlight = 0;
  maxInFlight = 0;
  nextId = 1;
  /** When set, every call fails as if the network were down. */
  down = false;

  constructor(
    private readonly latencyMs = 1,
    exists?: Partial<QueueConfig>,
  ) {
    if (exists) this.config = { ...DEFAULT_CONFIG, ...exists };
  }

  /** Publishes straight into the queue, as another client would. */
  seed(n: number): void {
    for (let i = 0; i < n; i++) this.ready.push({ id: this.nextId++, attempt: 0 });
  }

  /** Expires a lease now, as the broker would when it runs out. */
  expire(id: number): void {
    const l = this.leases.get(id);
    if (!l) return;
    this.leases.delete(id);
    this.ready.push({ id, attempt: l.attempt });
  }

  callsOf(op: Call["op"], consumer?: string): Call[] {
    return this.calls.filter((c) => c.op === op && (consumer === undefined || c.consumer === consumer));
  }

  private async answer<T>(call: Omit<Call, "at">, fn: () => T): Promise<T> {
    this.calls.push({ ...call, at: Date.now() });
    this.inFlight++;
    this.maxInFlight = Math.max(this.maxInFlight, this.inFlight);
    try {
      await new Promise((r) => setTimeout(r, this.latencyMs));
      if (this.down) throw new TypeError("Failed to fetch");
      this.expireDue();
      return fn();
    } finally {
      this.inFlight--;
    }
  }

  private expireDue(): void {
    const now = Date.now();
    for (const [id, l] of this.leases) if (l.until <= now) this.expire(id);
  }

  private snap(): QueueSnapshot {
    return {
      name: "sandbox",
      config: this.config!,
      stats: { ready: this.ready.length, leased: this.leases.size, acked: 0, dead: 0, delayed: 0 },
      seq: 0,
    };
  }

  private owned(id: number, consumer: string): Lease {
    const l = this.leases.get(id);
    if (!l || l.consumer !== consumer) throw new ApiError(409, "not_leased", `message ${id} is not leased to ${consumer}`);
    return l;
  }

  queues = () => this.answer({ op: "queues" }, () => (this.config ? [this.snap()] : []));

  putQueue = (_name: string, cfg: Partial<QueueConfig>) =>
    this.answer({ op: "putQueue" }, () => {
      this.config = { ...DEFAULT_CONFIG, ...this.config, ...cfg };
      return this.snap();
    });

  deleteQueue = (_name: string) =>
    this.answer({ op: "deleteQueue" }, () => {
      if (!this.config) throw new ApiError(404, "queue_not_found", "no such queue");
      this.config = null;
      this.ready = [];
      this.leases.clear();
    });

  publish = (_name: string, _body: unknown) =>
    this.answer({ op: "publish" }, () => {
      const id = this.nextId++;
      this.ready.push({ id, attempt: 0 });
      return { id };
    });

  receive = (_name: string, consumer: string, _wait: string) =>
    this.answer({ op: "receive", consumer }, (): Delivery | null => {
      if (!this.config) throw new ApiError(404, "queue_not_found", "no such queue");
      const m = this.ready.shift();
      if (!m) return null;
      const attempt = m.attempt + 1;
      this.leases.set(m.id, { consumer, attempt, until: Date.now() + this.config.lease_ms });
      return { id: m.id, body: {}, attempt, lease_deadline: new Date(Date.now() + this.config.lease_ms).toISOString() };
    });

  ack = (_name: string, id: number, consumer: string) =>
    this.answer({ op: "ack", id, consumer }, () => {
      this.owned(id, consumer);
      this.leases.delete(id);
    });

  nack = (_name: string, id: number, consumer: string, init?: RequestInit) => {
    const call = { op: "nack" as const, id, consumer, keepalive: init?.keepalive === true };
    return this.answer(call, () => {
      const l = this.owned(id, consumer);
      this.leases.delete(id);
      this.ready.push({ id, attempt: l.attempt });
    });
  };

  extend = (_name: string, id: number, consumer: string) =>
    this.answer({ op: "extend", id, consumer }, () => {
      const l = this.owned(id, consumer);
      l.until = Date.now() + this.config!.lease_ms;
      return { lease_deadline: new Date(l.until).toISOString() };
    });
}

/** A small seeded generator (mulberry32), so runs repeat exactly. */
export function seeded(seed = 1): () => number {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

export const fakeClock = {
  now: () => Date.now(),
  setTimeout: (fn: () => void, ms: number) => setTimeout(fn, ms),
  clearTimeout: (h: unknown) => clearTimeout(h as ReturnType<typeof setTimeout>),
};
