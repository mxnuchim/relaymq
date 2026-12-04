// The topology's pure parts: easing, layout, sampling, the particle field and
// the choreography. Assertions read as sentences.
import { describe, expect, it } from "vitest";
import { choreography, ease, spring } from "../../tokens/tokens";
import { cubicBezier, springEasing } from "./easing";
import { cubicAt, overlaps, type Box } from "./geometry";
import { DIM, MAX_CONSUMER_ROWS, MORE_ID, layoutTopology, lanesEqual, slotFor, type LaneInput } from "./layout";
import { EdgeSampler } from "./sampler";
import { ParticleField, alphaAt, type ParticleSpec } from "./particles";
import { choreograph, edgeKey } from "./choreo";
import { laneFor, topologyLanes } from "./select";
import { reduce } from "../../data/reducer";
import { initialState } from "../../data/state";
import { loadFixture, replay } from "../../data/replay.testutil";
import { EVENT_TYPES } from "../../data/types";

describe("easing", () => {
  for (const [name, curve] of Object.entries(ease)) {
    it(`the ${name} curve starts at 0, ends at 1 and never runs backwards`, () => {
      const f = cubicBezier(curve);
      expect(f(0), "value at 0").toBe(0);
      expect(f(1), "value at 1").toBe(1);
      let prev = 0;
      for (let i = 1; i <= 100; i++) {
        const v = f(i / 100);
        expect(v, `value at ${i / 100} is at least the value before it`).toBeGreaterThanOrEqual(prev - 1e-9);
        prev = v;
      }
    });
  }

  it("cubic-bezier(0.25, 0.1, 0.25, 1), CSS's `ease`, matches the browser's value at its midpoint", () => {
    // Chrome computes 0.8024 for `ease` at x = 0.5.
    expect(cubicBezier([0.25, 0.1, 0.25, 1])(0.5)).toBeCloseTo(0.8024, 3);
  });

  it("the bouncy spring overshoots, which is the nack bounce, and settles at 1", () => {
    const { ease: f, durationMs } = springEasing(spring.bouncy);
    let peak = 0;
    for (let i = 0; i <= 200; i++) peak = Math.max(peak, f(i / 200));
    expect(peak, "highest point of the bounce").toBeGreaterThan(1.15);
    expect(f(0.98), "position just before the end").toBeCloseTo(1, 2);
    expect(durationMs, "the bounce takes under a second").toBeLessThan(1000);
  });

  it("the snappy spring barely overshoots and is quicker than the bouncy one", () => {
    const snappy = springEasing(spring.snappy);
    const bouncy = springEasing(spring.bouncy);
    let peak = 0;
    for (let i = 0; i <= 200; i++) peak = Math.max(peak, snappy.ease(i / 200));
    expect(peak, "highest point of a snappy spring").toBeLessThan(1.02);
    expect(snappy.durationMs, "snappy settle time").toBeLessThan(bouncy.durationMs);
  });
});

