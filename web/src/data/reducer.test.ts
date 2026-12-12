// Reducer and catch-up protocol tests, driven by streams recorded from a real
// broker (web/fixtures, made by `make fixtures`). Assertions read as
// sentences; vitest prints the sentence, then want and got.
import { describe, expect, it } from "vitest";
import { reduce, type Action } from "./reducer";
import { initialState, MAX_STEPS, type AppState, type QueueView } from "./state";
import { countsOf, loadFixture, replay } from "./replay.testutil";
import type { QueueSnapshot, WireEvent } from "./types";
import { unobservedLeases } from "./selectors";

const run = (actions: Action[], from: AppState = initialState(0)) => reduce(from, actions);
/** One action at a time: the shape the batch reducer must agree with. */
const runOneByOne = (actions: Action[]) => actions.reduce((s, a) => reduce(s, [a]), initialState(0));

function viewOf(q: QueueView) {
  return { name: q.name, seq: q.seq, stats: q.stats };
}

function expectCountsMatch(state: AppState, finals: QueueSnapshot[], context: string) {
  const got = [...state.queues.values()].map(viewOf).sort((a, b) => a.name.localeCompare(b.name));
  const want = finals.map(countsOf).sort((a, b) => a.name.localeCompare(b.name));
  expect(got, `${context}: every queue's seq and counts equal what the broker reported`).toEqual(want);
}

const at = (iso: string) => Date.parse(iso);

describe("recorded scenarios end with exactly the broker's counts", () => {
  const table: { fixture: string; sentence: string }[] = [
    { fixture: "curl-demo", sentence: "watching examples/curl.sh from an empty broker" },
    { fixture: "late-join", sentence: "opening the tab mid-load and reading the snapshot while events keep coming" },
    { fixture: "restart-graceful", sentence: "across a graceful restart of a durable broker" },
    { fixture: "restart-kill9", sentence: "across a kill -9 of a durable broker" },
    { fixture: "memory-restart", sentence: "across the restart of an in-memory broker that comes back empty" },
    { fixture: "dropped", sentence: "after being dropped for falling behind, then reconnecting" },
  ];
  for (const { fixture, sentence } of table) {
    it(sentence, () => {
      const r = replay(loadFixture(fixture));
      const state = run(r.actions);
      expectCountsMatch(state, r.finals.at(-1)!, sentence);
      expect(state.conn.phase, `${sentence}: the connection ends live`).toBe("live");
      for (const q of state.queues.values()) {
        expect(q.sync, `${sentence}: queue ${q.name} is in sync`).toBe("live");
        for (const [k, v] of Object.entries(q.stats)) expect(v, `${sentence}: ${q.name}.${k} is never negative`).toBeGreaterThanOrEqual(0);
      }
    });

    it(`${sentence}, one action at a time, gives the same state as in one batch`, () => {
      const r = replay(loadFixture(fixture));
      const batched = run(r.actions);
      const single = runOneByOne(r.actions);
      const flat = (s: AppState) =>
        [...s.queues.values()].map((q) => ({ ...viewOf(q), tracks: [...q.messages.values()], consumers: [...q.consumers.values()], series: q.series }));
      expect(flat(single), "per-action and batched reduction agree on every queue, track, consumer and series").toEqual(flat(batched));
    });
  }
});

