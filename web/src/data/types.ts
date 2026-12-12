// Wire types: exactly what the broker sends (README "API reference" and
// "Live events"). Kept separate from the view state in state.ts, the same
// way the Go side separates wire types from internal ones.

export const EVENT_TYPES = [
  "published",
  "received",
  "acked",
  "nacked",
  "lease_expired",
  "lease_extended",
  "dead_lettered",
  "promoted",
  "requeued",
  // Not about a message: the whole queue is gone. Numbered one past the
  // queue's last event; a queue made later with the same name starts at 1.
  "queue_deleted",
] as const;
export type EventType = (typeof EVENT_TYPES)[number];
/** The events that are steps in one message's life: every type but queue_deleted. */
export type MessageEventType = Exclude<EventType, "queue_deleted">;

export type Cause = "nack" | "lease_expired" | "manual";

/** One event from /v1/events. Times are UTC RFC 3339 strings. */
export interface WireEvent {
  queue: string;
  seq: number;
  type: EventType;
  message_id: number;
  consumer?: string;
  attempt: number;
  cause?: Cause;
  available_at?: string;
  lease_deadline?: string;
  dedupe_key?: string;
  /** Only on published, and only with include_bodies=true. Any JSON value. */
  body?: unknown;
  at: string;
}

export interface QueueConfig {
  lease_ms: number;
  max_attempts: number;
  backoff_base_ms: number;
  backoff_max_ms: number;
  dedupe_window_ms: number;
  retention_ms: number;
}

export interface Stats {
  ready: number;
  leased: number;
  acked: number;
  dead: number;
  delayed: number;
}

export interface QueueSnapshot {
  name: string;
  config: QueueConfig;
  stats: Stats;
  /** The seq of the last event these stats include. */
  seq: number;
}

export interface DeadMessage {
  id: number;
  body?: unknown;
  attempts: number;
  cause: Cause | "none";
  dead_since: string;
  dedupe_key?: string;
}

export interface DeadPage {
  messages: DeadMessage[];
  total: number;
  next_after?: number;
}

export interface Delivery {
  id: number;
  body: unknown;
  attempt: number;
  lease_deadline: string;
}

export interface Health {
  status: string;
  /** When this broker process started. Changes iff the broker restarted. */
  started_at?: string;
}

export interface ApiErrorBody {
  error: { code: string; message: string };
}

/** Checks the shape of a parsed event line. A malformed line is skipped, not trusted. */
export function isWireEvent(v: unknown): v is WireEvent {
  if (typeof v !== "object" || v === null) return false;
  const e = v as Record<string, unknown>;
  return (
    typeof e.queue === "string" &&
    typeof e.seq === "number" &&
    typeof e.type === "string" &&
    (EVENT_TYPES as readonly string[]).includes(e.type) &&
    typeof e.message_id === "number" &&
    typeof e.at === "string"
  );
}
