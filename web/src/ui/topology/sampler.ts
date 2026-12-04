// Per-edge rates, and the decision of which events get a particle.
//
// Up to choreography.edgeStreamRate events/s on an edge, every event gets
// its own particle. Above it, the edge is drawn as a flowing stream with a
// rate label, and only one event in N gets a particle, where N keeps that
// edge at about the threshold (INTERFACE D-012). Sampling is deterministic
// (every Nth), not random, so a steady load looks steady.

import { choreography } from "../../tokens/tokens";

const BUCKET_MS = 100;
const BUCKETS = 10; // one second of history

interface EdgeRate {
  buckets: Int32Array;
  /** The bucket number (time / BUCKET_MS) of the newest bucket. */
  head: number;
  /** Events admitted or not, for every-Nth sampling. */
  n: number;
  lastAt: number;
}

export class EdgeSampler {
  private edges = new Map<string, EdgeRate>();

  constructor(private readonly threshold: number = choreography.edgeStreamRate) {}

  private advance(e: EdgeRate, now: number): void {
    const b = Math.floor(now / BUCKET_MS);
    if (b <= e.head) return;
    if (b - e.head >= BUCKETS) e.buckets.fill(0);
    else for (let k = e.head + 1; k <= b; k++) e.buckets[k % BUCKETS] = 0;
    e.head = b;
  }

  private get(key: string, now: number): EdgeRate {
    let e = this.edges.get(key);
    if (!e) {
      e = { buckets: new Int32Array(BUCKETS), head: Math.floor(now / BUCKET_MS), n: 0, lastAt: now };
      this.edges.set(key, e);
    }
    return e;
  }

  /** Records one event on an edge, and says whether to draw a particle for it. */
  admit(key: string, now: number): boolean {
    const e = this.get(key, now);
    this.advance(e, now);
    e.buckets[e.head % BUCKETS]!++;
    e.lastAt = now;
    const every = this.everyFor(e);
    const draw = e.n % every === 0;
    e.n++;
    return draw;
  }

  private sum(e: EdgeRate): number {
    let t = 0;
    for (const v of e.buckets) t += v;
    return t;
  }

  private everyFor(e: EdgeRate): number {
    const rate = this.sum(e);
    return rate <= this.threshold ? 1 : Math.ceil(rate / this.threshold);
  }

  /** Events per second on this edge over the last second. */
  rate(key: string, now: number): number {
    const e = this.edges.get(key);
    if (!e) return 0;
    this.advance(e, now);
    return this.sum(e);
  }

  /** 1 when every event is drawn; N when one in N is. */
  every(key: string, now: number): number {
    const e = this.edges.get(key);
    if (!e) return 1;
    this.advance(e, now);
    return this.everyFor(e);
  }

  /** Whether this edge is above the threshold and is drawn as a stream. */
  streaming(key: string, now: number): boolean {
    return this.rate(key, now) > this.threshold;
  }

  /** Forgets edges idle for `idleMs`, so the map does not grow with every queue and consumer ever seen. */
  prune(now: number, idleMs = 5000): void {
    for (const [k, e] of this.edges) if (now - e.lastAt > idleMs) this.edges.delete(k);
  }

  get size(): number {
    return this.edges.size;
  }
}
