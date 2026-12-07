// The live flow view (INTERFACE D-002, D-018): publishers → queues →
// consumers, with every message that moves drawn moving.
//
// Three layers in one box:
//   1. an SVG of the edges (static per layout),
//   2. HTML nodes, so text, links and focus are real text, links and focus,
//   3. one canvas on top for everything that moves (engine.ts), which never
//      takes pointer events.
// React re-renders only when the layout changes or a node's own numbers do;
// the events themselves go straight from the store to the canvas.

import { useEffect, useMemo, useRef, useState, type CSSProperties, type RefObject } from "react";
import { shallowArrayEqual, store, useNow, useStore } from "../live";
import { href } from "../router";
import { usePrefersReducedMotion } from "../reducedMotion";
import { NumberTicker } from "../primitives/NumberTicker";
import { StateGlyph } from "../primitives/StateGlyph";
import { Icon } from "../primitives/Icon";
import { consumerStatus, isSimulated } from "../../data/selectors";
import type { AppState } from "../../data/state";
import { cubicAt, cubicD, type Box } from "./geometry";
import { layoutTopology, lanesEqual, type LaneLayout, type Layout, type LaneInput } from "./layout";
import { topologyLanes } from "./select";
import { FlowEngine } from "./engine";
import { SimChip } from "./SimChip";
import { useSimMode } from "../sim";
import s from "./Topology.module.css";

export function formatRate(n: number): string {
  if (n <= 0) return "0/s";
  if (n < 10) return `${n.toFixed(1)}/s`;
  if (n < 10_000) return `${Math.round(n).toLocaleString("en-US")}/s`;
  return `${(n / 1000).toFixed(1)}k/s`;
}

const sameLanes = (a: { lanes: LaneInput[]; more: string[] }, b: { lanes: LaneInput[]; more: string[] }) =>
  lanesEqual(a.lanes, b.lanes) && shallowArrayEqual(a.more, b.more);

