// The client: a thin, typed layer over the broker's HTTP API, plus consume(),
// which is the reason to use it instead of fetch (see consume.ts).
//
// It uses only fetch, so it runs anywhere fetch does: Node 20+, Bun, Deno,
// browsers and edge runtimes. Nothing here imports a Node module.
import { Consumer, type ConsumeOptions, type Handler } from "./consume.js";
import { ApiError } from "./errors.js";
import { request, queuePath, type Fetch, type Transport } from "./http.js";
import type { DeadCause, DeadPage, Delivery, PublishOptions, Published, QueueConfig, QueueInfo } from "./types.js";

/** Where a client looks for the broker when not told: RELAYMQ_URL, else the default port. */
export const DEFAULT_URL = "http://localhost:7070";

export interface ClientOptions {
  /** The broker's address. Defaults to the RELAYMQ_URL environment variable, then http://localhost:7070. */
  url?: string;
  /** A fetch to use instead of the global one (for a proxy agent, or tests). */
  fetch?: Fetch;
}

// --- wire shapes (README "API reference") -----------------------------------

interface WireConfig {
  lease_ms: number;
  max_attempts: number;
  backoff_base_ms: number;
  backoff_max_ms: number;
  dedupe_window_ms: number;
  retention_ms: number;
}
interface WireQueue {
  name: string;
  config: WireConfig;
  stats: QueueInfo["stats"];
  seq: number;
}
interface WireDelivery {
  id: number;
  body: unknown;
  attempt: number;
  lease_deadline: string;
}
interface WireDeadPage {
  messages: { id: number; attempts: number; cause: string; dead_since: string; dedupe_key?: string; body?: unknown }[];
  total: number;
  next_after?: number;
}

const fromWireConfig = (c: WireConfig): QueueConfig => ({
  leaseMs: c.lease_ms,
  maxAttempts: c.max_attempts,
  backoffBaseMs: c.backoff_base_ms,
  backoffMaxMs: c.backoff_max_ms,
  dedupeWindowMs: c.dedupe_window_ms,
  retentionMs: c.retention_ms,
});
const fromWireQueue = (q: WireQueue): QueueInfo => ({ name: q.name, config: fromWireConfig(q.config), stats: q.stats, seq: q.seq });

function envURL(): string | undefined {
  // Read defensively: there is no `process` in a browser.
  const env = (globalThis as { process?: { env?: Record<string, string | undefined> } }).process?.env;
  return env?.RELAYMQ_URL || undefined;
}

/**
 * A connection to one broker. Cheap to make and holds no connection of its
 * own; make one and share it.
 *
 * ```ts
 * const mq = new RelayMQ();
 * await mq.publish("emails", { to: "ada@example.com" });
 * mq.consume("emails", async (job) => sendEmail(job.body));
 * ```
 */
export class RelayMQ {
  readonly url: string;
  /** @internal */
  readonly transport: Transport;

  constructor(options: string | ClientOptions = {}) {
    const o = typeof options === "string" ? { url: options } : options;
    this.url = (o.url ?? envURL() ?? DEFAULT_URL).replace(/\/+$/, "");
    const f = o.fetch ?? globalThis.fetch;
    if (typeof f !== "function") throw new TypeError("relaymq: no fetch available; pass one in ClientOptions.fetch");
    // Bound, so a global fetch is never called with the wrong `this`.
    this.transport = { url: this.url, fetch: f.bind(globalThis) };
  }

  // --- producing --------------------------------------------------------------

  /**
   * Adds a message to a queue, creating the queue if it does not exist.
   * `body` is any JSON value.
   */
  async publish<T = unknown>(queue: string, body: T, options: PublishOptions = {}): Promise<Published> {
    const req: Record<string, unknown> = { body };
    if (options.delayMs) req.delay_ms = options.delayMs;
    if (options.dedupeKey) req.dedupe_key = options.dedupeKey;
    const res = await request<{ id: number; deduplicated?: boolean }>(this.transport, "POST", `${queuePath(queue)}/messages`, req);
    return { id: res!.id, deduplicated: res!.deduplicated === true };
  }

  // --- consuming --------------------------------------------------------------

  /**
   * Runs `handler` for every message on `queue` until stopped. While a handler
   * runs its lease is extended for you; when it returns the message is acked,
   * and when it throws the message is nacked (retried after a backoff, or
   * dead-lettered on its last attempt).
   *
   * It is fine to call this before the queue exists: the consumer waits for
   * the first publish.
   *
   * ```ts
   * const consumer = mq.consume("emails", async (job) => {
   *   await sendEmail(job.body, { signal: job.signal });
   * }, { concurrency: 4 });
   * process.on("SIGTERM", () => consumer.stop());
   * ```
   */
  consume<T = unknown>(queue: string, handler: Handler<T>, options: ConsumeOptions = {}): Consumer {
    return new Consumer(this, queue, handler as Handler<unknown>, options);
  }

