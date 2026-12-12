import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { clampSettings, SANDBOX_CONFIG, Simulation, type SimSettings } from "./engine";
import { fakeClock, FakeBroker, seeded } from "./fakeBroker.testutil";

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
});

const quiet: Partial<SimSettings> = { rate: 0, consumers: 1, processingMs: 1000, failPct: 0 };

async function started(broker: FakeBroker, settings: Partial<SimSettings>) {
  const sim = new Simulation(broker, fakeClock, seeded(7));
  await settle(sim.start(settings));
  return sim;
}

/** Steps fake time until p settles: the broker's answers arrive on (fake) timers. */
async function settle<T>(p: Promise<T>): Promise<T> {
  let done = false;
  void p.finally(() => (done = true));
  while (!done) await advance(1);
  return p;
}
function advance(ms: number) {
  return vi.advanceTimersByTimeAsync(ms);
}

describe("starting", () => {
  it("creates the sandbox queue with short leases when it does not exist", async () => {
    const broker = new FakeBroker();
    const sim = await started(broker, quiet);
    expect(broker.callsOf("putQueue")).toHaveLength(1);
    expect(broker.config?.lease_ms).toBe(SANDBOX_CONFIG.lease_ms);
    expect(sim.getView().status).toBe("running");
    expect(sim.getView().leaseMs).toBe(5000);
  });

  it("leaves an existing sandbox queue's settings alone and works to its lease", async () => {
    const broker = new FakeBroker(1, { lease_ms: 12000 });
    const sim = await started(broker, quiet);
    expect(broker.callsOf("putQueue")).toHaveLength(0);
    expect(sim.getView().leaseMs).toBe(12000);
  });

  it("does not start, and says why, when the broker does not answer", async () => {
    const broker = new FakeBroker();
    broker.down = true;
    const sim = new Simulation(broker, fakeClock, seeded());
    await settle(sim.start(quiet));
    expect(sim.getView().status).toBe("idle");
    expect(sim.getView().error).toMatch(/did not answer/);
  });

  it("keeps every setting inside its limits", () => {
    expect(clampSettings({ rate: 5000, consumers: -3, processingMs: 1, failPct: 101.4 })).toEqual({
      rate: 100,
      consumers: 0,
      processingMs: 50,
      failPct: 100,
    });
  });
});

describe("producing", () => {
  it("publishes at the set rate", async () => {
    const broker = new FakeBroker();
    const sim = await started(broker, { rate: 20, consumers: 0 });
    await advance(2000);
    const published = broker.callsOf("publish").length;
    expect(published).toBeGreaterThanOrEqual(38);
    expect(published).toBeLessThanOrEqual(42);
    expect(sim.getView().rates.published).toBeGreaterThanOrEqual(18);
  });

  it("never has more than three requests in flight, however hard it is pushed", async () => {
    const broker = new FakeBroker(5);
    await started(broker, { rate: 100, consumers: 10, processingMs: 50, failPct: 30 });
    await advance(3000);
    expect(broker.maxInFlight).toBe(3);
    expect(broker.callsOf("ack").length).toBeGreaterThan(50);
  });

  it("does not make up for a throttled tab with a burst when it wakes", async () => {
    const broker = new FakeBroker();
    const clock = { ...fakeClock, setTimeout: (fn: () => void, ms: number) => setTimeout(fn, ms === 50 ? 5000 : ms) };
    const sim = new Simulation(broker, clock, seeded());
    await settle(sim.start({ rate: 100, consumers: 0 }));
    await advance(5001);
    // Five seconds passed in one tick: at most a quarter second's worth goes out.
    expect(broker.callsOf("publish").length).toBeLessThanOrEqual(25);
  });
});