describe("the curl.sh demo, event by event", () => {
  const r = replay(loadFixture("curl-demo"));
  const queue = r.events[0]!.queue;
  // State after the events up to and including seq n.
  const upTo = (n: number) => {
    const cut = r.actions.findIndex((a) => a.type === "event" && a.event.seq === n);
    return run(r.actions.slice(0, cut + 1)).queues.get(queue)!;
  };

  it("after a publish, message 1 is ready and its body was captured", () => {
    const t = upTo(1).messages.get(1)!;
    expect(t.state, "message 1's state").toBe("ready");
    expect(t.body, "message 1's body").toEqual({ to: "ada@example.com" });
    expect(t.sawPublish, "this tab saw message 1 being published").toBe(true);
  });

  it("after a receive, message 1 is leased by worker-1 until the deadline on the event", () => {
    const t = upTo(2).messages.get(1)!;
    expect({ state: t.state, consumer: t.consumer, attempt: t.attempt }, "message 1's lease").toEqual({ state: "leased", consumer: "worker-1", attempt: 1 });
    expect(t.leaseDeadline, "message 1's lease deadline").toBe(at("2026-12-04T10:00:53.709041Z"));
  });

  it("an extension moves message 1's deadline out", () => {
    expect(upTo(3).messages.get(1)!.leaseDeadline, "message 1's deadline after lease_extended").toBe(at("2026-12-04T10:00:53.730178Z"));
  });

  it("after a nack with backoff, message 2 is delayed until available_at and the lease is gone", () => {
    const q = upTo(7);
    const t = q.messages.get(2)!;
    expect({ state: t.state, cause: t.cause, consumer: t.consumer }, "message 2 after the nack").toEqual({ state: "delayed", cause: "nack", consumer: undefined });
    expect(t.availableAt, "message 2 is delayed until").toBe(at("2026-12-04T10:00:53.029045652Z"));
    expect(q.stats, "counts after the nack").toEqual({ ready: 0, leased: 0, acked: 1, dead: 0, delayed: 1 });
    expect(q.consumers.get("worker-1")!.leases, "worker-1 holds no lease after giving message 2 back").toEqual([]);
  });

  it("when backoff ends, message 2 is promoted back to ready", () => {
    const t = upTo(8).messages.get(2)!;
    expect({ state: t.state, availableAt: t.availableAt }, "message 2 after promotion").toEqual({ state: "ready", availableAt: undefined });
  });

  it("a nack on the last attempt dead-letters message 2 with cause nack, counted once", () => {
    const q = upTo(10);
    expect(q.messages.get(2)!.state, "message 2's state").toBe("dead");
    expect(q.messages.get(2)!.cause, "why message 2 died").toBe("nack");
    expect(q.stats.dead, "dead count").toBe(1);
    expect(q.consumers.get("worker-2")!.dead, "worker-2's dead-lettered count").toBe(1);
  });

  it("a requeue resets message 2's attempts and records a manual cause", () => {
    const t = upTo(11).messages.get(2)!;
    expect({ state: t.state, attempt: t.attempt, cause: t.cause }, "message 2 after requeue").toEqual({ state: "ready", attempt: 0, cause: "manual" });
  });

  it("message 2's whole observed life is ten steps in order", () => {
    const steps = upTo(13).messages.get(2)!.steps.map((s) => `${s.type}${s.consumer ? `:${s.consumer}` : ""}`);
    expect(steps, "message 2's timeline").toEqual([
      "published",
      "received:worker-1",
      "nacked:worker-1",
      "promoted",
      "received:worker-2",
      "dead_lettered:worker-2",
      "requeued",
      "received:worker-3",
      "acked:worker-3",
    ]);
  });

  it("a lease expiry is the consumer going silent: ghost is not 'seen' by it", () => {
    const q = upTo(16);
    const ghost = q.consumers.get("ghost")!;
    expect(ghost.expired, "ghost's expired count").toBe(1);
    expect(ghost.lastSeenAt, "ghost was last seen when it received, not when its lease expired").toBe(at("2026-12-04T10:00:53.963004Z"));
    expect(q.messages.get(3)!.state, "message 3 goes into backoff after the expiry").toBe("delayed");
    expect(q.messages.get(3)!.cause, "why message 3 left its lease").toBe("lease_expired");
  });

  it("a deduplicated publish keeps its dedupe key, and a delayed publish starts delayed", () => {
    const q = upTo(21);
    expect(q.messages.get(4)!.dedupeKey, "message 4's dedupe key").toBe("order-7");
    expect(q.messages.get(5)!.state, "message 5 published with a delay").toBe("delayed");
    expect(q.messages.get(5)!.availableAt, "message 5 is delayed until").toBe(at("2026-12-04T10:01:56.805531Z"));
  });

  it("every message's series counts add up to the events that happened", () => {
    const q = upTo(21);
    const sum = (k: keyof typeof q.series) => (q.series[k] as number[]).reduce((a, b) => a + b, 0);
    expect(
      { published: sum("published"), delivered: sum("delivered"), acked: sum("acked"), retried: sum("retried"), dead: sum("dead") },
      "per-second buckets over the demo",
    ).toEqual({ published: 5, delivered: 6, acked: 3, retried: 2, dead: 1 });
  });
});

