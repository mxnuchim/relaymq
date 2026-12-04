// Plain-English "why" for every step of a message's life (INTERFACE D-007).
// Pure: a track and its queue's config in, sentences out. Every sentence is
// built only from what the events say, so it can never claim more than the
// broker told this tab.

import type { MessageTrack, Step } from "./state";
import type { QueueConfig } from "./types";

/** "350ms", "1.2s", "45s", "2m 5s", "1h 3m". */
export function formatDuration(ms: number): string {
  const v = Math.max(0, Math.round(ms));
  if (v < 1000) return `${v}ms`;
  if (v < 10_000) return `${(v / 1000).toFixed(1).replace(/\.0$/, "")}s`;
  const s = Math.round(v / 1000);
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return s % 60 ? `${m}m ${s % 60}s` : `${m}m`;
  const h = Math.floor(m / 60);
  return m % 60 ? `${h}h ${m % 60}m` : `${h}h`;
}

/** "12:04:05", in the viewer's time zone. */
export function formatClock(ms: number): string {
  return new Date(ms).toLocaleTimeString("en-GB", { hour12: false });
}

const who = (s: Step) => s.consumer ?? "a consumer";

function attemptOf(n: number, max: number | undefined): string {
  return max && max > 0 ? `attempt ${n} of ${max}` : `attempt ${n}`;
}

/** The delivery a settling step belongs to: the last `received` before it. */
function deliveryBefore(steps: readonly Step[], i: number): Step | undefined {
  for (let k = i - 1; k >= 0; k--) {
    const s = steps[k]!;
    if (s.type === "received") return s;
  }
  return undefined;
}

/**
 * The lease in force at step i: the step just before it, if that was a
 * delivery or an extension. (A lease ends at the step after its last grant.)
 */
function leaseGrantBefore(steps: readonly Step[], i: number): Step | undefined {
  const s = i > 0 ? steps[i - 1] : undefined;
  return s && (s.type === "received" || s.type === "lease_extended") ? s : undefined;
}

/** What happens next after a failure: backoff, or ready at once. */
function retryClause(s: Step, max: number | undefined): string {
  const next = attemptOf(s.attempt + 1, max);
  if (s.availableAt === undefined) return `It is ready again at once for ${next}.`;
  return `It waits ${formatDuration(s.availableAt - s.at)} of backoff, then becomes ready for ${next}.`;
}

/** One sentence (sometimes two) explaining step `i` of a track. */
export function explainStep(track: MessageTrack, i: number, config: QueueConfig | null): string {
  const steps = track.steps;
  const s = steps[i]!;
  const max = config?.max_attempts;
  const held = () => {
    const d = deliveryBefore(steps, i);
    return d ? ` after ${formatDuration(s.at - d.at)}` : "";
  };
  switch (s.type) {
    case "published": {
      let out = "Published to the queue.";
      if (s.availableAt !== undefined) out += ` It was published with a delay, so it waits ${formatDuration(s.availableAt - s.at)} before any consumer can receive it.`;
      else out += " It is ready for the next consumer that asks.";
      return out;
    }
    case "received": {
      const lease = s.leaseDeadline !== undefined ? ` It has ${formatDuration(s.leaseDeadline - s.at)} to ack or nack before its lease runs out.` : "";
      const redelivery = s.attempt > 1 ? " This is a redelivery: an earlier attempt did not succeed." : "";
      return `Delivered to ${who(s)} (${attemptOf(s.attempt, max)}).${lease}${redelivery}`;
    }
    case "lease_extended":
      return s.leaseDeadline !== undefined
        ? `${who(s)} asked for more time, so the lease now runs until ${formatClock(s.leaseDeadline)}, ${formatDuration(s.leaseDeadline - s.at)} from then.`
        : `${who(s)} asked for more time.`;
    case "acked":
      return `${who(s)} acked it${held()}. The work is done, and the message will not be delivered again.`;
    case "nacked":
      return `${who(s)} nacked it${held()}: it reported that the work failed. ${retryClause(s, max)}`;
    case "lease_expired": {
      // Name the lease the consumer was given, not the time until the broker
      // noticed: expiry is found by a sweep, a little after the deadline.
      const g = leaseGrantBefore(steps, i);
      const lease = g?.leaseDeadline !== undefined ? ` within its ${formatDuration(g.leaseDeadline - g.at)}${g.type === "lease_extended" ? " extended" : ""} lease` : " before its lease ran out";
      return `${who(s)} did not ack or nack${lease}, so the broker took the message back, assuming the consumer had crashed. ${retryClause(s, max)}`;
    }
    case "dead_lettered": {
      const last = `${attemptOf(s.attempt, max)}, its last`;
      if (s.cause === "nack") return `${who(s)} nacked ${last}, so it was moved to dead letters instead of being retried. It stays there until someone requeues it.`;
      if (s.cause === "lease_expired")
        return `The lease held by ${who(s)} on ${last} ran out, so it was moved to dead letters instead of being retried. It stays there until someone requeues it.`;
      return `It ran out of attempts on ${last} and was moved to dead letters.`;
    }
    case "promoted": {
      // The wait as scheduled by the step that started it. The promotion
      // event itself comes when the broker next looks, which can be later.
      const prev = i > 0 ? steps[i - 1] : undefined;
      const wait = prev?.availableAt !== undefined ? ` of ${formatDuration(prev.availableAt - prev.at)}` : "";
      if (s.attempt === 0) return `Its publish delay${wait} is over. It is ready for its first delivery.`;
      return `Its backoff${wait} is over. It is ready for ${attemptOf(s.attempt + 1, max)}.`;
    }
    case "requeued":
      return "Someone requeued it from dead letters. It is ready again, and its attempts start over from 1.";
  }
}

