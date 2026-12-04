// A throttled live region. Important changes ("3 messages dead-lettered in
// emails") are announced, but at most once every ANNOUNCE_MS: at 2,000 events
// a second, announcing each one would make a screen reader unusable. Messages
// that arrive inside the window are summarised, not queued.

export const ANNOUNCE_MS = 5000;

type Listener = (text: string) => void;
let listener: Listener | null = null;
let pending = new Map<string, number>(); // message key -> count
let timer: ReturnType<typeof setTimeout> | null = null;
let lastAt = 0;

export function setAnnouncer(fn: Listener | null): void {
  listener = fn;
}

/**
 * Queues an announcement. `key` groups repeats: announce("dead:emails",
 * n => `${n} messages dead-lettered in emails`) called 40 times in a window
 * becomes one sentence with n = 40.
 */
const renderers = new Map<string, (n: number) => string>();
export function announce(key: string, render: (n: number) => string, count = 1): void {
  renderers.set(key, render);
  pending.set(key, (pending.get(key) ?? 0) + count);
  if (timer) return;
  const wait = Math.max(0, lastAt + ANNOUNCE_MS - Date.now());
  timer = setTimeout(flush, wait);
}

function flush(): void {
  timer = null;
  lastAt = Date.now();
  const parts: string[] = [];
  for (const [key, n] of pending) parts.push(renderers.get(key)!(n));
  pending = new Map();
  if (parts.length && listener) listener(parts.slice(0, 3).join(". ") + ".");
}
