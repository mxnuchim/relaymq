// Where everything on the topology goes. Pure: lanes in, boxes and curves
// out, so the geometry is tested without a browser.
//
// One lane per queue, left to right in the order a message travels:
//
//   [Publishers] ──▶ [ queue node   ] ──▶ (consumer)
//                    [backoff][dead ]  ──▶ (consumer)
//                                      ──▶ (+N more)
//
// The backoff and dead trays hang under the queue node, so a token that
// fails comes back *under* the path it went out on, and the difference
// between "will retry" and "gave up" is a place, not just a colour.

import { flowCurve, leftMid, rightMid, type Box, type Cubic, type Pt } from "./geometry";

/** Lanes drawn at most; more queues are listed below the flow instead. */
export const MAX_LANES = 8;
/** Consumer rows per lane, including the "+N more" row. */
export const MAX_CONSUMER_ROWS = 6;

export interface LaneInput {
  queue: string;
  /** Consumers to draw, in order. */
  consumers: string[];
  /** Consumers folded into the "+N more" row. */
  hidden: number;
}

export interface ConsumerSlot {
  id: string;
  box: Box;
  /** Where the consumer's dot (and its lease ring) is drawn. */
  dot: Pt;
}

export interface Edge {
  key: string;
  kind: "publish" | "deliver";
  path: Cubic;
}

export interface LaneLayout {
  queue: string;
  index: number;
  y: number;
  h: number;
  publisher: Box;
  node: Box;
  backoff: Box;
  dead: Box;
  consumers: ConsumerSlot[];
  more: (ConsumerSlot & { count: number }) | null;
  /** The placeholder drawn when no consumer has been seen. */
  vacant: Box | null;
  edges: Edge[];
  /** Delivery edges by consumer id; hidden consumers map to the "+N more" edge. */
  deliverTo: Map<string, Edge>;
}

export interface Layout {
  width: number;
  height: number;
  lanes: LaneLayout[];
  byQueue: Map<string, LaneLayout>;
}

// Sizes in px, on the 4px grid.
export const DIM = {
  pad: 24,
  lanePad: 20,
  pubW: 148,
  pubH: 44,
  nodeH: 68,
  trayGap: 8,
  trayH: 28,
  rowH: 28,
  rowGap: 6,
  // The narrowest the flow gets before it scrolls sideways: enough for every
  // column at its minimum and a 130px fan of delivery edges. 840 rather than
  // a rounder 900 so the flow still fits beside the simulation panel at
  // 1500px (D-024).
  minWidth: 840,
} as const;

export const MORE_ID = "+more";

const clamp = (v: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, v));

export function layoutTopology(lanes: readonly LaneInput[], width: number): Layout {
  const W = Math.max(width, DIM.minWidth);
  const nodeW = Math.round(clamp(W * 0.24, 248, 320));
  const consW = Math.round(clamp(W * 0.2, 200, 280));
  const avail = W - 2 * DIM.pad - DIM.pubW - nodeW - consW;
  // A third of the free width before the queue, two thirds after it: the
  // delivery edges fan out and need the room.
  const pubGap = Math.max(64, Math.round(avail / 3));
  const xPub = DIM.pad;
  const xNode = xPub + DIM.pubW + pubGap;
  const xCons = W - DIM.pad - consW;
  const blockH = DIM.nodeH + DIM.trayGap + DIM.trayH;

  const out: LaneLayout[] = [];
  let y = 0;
  lanes.forEach((lane, index) => {
    const rows = Math.max(1, lane.consumers.length + (lane.hidden > 0 ? 1 : 0));
    const consH = rows * DIM.rowH + (rows - 1) * DIM.rowGap;
    const inner = Math.max(blockH, consH);
    const h = inner + 2 * DIM.lanePad;

    const node: Box = { x: xNode, y: y + DIM.lanePad + (inner - blockH) / 2, w: nodeW, h: DIM.nodeH };
    const trayW = (nodeW - 8) / 2;
    const trayY = node.y + DIM.nodeH + DIM.trayGap;
    const backoff: Box = { x: xNode, y: trayY, w: trayW, h: DIM.trayH };
    const dead: Box = { x: xNode + trayW + 8, y: trayY, w: trayW, h: DIM.trayH };
    const publisher: Box = { x: xPub, y: node.y + DIM.nodeH / 2 - DIM.pubH / 2, w: DIM.pubW, h: DIM.pubH };

    const rowY = (r: number) => y + DIM.lanePad + (inner - consH) / 2 + r * (DIM.rowH + DIM.rowGap);
    const slot = (id: string, r: number): ConsumerSlot => {
      const box = { x: xCons, y: rowY(r), w: consW, h: DIM.rowH };
      return { id, box, dot: { x: box.x + 14, y: box.y + DIM.rowH / 2 } };
    };
    const consumers = lane.consumers.map((id, r) => slot(id, r));
    const more = lane.hidden > 0 ? { ...slot(MORE_ID, consumers.length), count: lane.hidden } : null;
    const vacant = consumers.length === 0 && !more ? slot("", 0).box : null;

    // Delivery edges leave the queue node spread down its right side, one
    // start point per row, so a fan of edges never piles into one pixel.
    const targets = more ? [...consumers, more] : consumers;
    const start = (r: number): Pt => {
      if (targets.length === 1) return rightMid(node);
      const top = node.y + 16;
      const span = DIM.nodeH - 32;
      return { x: node.x + node.w, y: top + (span * r) / (targets.length - 1) };
    };
    const edges: Edge[] = [{ key: `publish:${lane.queue}`, kind: "publish", path: flowCurve(rightMid(publisher), leftMid(node)) }];
    const deliverTo = new Map<string, Edge>();
    targets.forEach((t, r) => {
      const e: Edge = { key: `deliver:${lane.queue}:${t.id}`, kind: "deliver", path: flowCurve(start(r), leftMid(t.box)) };
      edges.push(e);
      deliverTo.set(t.id, e);
    });

    out.push({ queue: lane.queue, index, y, h, publisher, node, backoff, dead, consumers, more, vacant, edges, deliverTo });
    y += h;
  });

  return { width: W, height: y, lanes: out, byQueue: new Map(out.map((l) => [l.queue, l])) };
}

/** Where a consumer is drawn: its own row, or the "+N more" row it is folded into. */
export function slotFor(lane: LaneLayout, consumer: string | undefined): ConsumerSlot | null {
  if (consumer === undefined) return null;
  return lane.consumers.find((c) => c.id === consumer) ?? lane.more;
}

export function lanesEqual(a: readonly LaneInput[], b: readonly LaneInput[]): boolean {
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) {
    const x = a[i]!;
    const y = b[i]!;
    if (x.queue !== y.queue || x.hidden !== y.hidden || x.consumers.length !== y.consumers.length) return false;
    for (let j = 0; j < x.consumers.length; j++) if (x.consumers[j] !== y.consumers[j]) return false;
  }
  return true;
}
