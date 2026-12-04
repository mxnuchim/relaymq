// The particle field: every token, check and ripple alive on the topology.
//
// Bounded by choreography.maxParticles (INTERFACE D-012). When it is full, a
// new particle is refused and counted in `dropped`, never queued: a backlog
// of animation is a lie about the present. Particle objects are pooled, so a
// steady 2,000 events/s allocates nothing per event once the pool is warm.

import { choreography } from "../../tokens/tokens";
import { cubicAt, type Cubic, type Pt } from "./geometry";
import type { Easing } from "./easing";

export type Shape =
  /** A token travelling along a path. */
  | "dot"
  /** An ack: a check that pops and floats up as it fades. */
  | "check"
  /** An expanding ring that fades: a thud, a lease extended, a lease running out. */
  | "ripple";

export interface ParticleSpec {
  path: Cubic;
  durationMs: number;
  ease: Easing;
  color: string;
  shape: Shape;
  /** Dot radius, check size, or the ripple's final radius, in px. */
  size: number;
  /** Fade out over this last fraction of the time (dots only). Default 0.18. */
  fadeTail?: number;
  /** Started where this one ends, when it ends. */
  then?: ParticleSpec;
}

/** One live particle, as handed to the painter. */
export interface ParticleView {
  spec: ParticleSpec;
  /** Position now. */
  pos: Pt;
  /** Raw progress through its time, 0..1. */
  t: number;
  /** Opacity now, 0..1. */
  alpha: number;
}

interface Particle {
  spec: ParticleSpec;
  start: number;
}

export class ParticleField {
  private live: Particle[] = [];
  private pool: Particle[] = [];
  private readonly view: ParticleView = { spec: undefined as unknown as ParticleSpec, pos: { x: 0, y: 0 }, t: 0, alpha: 0 };
  /** Particles refused because the field was full. */
  dropped = 0;
  /** When a particle was last refused (epoch ms). */
  lastDropAt = -Infinity;
  spawned = 0;

  constructor(readonly capacity: number = choreography.maxParticles) {}

  get count(): number {
    return this.live.length;
  }

  /** Adds a particle starting at `now`. False if the field is full. */
  spawn(spec: ParticleSpec, now: number): boolean {
    if (this.live.length >= this.capacity) {
      this.dropped++;
      this.lastDropAt = now;
      return false;
    }
    const p = this.pool.pop() ?? { spec, start: now };
    p.spec = spec;
    p.start = now;
    this.live.push(p);
    this.spawned++;
    return true;
  }

  /**
   * Visits every live particle at time `now`, then removes the finished ones
   * (starting their follow-ups). The view object is reused between calls:
   * read it inside the callback, do not keep it.
   */
  frame(now: number, visit?: (p: ParticleView) => void): void {
    const v = this.view;
    for (let i = 0; i < this.live.length; ) {
      const p = this.live[i]!;
      const raw = (now - p.start) / p.spec.durationMs;
      if (raw >= 1) {
        // Swap-remove: order does not matter, and this keeps removal O(1).
        const last = this.live.pop()!;
        if (last !== p) this.live[i] = last;
        this.pool.push(p);
        if (p.spec.then) this.spawn(p.spec.then, p.start + p.spec.durationMs);
        continue;
      }
      if (visit) {
        const t = Math.max(0, raw);
        v.spec = p.spec;
        v.t = t;
        v.alpha = alphaAt(p.spec, t);
        cubicAt(p.spec.path, p.spec.ease(t), v.pos);
        visit(v);
      }
      i++;
    }
  }

  clear(): void {
    while (this.live.length) this.pool.push(this.live.pop()!);
  }
}

/** Opacity over a particle's life: a quick fade in, and a tail that fades as it arrives. */
export function alphaAt(spec: ParticleSpec, t: number): number {
  switch (spec.shape) {
    case "ripple":
      return 1 - t;
    case "check":
      // Pops in over the first fifth, then fades as it floats away.
      return t < 0.2 ? t / 0.2 : 1 - ((t - 0.2) / 0.8) ** 2;
    case "dot": {
      const tail = spec.fadeTail ?? 0.18;
      const fadeIn = Math.min(1, t / 0.08);
      const fadeOut = t > 1 - tail ? (1 - t) / tail : 1;
      return Math.max(0, Math.min(fadeIn, fadeOut));
    }
  }
}