describe("the catch-up protocol", () => {
  it("events that arrive before the snapshot wait for it, and are not applied twice", () => {
    const r = replay(loadFixture("late-join"));
    const snapIndex = r.actions.findIndex((a) => a.type === "snapshot");
    const before = run(r.actions.slice(0, snapIndex));
    expect(before.mode, "until the snapshot lands the tab is buffering").toBe("buffering");
    expect(before.queues.size, "no queue is shown from events alone before the snapshot").toBe(0);
    expect(before.buffer.length, "events received before the snapshot are held").toBeGreaterThan(0);

    const after = run(r.actions);
    expect(after.counters.duplicates, "events at or below the snapshot's seq were skipped, not counted again").toBeGreaterThan(0);
    expect(after.counters.gaps, "a real stream from a healthy broker has no gaps").toBe(0);
  });

  it("a gap in seq makes the queue resync, and the next snapshot puts the counts right", () => {
    const fx = loadFixture("curl-demo");
    // The recorded stream with event 9 removed: as if the tab had missed it.
    const r = replay(fx, (e) => (e.seq === 9 ? [] : [e]));
    const state = run(r.actions);
    const q = [...state.queues.values()][0]!;
    expect(q.sync, "after the gap the queue waits for a snapshot").toBe("resyncing");
    expect(q.lastGap && { from: q.lastGap.from, to: q.lastGap.to }, "the gap the tab knows it missed").toEqual({ from: 9, to: 9 });
    expect(q.seq, "counts stop at the last event before the gap").toBe(8);

    const final = r.finals.at(-1)!;
    const healed = run([{ type: "queue-snapshot", at: 1, queue: final[0]! }], state);
    expectCountsMatch(healed, final, "after resyncing from the recorded final snapshot");
    expect(healed.queues.get(q.name)!.sync, "the queue is live again").toBe("live");
  });

  it("repeated events change nothing and are counted as duplicates", () => {
    const fx = loadFixture("curl-demo");
    const clean = run(replay(fx).actions);
    const doubled = run(replay(fx, (e) => (e.seq >= 5 && e.seq <= 8 ? [e, e] : [e])).actions);
    expect([...doubled.queues.values()].map(viewOf), "counts with events 5–8 delivered twice").toEqual([...clean.queues.values()].map(viewOf));
    expect(doubled.counters.duplicates - clean.counters.duplicates, "extra duplicates skipped").toBe(4);
  });

  it("a queue first seen mid-stream (seq above 1) is resynced rather than counted from zero", () => {
    const e: WireEvent = { queue: "jobs", seq: 40, type: "published", message_id: 9, attempt: 0, at: "2026-12-04T10:00:00Z" };
    const s = run([
      { type: "conn/open", at: 0, includeBodies: false },
      { type: "snapshot", at: 0, queues: [] },
      { type: "event", event: e },
    ]);
    const q = s.queues.get("jobs")!;
    expect(q.sync, "a queue whose first event is seq 40 needs a snapshot").toBe("resyncing");
    expect(q.stats, "and shows no invented counts meanwhile").toEqual({ ready: 0, leased: 0, acked: 0, dead: 0, delayed: 0 });
  });

  it("a queue first seen at seq 1 needs no snapshot: its counts start at zero", () => {
    const e: WireEvent = { queue: "fresh", seq: 1, type: "published", message_id: 1, attempt: 0, at: "2026-12-04T10:00:00Z" };
    const s = run([
      { type: "conn/open", at: 0, includeBodies: false },
      { type: "snapshot", at: 0, queues: [] },
      { type: "event", event: e },
    ]);
    const q = s.queues.get("fresh")!;
    expect({ sync: q.sync, ready: q.stats.ready, config: q.config }, "a brand-new queue").toEqual({ sync: "live", ready: 1, config: null });
  });
});

