import { describe, expect, it } from "vitest";
import { Priority, RequestPool } from "./pool";

const deferred = () => {
  let resolve!: () => void;
  const p = new Promise<void>((r) => (resolve = r));
  return { p, resolve };
};
const flush = () => new Promise((r) => setTimeout(r, 0));

describe("the request pool", () => {
  it("never runs more than its limit at once", async () => {
    const pool = new RequestPool(3);
    const gates = Array.from({ length: 6 }, deferred);
    let running = 0;
    let most = 0;
    const done = gates.map((g) =>
      pool.run(Priority.receive, async () => {
        running++;
        most = Math.max(most, running);
        await g.p;
        running--;
      }),
    );
    await flush();
    expect(pool.inFlight).toBe(3);
    expect(pool.waiting()).toBe(3);
    gates.forEach((g) => g.resolve());
    await Promise.all(done);
    expect(most).toBe(3);
  });

  it("runs settling work before publishes, and publishes before receives", async () => {
    const pool = new RequestPool(1);
    const gate = deferred();
    const order: string[] = [];
    const first = pool.run(Priority.receive, () => gate.p);
    const later = [
      pool.run(Priority.receive, async () => void order.push("receive")),
      pool.run(Priority.publish, async () => void order.push("publish")),
      pool.run(Priority.settle, async () => void order.push("ack")),
    ];
    gate.resolve();
    await Promise.all([first, ...later]);
    expect(order).toEqual(["ack", "publish", "receive"]);
  });

  it("rejects only the request that throws, even synchronously, and keeps going", async () => {
    const pool = new RequestPool(1);
    const bad = pool.run(Priority.settle, () => {
      throw new Error("boom");
    });
    const good = pool.run(Priority.settle, async () => "ok");
    await expect(bad).rejects.toThrow("boom");
    await expect(good).resolves.toBe("ok");
  });

  it("drops waiting requests on clear, with the reason given", async () => {
    const pool = new RequestPool(1);
    const gate = deferred();
    const running = pool.run(Priority.settle, () => gate.p);
    const waiting = pool.run(Priority.receive, async () => "never");
    pool.clear("stopped");
    await expect(waiting).rejects.toBe("stopped");
    gate.resolve();
    await expect(running).resolves.toBeUndefined();
  });
});