describe("consuming", () => {
  it("acks each message after about the processing time", async () => {
    const broker = new FakeBroker();
    broker.seed(1);
    await started(broker, quiet);
    await advance(500);
    expect(broker.leases.size).toBe(1);
    expect(broker.callsOf("ack")).toHaveLength(0);
    await advance(1300);
    expect(broker.callsOf("ack")).toHaveLength(1);
    expect(broker.leases.size).toBe(0);
  });

  it("nacks instead of acking when every delivery fails", async () => {
    const broker = new FakeBroker();
    broker.seed(3);
    const sim = await started(broker, { ...quiet, processingMs: 100, failPct: 100 });
    await advance(1000);
    expect(broker.callsOf("ack")).toHaveLength(0);
    expect(broker.callsOf("nack").length).toBeGreaterThanOrEqual(3);
    expect(sim.getView().workers[0]!.failed).toBe(sim.getView().totals.nacked);
  });

  it("asks again on a jittered tick when the queue is empty, never in a tight loop", async () => {
    const broker = new FakeBroker();
    await started(broker, { ...quiet, consumers: 2 });
    await advance(2000);
    const polls = broker.callsOf("receive").length;
    // Two consumers, one ask every 250–500ms each: between 8 and 18 in two seconds.
    expect(polls).toBeGreaterThanOrEqual(8);
    expect(polls).toBeLessThanOrEqual(18);
  });

  it("adds consumers as sim-1, sim-2… and gives back what removed ones held", async () => {
    const broker = new FakeBroker();
    broker.seed(3);
    const sim = await started(broker, { ...quiet, consumers: 3, processingMs: 5000 });
    await advance(400);
    expect(sim.getView().workers.map((w) => w.id)).toEqual(["sim-1", "sim-2", "sim-3"]);
    expect(broker.leases.size).toBe(3);
    sim.set({ consumers: 1 });
    await advance(50);
    expect(sim.getView().workers.map((w) => w.id)).toEqual(["sim-1"]);
    expect(broker.callsOf("nack").map((c) => c.consumer).sort()).toEqual(["sim-2", "sim-3"]);
    // Those two went back to ready; sim-1 still holds its own.
    expect([...broker.leases.values()].map((l) => l.consumer)).toEqual(["sim-1"]);
  });
});

describe("crashing a consumer", () => {
  it("abandons its lease: it never settles the message and stops asking for more", async () => {
    const broker = new FakeBroker();
    broker.seed(2);
    const sim = await started(broker, { ...quiet, processingMs: 2000 });
    await advance(400);
    const [held] = [...broker.leases.keys()];
    sim.setMode("sim-1", "crashed");
    const asked = broker.callsOf("receive", "sim-1").length;
    await advance(3000);
    expect(broker.callsOf("receive", "sim-1")).toHaveLength(asked);
    expect(broker.calls.filter((c) => c.id === held && (c.op === "ack" || c.op === "nack"))).toHaveLength(0);
    expect(sim.getView().totals.abandoned).toBe(1);
    expect(sim.getView().workers[0]).toMatchObject({ mode: "crashed", holding: undefined, abandoned: held });
  });

  it("says it abandoned nothing when it crashed while waiting for work, and forgets the lease once restarted", async () => {
    const broker = new FakeBroker();
    const sim = await started(broker, quiet); // nothing to receive
    await advance(400);
    sim.setMode("sim-1", "crashed");
    expect(sim.getView().workers[0], "crashed idle").toMatchObject({ mode: "crashed", abandoned: undefined });
    expect(sim.getView().totals.abandoned, "nothing counted as abandoned").toBe(0);

    broker.seed(1);
    sim.setMode("sim-1", "normal");
    await advance(1000);
    sim.setMode("sim-1", "crashed");
    expect(sim.getView().workers[0]?.abandoned, "crashed holding message 1").toBe(1);
    sim.setMode("sim-1", "normal");
    expect(sim.getView().workers[0]?.abandoned, "a restarted consumer has abandoned nothing").toBeUndefined();
    await settle(sim.stop());
  });

  it("counts the abandoned lease as held until it runs out, then lets it go", async () => {
    const broker = new FakeBroker();
    broker.seed(1);
    const sim = await started(broker, quiet);
    await advance(400);
    sim.setMode("sim-1", "crashed");
    expect(sim.held()).toHaveLength(1);
    await advance(5000);
    expect(sim.held()).toHaveLength(0);
  });

  it("asks for work again once restarted", async () => {
    const broker = new FakeBroker();
    const sim = await started(broker, quiet);
    sim.setMode("sim-1", "crashed");
    await advance(1000);
    const asked = broker.callsOf("receive", "sim-1").length;
    sim.setMode("sim-1", "normal");
    await advance(600);
    expect(broker.callsOf("receive", "sim-1").length).toBeGreaterThan(asked);
  });
});

