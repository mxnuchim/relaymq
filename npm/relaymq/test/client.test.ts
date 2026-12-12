import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { ApiError, ConnectionError, RelayMQ } from "../src/index.js";
import { startBroker, type RunningBroker } from "../src/broker.js";

let broker: RunningBroker;
let mq: RelayMQ;
beforeAll(async () => {
  broker = await startBroker();
  mq = broker.client;
});
afterAll(() => broker.stop());

let n = 0;
const fresh = () => `q${++n}-${Date.now()}`;

describe("producing and receiving by hand", () => {
  it("publishes a JSON body and receives it back on attempt 1, with a lease deadline in the future", async () => {
    const q = fresh();
    const { id, deduplicated } = await mq.publish(q, { to: "ada@example.com", n: 1 });
    expect(deduplicated, "a plain publish is not deduplicated").toBe(false);

    const d = await mq.receive<{ to: string }>(q, { consumer: "w1" });
    expect(d && { id: d.id, body: d.body, attempt: d.attempt, consumer: d.consumer }, "the delivery").toEqual({
      id,
      body: { to: "ada@example.com", n: 1 },
      attempt: 1,
      consumer: "w1",
    });
    expect(d!.leaseDeadline.getTime(), "the lease ends in the future").toBeGreaterThan(Date.now());
    await d!.ack();
    expect((await mq.queue(q)).stats, "after the ack").toMatchObject({ ready: 0, leased: 0, acked: 1 });
  });

  it("returns null when there is nothing to receive, and when the queue does not exist yet", async () => {
    const q = fresh();
    expect(await mq.receive(q, { consumer: "w" }), "a queue that does not exist").toBeNull();
    await mq.createQueue(q);
    expect(await mq.receive(q, { consumer: "w", waitMs: 50 }), "an empty queue, after a short wait").toBeNull();
  });

  it("a dedupe key makes a second publish return the first message's id and add nothing", async () => {
    const q = fresh();
    const a = await mq.publish(q, 1, { dedupeKey: "order-7" });
    const b = await mq.publish(q, 2, { dedupeKey: "order-7" });
    expect(b, "the second publish").toEqual({ id: a.id, deduplicated: true });
    expect((await mq.queue(q)).stats.ready, "messages in the queue").toBe(1);
  });

  it("a delayed message waits before it can be received", async () => {
    const q = fresh();
    await mq.publish(q, "later", { delayMs: 60_000 });
    expect((await mq.queue(q)).stats, "counts").toMatchObject({ ready: 0, delayed: 1 });
    expect(await mq.receive(q, { consumer: "w" }), "nothing is receivable yet").toBeNull();
  });

  it("nack hands a message back for another attempt, and extend moves its deadline later", async () => {
    const q = fresh();
    await mq.createQueue(q, { leaseMs: 5_000, backoffBaseMs: -1 }); // no backoff: straight back to ready
    await mq.publish(q, "x");
    const d1 = (await mq.receive(q, { consumer: "w" }))!;
    const before = d1.leaseDeadline.getTime();
    await new Promise((r) => setTimeout(r, 20));
    const after = await d1.extend();
    expect(after.getTime(), "the extended deadline is later").toBeGreaterThan(before);
    expect(d1.leaseDeadline, "the delivery shows the new deadline").toEqual(after);
    await d1.nack();
    const d2 = (await mq.receive(q, { consumer: "w" }))!;
    expect(d2.attempt, "the redelivery's attempt").toBe(2);
    await d2.ack();
  });
});

describe("queues", () => {
  it("creates a queue with camelCase settings and reads them back", async () => {
    const q = fresh();
    const info = await mq.createQueue(q, { leaseMs: 7_000, maxAttempts: 2 });
    expect(info.config, "the config").toMatchObject({ leaseMs: 7_000, maxAttempts: 2 });
    expect((await mq.queues()).map((x) => x.name), "the queue list").toContain(q);
  });

  it("deletes a queue, and says queue_not_found the second time", async () => {
    const q = fresh();
    await mq.publish(q, 1);
    await mq.deleteQueue(q);
    const err = await mq.deleteQueue(q).catch((e: unknown) => e);
    expect(err, "the second delete").toBeInstanceOf(ApiError);
    expect(err, "its status and code").toMatchObject({ status: 404, code: "queue_not_found" });
  });

  it("lists dead letters with their cause, with bodies on request, and requeues one", async () => {
    const q = fresh();
    await mq.createQueue(q, { maxAttempts: 1 });
    await mq.publish(q, { doomed: true });
    const d = (await mq.receive(q, { consumer: "w" }))!;
    await d.nack();

    const page = await mq.deadLetters<{ doomed: boolean }>(q, { includeBodies: true });
    expect(page.total, "dead letters").toBe(1);
    expect(page.messages[0], "the dead letter").toMatchObject({ id: d.id, attempts: 1, cause: "nack", body: { doomed: true } });
    expect(page.messages[0]!.deadSince, "dead since").toBeInstanceOf(Date);
    expect(page.nextAfter, "one page only").toBeUndefined();

    await mq.requeue(q, d.id);
    expect((await mq.queue(q)).stats, "after the requeue").toMatchObject({ ready: 1, dead: 0 });
  });
});

describe("errors", () => {
  it("an ack by the wrong consumer is an ApiError with the broker's code", async () => {
    const q = fresh();
    await mq.publish(q, 1);
    const d = (await mq.receive(q, { consumer: "right" }))!;
    const wrong = mq.delivery(q, "wrong", { id: d.id, body: 1, attempt: 1, lease_deadline: d.leaseDeadline.toISOString() });
    await expect(wrong.ack(), "acking as someone else").rejects.toMatchObject({ name: "ApiError", status: 409, code: "wrong_consumer" });
  });

  it("an unreachable broker is a ConnectionError that says where it looked", async () => {
    const nobody = new RelayMQ("http://127.0.0.1:1");
    const err = await nobody.publish("q", 1).catch((e: unknown) => e);
    expect(err, "the error").toBeInstanceOf(ConnectionError);
    expect((err as Error).message, "its message names the address").toContain("http://127.0.0.1:1");
  });

  it("reports health, with the time the broker started", async () => {
    const h = await mq.health();
    expect(h.status, "status").toBe("ok");
    expect(h.startedAt.getTime(), "started in the past").toBeLessThanOrEqual(Date.now());
  });
});

describe("the default address", () => {
  it("is RELAYMQ_URL when set, otherwise http://localhost:7070, with any trailing slash removed", () => {
    const was = process.env.RELAYMQ_URL;
    try {
      delete process.env.RELAYMQ_URL;
      expect(new RelayMQ().url, "with nothing set").toBe("http://localhost:7070");
      process.env.RELAYMQ_URL = "http://broker.internal:9000/";
      expect(new RelayMQ().url, "from RELAYMQ_URL").toBe("http://broker.internal:9000");
      expect(new RelayMQ("http://x:1").url, "an explicit url wins").toBe("http://x:1");
    } finally {
      if (was === undefined) delete process.env.RELAYMQ_URL;
      else process.env.RELAYMQ_URL = was;
    }
  });
});
