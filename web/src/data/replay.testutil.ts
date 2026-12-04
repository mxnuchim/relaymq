// Test helper: replays a recorded fixture (web/fixtures, made by
// tools/fixtures from a real broker) through the real SSE parser, producing
// the actions the live client would have dispatched, in the order it would
// have dispatched them.
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { endReasonOf, SSEParser, type EndReason } from "./sse";
import { isWireEvent, type QueueSnapshot, type WireEvent } from "./types";
import type { Action } from "./reducer";

export interface FixtureMark {
  offset: number;
  /** dead-page and requeue are API answers the dead-letters fixture recorded. */
  kind: "snapshot" | "health" | "dead-page" | "requeue";
  body: unknown;
  note?: string;
}
export interface FixtureStep {
  kind: "stream";
  raw: string;
  ended_by: "comment" | "connection-closed" | "client-closed";
  marks: FixtureMark[];
  note?: string;
}
export interface Fixture {
  scenario: string;
  description: string;
  steps: FixtureStep[];
}

export function loadFixture(name: string): Fixture {
  // Resolved from vitest's root (web/), not import.meta.url: under the jsdom
  // environment import.meta.url is not a file: URL.
  return JSON.parse(readFileSync(resolve(process.cwd(), "fixtures", `${name}.json`), "utf8")) as Fixture;
}

export interface Replay {
  /** Everything the client would dispatch, in order. */
  actions: Action[];
  /** The last snapshot of each stream: what the counts must equal at the end. */
  finals: QueueSnapshot[][];
  /** Why each stream ended, as the client would classify it. */
  ends: (EndReason | "client-closed")[];
  /** Every event, in arrival order. */
  events: WireEvent[];
  /** Other API answers, each with how many events had arrived before it. */
  api: { afterEvents: number; kind: "dead-page" | "requeue"; body: unknown; note?: string }[];
}

/**
 * Replays a fixture. The first snapshot after each stream opens is the
 * catch-up snapshot (protocol step 2) and is dispatched; any later snapshot
 * marks are the recorder's final check and are returned in `finals` instead.
 * `transform`, if given, maps each event to the events to feed in its place:
 * [] drops it (a gap), [e, e] repeats it (a duplicate).
 */
export function replay(fx: Fixture, transform?: (e: WireEvent, stream: number) => WireEvent[]): Replay {
  const out: Replay = { actions: [], finals: [], ends: [], events: [], api: [] };
  let clock = 0;
  const enc = new TextEncoder();
  const dec = new TextDecoder();

  fx.steps.forEach((step, si) => {
    // Times come from the events themselves, so state timestamps are real.
    out.actions.push({ type: "conn/open", at: clock, includeBodies: step.raw.includes('"body":') });
    const bytes = enc.encode(step.raw);
    const parser = new SSEParser();
    let pos = 0;
    let lastComment = "";
    let snapshotsSeen = 0;
    let final: QueueSnapshot[] = [];

    // Cut the raw stream at each mark's byte offset and interleave.
    const cuts = [...step.marks.map((m) => m.offset), bytes.length];
    const marks = [...step.marks];
    const sequence: ({ kind: "event"; e: WireEvent } | { kind: "mark"; m: FixtureMark })[] = [];
    for (const cut of cuts) {
      for (const it of parser.push(dec.decode(bytes.slice(pos, cut)))) {
        if (it.kind === "comment") lastComment = it.text;
        if (it.kind === "data") {
          const v: unknown = JSON.parse(it.data);
          if (isWireEvent(v)) sequence.push({ kind: "event", e: v });
        }
      }
      pos = cut;
      const m = marks.shift();
      if (m) sequence.push({ kind: "mark", m });
    }

    for (const item of sequence) {
      if (item.kind === "event") {
        for (const e of transform ? transform(item.e, si) : [item.e]) pushEvent(e);
        continue;
      }
      const m = item.m;
      if (m.kind === "health") {
        const h = m.body as { started_at?: string };
        if (h.started_at) out.actions.push({ type: "conn/health", at: clock, startedAt: h.started_at });
      } else if (m.kind === "dead-page" || m.kind === "requeue") {
        out.api.push({ afterEvents: out.events.length, kind: m.kind, body: m.body, note: m.note });
      } else {
        snapshotsSeen++;
        const qs = m.body as QueueSnapshot[];
        if (snapshotsSeen === 1) out.actions.push({ type: "snapshot", at: clock, queues: qs });
        final = qs;
      }
    }
    out.finals.push(final);

    const reason: EndReason | "client-closed" =
      step.ended_by === "comment" ? (endReasonOf(lastComment) ?? "eof") : step.ended_by === "connection-closed" ? "network" : "client-closed";
    out.ends.push(reason);
    if (reason !== "client-closed") out.actions.push({ type: "conn/end", at: clock, reason, retryAt: clock + 2000 });
  });
  return out;

  function pushEvent(e: WireEvent) {
    clock = Math.max(clock, Date.parse(e.at));
    out.events.push(e);
    out.actions.push({ type: "event", event: e });
  }
}

/** The parts of a queue's view that must match the broker exactly. */
export function countsOf(snap: QueueSnapshot) {
  return { name: snap.name, seq: snap.seq, stats: snap.stats };
}
