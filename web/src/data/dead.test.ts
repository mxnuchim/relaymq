// The dead-letters list, checked against a real recording (tools/fixtures,
// "dead-letters"): over a hundred messages die, then the broker's own pages,
// a requeue, and a refused second requeue.
import { describe, expect, it } from "vitest";
import { bodyQueryFor, causeLabel, deadReducer, emptyDeadList, type DeadAction, type DeadList } from "./dead";
import { loadFixture, replay } from "./replay.testutil";
import type { DeadPage, WireEvent } from "./types";

const r = replay(loadFixture("dead-letters"));
const pages = r.api.filter((a) => a.kind === "dead-page");
const [page1, page2, page1Bodies] = pages.map((p) => p.body as DeadPage) as [DeadPage, DeadPage, DeadPage];
const requeues = r.api.filter((a) => a.kind === "requeue").map((a) => ({ ...(a.body as { id: number; status: number }), afterEvents: a.afterEvents }));
const requeuedId = requeues[0]!.id;
const deadEvents = r.events.filter((e) => e.type === "dead_lettered" || e.type === "requeued");
const requeuedEvent = r.events.find((e) => e.type === "requeued")!;
const diedEvent = r.events.find((e) => e.type === "dead_lettered" && e.message_id === requeuedId)!;

const run = (actions: DeadAction[], from: DeadList = emptyDeadList()) => actions.reduce(deadReducer, from);
const ids = (s: DeadList) => s.rows.map((x) => x.id);
const ev = (e: WireEvent): DeadAction => ({ type: "event", event: e });

describe("the recording itself", () => {
  it("has two pages of 50, a page with bodies, one requeue that worked and one that was refused", () => {
    expect(page1.messages).toHaveLength(50);
    expect(page2.messages).toHaveLength(50);
    expect(page1.next_after, "more pages after the first").toBeDefined();
    expect(page1Bodies.messages.every((m) => m.body !== undefined), "the third page asked for bodies").toBe(true);
    expect(requeues.map((q) => q.status)).toEqual([204, 409]);
  });
});

describe("paging", () => {
  it("the first page lists 50 dead letters, oldest first, and says there are more", () => {
    const s = run([{ type: "loading" }, { type: "page", page: page1 }]);
    expect(s.loaded && !s.loading).toBe(true);
    expect(ids(s)).toEqual(page1.messages.map((m) => m.id));
    expect(ids(s), "in ID order").toEqual([...ids(s)].sort((a, b) => a - b));
    expect(s.nextAfter).toBe(page1.next_after);
  });

  it("the second page follows on from the first", () => {
    const s = run([{ type: "page", page: page1 }, { type: "page", page: page2 }]);
    expect(s.rows).toHaveLength(100);
    expect(s.rows[50]!.id, "the second page starts after the first's next_after").toBeGreaterThan(page1.next_after!);
    expect(s.nextAfter).toBe(page2.next_after);
  });

  it("each row carries the broker's attempts, cause and time of death", () => {
    const s = run([{ type: "page", page: page1 }]);
    const m = page1.messages[0]!;
    expect(s.rows[0]).toEqual({ id: m.id, attempts: m.attempts, cause: m.cause, deadSince: Date.parse(m.dead_since), dedupeKey: m.dedupe_key });
    expect(s.rows[0]!.attempts, "two attempts each, as the queue was set up").toBe(2);
  });

  it("a failed load keeps what was shown and says why", () => {
    const s = run([{ type: "page", page: page1 }, { type: "loading" }, { type: "failed", message: "the broker is unreachable" }]);
    expect(s.rows).toHaveLength(50);
    expect(s.error).toBe("the broker is unreachable");
    expect(s.loading).toBe(false);
  });
});

describe("live events", () => {
  it("folding the stream's dead_lettered events gives the same first 50 IDs as the broker's first page", () => {
    // Up to where the first page was read. (Not up to the requeue's answer:
    // the broker emits the requeued event before it answers the request.)
    const before = r.events.slice(0, pages[0]!.afterEvents).filter((e) => e.type === "dead_lettered" || e.type === "requeued");
    const s = run(before.map(ev));
    expect(ids(s).slice(0, 50)).toEqual(page1.messages.map((m) => m.id));
  });

  it("a requeued event removes the row, and a page read before it does not bring it back", () => {
    const s = run([{ type: "page", page: page1 }, ev(requeuedEvent), { type: "page", page: page1 }]);
    expect(ids(s)).not.toContain(requeuedId);
    expect(s.rows).toHaveLength(49);
  });

  it("a message that dies again after a requeue comes back", () => {
    const s = run([{ type: "page", page: page1 }, ev(requeuedEvent), ev({ ...diedEvent, seq: 1e9 })]);
    expect(ids(s)).toContain(requeuedId);
    expect(s.gone.has(requeuedId)).toBe(false);
  });

  it("other events change nothing", () => {
    const s = run([{ type: "page", page: page1 }]);
    const other = r.events.find((e) => e.type === "acked")!;
    expect(deadReducer(s, ev(other))).toBe(s);
  });

  it("the whole recorded stream leaves the requeued message out", () => {
    const s = run(deadEvents.map(ev));
    expect(ids(s)).not.toContain(requeuedId);
    expect(s.rows.length, "the broker's final count of dead letters").toBe(r.finals.at(-1)![0]!.stats.dead);
  });
});

