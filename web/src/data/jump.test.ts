// Jump to a message, checked against real recorded streams: the curl.sh demo
// (one queue) and a late join under load (two queues whose IDs overlap).
import { describe, expect, it } from "vitest";
import { reduce } from "./reducer";
import { initialState } from "./state";
import { loadFixture, replay } from "./replay.testutil";
import { resolveJump } from "./jump";

const demo = reduce(initialState(0), replay(loadFixture("curl-demo")).actions);
const demoQueue = [...demo.queues.keys()][0]!;
const load = reduce(initialState(0), replay(loadFixture("late-join")).actions);
const q0 = load.queues.get("load-0")!;
const q1 = load.queues.get("load-1")!;
const inBoth = [...q0.messages.keys()].find((id) => q1.messages.has(id))!;
const onlyIn0 = [...q0.messages.keys()].find((id) => !q1.messages.has(id))!;
const inNeither = Math.max(...q0.messages.keys(), ...q1.messages.keys()) + 1000;

describe("what can be typed", () => {
  const forms = ["2", "#2", `${demoQueue}/2`, `${demoQueue}#2`, `${demoQueue} 2`, `  ${demoQueue} / #2  `];
  for (const f of forms) it(`"${f}" opens message 2 in the demo queue`, () => expect(resolveJump(f, demo)).toEqual({ kind: "go", queue: demoQueue, id: 2 }));

  it("an empty box asks for an ID", () => expect(resolveJump("  ", demo)).toMatchObject({ kind: "error", message: expect.stringMatching(/Type a message ID/) }));
  it("text that is not an ID says what an ID looks like", () => expect(resolveJump("abc", demo)).toMatchObject({ kind: "error", message: expect.stringMatching(/IDs are numbers/) }));
  it("a queue that does not exist is named in the error", () => expect(resolveJump("nope/4", demo)).toEqual({ kind: "error", message: 'There is no queue called "nope".' }));
});

describe("where a bare ID goes", () => {
  it("to the queue being viewed, even if another queue has seen the same ID", () =>
    expect(resolveJump(String(inBoth), load, "load-1")).toEqual({ kind: "go", queue: "load-1", id: inBoth }));
  it("to the only queue that has seen it, from the overview", () => expect(resolveJump(String(onlyIn0), load)).toEqual({ kind: "go", queue: "load-0", id: onlyIn0 }));
  it("to a choice when several queues have seen it, since each queue numbers its own messages", () =>
    expect(resolveJump(String(inBoth), load)).toEqual({ kind: "choose", id: inBoth, queues: ["load-0", "load-1"] }));
  it("to the only queue there is, even if this tab never saw the message, so the drawer can explain", () =>
    expect(resolveJump("999", demo)).toEqual({ kind: "go", queue: demoQueue, id: 999 }));
  it("nowhere when no queue has seen it and there are several, with a hint to name the queue", () =>
    expect(resolveJump(String(inNeither), load)).toMatchObject({ kind: "error", message: expect.stringMatching(/try queue\//) }));
  it("nowhere when there are no queues at all", () => expect(resolveJump("1", initialState(0))).toEqual({ kind: "error", message: "There are no queues yet." }));
  it("a named queue wins over the queue being viewed", () => expect(resolveJump(`load-0/${inBoth}`, load, "load-1")).toEqual({ kind: "go", queue: "load-0", id: inBoth }));
});
