// Easing for the canvas. CSS and Motion animate everything else from the same
// tokens (INTERFACE D-012); the canvas has neither, so the curves are
// evaluated here: cubic-bezier exactly as browsers solve it, and a spring as
// the closed-form motion of a damped oscillator.

export type Easing = (t: number) => number;

/** CSS `cubic-bezier(x1, y1, x2, y2)`. Newton's method, then bisection if that stalls. */
export function cubicBezier(b: readonly number[]): Easing {
  const [x1 = 0, y1 = 0, x2 = 1, y2 = 1] = b;
  const cx = 3 * x1;
  const bx = 3 * (x2 - x1) - cx;
  const ax = 1 - cx - bx;
  const cy = 3 * y1;
  const by = 3 * (y2 - y1) - cy;
  const ay = 1 - cy - by;
  const sampleX = (t: number) => ((ax * t + bx) * t + cx) * t;
  const sampleY = (t: number) => ((ay * t + by) * t + cy) * t;
  const slopeX = (t: number) => (3 * ax * t + 2 * bx) * t + cx;

  const solve = (x: number): number => {
    let t = x;
    for (let i = 0; i < 8; i++) {
      const err = sampleX(t) - x;
      if (Math.abs(err) < 1e-6) return t;
      const d = slopeX(t);
      if (Math.abs(d) < 1e-6) break;
      t -= err / d;
    }
    let lo = 0;
    let hi = 1;
    t = x;
    for (let i = 0; i < 40; i++) {
      const v = sampleX(t);
      if (Math.abs(v - x) < 1e-6) break;
      if (x > v) lo = t;
      else hi = t;
      t = (lo + hi) / 2;
    }
    return t;
  };

  return (x) => (x <= 0 ? 0 : x >= 1 ? 1 : sampleY(solve(x)));
}

export interface SpringParams {
  stiffness: number;
  damping: number;
  mass: number;
}

/**
 * A spring released from 0 towards 1, as an easing over the time it takes to
 * settle within `tolerance` of 1. Values above 1 are the overshoot; for the
 * bouncy preset that overshoot is the whole point (the nack bounce).
 */
export function springEasing(p: SpringParams, tolerance = 0.005): { ease: Easing; durationMs: number } {
  const w0 = Math.sqrt(p.stiffness / p.mass);
  const zeta = p.damping / (2 * Math.sqrt(p.stiffness * p.mass));
  let x: (t: number) => number;
  let settle: number;
  if (zeta < 1) {
    const wd = w0 * Math.sqrt(1 - zeta * zeta);
    const k = (zeta * w0) / wd;
    x = (t) => 1 - Math.exp(-zeta * w0 * t) * (Math.cos(wd * t) + k * Math.sin(wd * t));
    // The envelope bounds the error: e^(-ζω₀t)·√(1+k²) < tolerance.
    settle = Math.log(Math.sqrt(1 + k * k) / tolerance) / (zeta * w0);
  } else {
    // Critically damped (or over-damped, treated as critical: close enough
    // for a UI and never overshoots).
    x = (t) => 1 - Math.exp(-w0 * t) * (1 + w0 * t);
    settle = (Math.log(1 / tolerance) + 2) / w0;
  }
  const T = Math.min(settle, 2);
  return { ease: (u) => (u <= 0 ? 0 : u >= 1 ? 1 : x(u * T)), durationMs: Math.round(T * 1000) };
}

export const linear: Easing = (t) => (t <= 0 ? 0 : t >= 1 ? 1 : t);