/** The consumer that last held the message, as far as this tab saw. */
export function lastConsumer(track: MessageTrack): string | undefined {
  if (track.consumer) return track.consumer;
  for (let i = track.steps.length - 1; i >= 0; i--) {
    const c = track.steps[i]!.consumer;
    if (c) return c;
  }
  return undefined;
}

/**
 * A countdown rounds up to the second, as clocks do: "ready in 1s" until it is
 * ready, never "ready in 0s". The countdown bars use the same rule, so the
 * sentence and the bar always agree.
 */
export const wholeSeconds = (ms: number) => (ms >= 1000 ? Math.ceil(ms / 1000) * 1000 : ms);

/** Where the message stands now, in one sentence, with live countdowns. */
export function explainNow(track: MessageTrack, now: number, config: QueueConfig | null): string {
  const max = config?.max_attempts;
  switch (track.state) {
    case "ready":
      return track.attempt > 0 ? `Waiting in the queue for ${attemptOf(track.attempt + 1, max)}.` : "Waiting in the queue for a consumer.";
    case "leased": {
      const left = track.leaseDeadline !== undefined ? track.leaseDeadline - now : undefined;
      const clock =
        left === undefined ? "" : left > 0 ? ` It must ack within ${formatDuration(wholeSeconds(left))}, or the lease runs out.` : " Its lease has run out; the broker will reclaim it any moment.";
      return `Held by ${track.consumer ?? "a consumer"} on ${attemptOf(track.attempt, max)}.${clock}`;
    }
    case "delayed": {
      const left = track.availableAt !== undefined ? track.availableAt - now : undefined;
      const why = track.attempt === 0 ? "Waiting out its publish delay" : "Backing off after a failed attempt";
      if (left === undefined) return `${why}.`;
      return left > 0 ? `${why}; ready in ${formatDuration(wholeSeconds(left))}.` : `${why}; due now.`;
    }
    case "acked": {
      const by = lastConsumer(track);
      return by ? `Done: ${by} acked it on ${attemptOf(track.attempt, max)}.` : "Done: a consumer acked it.";
    }
    case "dead":
      return track.cause === "lease_expired"
        ? "Dead: its last lease ran out. It waits in dead letters until someone requeues it."
        : "Dead: its last attempt was nacked. It waits in dead letters until someone requeues it.";
  }
}

/** A short label for a step, for the timeline's headline. */
export function stepLabel(s: Step): string {
  switch (s.type) {
    case "published":
      return s.availableAt !== undefined ? "Published, delayed" : "Published";
    case "received":
      return `Delivered to ${who(s)}`;
    case "lease_extended":
      return `Lease extended by ${who(s)}`;
    case "acked":
      return `Acked by ${who(s)}`;
    case "nacked":
      return `Nacked by ${who(s)}`;
    case "lease_expired":
      return `Lease ran out on ${who(s)}`;
    case "dead_lettered":
      return "Dead-lettered";
    case "promoted":
      return "Ready again";
    case "requeued":
      return "Requeued";
  }
}
