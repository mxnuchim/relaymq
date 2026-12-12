// The broker's HTTP API, as typed fetch calls. Same origin, so no CORS and
// no configuration: every path is relative to wherever the app was served.

import type { DeadPage, Delivery, Health, QueueConfig, QueueSnapshot } from "./types";

export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
  ) {
    super(message);
    this.name = "ApiError";
  }
}

async function call<T>(method: string, path: string, body?: unknown, init?: RequestInit): Promise<{ status: number; data: T | null }> {
  const res = await fetch(path, {
    method,
    headers: body === undefined ? undefined : { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
    cache: "no-store",
    ...init,
  });
  if (res.status === 204) return { status: 204, data: null };
  const text = await res.text();
  let parsed: unknown = null;
  if (text) {
    try {
      parsed = JSON.parse(text);
    } catch {
      parsed = null;
    }
  }
  if (!res.ok) {
    const err = (parsed as { error?: { code?: string; message?: string } } | null)?.error;
    throw new ApiError(res.status, err?.code ?? `http_${res.status}`, err?.message ?? (text || res.statusText));
  }
  return { status: res.status, data: parsed as T };
}

const q = (name: string) => `/v1/queues/${encodeURIComponent(name)}`;

export const api = {
  health: async (signal?: AbortSignal) => (await call<Health>("GET", "/healthz", undefined, { signal })).data!,
  queues: async (signal?: AbortSignal) =>
    (await call<{ queues: QueueSnapshot[] }>("GET", "/v1/queues", undefined, { signal })).data!.queues,
  queue: async (name: string, signal?: AbortSignal) => (await call<QueueSnapshot>("GET", q(name), undefined, { signal })).data!,
  /** Deletes a queue and every message in it. 404 if it does not exist. */
  deleteQueue: async (name: string) => {
    await call("DELETE", q(name));
  },
  putQueue: async (name: string, config: Partial<QueueConfig>) =>
    (await call<QueueSnapshot>("PUT", q(name), config)).data!,
  publish: async (name: string, body: unknown, opts: { delay_ms?: number; dedupe_key?: string } = {}) =>
    (await call<{ id: number; deduplicated?: boolean }>("POST", `${q(name)}/messages`, { body, ...opts })).data!,
  /** wait=0 returns at once: see sim/pool.ts for why the UI never long-polls. */
  receive: async (name: string, consumer: string, wait = "0s", signal?: AbortSignal): Promise<Delivery | null> =>
    (
      await call<Delivery>(
        "POST",
        `${q(name)}/receive?consumer=${encodeURIComponent(consumer)}&wait=${encodeURIComponent(wait)}`,
        undefined,
        { signal },
      )
    ).data,
  ack: async (name: string, id: number, consumer: string) => {
    await call("POST", `${q(name)}/messages/${id}/ack`, { consumer });
  },
  nack: async (name: string, id: number, consumer: string, init?: RequestInit) => {
    await call("POST", `${q(name)}/messages/${id}/nack`, { consumer }, init);
  },
  extend: async (name: string, id: number, consumer: string) =>
    (await call<{ lease_deadline: string }>("POST", `${q(name)}/messages/${id}/extend`, { consumer })).data!,
  dead: async (name: string, opts: { limit?: number; after?: number; includeBodies?: boolean } = {}, signal?: AbortSignal) => {
    const p = new URLSearchParams();
    if (opts.limit) p.set("limit", String(opts.limit));
    if (opts.after) p.set("after", String(opts.after));
    if (opts.includeBodies) p.set("include_bodies", "true");
    return (await call<DeadPage>("GET", `${q(name)}/dead?${p}`, undefined, { signal })).data!;
  },
  requeue: async (name: string, id: number) => {
    await call("POST", `${q(name)}/dead/${id}/requeue`);
  },
};