describe("layout", () => {
  const lanes: LaneInput[] = [
    { queue: "emails", consumers: ["w-1", "w-2"], hidden: 0 },
    { queue: "images", consumers: ["a", "b", "c", "d", "e"], hidden: 7 },
    { queue: "quiet", consumers: [], hidden: 0 },
  ];

  for (const width of [900, 1032, 1400, 1672]) {
    const L = layoutTopology(lanes, width);
    it(`at ${width}px every lane sits below the one before, without overlapping`, () => {
      for (let i = 1; i < L.lanes.length; i++) expect(L.lanes[i]!.y, `lane ${i} starts where lane ${i - 1} ends`).toBe(L.lanes[i - 1]!.y + L.lanes[i - 1]!.h);
      expect(L.height, "the drawing is as tall as its lanes").toBe(L.lanes.reduce((n, l) => n + l.h, 0));
    });

    it(`at ${width}px no two nodes overlap and every node fits inside the drawing`, () => {
      for (const l of L.lanes) {
        const boxes: [string, Box][] = [
          ["publisher", l.publisher],
          ["queue", l.node],
          ["backoff", l.backoff],
          ["dead", l.dead],
          ...l.consumers.map((c) => [`consumer ${c.id}`, c.box] as [string, Box]),
          ...(l.more ? [["more", l.more.box] as [string, Box]] : []),
          ...(l.vacant ? [["vacant", l.vacant] as [string, Box]] : []),
        ];
        for (const [name, b] of boxes) {
          expect(b.x, `${l.queue} ${name} starts inside the drawing`).toBeGreaterThanOrEqual(0);
          expect(b.x + b.w, `${l.queue} ${name} ends inside the drawing`).toBeLessThanOrEqual(L.width);
          expect(b.y, `${l.queue} ${name} is inside its lane`).toBeGreaterThanOrEqual(l.y);
          expect(b.y + b.h, `${l.queue} ${name} is inside its lane`).toBeLessThanOrEqual(l.y + l.h);
        }
        for (let i = 0; i < boxes.length; i++)
          for (let j = i + 1; j < boxes.length; j++)
            expect(overlaps(boxes[i]![1], boxes[j]![1]), `${l.queue}: ${boxes[i]![0]} and ${boxes[j]![0]} do not overlap`).toBe(false);
      }
    });

    it(`at ${width}px every edge leaves one node and arrives at the next`, () => {
      for (const l of L.lanes) {
        const pub = l.edges[0]!;
        expect(pub.path[0], "the publish edge starts at the publishers' right side").toBe(l.publisher.x + l.publisher.w);
        expect(pub.path[6], "and ends at the queue's left side").toBe(l.node.x);
        for (const e of l.edges.slice(1)) {
          expect(e.path[0], `${e.key} starts at the queue's right side`).toBe(l.node.x + l.node.w);
          expect(e.path[6], `${e.key} ends at a consumer's left side`).toBe(l.consumers[0]?.box.x ?? l.more?.box.x);
        }
      }
    });
  }

  it("a lane with more consumers than rows folds the rest into one '+N more' row, and routes them there", () => {
    const L = layoutTopology(lanes, 1200);
    const images = L.byQueue.get("images")!;
    expect(images.consumers.length + 1, "rows drawn").toBeLessThanOrEqual(MAX_CONSUMER_ROWS);
    expect(images.more?.count, "consumers folded into '+N more'").toBe(7);
    expect(slotFor(images, "z")?.id, "a consumer not drawn is shown as the '+N more' row").toBe(MORE_ID);
    expect(slotFor(images, "c")?.id, "a drawn consumer is shown as itself").toBe("c");
  });

  it("a queue with no consumers seen gets a placeholder and no delivery edges", () => {
    const quiet = layoutTopology(lanes, 1200).byQueue.get("quiet")!;
    expect(quiet.vacant, "placeholder").not.toBeNull();
    expect(quiet.edges.map((e) => e.kind), "edges").toEqual(["publish"]);
  });

  it("a lane is never shorter than the queue node and its trays", () => {
    const L = layoutTopology([{ queue: "q", consumers: [], hidden: 0 }], 1200);
    expect(L.lanes[0]!.h).toBe(DIM.nodeH + DIM.trayGap + DIM.trayH + 2 * DIM.lanePad);
  });

  it("lanesEqual notices a consumer joining, and nothing else", () => {
    expect(lanesEqual(lanes, lanes.map((l) => ({ ...l, consumers: [...l.consumers] }))), "copies are equal").toBe(true);
    expect(lanesEqual(lanes, [{ ...lanes[0]!, consumers: ["w-1", "w-2", "w-3"] }, lanes[1]!, lanes[2]!]), "a new consumer is a change").toBe(false);
  });
});