  /**
   * Takes one message, if there is one, and leases it to `consumer`. Waits up
   * to `waitMs` (at most 60s) for one to arrive. Returns null if none did, or
   * if the queue does not exist. Most code wants consume() instead.
   */
  async receive<T = unknown>(queue: string, options: { consumer: string; waitMs?: number; signal?: AbortSignal }): Promise<Delivery<T> | null> {
    const p = new URLSearchParams({ consumer: options.consumer });
    if (options.waitMs) p.set("wait", `${Math.min(60_000, Math.ceil(options.waitMs))}ms`);
    let d: WireDelivery | null;
    try {
      d = await request<WireDelivery>(this.transport, "POST", `${queuePath(queue)}/receive?${p}`, undefined, options.signal);
    } catch (e) {
      // A queue appears with its first publish; until then there is simply
      // nothing to receive.
      if (e instanceof ApiError && e.code === "queue_not_found") return null;
      throw e;
    }
    if (!d) return null;
    return this.delivery<T>(queue, options.consumer, d);
  }

  /** @internal Wraps a wire delivery with its settle methods. */
  delivery<T>(queue: string, consumer: string, d: WireDelivery): Delivery<T> {
    const base = `${queuePath(queue)}/messages/${d.id}`;
    const t = this.transport;
    let deadline = new Date(d.lease_deadline);
    return {
      queue,
      id: d.id,
      body: d.body as T,
      attempt: d.attempt,
      get leaseDeadline() {
        return deadline;
      },
      consumer,
      ack: async () => {
        await request(t, "POST", `${base}/ack`, { consumer });
      },
      nack: async () => {
        await request(t, "POST", `${base}/nack`, { consumer });
      },
      extend: async () => {
        const r = await request<{ lease_deadline: string }>(t, "POST", `${base}/extend`, { consumer });
        deadline = new Date(r!.lease_deadline);
        return deadline;
      },
    };
  }

  // --- queues -----------------------------------------------------------------

  /** Every queue, with its settings and counts. */
  async queues(): Promise<QueueInfo[]> {
    const res = await request<{ queues: WireQueue[] }>(this.transport, "GET", "/v1/queues");
    return res!.queues.map(fromWireQueue);
  }

  /** One queue's settings and counts. Throws ApiError `queue_not_found` if there is no such queue. */
  async queue(name: string): Promise<QueueInfo> {
    return fromWireQueue((await request<WireQueue>(this.transport, "GET", queuePath(name)))!);
  }

  /**
   * Creates a queue with these settings, or changes an existing queue's
   * settings from now on. Omitted settings take the broker's defaults (this
   * replaces the whole config; it does not merge). Publishing creates a queue
   * with defaults, so this is only needed for other settings.
   */
  async createQueue(name: string, config: Partial<QueueConfig> = {}): Promise<QueueInfo> {
    const body: Partial<WireConfig> = {};
    if (config.leaseMs !== undefined) body.lease_ms = config.leaseMs;
    if (config.maxAttempts !== undefined) body.max_attempts = config.maxAttempts;
    if (config.backoffBaseMs !== undefined) body.backoff_base_ms = config.backoffBaseMs;
    if (config.backoffMaxMs !== undefined) body.backoff_max_ms = config.backoffMaxMs;
    if (config.dedupeWindowMs !== undefined) body.dedupe_window_ms = config.dedupeWindowMs;
    if (config.retentionMs !== undefined) body.retention_ms = config.retentionMs;
    return fromWireQueue((await request<WireQueue>(this.transport, "PUT", queuePath(name), body))!);
  }

  /** Deletes a queue and every message in it. Throws ApiError `queue_not_found` if there is no such queue. */
  async deleteQueue(name: string): Promise<void> {
    await request(this.transport, "DELETE", queuePath(name));
  }

  // --- dead letters -----------------------------------------------------------

  /** One page of a queue's dead letters, oldest first. */
  async deadLetters<T = unknown>(queue: string, options: { limit?: number; after?: number; includeBodies?: boolean } = {}): Promise<DeadPage<T>> {
    const p = new URLSearchParams();
    if (options.limit) p.set("limit", String(options.limit));
    if (options.after) p.set("after", String(options.after));
    if (options.includeBodies) p.set("include_bodies", "true");
    const q = p.size ? `?${p}` : "";
    const res = (await request<WireDeadPage>(this.transport, "GET", `${queuePath(queue)}/dead${q}`))!;
    const page: DeadPage<T> = {
      total: res.total,
      messages: res.messages.map((m) => {
        const out: DeadPage<T>["messages"][number] = { id: m.id, attempts: m.attempts, cause: m.cause as DeadCause, deadSince: new Date(m.dead_since) };
        if (m.dedupe_key) out.dedupeKey = m.dedupe_key;
        if ("body" in m) out.body = m.body as T;
        return out;
      }),
    };
    if (res.next_after) page.nextAfter = res.next_after;
    return page;
  }

  /** Sends a dead letter back to the queue with a fresh attempt count. */
  async requeue(queue: string, id: number): Promise<void> {
    await request(this.transport, "POST", `${queuePath(queue)}/dead/${id}/requeue`);
  }

  // --- the broker -------------------------------------------------------------

  /** Resolves if the broker is up; `startedAt` changes exactly when it restarts. */
  async health(): Promise<{ status: string; startedAt: Date }> {
    const h = (await request<{ status: string; started_at: string }>(this.transport, "GET", "/healthz"))!;
    return { status: h.status, startedAt: new Date(h.started_at) };
  }
}