describe("optimistic requeue", () => {
  const loaded = run([{ type: "page", page: page1 }]);

  it("the row leaves at once, before the broker answers", () => {
    const s = run([{ type: "requeue", id: requeuedId }], loaded);
    expect(ids(s)).not.toContain(requeuedId);
    expect(s.requeuing.has(requeuedId)).toBe(true);
  });

  it("if the broker refuses, the row comes back where it was", () => {
    const s = run([{ type: "requeue", id: requeuedId }, { type: "requeue-failed", id: requeuedId }], loaded);
    expect(ids(s)).toEqual(ids(loaded));
    expect(s.requeuing.size).toBe(0);
  });

  it("if the broker accepts, it stays gone, even when a stale page lists it again", () => {
    const s = run([{ type: "requeue", id: requeuedId }, { type: "requeue-done", id: requeuedId }, { type: "page", page: page1 }], loaded);
    expect(ids(s)).not.toContain(requeuedId);
  });

  it("if the requeued event arrives before the answer, the answer changes nothing", () => {
    const s = run([{ type: "requeue", id: requeuedId }, ev(requeuedEvent)], loaded);
    expect(s.requeuing.size, "the event settles it").toBe(0);
    expect(deadReducer(s, { type: "requeue-done", id: requeuedId })).toBe(s);
  });

  it("a refusal after someone else's requeue already landed does not resurrect the row", () => {
    const s = run([{ type: "requeue", id: requeuedId }, ev(requeuedEvent), { type: "requeue-failed", id: requeuedId }], loaded);
    expect(ids(s)).not.toContain(requeuedId);
  });

  it("requeuing a row that is not listed does nothing", () => {
    expect(deadReducer(loaded, { type: "requeue", id: 999_999 })).toBe(loaded);
  });
});

describe("bodies", () => {
  it("a page read with bodies fills the cache for every message on it", () => {
    const s = run([{ type: "page", page: page1 }, { type: "page", page: page1Bodies }]);
    expect(s.bodies.size).toBe(50);
    expect(s.bodies.get(page1.messages[0]!.id)).toEqual(page1Bodies.messages[0]!.body);
  });

  it("opening a row asks for its page, from that row on", () => {
    expect(bodyQueryFor(page1.messages[0]!.id)).toEqual({ after: page1.messages[0]!.id - 1, limit: 50 });
  });

  it("asking settles every ID asked for, even one the answer no longer lists", () => {
    const asked = [page1.messages[0]!.id, 123_456];
    const s = run([
      { type: "bodies-loading", ids: asked },
      { type: "bodies", messages: page1Bodies.messages, asked },
    ]);
    expect(s.bodiesLoading.size).toBe(0);
    expect(s.bodies.has(asked[0]!)).toBe(true);
  });

  it("a failed fetch stops the spinner and caches nothing", () => {
    const s = run([{ type: "bodies-loading", ids: [1, 2] }, { type: "bodies-failed", ids: [1, 2] }]);
    expect(s.bodiesLoading.size).toBe(0);
    expect(s.bodies.size).toBe(0);
  });

  it("starting over keeps the bodies, which never change", () => {
    const s = run([{ type: "page", page: page1Bodies }, { type: "reset" }]);
    expect(s.rows).toHaveLength(0);
    expect(s.bodies.size).toBe(50);
  });
});

describe("causeLabel", () => {
  const table: [Parameters<typeof causeLabel>[0], string][] = [
    ["nack", "nacked on its last attempt"],
    ["lease_expired", "lease ran out on its last attempt"],
    ["manual", "dead-lettered by hand"],
    ["none", "cause not recorded"],
  ];
  for (const [c, want] of table) it(`${c} reads as "${want}"`, () => expect(causeLabel(c)).toBe(want));
});