describe("restarts and disconnects", () => {
  it("a graceful restart is announced by the stream and detected by started_at", () => {
    const r = replay(loadFixture("restart-graceful"));
    expect(r.ends[0], "the first stream's last line says why it ended").toBe("server-stopping");
    const s = run(r.actions);
    expect(s.conn.restartedAt, "the tab noticed the broker restarted").toBeDefined();
  });

  it("a lease held across a durable restart is still held, and is acked after it", () => {
    const r = replay(loadFixture("restart-graceful"));
    const reconnect = r.actions.findIndex((a, i) => a.type === "snapshot" && i > 0 && r.actions.slice(0, i).some((b) => b.type === "conn/end"));
    const mid = run(r.actions.slice(0, reconnect + 1));
    const t = mid.queues.get("jobs")!.messages.get(2)!;
    expect({ state: t.state, consumer: t.consumer, stale: t.stale }, "message 2 right after the restart").toEqual({ state: "leased", consumer: "worker-1", stale: false });
    const end = run(r.actions);
    expect(end.queues.get("jobs")!.messages.get(2)!.state, "message 2 at the end").toBe("acked");
  });

  it("a kill -9 ends the stream without a word, which reads as a network failure and counts towards backoff", () => {
    const r = replay(loadFixture("restart-kill9"));
    expect(r.ends[0], "how the first stream ended").toBe("network");
    const end = r.actions.findIndex((a) => a.type === "conn/end");
    const s = run(r.actions.slice(0, end + 1));
    expect({ phase: s.conn.phase, attempt: s.conn.attempt, reason: s.conn.lastEnd?.reason }, "the connection right after the kill").toEqual({
      phase: "reconnecting",
      attempt: 1,
      reason: "network",
    });
  });

  it("an in-memory restart that comes back empty removes every queue the tab knew, and says so", () => {
    const r = replay(loadFixture("memory-restart"));
    const reconnect = r.actions.findIndex((a, i) => a.type === "snapshot" && r.actions.slice(0, i).some((b) => b.type === "conn/end"));
    const mid = run(r.actions.slice(0, reconnect + 1));
    expect(mid.queues.size, "queues left right after the empty snapshot").toBe(0);
    expect(mid.conn.lastCatchUp?.removed.sort(), "the catch-up reports which queues vanished").toEqual(["emails", "thumbnails"]);

    const s = run(r.actions);
    const q = s.queues.get("emails")!;
    expect([...s.queues.keys()], "the queues at the end").toEqual(["emails"]);
    expect([...q.messages.keys()], "emails knows only the message published after the restart").toEqual([1]);
    expect(q.messages.get(1)!.steps.length, "and that message's history starts after the restart").toBe(1);
  });

  it("an in-memory restart whose queue already exists again (seq went backwards) resets that queue", () => {
    // Before the restart emails reached seq 4. The broker's final snapshot
    // after the restart reports emails at seq 1: history went backwards.
    const r = replay(loadFixture("memory-restart"));
    const end = r.actions.findIndex((a) => a.type === "conn/end");
    const backwards = r.finals.at(-1)!;
    const s = run([...r.actions.slice(0, end + 1), { type: "conn/open", at: 2, includeBodies: false }, { type: "snapshot", at: 3, queues: backwards }]);
    const q = s.queues.get("emails")!;
    expect({ seq: q.seq, resetAt: q.resetAt, tracks: q.messages.size }, "emails after the backwards snapshot").toEqual({ seq: 1, resetAt: 3, tracks: 0 });
    expect(s.conn.lastCatchUp, "the catch-up reports the reset and the vanished queue").toEqual({ at: 3, removed: ["thumbnails"], reset: ["emails"] });
  });

  it("a dropped viewer does not count as a failure, and after resyncing knows which messages may have moved unseen", () => {
    const r = replay(loadFixture("dropped"));
    expect(r.ends[0], "the dropped stream's last line").toBe("dropped");
    const end = r.actions.findIndex((a) => a.type === "conn/end");
    const s = run(r.actions.slice(0, end + 1));
    expect(s.conn.attempt, "a drop does not count towards backoff").toBe(0);

    const after = run(r.actions);
    const staleCount = [...after.queues.values()].reduce((n, q) => n + [...q.messages.values()].filter((t) => t.stale).length, 0);
    const gapped = [...after.queues.values()].filter((q) => q.lastGap).length;
    expect(gapped, "queues that know they missed events while disconnected").toBeGreaterThan(0);
    expect(staleCount, "unfinished messages the tab last saw before the drop are flagged as possibly out of date").toBeGreaterThan(0);
    for (const q of after.queues.values()) {
      for (const t of q.messages.values()) {
        if (t.state === "leased" && !t.stale) {
          const holder = q.consumers.get(t.consumer!);
          expect(holder?.leases.includes(t.id), `consumer ${t.consumer} holds message ${t.id} it is shown leasing`).toBe(true);
        }
      }
      expect(unobservedLeases(q), `${q.name}: unseen leases are never negative`).toBeGreaterThanOrEqual(0);
    }
  });
});