describe("a slow consumer", () => {
  it("extends its lease before it runs out, keeps the message, and acks it in the end", async () => {
    const broker = new FakeBroker();
    broker.seed(1);
    const sim = await started(broker, quiet);
    sim.setMode("sim-1", "slow");
    await advance(400);
    const [id] = [...broker.leases.keys()];
    await advance(10_000);
    const extends_ = broker.callsOf("extend", "sim-1");
    expect(extends_.length).toBeGreaterThanOrEqual(3);
    // Each extend lands well inside the 5s lease it renews.
    for (let i = 1; i < extends_.length; i++) expect(extends_[i]!.at - extends_[i - 1]!.at).toBeLessThan(5000);
    expect(broker.leases.get(id!)?.consumer).toBe("sim-1");
    await advance(4000);
    expect(broker.callsOf("ack", "sim-1").map((c) => c.id)).toEqual([id]);
    expect(sim.getView().totals.lost).toBe(0);
  });
});

describe("losing a lease", () => {
  it("lets the message go and counts it, rather than retrying an ack that cannot win", async () => {
    const broker = new FakeBroker();
    broker.seed(1);
    const sim = await started(broker, quiet);
    await advance(400);
    const [id] = [...broker.leases.keys()];
    broker.expire(id!); // as if the lease ran out
    await advance(1500);
    expect(sim.getView().totals.lost).toBe(1);
    expect(broker.callsOf("ack").filter((c) => c.id === id)).toHaveLength(1);
    expect(sim.getView().status).toBe("running");
  });

  it("stops on its own after five network failures in a row, and says why", async () => {
    const broker = new FakeBroker();
    const sim = await started(broker, { rate: 20, consumers: 1 });
    broker.down = true;
    await advance(2000);
    expect(sim.getView().status).toBe("idle");
    expect(sim.getView().error).toMatch(/stopped answering/);
  });
});

describe("stopping", () => {
  it("nacks everything this tab holds, including leases a crashed consumer abandoned", async () => {
    const broker = new FakeBroker();
    broker.seed(2);
    const sim = await started(broker, { ...quiet, consumers: 2, processingMs: 5000 });
    await advance(400);
    sim.setMode("sim-2", "crashed");
    await settle(sim.stop());
    expect(broker.leases.size).toBe(0);
    expect(broker.ready).toHaveLength(2);
    expect(sim.getView()).toMatchObject({ status: "idle", workers: [] });
  });

  it("gives back a message that arrives after the stop", async () => {
    const broker = new FakeBroker(100);
    broker.seed(1);
    const sim = await started(broker, quiet);
    await advance(260); // the receive is in flight
    await settle(sim.stop());
    await advance(300); // the late delivery arrives, and is nacked
    expect(broker.leases.size).toBe(0);
  });

  it("on pagehide, nacks every held lease with keepalive before returning", async () => {
    const broker = new FakeBroker();
    broker.seed(3);
    const sim = await started(broker, { ...quiet, consumers: 3, processingMs: 5000 });
    await advance(400);
    const n = sim.pagehide();
    expect(n).toBe(3);
    // Sent synchronously: the calls are recorded before any timer runs.
    expect(broker.callsOf("nack").every((c) => c.keepalive)).toBe(true);
    expect(broker.callsOf("nack")).toHaveLength(3);
    expect(sim.getView().status).toBe("idle");
  });
});

describe("removing the sandbox", () => {
  it("deletes the queue once stopped, and starts the totals again from zero", async () => {
    const broker = new FakeBroker();
    const sim = await started(broker, { ...quiet, rate: 20 });
    await advance(1000);
    await settle(sim.stop());
    expect(sim.getView().totals.published, "it published something first").toBeGreaterThan(0);

    await settle(sim.removeQueue());
    expect(broker.config, "the sandbox queue is gone from the broker").toBeNull();
    expect(sim.getView().totals, "the totals start again").toMatchObject({ published: 0, acked: 0, nacked: 0 });
  });

  it("refuses while running, because the running simulation would publish the queue back into being", async () => {
    const broker = new FakeBroker();
    const sim = await started(broker, quiet);
    await expect(sim.removeQueue(), "removing while running").rejects.toThrow(/Stop the simulation/);
    expect(broker.callsOf("deleteQueue"), "no delete was sent").toHaveLength(0);
    await settle(sim.stop());
  });

  it("counts a sandbox that is already gone as removed", async () => {
    const broker = new FakeBroker();
    const sim = new Simulation(broker, fakeClock, seeded(7));
    await expect(settle(sim.removeQueue()), "removing a sandbox that does not exist").resolves.toBeUndefined();
  });
});
