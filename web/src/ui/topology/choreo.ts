// The choreography: what each event looks like on the topology (INTERFACE
// D-018). Pure: an event and a lane in, particle specs out.
//
//   published      a ready token glides from Publishers into the queue
//                  (into the backoff tray if it is scheduled for later)
//   received       an orange token travels from the queue to the consumer
//   acked          a green check pops at the consumer and floats away
//   nacked         the token bounces back under the queue into backoff
//   lease_expired  the lease ring bursts, then the same bounce
//   dead_lettered  a red token drops, slowly then hard, into the dead tray
//   promoted       a token hops from backoff up into the queue
//   requeued       a token rises from the dead tray back into the queue
//   lease_extended a ripple at the consumer: it asked for more time
//
// Every event also names the edge it belongs to, so the sampler can count
// rates and thin out busy edges.

import { color, duration, ease, spring } from "../../tokens/tokens";
import type { WireEvent } from "../../data/types";
import { arriveCurve, center, leftMid, rightMid, topMid, type Cubic, type Pt } from "./geometry";
import { cubicBezier, springEasing, type Easing } from "./easing";
import { slotFor, type LaneLayout } from "./layout";
import type { ParticleSpec } from "./particles";

const easeEnter = cubicBezier(ease.enter);
const easeStandard = cubicBezier(ease.standard);
const easeWeighty = cubicBezier(ease.weighty);
const bounce = springEasing(spring.bouncy);

const still = (p: Pt, dy = 0): Cubic => [p.x, p.y, p.x, p.y + dy / 3, p.x, p.y + (2 * dy) / 3, p.x, p.y + dy];

function dot(path: Cubic, c: string, durationMs: number, e: Easing, extra: Partial<ParticleSpec> = {}): ParticleSpec {
  return { path, durationMs, ease: e, color: c, shape: "dot", size: 3.5, ...extra };
}

function ripple(at: Pt, c: string, size: number, durationMs: number = duration.medium): ParticleSpec {
  return { path: still(at), durationMs, ease: easeStandard, color: c, shape: "ripple", size };
}

export interface Choreo {
  /** The edge this event counts towards, for rates and sampling. */
  edge: string;
  specs: ParticleSpec[];
}

/** Where a retried token lands: the backoff tray if it waits, the queue if it is ready at once. */
function retryTarget(lane: LaneLayout, delayed: boolean): Pt {
  // Into the backoff ring itself (engine.ts draws it 14px into the tray).
  if (delayed) return { x: lane.backoff.x + 14, y: lane.backoff.y + lane.backoff.h / 2 };
  return { x: lane.node.x + lane.node.w - 24, y: lane.node.y + lane.node.h - 14 };
}

/**
 * The edge an event counts towards, without building its particles: the
 * sampler decides from this whether the particles are worth building.
 */
export function edgeKey(e: WireEvent, lane: LaneLayout): string | null {
  const q = lane.queue;
  switch (e.type) {
    case "published":
      return `publish:${q}`;
    case "received":
      return lane.deliverTo.get(slotFor(lane, e.consumer)?.id ?? "")?.key ?? null;
    case "acked":
    case "lease_extended": {
      const slot = slotFor(lane, e.consumer);
      return slot ? `${e.type === "acked" ? "ack" : "extend"}:${q}:${slot.id}` : null;
    }
    case "nacked":
    case "lease_expired":
      return `retry:${q}`;
    case "dead_lettered":
      return `dead:${q}`;
    case "promoted":
      return `promote:${q}`;
    case "requeued":
      return `requeue:${q}`;
    case "queue_deleted":
      return null; // the lane itself goes away
  }
}

export function choreograph(e: WireEvent, lane: LaneLayout): Choreo | null {
  const q = lane.queue;
  const delayed = e.available_at !== undefined;
  switch (e.type) {
    case "published": {
      if (!delayed) return { edge: `publish:${q}`, specs: [dot(lane.edges[0]!.path, color.stateReady, duration.large, easeEnter, { fadeTail: 0.35 })] };
      const to = { x: lane.backoff.x + 10, y: lane.backoff.y + lane.backoff.h / 2 };
      return { edge: `publish:${q}`, specs: [dot(arriveCurve(rightMid(lane.publisher), to, 1, 0, 60, { x: 60, y: 0 }), color.stateDelayed, duration.large, easeEnter)] };
    }
    case "received": {
      const slot = slotFor(lane, e.consumer);
      const edge = slot && lane.deliverTo.get(slot.id);
      if (!edge) return null;
      // The standard curve spends its last third creeping in; fading over
      // that stretch keeps arrivals from looking like a queue at the door.
      return { edge: edge.key, specs: [dot(edge.path, color.stateInflight, duration.large, easeStandard, { fadeTail: 0.35 })] };
    }
    case "acked": {
      const slot = slotFor(lane, e.consumer);
      if (!slot) return null;
      return {
        edge: `ack:${q}:${slot.id}`,
        specs: [{ path: still(slot.dot, -12), durationMs: duration.large, ease: easeStandard, color: color.stateAcked, shape: "check", size: 5 }],
      };
    }
    case "nacked":
    case "lease_expired": {
      const slot = slotFor(lane, e.consumer);
      if (!slot) return null;
      const from = leftMid(slot.box);
      // Swing out under the delivery edges, then arrive travelling left, so
      // the spring's overshoot carries the token into the tray and back.
      // A short final approach keeps the overshoot (about a third of it) inside the tray.
      const path = arriveCurve(from, retryTarget(lane, delayed), -1, 0, 28, { x: -48, y: 28 });
      const c = delayed ? color.stateDelayed : color.stateReady;
      const back = dot(path, c, bounce.durationMs, bounce.ease, { fadeTail: 0.3 });
      if (e.type === "lease_expired") return { edge: `retry:${q}`, specs: [ripple(slot.dot, color.stateInflight, 14, duration.small), back] };
      return { edge: `retry:${q}`, specs: [back] };
    }
    case "dead_lettered": {
      const slot = slotFor(lane, e.consumer);
      // A message can die without a consumer in view (an expired lease from
      // before this tab opened); it then falls from above the tray.
      const from = slot ? leftMid(slot.box) : { x: lane.dead.x + lane.dead.w / 2 + 40, y: lane.node.y };
      const pile = center(lane.dead);
      const path = arriveCurve(from, pile, 0, 1, 56, { x: -64, y: -28 });
      return {
        edge: `dead:${q}`,
        specs: [dot(path, color.stateDead, duration.weighty, easeWeighty, { size: 4, fadeTail: 0.08, then: ripple(pile, color.stateDead, 22) })],
      };
    }
    case "promoted": {
      const from = topMid(lane.backoff);
      const to = { x: from.x, y: lane.node.y + lane.node.h - 12 };
      return { edge: `promote:${q}`, specs: [dot(arriveCurve(from, to, 0, -1, 10, { x: 0, y: -4 }), color.stateReady, duration.small, easeStandard)] };
    }
    case "requeued": {
      const from = topMid(lane.dead);
      const to = { x: from.x, y: lane.node.y + lane.node.h / 2 };
      return { edge: `requeue:${q}`, specs: [dot(arriveCurve(from, to, 0, -1, 16, { x: 0, y: -8 }), color.stateReady, duration.large, easeEnter)] };
    }
    case "queue_deleted":
      return null; // the lane itself goes away
    case "lease_extended": {
      const slot = slotFor(lane, e.consumer);
      if (!slot) return null;
      return { edge: `extend:${q}:${slot.id}`, specs: [ripple(slot.dot, color.stateInflight, 12)] };
    }
  }
}