describe("the reducer itself", () => {
  it("never mutates the state it was given", () => {
    const r = replay(loadFixture("curl-demo"));
    const half = Math.floor(r.actions.length / 2);
    const mid = run(r.actions.slice(0, half));
    const before = JSON.stringify(serialise(mid));
    run(r.actions.slice(half), mid);
    expect(JSON.stringify(serialise(mid)), "the input state after reducing more actions onto it").toBe(before);
  });

  it("returns the very same state for an empty batch", () => {
    const s = initialState(0);
    expect(reduce(s, []), "reduce(s, [])").toBe(s);
  });

  it(`keeps at most ${MAX_STEPS} steps per message, counting the ones it dropped`, () => {
    const actions: Action[] = [
      { type: "conn/open", at: 0, includeBodies: false },
      { type: "snapshot", at: 0, queues: [] },
    ];
    let seq = 0;
    const ev = (type: WireEvent["type"], extra: Partial<WireEvent> = {}): Action => ({
      type: "event",
      event: { queue: "q", seq: ++seq, type, message_id: 1, attempt: 1, consumer: "w", at: new Date(1e12 + seq * 1000).toISOString(), ...extra },
    });
    actions.push(ev("published", { consumer: undefined, attempt: 0 }), ev("received"));
    for (let i = 0; i < 100; i++) actions.push(ev("lease_extended"));
    const t = run(actions).queues.get("q")!.messages.get(1)!;
    expect(t.steps.length, "steps kept").toBe(MAX_STEPS);
    expect(t.droppedSteps, "older steps dropped and counted").toBe(102 - MAX_STEPS);
  });
});

function serialise(s: AppState) {
  return {
    conn: s.conn,
    mode: s.mode,
    buffer: s.buffer,
    counters: s.counters,
    queues: [...s.queues.values()].map((q) => ({ ...q, messages: [...q.messages.entries()], consumers: [...q.consumers.entries()] })),
  };
}

describe("a deleted queue", () => {
  const CONFIG = { lease_ms: 5000, max_attempts: 3, backoff_base_ms: 1000, backoff_max_ms: 8000, dedupe_window_ms: 0, retention_ms: 0 };
  const ev = (queue: string, seq: number, type: WireEvent["type"], id = 1): WireEvent => ({
    queue,
    seq,
    type,
    message_id: type === "queue_deleted" ? 0 : id,
    attempt: 0,
    at: new Date(1e12 + seq * 1000).toISOString(),
  });
  const live: Action[] = [
    { type: "conn/open", at: 0, includeBodies: false },
    { type: "snapshot", at: 0, queues: [] },
  ];
  const events = (...es: WireEvent[]): Action[] => es.map((event) => ({ type: "event", event }));

  it("disappears when its queue_deleted event arrives, leaving the other queues alone", () => {
    const s = run([
      ...live,
      ...events(ev("sandbox", 1, "published"), ev("sandbox", 2, "published", 2), ev("emails", 1, "published")),
      ...events(ev("sandbox", 3, "queue_deleted")),
    ]);
    expect([...s.queues.keys()], "the queues left").toEqual(["emails"]);
  });

  it("can come back under the same name, starting again from seq 1, without its events being taken for duplicates", () => {
    const s = run([...live, ...events(ev("sandbox", 1, "published"), ev("sandbox", 2, "queue_deleted"), ev("sandbox", 1, "published", 7))]);
    const q = s.queues.get("sandbox");
    expect(q && { seq: q.seq, ready: q.stats.ready, ids: [...q.messages.keys()] }, "the new sandbox").toEqual({ seq: 1, ready: 1, ids: [7] });
    expect(s.counters.duplicates, "nothing was skipped as a duplicate").toBe(0);
  });

  it("is dropped even while it is waiting for a resync", () => {
    // seq 3 without 2: a gap, so the queue holds events until a snapshot.
    const s = run([...live, ...events(ev("sandbox", 1, "published"), ev("sandbox", 3, "published", 3), ev("sandbox", 4, "queue_deleted"))]);
    expect(s.queues.has("sandbox"), "the sandbox is gone").toBe(false);
  });

  it("deleted after the catch-up snapshot was read is gone once the buffered events are applied", () => {
    const snap: QueueSnapshot = { name: "sandbox", config: CONFIG, stats: { ready: 2, leased: 0, delayed: 0, acked: 0, dead: 0 }, seq: 2 };
    const s = run([
      { type: "conn/open", at: 0, includeBodies: false },
      // Streamed while the snapshot was being read: one event it includes,
      // then the delete, then the first event of a new sandbox.
      ...events(ev("sandbox", 2, "published", 2), ev("sandbox", 3, "queue_deleted"), ev("sandbox", 1, "published", 9)),
      { type: "snapshot", at: 1, queues: [snap] },
    ]);
    const q = s.queues.get("sandbox");
    expect(q && { seq: q.seq, ready: q.stats.ready, ids: [...q.messages.keys()] }, "only the new sandbox, from its first event").toEqual({ seq: 1, ready: 1, ids: [9] });
  });

  it("that this tab never knew is simply ignored", () => {
    const s = run([...live, ...events(ev("ghost", 5, "queue_deleted"))]);
    expect(s.queues.size, "no queue was invented").toBe(0);
  });
});