describe("EdgeSampler", () => {
  it(`draws every event while an edge stays at or under ${choreography.edgeStreamRate} events/s`, () => {
    const s = new EdgeSampler();
    let drawn = 0;
    // 30 events/s for 3 seconds.
    for (let i = 0; i < 90; i++) if (s.admit("e", 1000 + i * (1000 / 30))) drawn++;
    expect(drawn).toBe(90);
    expect(s.streaming("e", 4000), "streaming").toBe(false);
  });

  it("thins a busy edge to about the threshold, deterministically, and says it is a stream", () => {
    const s = new EdgeSampler();
    let drawn = 0;
    // 400 events/s for 2 seconds; count only the second, steady one.
    for (let i = 0; i < 800; i++) {
      const at = 1000 + i * 2.5;
      const d = s.admit("e", at);
      if (at >= 2000 && d) drawn++;
    }
    expect(drawn, "particles drawn in the steady second").toBeGreaterThanOrEqual(choreography.edgeStreamRate * 0.8);
    expect(drawn, "particles drawn in the steady second").toBeLessThanOrEqual(choreography.edgeStreamRate * 1.2);
    expect(s.rate("e", 2999), "reported rate").toBeGreaterThan(380);
    expect(s.every("e", 2999), "one in N drawn").toBe(10);
    expect(s.streaming("e", 2999), "streaming").toBe(true);
  });

  it("forgets the rate once an edge has been quiet for a second, and the edge entirely after five", () => {
    const s = new EdgeSampler();
    for (let i = 0; i < 100; i++) s.admit("e", 1000 + i);
    expect(s.rate("e", 2500), "rate a second and a half later").toBe(0);
    s.prune(7000);
    expect(s.size, "edges remembered").toBe(0);
  });
});

describe("ParticleField", () => {
  const spec = (over: Partial<ParticleSpec> = {}): ParticleSpec => ({
    path: [0, 0, 10, 0, 20, 0, 30, 0],
    durationMs: 100,
    ease: (t) => t,
    color: "#fff",
    shape: "dot",
    size: 3,
    ...over,
  });

  it(`never holds more than ${choreography.maxParticles} particles, and counts what it refused`, () => {
    const f = new ParticleField();
    for (let i = 0; i < 500; i++) f.spawn(spec(), 0);
    expect(f.count, "alive").toBe(choreography.maxParticles);
    expect(f.dropped, "refused").toBe(500 - choreography.maxParticles);
  });

  it("removes particles when their time is up, and starts their follow-ups where they ended", () => {
    const f = new ParticleField();
    f.spawn(spec({ then: spec({ shape: "ripple", durationMs: 50 }) }), 0);
    f.frame(50);
    expect(f.count, "halfway").toBe(1);
    f.frame(100);
    expect(f.count, "the token is gone and its ripple has started").toBe(1);
    const seen: string[] = [];
    f.frame(120, (p) => seen.push(p.spec.shape));
    expect(seen).toEqual(["ripple"]);
    f.frame(151);
    expect(f.count, "the ripple is gone too").toBe(0);
  });

  it("moves a particle along its path by its easing", () => {
    const f = new ParticleField();
    f.spawn(spec(), 0);
    const xs: number[] = [];
    f.frame(50, (p) => xs.push(p.pos.x));
    expect(xs[0]).toBeCloseTo(15, 5);
    expect(cubicAt([0, 0, 10, 0, 20, 0, 30, 0], 1, { x: 0, y: 0 }).x, "the path ends at 30").toBe(30);
  });

  it("fades a token in as it leaves and out as it arrives, so it enters its target rather than stopping on it", () => {
    const s = spec();
    expect(alphaAt(s, 0), "at the start").toBe(0);
    expect(alphaAt(s, 0.5), "in the middle").toBe(1);
    expect(alphaAt(s, 0.999), "at the end").toBeLessThan(0.01);
  });

  it("reuses particle objects, so a steady stream allocates nothing once warm", () => {
    const f = new ParticleField(4);
    for (let round = 0; round < 3; round++) {
      for (let i = 0; i < 4; i++) f.spawn(spec(), round * 200);
      f.frame(round * 200 + 150);
    }
    expect(f.spawned, "spawned").toBe(12);
    expect(f.count, "alive").toBe(0);
  });
});