function useWidth(ref: RefObject<HTMLElement | null>): number {
  const [w, setW] = useState(0);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const ro = new ResizeObserver(([entry]) => {
      if (entry) setW(Math.round(entry.contentRect.width));
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, [ref]);
  return w;
}

const at = (b: Box, lane: LaneLayout): CSSProperties => ({ left: b.x, top: b.y - lane.y, width: b.w, height: b.h });

export function Topology() {
  const reduced = usePrefersReducedMotion();
  const now = useNow(1000);
  const { lanes, more } = useStore((st) => topologyLanes(st, now), [now], sameLanes);
  // Measure the scroll container, never the stage: the stage's min-width
  // comes from the layout, so measuring it would feed the layout's own guess
  // back into itself and never shrink.
  const scroller = useRef<HTMLDivElement>(null);
  const width = useWidth(scroller);
  const layout = useMemo(() => layoutTopology(lanes, width || 1032), [lanes, width]);
  const [engine] = useState(() => new FlowEngine(store.getState));
  const [hot, setHot] = useState<string | null>(null);

  useEffect(() => {
    const off = store.onFlush(engine.onFlush);
    return () => {
      off();
      engine.destroy();
    };
  }, [engine]);
  useEffect(() => engine.setLayout(layout), [engine, layout]);
  useEffect(() => engine.setReduced(reduced), [engine, reduced]);

  return (
    <section className={s.panel} aria-labelledby="flow-title">
      <header className={s.head}>
        <h2 id="flow-title" className={s.title}>
          Flow
        </h2>
        <Legend />
        <span className={s.note}>{reduced ? "Reduced motion: rates instead of moving tokens" : <SamplingNote engine={engine} layout={layout} />}</span>
      </header>
      <div ref={scroller} className={s.scroller}>
        <div className={s.stage} style={{ height: layout.height, minWidth: layout.width }}>
          <svg className={s.edges} width={layout.width} height={layout.height} aria-hidden="true">
            {layout.lanes.map((lane) => (
              <g key={lane.queue} className={hot === lane.queue ? s.hot : undefined}>
                {lane.edges.map((e) => (
                  <path key={e.key} d={cubicD(e.path)} className={e.kind === "publish" ? s.edgePublish : s.edgeDeliver} />
                ))}
              </g>
            ))}
          </svg>
          {layout.lanes.map((lane) => (
            <Lane key={lane.queue} lane={lane} engine={engine} onHover={setHot} />
          ))}
          <EdgeLabels engine={engine} layout={layout} reduced={reduced} />
          <canvas ref={(c) => engine.setCanvas(c)} className={s.canvas} aria-hidden="true" />
        </div>
      </div>
      {more.length > 0 && (
        <p className={s.more}>
          {more.length} more {more.length === 1 ? "queue is" : "queues are"} not drawn here: {more.slice(0, 6).join(", ")}
          {more.length > 6 ? "…" : ""}. Each has a card below.
        </p>
      )}
    </section>
  );
}

function Legend() {
  const items: [Parameters<typeof StateGlyph>[0]["state"], string][] = [
    ["ready", "Published"],
    ["leased", "Delivered"],
    ["acked", "Acked"],
    ["delayed", "Retrying"],
    ["dead", "Dead-lettered"],
  ];
  return (
    <ul className={s.legend} aria-label="What the moving tokens mean">
      {items.map(([st, label]) => (
        <li key={st}>
          <StateGlyph state={st} size={11} />
          {label}
        </li>
      ))}
    </ul>
  );
}

/** Said only while some edge is being sampled, or the field was recently full. */
function SamplingNote({ engine, layout }: { engine: FlowEngine; layout: Layout }) {
  const now = useNow(1000);
  let every = 1;
  for (const lane of layout.lanes) for (const e of lane.edges) every = Math.max(every, engine.sampler.every(e.key, now));
  const full = now - engine.field.lastDropAt < 2000;
  if (every > 1 || full) return <>Busy: showing a sample of tokens{every > 1 ? `, as few as 1 in ${every}` : ""}</>;
  return null;
}

/** Delivery rates on the edges: always with reduced motion (they replace the tokens), otherwise only on edges busy enough to stream. */
function EdgeLabels({ engine, layout, reduced }: { engine: FlowEngine; layout: Layout; reduced: boolean }) {
  const now = useNow(1000);
  const p = { x: 0, y: 0 };
  const labels: { key: string; x: number; y: number; text: string; kind: string }[] = [];
  for (const lane of layout.lanes)
    for (const e of lane.edges) {
      // The publishers node already shows the publish rate.
      if (e.kind === "publish") continue;
      const rate = engine.sampler.rate(e.key, now);
      if (rate === 0 || (!reduced && !engine.sampler.streaming(e.key, now))) continue;
      cubicAt(e.path, 0.62, p);
      labels.push({ key: e.key, x: p.x, y: p.y, text: formatRate(rate), kind: e.kind });
    }
  return (
    <>
      {labels.map((l) => (
        <span key={l.key} className={[s.edgeLabel, l.kind === "publish" ? s.edgeLabelPublish : ""].join(" ")} style={{ transform: `translate(${l.x}px, ${l.y}px) translate(-50%, -50%)` }} aria-hidden="true">
          {l.text}
        </span>
      ))}
    </>
  );
}

function Lane({ lane, engine, onHover }: { lane: LaneLayout; engine: FlowEngine; onHover: (q: string | null) => void }) {
  return (
    <div
      className={s.lane}
      style={{ top: lane.y, height: lane.h }}
      role="group"
      aria-label={`Queue ${lane.queue}`}
      onMouseEnter={() => onHover(lane.queue)}
      onMouseLeave={() => onHover(null)}
    >
      <PublisherNode lane={lane} engine={engine} />
      <QueueNode lane={lane} />
      <BackoffTray lane={lane} />
      <DeadTray lane={lane} />
      {lane.consumers.map((c) => (
        <ConsumerChip key={c.id} queue={lane.queue} id={c.id} box={c.box} lane={lane} />
      ))}
      {lane.more && <MoreChip lane={lane} />}
      {lane.vacant && (
        <div className={s.vacant} style={at(lane.vacant, lane)}>
          No consumers seen yet
        </div>
      )}
    </div>
  );
}

function PublisherNode({ lane, engine }: { lane: LaneLayout; engine: FlowEngine }) {
  const now = useNow(1000);
  // The same one-second rate as the edges, so the flow never shows two
  // different numbers for one thing.
  const rate = engine.sampler.rate(`publish:${lane.queue}`, now);
  return (
    <div className={s.publisher} style={at(lane.publisher, lane)} title="Anything that publishes to this queue. The broker does not record who published, so publishers share one node.">
      <Icon name="send" size={14} />
      <span className={s.pubLabel}>Publishers</span>
      <span className={s.pubRate}>{formatRate(rate)}</span>
    </div>
  );
}

function QueueNode({ lane }: { lane: LaneLayout }) {
  const stats = useStore((st) => st.queues.get(lane.queue)?.stats, [lane.queue]);
  const consumers = useStore((st) => st.queues.get(lane.queue)?.consumers.size ?? 0, [lane.queue]);
  const syncing = useStore((st) => st.queues.get(lane.queue)?.sync === "resyncing", [lane.queue]);
  if (!stats) return null;
  // The link's name is built from what it shows, in the same order, with the
  // rest added as screen-reader text: "emails: 8 ready, 1 leased, 1 delayed,
  // 0 dead; 2 consumers seen. Open the queue." An aria-label would replace the
  // visible words, and voice control users say what they see (WCAG 2.5.3).
  return (
    <a className={s.queue} style={at(lane.node, lane)} href={href({ name: "queue", queue: lane.queue, tab: "messages" })}>
      <span className={s.queueHead}>
        <span className={s.queueName}>{lane.queue}</span>
        <span className="sr-only">: </span>
        {syncing && <span className={s.syncing}>syncing</span>}
      </span>
      <span className={s.queueStats}>
        <span className={s.stat}>
          <StateGlyph state="ready" size={11} />
          <NumberTicker value={stats.ready} />
          <span className={s.statLabel}>ready</span>
        </span>
        <span className="sr-only">, </span>
        <span className={s.stat}>
          <StateGlyph state="leased" size={11} />
          <NumberTicker value={stats.leased} />
          <span className={s.statLabel}>leased</span>
        </span>
        <span className="sr-only">
          , {stats.delayed} delayed, {stats.dead} dead; {consumers} {consumers === 1 ? "consumer" : "consumers"} seen. Open the queue.
        </span>
      </span>
    </a>
  );
}

/** The soonest backoff this tab knows about, for the tray's countdown. */
function soonestBackoff(st: AppState, queue: string): number | null {
  const q = st.queues.get(queue);
  if (!q || q.stats.delayed === 0) return null;
  let best: number | null = null;
  for (const t of q.messages.values()) if (t.state === "delayed" && t.availableAt !== undefined && (best === null || t.availableAt < best)) best = t.availableAt;
  return best;
}

function BackoffTray({ lane }: { lane: LaneLayout }) {
  const now = useNow(1000);
  const delayed = useStore((st) => st.queues.get(lane.queue)?.stats.delayed ?? 0, [lane.queue]);
  const next = useStore((st) => soonestBackoff(st, lane.queue), [lane.queue]);
  const secs = next === null ? null : Math.max(0, Math.ceil((next - now) / 1000));
  return (
    <div className={[s.tray, delayed > 0 ? s.trayBusy : ""].join(" ")} style={at(lane.backoff, lane)} title="Messages waiting on a timer: a publish delay, or backoff before a retry">
      <span className={s.trayGlyph}>
        <StateGlyph state="delayed" size={11} />
      </span>
      <NumberTicker value={delayed} />
      <span className={s.trayLabel}>delayed</span>
      {secs !== null && <span className={s.trayTimer}>{secs > 0 ? `${secs}s` : "now"}</span>}
    </div>
  );
}

function DeadTray({ lane }: { lane: LaneLayout }) {
  const dead = useStore((st) => st.queues.get(lane.queue)?.stats.dead ?? 0, [lane.queue]);
  return (
    <a
      className={[s.tray, s.trayDead, dead > 0 ? s.trayDeadBusy : ""].join(" ")}
      style={at(lane.dead, lane)}
      href={href({ name: "queue", queue: lane.queue, tab: "dead" })}
    >
      <span className={s.trayGlyph}>
        <StateGlyph state="dead" size={11} />
      </span>
      <NumberTicker value={dead} />
      <span className={s.trayLabel}>dead</span>
      {/* Named from the visible "N dead", then the context (WCAG 2.5.3). */}
      <span className="sr-only"> letters in {lane.queue}. Open them.</span>
    </a>
  );
}

function ConsumerChip({ queue, id, box, lane }: { queue: string; id: string; box: Box; lane: LaneLayout }) {
  const now = useNow(1000);
  const leases = useStore((st) => st.queues.get(queue)?.consumers.get(id)?.leases.length ?? 0, [queue, id]);
  const status = useStore((st) => {
      const q = st.queues.get(queue);
      const c = q?.consumers.get(id);
      return q && c ? consumerStatus(c, q, now) : "quiet";
    }, [queue, id, now]);
  // Set only for a simulated consumer this tab runs; one from another tab or
  // an earlier visit is drawn like any other consumer.
  const mode = useSimMode(queue, id);
  const sim = isSimulated(id);
  const cls = [s.consumer, s[status] ?? "", mode === "crashed" ? s.crashed : "", mode === "slow" ? s.slow : ""].join(" ");
  const content = (
    <>
      <span className={s.dot} aria-hidden="true" />
      <span className={s.consumerId}>{id}</span>
      {sim && <span className={s.sim}>SIM</span>}
      {mode === "crashed" && (
        <span className={s.modeLabel}>
          <Icon name="x" size={10} /> crashed
        </span>
      )}
      {mode === "slow" && (
        <span className={s.modeLabel}>
          <Icon name="turtle" size={11} /> slow
        </span>
      )}
      {status === "working" && (
        <span className={s.leases}>
          <StateGlyph state="leased" size={10} />
          {leases}
        </span>
      )}
      {status === "quiet" && !mode && <span className={s.quietLabel}>quiet</span>}
    </>
  );
  if (mode)
    return (
      <SimChip id={id} mode={mode} className={cls} style={at(box, lane)}>
        {content}
      </SimChip>
    );
  return (
    <div className={cls} style={at(box, lane)} title={`${id}: ${status === "working" ? `holding ${leases} ${leases === 1 ? "lease" : "leases"}` : status === "idle" ? "seen recently, holding nothing" : "not seen for a while"}`}>
      {content}
    </div>
  );
}

function MoreChip({ lane }: { lane: LaneLayout }) {
  const more = lane.more!;
  const shown = useMemo(() => new Set(lane.consumers.map((c) => c.id)), [lane]);
  const leases = useStore((st) => {
    const q = st.queues.get(lane.queue);
    let n = 0;
    if (q) for (const c of q.consumers.values()) if (!shown.has(c.id)) n += c.leases.length;
    return n;
  }, [lane.queue, shown]);
  return (
    <div className={[s.consumer, s.moreChip].join(" ")} style={at(more.box, lane)}>
      <span className={s.dot} aria-hidden="true" />
      <span className={s.consumerId}>+{more.count} more</span>
      {leases > 0 && (
        <span className={s.leases}>
          <StateGlyph state="leased" size={10} />
          {leases}
        </span>
      )}
    </div>
  );
}
