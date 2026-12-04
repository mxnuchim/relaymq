// Jump to a message (INTERFACE D-022): turn what someone typed into a place
// to go. Pure, so it is tested without a browser.
import type { AppState } from "./state";

export type JumpResult =
  | { kind: "go"; queue: string; id: number }
  | { kind: "choose"; id: number; queues: string[] }
  | { kind: "error"; message: string };

/**
 * Accepts "42", "#42", "emails/42", "emails#42" and "emails 42".
 *
 * A bare ID goes to the current queue when there is one. Otherwise it goes to
 * the one queue this tab has seen that ID in; when several have it (each queue
 * numbers its own messages), the caller lists them. When none has, it goes to
 * the only queue if there is just one, so the drawer can say what it knows.
 */
export function resolveJump(input: string, s: Pick<AppState, "queues">, current?: string): JumpResult {
  const text = input.trim();
  if (text === "") return { kind: "error", message: "Type a message ID, like 42 or emails/42." };
  const m = /^(?:(.+?)\s*[/#\s]\s*)?#?(\d+)$/.exec(text);
  if (!m) return { kind: "error", message: `"${text}" is not a message ID. IDs are numbers, like 42 or emails/42.` };
  const id = Number(m[2]);
  const named = m[1]?.trim();
  if (named) {
    if (!s.queues.has(named)) return { kind: "error", message: `There is no queue called "${named}".` };
    return { kind: "go", queue: named, id };
  }
  if (current && s.queues.has(current)) return { kind: "go", queue: current, id };
  const seenIn = [...s.queues.values()].filter((q) => q.messages.has(id)).map((q) => q.name);
  seenIn.sort((a, b) => a.localeCompare(b));
  if (seenIn.length === 1) return { kind: "go", queue: seenIn[0]!, id };
  if (seenIn.length > 1) return { kind: "choose", id, queues: seenIn };
  if (s.queues.size === 1) return { kind: "go", queue: [...s.queues.keys()][0]!, id };
  if (s.queues.size === 0) return { kind: "error", message: "There are no queues yet." };
  return { kind: "error", message: `This tab has not seen message #${id} in any queue. Each queue numbers its own messages: try queue/${id}.` };
}
