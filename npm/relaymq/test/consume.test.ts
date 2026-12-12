import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { JobFailedError, LeaseLostError, RelayMQ, type Job, type RelayMQError } from "../src/index.js";
import { startBroker, type RunningBroker } from "../src/broker.js";

let broker: RunningBroker;
let mq: RelayMQ;
beforeAll(async () => {
  broker = await startBroker();
  mq = broker.client;
});
afterAll(() => broker.stop());

let n = 0;
const fresh = () => `c${++n}-${Date.now()}`;
const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

async function until(what: string, ok: () => boolean | Promise<boolean>, ms = 10_000) {
  const end = Date.now() + ms;
  while (Date.now() < end) {
    if (await ok()) return;
    await sleep(25);
  }
  throw new Error(`timed out after ${ms}ms waiting for ${what}`);
}

/** Collects onError calls, so a test can assert on exactly what was reported. */
function errors() {
  const seen: { error: RelayMQError; job?: Job }[] = [];
  return { seen, onError: (error: RelayMQError, job?: Job) => void seen.push(job ? { error, job } : { error }) };
}

describe("consume()", () => {
  it("runs the handler for each message and acks it when the handler returns", async () => {
    const q = fresh();
    for (let i = 0; i < 5; i++) await mq.publish(q, { i });
    const bodies: number[] = [];
    const c = mq.consume<{ i: number }>(q, (job) => void bodies.push(job.body.i));
    await until("5 jobs", () => bodies.length === 5);
    await c.stop();
    expect(bodies, "the jobs, in order, one at a time").toEqual([0, 1, 2, 3, 4]);
    expect((await mq.queue(q)).stats, "every message acked").toMatchObject({ ready: 0, leased: 0, acked: 5 });
  });

  it("nacks a message whose handler throws, reports it, and gets it again on the next attempt", async () => {
    const q = fresh();
    await mq.createQueue(q, { backoffBaseMs: -1 }); // retry at once
    await mq.publish(q, "flaky");
    const attempts: number[] = [];
    const e = errors();
    const c = mq.consume(
      q,
      (job) => {
        attempts.push(job.attempt);
        if (job.attempt === 1) throw new Error("smtp is down");
      },
      { onError: e.onError },
    );
    await until("the second attempt to be acked", async () => (await mq.queue(q)).stats.acked === 1);
    await c.stop();
    expect(attempts, "attempts seen by the handler").toEqual([1, 2]);
    expect(e.seen.length, "one failure reported").toBe(1);
    expect(e.seen[0]!.error, "it is a JobFailedError").toBeInstanceOf(JobFailedError);
    expect(e.seen[0]!.error.message, "it names the job and the cause").toMatch(/job \d+ on .* failed on attempt 1: smtp is down/);
    expect((e.seen[0]!.error.cause as Error).message, "the handler's own error is the cause").toBe("smtp is down");
  });

  it("dead-letters a message whose handler keeps throwing, once it is out of attempts", async () => {
    const q = fresh();
    await mq.createQueue(q, { maxAttempts: 2, backoffBaseMs: -1 });
    await mq.publish(q, "always fails");
    const c = mq.consume(q, () => Promise.reject(new Error("no")), { onError: () => {} });
    await until("a dead letter", async () => (await mq.queue(q)).stats.dead === 1);
    await c.stop();
    expect((await mq.deadLetters(q)).messages[0], "the dead letter").toMatchObject({ attempts: 2, cause: "nack" });
  });

  it("keeps a slow job's lease alive by extending it, so it is never redelivered", async () => {
    const q = fresh();
    await mq.createQueue(q, { leaseMs: 1_000 });
    await mq.publish(q, "slow");
    let runs = 0;
    const deadlines: number[] = [];
    const e = errors();
    const c = mq.consume(
      q,
      async (job) => {
        runs++;
        for (let t = 0; t < 6; t++) {
          deadlines.push(job.leaseDeadline.getTime());
          await sleep(500); // 3s in all: three leases' worth
        }
      },
      { onError: e.onError },
    );
    await until("the slow job to be acked", async () => (await mq.queue(q)).stats.acked === 1, 10_000);
    await c.stop();
    expect(runs, "the handler ran once: the message was never redelivered").toBe(1);
    expect(deadlines.at(-1)! - deadlines[0]!, "the deadline the job sees moved later as it was extended").toBeGreaterThan(1_500);
    expect(e.seen, "nothing went wrong").toEqual([]);
  });

  it("runs up to `concurrency` jobs at once", async () => {
    const q = fresh();
    for (let i = 0; i < 6; i++) await mq.publish(q, i);
    let now = 0;
    let peak = 0;
    const c = mq.consume(
      q,
      async () => {
        peak = Math.max(peak, ++now);
        await sleep(200);
        now--;
      },
      { concurrency: 3 },
    );
    expect(c.concurrency, "the consumer's concurrency").toBe(3);
    await until("6 acks", async () => (await mq.queue(q)).stats.acked === 6);
    await c.stop();
    expect(peak, "jobs running at the same time, at most").toBe(3);
  });

  it("aborts the job's signal with a LeaseLostError when the lease is lost, and does not settle the message", async () => {
    const q = fresh();
    await mq.createQueue(q, { leaseMs: 1_000 });
    await mq.publish(q, "doomed");
    const e = errors();
    let reason: unknown;
    const c = mq.consume(
      q,
      async (job) => {
        // Delete the queue under the running job: the next extension is refused.
        await mq.deleteQueue(q);
        await new Promise<void>((resolve) => job.signal.addEventListener("abort", () => resolve(), { once: true }));
        reason = job.signal.reason;
      },
      { onError: e.onError },
    );
    await until("the lease to be reported lost", () => e.seen.length > 0, 5_000);
    await c.stop();
    expect(reason, "the signal's reason").toBeInstanceOf(LeaseLostError);
    expect(e.seen.map((x) => x.error.name), "what was reported: the loss, once, and no failed ack").toEqual(["LeaseLostError"]);
    expect(e.seen[0]!.job?.id, "the report names the job").toBeGreaterThan(0);
  });

  it("waits for a queue that does not exist yet, then consumes it once something is published", async () => {
    const q = fresh();
    const got: unknown[] = [];
    const c = mq.consume(q, (job) => void got.push(job.body));
    await sleep(300);
    await mq.publish(q, "first");
    await until("the first message", () => got.length === 1, 5_000);
    await c.stop();
    expect(got, "what it received").toEqual(["first"]);
  });

  it("stop() waits for the running job to finish and be acked, then takes nothing more", async () => {
    const q = fresh();
    await mq.publish(q, 1);
    await mq.publish(q, 2);
    let started = 0;
    let finished = 0;
    const c = mq.consume(q, async () => {
      started++;
      await sleep(300);
      finished++;
    });
    await until("the first job to start", () => started === 1);
    expect(c.inFlight, "jobs in flight").toBe(1);
    await c.stop();
    expect({ started, finished }, "the running job finished; the second never started").toEqual({ started: 1, finished: 1 });
    expect(c.running, "running after stop").toBe(false);
    expect((await mq.queue(q)).stats, "one acked, one still waiting").toMatchObject({ acked: 1, ready: 1, leased: 0 });
  });

  it("stops promptly while it is waiting for messages, and when its signal is aborted", async () => {
    const q = fresh();
    const ctl = new AbortController();
    const c = mq.consume(q, () => {}, { signal: ctl.signal });
    await sleep(100);
    const t0 = Date.now();
    ctl.abort();
    await c.stop();
    expect(Date.now() - t0, "ms to stop from a 20s long poll").toBeLessThan(1_000);
  });

  it("reports a broker it cannot reach, keeps trying, and still stops cleanly", async () => {
    const e = errors();
    const c = new RelayMQ("http://127.0.0.1:1").consume("q", () => {}, { onError: e.onError });
    await until("a reported connection error", () => e.seen.length >= 1, 5_000);
    await c.stop();
    expect(e.seen[0]!.error.name, "the error").toBe("ConnectionError");
  });

  it("names its consumer, as the broker and the UI will see it", async () => {
    const q = fresh();
    await mq.publish(q, 1);
    const consumers: string[] = [];
    const named = mq.consume(q, (job) => void consumers.push(job.consumer), { consumer: "mailer-1" });
    await until("the job", () => consumers.length === 1);
    await named.stop();
    expect(consumers, "the job's consumer").toEqual(["mailer-1"]);
    const anon = mq.consume(fresh(), () => {});
    expect(anon.id, "a generated id").toMatch(/^node-\d+-[a-z0-9]{1,4}$/);
    await anon.stop();
  });
});
