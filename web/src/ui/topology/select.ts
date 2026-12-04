// What the topology draws, chosen from the state. Pure.
import type { AppState, QueueView } from "../../data/state";
import { consumerStatus, queueNames } from "../../data/selectors";
import { MAX_CONSUMER_ROWS, MAX_LANES, type LaneInput } from "./layout";

const byId = new Intl.Collator("en", { numeric: true }).compare;

/**
 * The consumers a lane shows, in a stable order: everyone seen recently
 * first, then the quiet ones, each group by id ("worker-2" before
 * "worker-10"). Holding a lease or not does not reorder anything, because
 * that flips many times a second under load and rows must not jump.
 */
export function laneFor(q: QueueView, now: number, maxRows = MAX_CONSUMER_ROWS): LaneInput {
  const recent: string[] = [];
  const quiet: string[] = [];
  for (const c of q.consumers.values()) (consumerStatus(c, q, now) === "quiet" ? quiet : recent).push(c.id);
  recent.sort(byId);
  quiet.sort(byId);
  const all = recent.concat(quiet);
  if (all.length <= maxRows) return { queue: q.name, consumers: all, hidden: 0 };
  return { queue: q.name, consumers: all.slice(0, maxRows - 1), hidden: all.length - (maxRows - 1) };
}

export function topologyLanes(s: AppState, now: number, maxLanes = MAX_LANES): { lanes: LaneInput[]; more: string[] } {
  const names = queueNames(s);
  const lanes: LaneInput[] = [];
  for (const n of names.slice(0, maxLanes)) {
    const q = s.queues.get(n);
    if (q) lanes.push(laneFor(q, now));
  }
  return { lanes, more: names.slice(maxLanes) };
}
