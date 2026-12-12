// The shapes this package hands to its users: camelCase, with Dates for times.
// The broker's wire format (snake_case, README "API reference") stays inside
// client.ts.

/** A queue's settings. Every field has a broker default; see README "Queues". */
export interface QueueConfig {
  /** How long a consumer holds a message before the broker takes it back. */
  leaseMs: number;
  /** Deliveries before a message is dead-lettered. */
  maxAttempts: number;
  /** First retry backoff; it doubles each attempt. Negative turns backoff off. */
  backoffBaseMs: number;
  /** The most a retry backoff can grow to. */
  backoffMaxMs: number;
  /** How long a dedupe key is remembered. Negative turns dedupe off. */
  dedupeWindowMs: number;
  /** How long an acked message stays queryable. */
  retentionMs: number;
}

/** How many messages are in each state. `acked` is a running total. */
export interface QueueStats {
  ready: number;
  leased: number;
  delayed: number;
  acked: number;
  dead: number;
}

export interface QueueInfo {
  name: string;
  config: QueueConfig;
  stats: QueueStats;
  /** The number of the last event these stats include. */
  seq: number;
}

export interface PublishOptions {
  /** Hold the message this long before it can be received. */
  delayMs?: number;
  /**
   * Makes the publish idempotent within the queue's dedupe window: publishing
   * again with the same key returns the first message's id and adds nothing.
   */
  dedupeKey?: string;
}

export interface Published {
  id: number;
  /** True when the dedupe key was already used and nothing was added. */
  deduplicated: boolean;
}

/** One message handed to a consumer, from `receive()`. Settle it with ack or nack. */
export interface Delivery<T = unknown> {
  readonly queue: string;
  readonly id: number;
  readonly body: T;
  /** 1 on the first delivery; higher means a redelivery. */
  readonly attempt: number;
  /** When the lease ends, unless extended. */
  readonly leaseDeadline: Date;
  /** The consumer holding the lease. */
  readonly consumer: string;
  /** Done: the message is removed from the queue. */
  ack(): Promise<void>;
  /** Failed: it is retried after a backoff, or dead-lettered on its last attempt. */
  nack(): Promise<void>;
  /** Still working: pushes the lease out by a full lease and returns the new deadline. */
  extend(): Promise<Date>;
}

/** One message handed to a `consume()` handler. It is acked or nacked for you. */
export interface Job<T = unknown> {
  readonly queue: string;
  readonly id: number;
  readonly body: T;
  /** 1 on the first delivery; higher means a redelivery. */
  readonly attempt: number;
  /** When the lease ends. It moves later each time the lease is extended for you. */
  readonly leaseDeadline: Date;
  /** The consumer holding the lease. */
  readonly consumer: string;
  /**
   * Aborted, with a LeaseLostError, if the lease is lost while the handler
   * runs. Pass it to fetch() and the like to stop work that no longer counts.
   */
  readonly signal: AbortSignal;
}

export type DeadCause = "nack" | "lease_expired" | "manual" | "none";

export interface DeadLetter<T = unknown> {
  id: number;
  attempts: number;
  /** Why it died: nacked on its last attempt, or its last lease ran out. */
  cause: DeadCause;
  deadSince: Date;
  dedupeKey?: string;
  /** Only when listed with `includeBodies: true`. */
  body?: T;
}

export interface DeadPage<T = unknown> {
  messages: DeadLetter<T>[];
  /** Dead letters in the queue in all. */
  total: number;
  /** Pass as `after` for the next page; absent on the last one. */
  nextAfter?: number;
}
