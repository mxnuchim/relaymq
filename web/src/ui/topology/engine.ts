// The canvas half of the topology: particles, lease rings, backoff timers and
// streams. React draws the nodes and edges once per layout; this draws
// everything that moves, outside React, on one canvas laid over the nodes.
//
// It runs a frame loop only while something is moving: a particle in
// flight, a lease or backoff timer draining, or an edge streaming. An idle
// broker costs no frames. With reduced motion it spawns no particles at all
// and redraws once a second, so timers step instead of draining.

import { color } from "../../tokens/tokens";
import type { FlushInfo } from "../../data/store";
import type { AppState } from "../../data/state";
import { cubicD } from "./geometry";
import { choreograph, edgeKey } from "./choreo";
import { cubicBezier } from "./easing";
import { ease } from "../../tokens/tokens";
import type { Layout } from "./layout";
import { ParticleField, type ParticleView } from "./particles";
import { EdgeSampler } from "./sampler";

/** A draining timer: a consumer's soonest lease, or a queue's soonest backoff. */
export interface Timer {
  x: number;
  y: number;
  r: number;
  /** Epoch ms when it runs out. */
  end: number;
  /** Its full length in ms, for the fraction left. */
  total: number;
  color: string;
}

const RING_REFRESH_MS = 250;
const popIn = cubicBezier(ease.enter);

/** Timers for what is on screen: the soonest lease of each drawn consumer, and each queue's soonest backoff. */
export function timersFor(state: AppState, layout: Layout): Timer[] {
  const out: Timer[] = [];
  for (const lane of layout.lanes) {
    const q = state.queues.get(lane.queue);
    if (!q) continue;
    for (const slot of lane.consumers) {
      const c = q.consumers.get(slot.id);
      if (!c || c.leases.length === 0) continue;
      let best: Timer | null = null;
      for (const id of c.leases) {
        const t = q.messages.get(id);
        if (t?.leaseDeadline === undefined) continue;
        if (!best || t.leaseDeadline < best.end) best = { x: slot.dot.x, y: slot.dot.y, r: 7, end: t.leaseDeadline, total: Math.max(1, t.leaseDeadline - t.lastAt), color: color.stateInflight };
      }
      if (best) out.push(best);
    }
    if (q.stats.delayed > 0) {
      let best: Timer | null = null;
      for (const t of q.messages.values()) {
        if (t.state !== "delayed" || t.availableAt === undefined) continue;
        if (!best || t.availableAt < best.end)
          best = { x: lane.backoff.x + 14, y: lane.backoff.y + lane.backoff.h / 2, r: 8, end: t.availableAt, total: Math.max(1, t.availableAt - t.lastAt), color: color.stateDelayed };
      }
      if (best) out.push(best);
    }
  }
  return out;
}

/** The fraction of a timer left at `now`, whole seconds at a time when motion is reduced. */
export function timerFraction(t: Timer, now: number, reduced: boolean): number {
  let left = t.end - now;
  if (reduced) left = Math.ceil(left / 1000) * 1000;
  return Math.min(1, Math.max(0, left / t.total));
}

export class FlowEngine {
  readonly field = new ParticleField();
  readonly sampler = new EdgeSampler();
  private layout: Layout | null = null;
  private paths = new Map<string, Path2D>();
  private canvas: HTMLCanvasElement | null = null;
  private ctx: CanvasRenderingContext2D | null = null;
  private dpr = 1;
  private raf = 0;
  private timeout: ReturnType<typeof setTimeout> | null = null;
  private timers: Timer[] = [];
  private timersAt = 0;
  private timersTrailing: ReturnType<typeof setTimeout> | null = null;
  private reduced = false;

  constructor(private readonly getState: () => AppState) {}

  setCanvas(c: HTMLCanvasElement | null): void {
    this.canvas = c;
    this.ctx = c?.getContext("2d") ?? null;
    this.resize();
  }

  setLayout(layout: Layout): void {
    this.layout = layout;
    this.paths.clear();
    if (typeof Path2D !== "undefined") for (const lane of layout.lanes) for (const e of lane.edges) this.paths.set(e.key, new Path2D(cubicD(e.path)));
    // Particles in flight were aimed at the old positions.
    this.field.clear();
    this.resize();
    this.refreshTimers(true);
  }

  setReduced(reduced: boolean): void {
    if (reduced === this.reduced) return;
    this.reduced = reduced;
    this.field.clear();
    this.stop();
    this.kick();
  }

  private resize(): void {
    const c = this.canvas;
    if (!c || !this.layout) return;
    this.dpr = Math.min(2, window.devicePixelRatio || 1);
    const w = this.layout.width;
    const h = Math.max(1, this.layout.height);
    c.width = Math.round(w * this.dpr);
    c.height = Math.round(h * this.dpr);
    c.style.width = `${w}px`;
    c.style.height = `${h}px`;
    this.kick();
  }

  /** Store flush listener: one batch of newly applied events. */
  onFlush = (info: FlushInfo): void => {
    const layout = this.layout;
    if (!layout || (typeof document !== "undefined" && document.hidden)) return;
    const now = Date.now();
    for (const e of info.events) {
      const lane = layout.byQueue.get(e.queue);
      if (!lane) continue;
      const key = edgeKey(e, lane);
      if (key === null) continue;
      // Count every event, so rates are true; draw only what the sampler admits.
      if (!this.sampler.admit(key, now) || this.reduced) continue;
      const c = choreograph(e, lane);
      if (c) for (const s of c.specs) this.field.spawn(s, now);
    }
    this.refreshTimers(false);
    this.kick();
  };

