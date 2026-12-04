// The "why" sentences (INTERFACE D-007), checked against the recorded
// curl.sh demo: every sentence below comes from a real broker's events.
import { describe, expect, it } from "vitest";
import { reduce } from "./reducer";
import { initialState, type MessageTrack } from "./state";
import { loadFixture, replay } from "./replay.testutil";
import { explainNow, explainStep, formatDuration, stepLabel } from "./explain";

const r = replay(loadFixture("curl-demo"));
const state = reduce(initialState(0), r.actions);
const q0 = [...state.queues.values()].find((x) => x.name.startsWith("demo-"))!;
// The demo creates its queue after the stream opened, so its config arrives
// the way the live client gets it: read from the broker (here, the final
// snapshot recorded with the fixture).
const q = { ...q0, config: r.finals.at(-1)!.find((f) => f.name === q0.name)!.config };
const story = (id: number) => {
  const t = q.messages.get(id)!;
  return t.steps.map((s, i) => `${s.type}: ${explainStep(t, i, q.config)}`);
};

describe("formatDuration", () => {
  const table: [number, string][] = [
    [0, "0ms"],
    [350, "350ms"],
    [1000, "1s"],
    [1234, "1.2s"],
    [45_000, "45s"],
    [125_000, "2m 5s"],
    [120_000, "2m"],
    [3_780_000, "1h 3m"],
  ];
  for (const [ms, want] of table) it(`${ms}ms reads as "${want}"`, () => expect(formatDuration(ms)).toBe(want));
});

describe("the curl.sh demo, told step by step", () => {
  it("the first message was delivered, given more time, and acked", () => {
    const s = story(1);
    expect(s[0], "publish").toMatch(/^published: Published to the queue\. It is ready/);
    expect(s[1], "delivery names the consumer, the attempt and the lease").toMatch(/^received: Delivered to worker-1 \(attempt 1 of 2\)\. It has \d.* to ack or nack/);
    expect(s[2], "extend").toMatch(/^lease_extended: worker-1 asked for more time, so the lease now runs until \d\d:\d\d:\d\d/);
    expect(s[3], "ack").toMatch(/^acked: worker-1 acked it after \d.*\. The work is done/);
  });

  it("the flaky message failed twice, died, came back by hand, and was done", () => {
    const s = story(2).join("\n");
    expect(s, "the first nack schedules a retry").toMatch(/nacked: worker-1 nacked it after .*It waits .* of backoff, then becomes ready for attempt 2 of 2\./);
    expect(s, "the backoff ending names the backoff that was scheduled").toMatch(/promoted: Its backoff of \d+ms is over\. It is ready for attempt 2 of 2\./);
    expect(s, "the second delivery is called a redelivery").toMatch(/received: Delivered to worker-2 \(attempt 2 of 2\)\..*This is a redelivery/);
    expect(s, "the second nack is the last").toMatch(/dead_lettered: worker-2 nacked attempt 2 of 2, its last, so it was moved to dead letters/);
    expect(s, "requeue starts the attempts over").toMatch(/requeued: Someone requeued it from dead letters\. .*start over from 1\./);
    expect(s, "and worker-3 finishes it").toMatch(/acked: worker-3 acked it/);
  });

  it("the abandoned message's lease ran out on ghost, and worker-4 finished it", () => {
    const s = story(3).join("\n");
    expect(s, "silence is explained by the lease it was given").toMatch(/lease_expired: ghost did not ack or nack within its 1s lease, so the broker took the message back/);
    expect(s, "worker-4 gets the redelivery").toMatch(/received: Delivered to worker-4 \(attempt 2 of 2\)/);
    expect(s, "and acks it").toMatch(/acked: worker-4 acked it/);
  });

  it("the scheduled message says how long it waits before anyone can receive it", () => {
    const delayed = [...q.messages.values()].find((t) => t.steps[0]?.availableAt !== undefined)!;
    expect(explainStep(delayed, 0, q.config)).toMatch(/published with a delay, so it waits (59|60|1m)/);
    expect(explainNow(delayed, delayed.steps[0]!.at + 10_000, q.config), "ten seconds later").toMatch(/^Waiting out its publish delay; ready in 5\ds\.$/);
  });

  it("every step of every message has a sentence and a label", () => {
    for (const t of q.messages.values())
      t.steps.forEach((step, i) => {
        expect(explainStep(t, i, q.config).length, `${step.type} on #${t.id}`).toBeGreaterThan(10);
        expect(stepLabel(step).length, `${step.type} label`).toBeGreaterThan(3);
      });
  });
});

describe("where a message stands now", () => {
  const base: MessageTrack = { id: 9, state: "ready", attempt: 0, hasBody: false, steps: [], droppedSteps: 0, sawPublish: true, stale: false, lastAt: 0 };
  const cfg = q.config;
  const table: [string, MessageTrack, RegExp][] = [
    ["new and waiting", base, /^Waiting in the queue for a consumer\.$/],
    ["waiting for a retry", { ...base, attempt: 1 }, /^Waiting in the queue for attempt 2 of 2\.$/],
    ["leased with time left", { ...base, state: "leased", attempt: 1, consumer: "w", leaseDeadline: 12_000 }, /^Held by w on attempt 1 of 2\. It must ack within 12s/],
    ["leased past its deadline", { ...base, state: "leased", attempt: 1, consumer: "w", leaseDeadline: -1 }, /lease has run out; the broker will reclaim it/],
    ["backing off", { ...base, state: "delayed", attempt: 1, availableAt: 3000 }, /^Backing off after a failed attempt; ready in 3s\.$/],
    ["dead after an expired lease", { ...base, state: "dead", cause: "lease_expired" }, /^Dead: its last lease ran out/],
    ["dead after a nack", { ...base, state: "dead", cause: "nack" }, /^Dead: its last attempt was nacked/],
    ["acked, by a consumer this tab did not see", { ...base, state: "acked" }, /^Done: a consumer acked it\.$/],
    [
      "acked, naming who",
      { ...base, state: "acked", attempt: 2, steps: [{ seq: 1, type: "acked", at: 0, consumer: "worker-4", attempt: 2 }] },
      /^Done: worker-4 acked it on attempt 2 of 2\.$/,
    ],
  ];
  for (const [name, t, want] of table) it(`a message ${name}`, () => expect(explainNow(t, 0, cfg)).toMatch(want));
});
