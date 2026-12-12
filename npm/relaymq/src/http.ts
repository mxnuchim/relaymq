// The one place this package talks HTTP. It turns the broker's error envelope
// into ApiError and a failed fetch into ConnectionError, so nothing above it
// handles raw responses.
import { ApiError, ConnectionError } from "./errors.js";

export type Fetch = typeof globalThis.fetch;

export interface Transport {
  readonly url: string;
  readonly fetch: Fetch;
}

/**
 * Makes one request and returns the parsed JSON body, or null for 204.
 * `body`, when given, is sent as JSON.
 */
export async function request<T>(t: Transport, method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<T | null> {
  const init: RequestInit = { method };
  if (body !== undefined) {
    init.body = JSON.stringify(body);
    init.headers = { "content-type": "application/json" };
  }
  if (signal) init.signal = signal;

  let res: Response;
  try {
    res = await t.fetch(t.url + path, init);
  } catch (err) {
    // An abort is the caller's own doing: pass it through untouched, so
    // `signal.aborted` checks and AbortError handling keep working.
    if (signal?.aborted) throw err;
    throw new ConnectionError(`could not reach the broker at ${t.url}: ${(err as Error).message}`, { cause: err });
  }

  if (res.status === 204) return null;
  const text = await res.text();
  if (!res.ok) {
    let code = "http_" + res.status;
    let message = text || res.statusText;
    try {
      const env = JSON.parse(text) as { error?: { code?: string; message?: string } };
      if (env.error?.code) code = env.error.code;
      if (env.error?.message) message = env.error.message;
    } catch {
      // Not the broker's envelope (a proxy's error page, say): keep the text.
    }
    throw new ApiError(res.status, code, message);
  }
  return text === "" ? null : (JSON.parse(text) as T);
}

/** Encodes a queue name for a path: names may contain any character. */
export const queuePath = (name: string) => `/v1/queues/${encodeURIComponent(name)}`;
