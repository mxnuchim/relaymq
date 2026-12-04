import { describe, expect, it } from "vitest";
import { Store, type Scheduler } from "./store";
import { Ring } from "./ring";
import { reconnectDelay } from "./client";
import { loadFixture, replay } from "./replay.testutil";

/** A scheduler the test flushes by hand, standing in for requestAnimationFrame. */
function manual(): Scheduler & { run(): number } {
  let queue: (() => void)[] = [];
  return {
    schedule: (fn) => void queue.push(fn),
    run() {
      const q = queue;
      queue = [];
      q.forEach((f) => f());
      return q.length;
    },
  };
}

describe("Store", () => {
  it("folds a whole frame of events into one state change and one notification", () => {
    const sched = manual();
    const store = new Store(0, sched);
    let notified = 0;
    store.subscribe(() => notified++);
    const r = replay(loadFixture("late-join"));
    for (const a of r.actions) store.dispatch(a);
    expect(notified, "notifications before the frame runs").toBe(0);
    expect(sched.run(), "frames scheduled for thousands of actions").toBe(1);
    expect(notified, "notifications after one frame").toBe(1);
    expect(store.getState().queues.size, "queues after the frame").toBeGreaterThan(0);
  });

  it("tells flush listeners which events it applied, skipping ones already counted", () => {
    const sched = manual();
    const store = new Store(0, sched);
    const r = replay(loadFixture("curl-demo"));
    const snap = r.actions.findIndex((a) => a.type === "snapshot");
    r.actions.slice(0, snap + 1).forEach((a) => store.dispatch(a));
    sched.run();
    const seen: number[] = [];
    store.onFlush(({ events }) => seen.push(...events.map((e) => e.seq)));
    const events = r.actions.slice(snap + 1).filter((a) => a.type === "event");
    events.forEach((a) => store.dispatch(a));
    events.slice(0, 3).forEach((a) => store.dispatch(a)); // three repeats
    sched.run();
    expect(seen, "seqs handed to the animation layer").toEqual(Array.from({ length: 21 }, (_, i) => i + 1));
  });

  it("tells views at most every 100ms under load, and always ends on the latest state", async () => {
    let now = 0;
    const sched = manual();
    const store = new Store(0, sched, false, () => now);
    const seen: number[] = [];
    store.subscribe(() => seen.push(store.getState().counters.received));
    const r = replay(loadFixture("late-join"));
    const per = Math.ceil(r.actions.length / 30);
    // 30 frames, 16ms apart: half a second of a busy stream.
    for (let f = 0; f < 30; f++) {
      r.actions.slice(f * per, (f + 1) * per).forEach((a) => store.dispatch(a));
      sched.run();
      now += 16;
    }
    expect(seen.length, "notifications for 30 frames in 480ms").toBeLessThanOrEqual(6);
    await new Promise((res) => setTimeout(res, 120));
    expect(seen.at(-1), "the last notification carries the final state").toBe(store.getState().counters.received);
  });

  it("logs every received event in a bounded ring", () => {
    const store = new Store(0, manual());
    const r = replay(loadFixture("late-join"));
    r.actions.forEach((a) => store.dispatch(a));
    expect(store.log.size, "events in the log").toBe(Math.min(10_000, r.events.length));
  });
});

describe("Ring", () => {
  it("keeps the newest items, oldest first, and never grows past its capacity", () => {
    const r = new Ring<number>(3);
    for (let i = 1; i <= 7; i++) r.push(i);
    expect({ size: r.size, items: r.toArray() }, "a ring of 3 after pushing 1..7").toEqual({ size: 3, items: [5, 6, 7] });
  });
  it("refuses a capacity below one", () => {
    expect(() => new Ring(0)).toThrow();
  });
});

describe("reconnectDelay", () => {
  // random() = 1 gives the top of the jitter range, 0 the bottom (d/2).
  const cases: [string, Parameters<typeof reconnectDelay>, number][] = [
    ["after being dropped, reconnect almost at once whatever the attempt", ["dropped", 5, 2000, () => 1], 150],
    ["the first failure waits the broker's retry value, at most", ["network", 1, 2000, () => 1], 2000],
    ["the first failure waits at least half of it", ["network", 1, 2000, () => 0], 1000],
    ["the third failure waits up to four times as long", ["network", 3, 2000, () => 1], 8000],
    ["the wait is capped at 15s", ["network", 10, 2000, () => 1], 15_000],
    ["a shutting-down broker gets the same backoff", ["server-stopping", 1, 2000, () => 1], 2000],
  ];
  for (const [sentence, args, want] of cases) {
    it(sentence, () => expect(reconnectDelay(...args), sentence).toBe(want));
  }
});