  /** Re-reads timers from the state, at most every RING_REFRESH_MS, with a trailing refresh so the last change is never missed. */
  refreshTimers(force: boolean): void {
    const now = Date.now();
    if (!force && now - this.timersAt < RING_REFRESH_MS) {
      this.timersTrailing ??= setTimeout(() => {
        this.timersTrailing = null;
        this.refreshTimers(true);
      }, RING_REFRESH_MS);
      return;
    }
    this.timersAt = now;
    if (this.layout) this.timers = timersFor(this.getState(), this.layout);
    this.sampler.prune(now);
    this.kick();
  }

  kick(): void {
    if (this.raf || this.timeout || !this.ctx) return;
    this.schedule();
  }

  private schedule(): void {
    if (this.reduced) {
      // Step once a second, on the second, so countdowns tick together.
      this.timeout = setTimeout(this.frame, 1000 - (Date.now() % 1000) + 5);
    } else {
      this.raf = requestAnimationFrame(this.frame);
    }
  }

  private stop(): void {
    if (this.raf) cancelAnimationFrame(this.raf);
    if (this.timeout) clearTimeout(this.timeout);
    this.raf = 0;
    this.timeout = null;
  }

  private frame = (): void => {
    this.raf = 0;
    this.timeout = null;
    if (this.draw(Date.now())) this.schedule();
  };

  /** Paints one frame. Returns whether anything is still moving. */
  private draw(now: number): boolean {
    const ctx = this.ctx;
    const layout = this.layout;
    if (!ctx || !layout) return false;
    ctx.setTransform(this.dpr, 0, 0, this.dpr, 0, 0);
    ctx.clearRect(0, 0, layout.width, layout.height);
    let busy = false;

    // Streams: an edge above the threshold flows instead of carrying dots.
    if (!this.reduced) {
      ctx.lineCap = "round";
      ctx.lineWidth = 2.5;
      ctx.setLineDash([1.5, 9]);
      ctx.lineDashOffset = -((now / 1000) * 48) % 10.5;
      for (const lane of layout.lanes)
        for (const e of lane.edges) {
          if (!this.sampler.streaming(e.key, now)) continue;
          const p = this.paths.get(e.key);
          if (!p) continue;
          busy = true;
          ctx.globalAlpha = 0.55;
          ctx.strokeStyle = e.kind === "publish" ? color.stateReady : color.stateInflight;
          ctx.stroke(p);
        }
      ctx.setLineDash([]);
    }

    // Timers: rings that drain as a lease or a backoff runs out.
    ctx.lineCap = "round";
    for (const t of this.timers) {
      const f = timerFraction(t, now, this.reduced);
      if (f > 0) busy = true;
      ctx.globalAlpha = 1;
      ctx.lineWidth = 2;
      ctx.strokeStyle = "rgba(255,255,255,0.10)";
      ctx.beginPath();
      ctx.arc(t.x, t.y, t.r, 0, Math.PI * 2);
      ctx.stroke();
      if (f <= 0) continue;
      ctx.strokeStyle = t.color;
      ctx.beginPath();
      ctx.arc(t.x, t.y, t.r, -Math.PI / 2, -Math.PI / 2 + Math.PI * 2 * f);
      ctx.stroke();
    }

    // Particles.
    if (this.field.count > 0) busy = true;
    this.field.frame(now, (p) => paint(ctx, p));
    ctx.globalAlpha = 1;
    return busy;
  }

  destroy(): void {
    this.stop();
    if (this.timersTrailing) clearTimeout(this.timersTrailing);
    this.timersTrailing = null;
    this.field.clear();
  }
}

function paint(ctx: CanvasRenderingContext2D, p: ParticleView): void {
  const { spec, pos, t, alpha } = p;
  if (alpha <= 0) return;
  switch (spec.shape) {
    case "dot":
      // A soft halo, then the token.
      ctx.globalAlpha = alpha * 0.22;
      ctx.fillStyle = spec.color;
      ctx.beginPath();
      ctx.arc(pos.x, pos.y, spec.size * 2.4, 0, Math.PI * 2);
      ctx.fill();
      ctx.globalAlpha = alpha;
      ctx.beginPath();
      ctx.arc(pos.x, pos.y, spec.size, 0, Math.PI * 2);
      ctx.fill();
      return;
    case "check": {
      const s = spec.size * (0.6 + 0.4 * popIn(Math.min(1, t / 0.25)));
      ctx.globalAlpha = alpha;
      ctx.strokeStyle = spec.color;
      ctx.lineWidth = 2;
      ctx.lineCap = "round";
      ctx.lineJoin = "round";
      ctx.beginPath();
      ctx.moveTo(pos.x - 0.9 * s, pos.y + 0.05 * s);
      ctx.lineTo(pos.x - 0.3 * s, pos.y + 0.65 * s);
      ctx.lineTo(pos.x + 0.95 * s, pos.y - 0.6 * s);
      ctx.stroke();
      return;
    }
    case "ripple":
      ctx.globalAlpha = alpha * 0.9;
      ctx.strokeStyle = spec.color;
      ctx.lineWidth = 1.5;
      ctx.beginPath();
      ctx.arc(pos.x, pos.y, Math.max(0.5, spec.size * spec.ease(t)), 0, Math.PI * 2);
      ctx.stroke();
      return;
  }
}
