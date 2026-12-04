// Points, boxes and the cubic Bézier curves every edge and particle path is
// made of. Pure and allocation-free on the hot path (cubicAt writes into an
// existing point), because the canvas evaluates it for every live particle
// on every frame.

export interface Pt {
  x: number;
  y: number;
}

export interface Box {
  x: number;
  y: number;
  w: number;
  h: number;
}

/** A cubic Bézier as [x0, y0, x1, y1, x2, y2, x3, y3]: start, two control points, end. */
export type Cubic = readonly [number, number, number, number, number, number, number, number];

/**
 * The point at t. t outside [0, 1] extrapolates along the curve's polynomial,
 * which continues past the end in the direction it arrived: that is what a
 * spring's overshoot looks like on a path.
 */
export function cubicAt(c: Cubic, t: number, out: Pt): Pt {
  const u = 1 - t;
  const a = u * u * u;
  const b = 3 * u * u * t;
  const d = 3 * u * t * t;
  const e = t * t * t;
  out.x = a * c[0] + b * c[2] + d * c[4] + e * c[6];
  out.y = a * c[1] + b * c[3] + d * c[5] + e * c[7];
  return out;
}

/** The curve as an SVG path. */
export function cubicD(c: Cubic): string {
  const r = (n: number) => Math.round(n * 10) / 10;
  return `M${r(c[0])} ${r(c[1])}C${r(c[2])} ${r(c[3])} ${r(c[4])} ${r(c[5])} ${r(c[6])} ${r(c[7])}`;
}

/** A left-to-right flow: leaves `a` and arrives at `b` horizontally, like a cable. */
export function flowCurve(a: Pt, b: Pt): Cubic {
  const k = Math.max(24, (b.x - a.x) * 0.5);
  return [a.x, a.y, a.x + k, a.y, b.x - k, b.y, b.x, b.y];
}

/**
 * A curve from `a` to `b` whose last stretch arrives travelling in direction
 * (dx, dy), from `reach` pixels away. Used for returns and drops, which must
 * arrive from a particular side so that an overshoot reads as a bounce into
 * the target rather than past it.
 */
export function arriveCurve(a: Pt, b: Pt, dx: number, dy: number, reach: number, lead: Pt = { x: -reach, y: 0 }): Cubic {
  return [a.x, a.y, a.x + lead.x, a.y + lead.y, b.x - dx * reach, b.y - dy * reach, b.x, b.y];
}

export const leftMid = (b: Box): Pt => ({ x: b.x, y: b.y + b.h / 2 });
export const rightMid = (b: Box): Pt => ({ x: b.x + b.w, y: b.y + b.h / 2 });
export const center = (b: Box): Pt => ({ x: b.x + b.w / 2, y: b.y + b.h / 2 });
export const bottomMid = (b: Box): Pt => ({ x: b.x + b.w / 2, y: b.y + b.h });
export const topMid = (b: Box): Pt => ({ x: b.x + b.w / 2, y: b.y });

export function overlaps(a: Box, b: Box): boolean {
  return a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;
}