describe("choreography, over the recorded curl.sh demo", () => {
  const r = replay(loadFixture("curl-demo"));
  const state = reduce(initialState(0), r.actions);
  const now = Math.max(...[...state.queues.values()].map((q) => q.lastEventAt));
  const { lanes } = topologyLanes(state, now);
  const L = layoutTopology(lanes, 1200);

  it("gives every event a lane, an edge and at least one particle", () => {
    const types = new Set<string>();
    for (const e of r.events) {
      const lane = L.byQueue.get(e.queue);
      expect(lane, `a lane for queue ${e.queue}`).toBeDefined();
      const c = choreograph(e, lane!);
      expect(c, `${e.type} #${e.message_id} has a choreography`).not.toBeNull();
      expect(c!.specs.length, `${e.type} #${e.message_id} draws something`).toBeGreaterThan(0);
      expect(c!.edge, `${e.type} names its edge`).toMatch(/^[a-z]+:/);
      expect(edgeKey(e, lane!), `${e.type}: the cheap edge key agrees with the full choreography`).toBe(c!.edge);
      types.add(e.type);
    }
    // The demo exercises most of the lifecycle; make sure the test does too.
    expect(types.size, `event types seen: ${[...types].join(", ")}`).toBeGreaterThanOrEqual(6);
  });

  it("colours each token by the state it is moving into", () => {
    const lane = L.lanes[0]!;
    const one = (type: (typeof EVENT_TYPES)[number], extra: object = {}) =>
      choreograph({ queue: lane.queue, seq: 1, type, message_id: 1, attempt: 1, at: "", consumer: lane.consumers[0]?.id ?? "x", ...extra }, lane)!.specs.at(-1)!.color;
    expect(one("published"), "published → ready").toBe("#D4D4D4");
    expect(one("published", { available_at: "x" }), "published with a delay → delayed").toBe("#7C8CFF");
    expect(one("received"), "received → in flight").toBe("#FF6A00");
    expect(one("acked"), "acked → acked").toBe("#3FB950");
    expect(one("nacked", { available_at: "x" }), "nacked with backoff → delayed").toBe("#7C8CFF");
    expect(one("dead_lettered"), "dead-lettered → dead").toBe("#F04438");
    expect(one("requeued"), "requeued → ready").toBe("#D4D4D4");
  });

  it("drops a dead letter slowly, then hard, and lands it with a thud in the dead tray", () => {
    const lane = L.lanes[0]!;
    const c = choreograph({ queue: lane.queue, seq: 1, type: "dead_lettered", message_id: 1, attempt: 3, at: "", consumer: "x" }, lane)!;
    const drop = c.specs[0]!;
    expect(drop.durationMs, "the drop takes the weighty duration").toBe(560);
    expect(drop.ease(0.5), "halfway through the time it has covered less than half the distance").toBeLessThan(0.5);
    expect(drop.then?.shape, "it lands with a ripple").toBe("ripple");
    const end = cubicAt(drop.path, 1, { x: 0, y: 0 });
    expect(end.x > lane.dead.x && end.x < lane.dead.x + lane.dead.w && end.y > lane.dead.y && end.y < lane.dead.y + lane.dead.h, "it lands inside the dead tray").toBe(true);
  });
});

describe("which consumers a lane shows", () => {
  const r = replay(loadFixture("late-join"));
  const state = reduce(initialState(0), r.actions);
  const q = [...state.queues.values()].sort((a, b) => b.consumers.size - a.consumers.size)[0]!;
  const now = q.lastEventAt;

  it(`never draws more than ${MAX_CONSUMER_ROWS} rows, and accounts for everyone`, () => {
    const lane = laneFor(q, now);
    expect(lane.consumers.length + (lane.hidden > 0 ? 1 : 0), "rows").toBeLessThanOrEqual(MAX_CONSUMER_ROWS);
    expect(lane.consumers.length + lane.hidden, "consumers drawn or folded").toBe(q.consumers.size);
  });

  it("orders consumers by id with numbers in numeric order, and keeps that order as leases come and go", () => {
    const ids = ["w-10", "w-2", "w-1"];
    const fake = { ...q, consumers: new Map(ids.map((id) => [id, { id, firstSeenAt: now, lastSeenAt: now, leases: id === "w-10" ? [1] : [], received: 0, acked: 0, nacked: 0, expired: 0, dead: 0, extended: 0 }])) };
    expect(laneFor(fake, now).consumers).toEqual(["w-1", "w-2", "w-10"]);
  });

  it("puts consumers that have gone quiet after those seen recently", () => {
    const old = now - 10 * 60_000;
    const fake = {
      ...q,
      consumers: new Map([
        ["a", { id: "a", firstSeenAt: old, lastSeenAt: old, leases: [], received: 0, acked: 0, nacked: 0, expired: 0, dead: 0, extended: 0 }],
        ["b", { id: "b", firstSeenAt: now, lastSeenAt: now, leases: [], received: 0, acked: 0, nacked: 0, expired: 0, dead: 0, extended: 0 }],
      ]),
    };
    expect(laneFor(fake, now).consumers).toEqual(["b", "a"]);
  });
});
