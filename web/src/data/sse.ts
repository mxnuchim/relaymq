// A server-sent-events client built on fetch, not EventSource.
//
// Why not EventSource: the broker says *why* a stream ended in a comment line
// (": dropped: …", ": the broker is shutting down", ": the server is shutting
// down"), and EventSource discards comments. Without them the UI could not
// tell "you fell behind, resync now" from "the broker is restarting, wait".
// Owning the parser also gives us our own reconnect policy and countdown.

/** One parsed item from the stream. */
export type SSEItem =
  | { kind: "data"; data: string }
  | { kind: "comment"; text: string }
  | { kind: "retry"; ms: number };

/**
 * Incremental parser for text/event-stream (WHATWG HTML §9.2.6, the parts the
 * broker uses). Feed it chunks as they arrive; it returns completed items.
 * Chunks may split anywhere, including between a \r and its \n.
 */
export class SSEParser {
  private buf = "";
  private data: string[] = [];
  private sawCR = false;

  push(chunk: string): SSEItem[] {
    const out: SSEItem[] = [];
    let text = chunk;
    // A \r at the end of the previous chunk already ended a line; a \n that
    // starts this one belongs to the same line ending.
    if (this.sawCR && text.startsWith("\n")) text = text.slice(1);
    this.sawCR = false;

    let start = 0;
    for (let i = 0; i < text.length; i++) {
      const c = text.charCodeAt(i);
      if (c !== 10 && c !== 13) continue;
      this.line(this.buf + text.slice(start, i), out);
      this.buf = "";
      if (c === 13) {
        if (i + 1 < text.length) {
          if (text.charCodeAt(i + 1) === 10) i++;
        } else {
          this.sawCR = true;
        }
      }
      start = i + 1;
    }
    this.buf += text.slice(start);
    return out;
  }

  private line(line: string, out: SSEItem[]): void {
    if (line === "") {
      // A blank line dispatches the event built so far.
      if (this.data.length > 0) out.push({ kind: "data", data: this.data.join("\n") });
      this.data = [];
      return;
    }
    if (line.startsWith(":")) {
      out.push({ kind: "comment", text: line.slice(1).trimStart() });
      return;
    }
    const colon = line.indexOf(":");
    const field = colon === -1 ? line : line.slice(0, colon);
    let value = colon === -1 ? "" : line.slice(colon + 1);
    if (value.startsWith(" ")) value = value.slice(1);
    if (field === "data") this.data.push(value);
    else if (field === "retry" && /^\d+$/.test(value)) out.push({ kind: "retry", ms: Number(value) });
    // event: and id: are not sent by the broker (DECISIONS "Live events").
  }
}

/** Why a stream ended, as far as the client can tell. */
export type EndReason =
  | "dropped" // the broker disconnected us for falling more than 1024 events behind
  | "broker-stopping" // the broker is shutting down
  | "server-stopping" // the HTTP server is shutting down
  | "network" // the connection failed or broke with no explanation (crash, kill -9)
  | "http-error" // the broker answered, but not with a stream
  | "eof"; // the stream ended cleanly but said nothing

/** Classifies a comment line that explains a stream's end; null if it is not one. */
export function endReasonOf(comment: string): EndReason | null {
  if (comment.startsWith("dropped")) return "dropped";
  if (comment.startsWith("the broker is shutting down")) return "broker-stopping";
  if (comment.startsWith("the server is shutting down")) return "server-stopping";
  return null;
}

export interface StreamHandlers {
  onOpen(): void;
  onItems(items: SSEItem[]): void;
  onEnd(reason: EndReason, detail?: string): void;
}

/**
 * Opens one stream and reads it to the end. Resolves when it has ended
 * (onEnd has been called exactly once), unless the signal aborts it first, in
 * which case onEnd is not called: the caller asked for the end.
 */
export async function readStream(url: string, signal: AbortSignal, h: StreamHandlers): Promise<void> {
  let res: Response;
  try {
    res = await fetch(url, { signal, headers: { Accept: "text/event-stream" }, cache: "no-store" });
  } catch (err) {
    if (!signal.aborted) h.onEnd("network", String(err));
    return;
  }
  if (!res.ok || !res.body) {
    if (!signal.aborted) h.onEnd("http-error", `HTTP ${res.status}`);
    return;
  }

  h.onOpen();
  const parser = new SSEParser();
  const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
  let reason: EndReason | null = null;
  let detail: string | undefined;
  try {
    for (;;) {
      const { value, done } = await reader.read();
      if (done) break;
      const items = parser.push(value);
      for (const it of items) {
        if (it.kind === "comment") {
          const r = endReasonOf(it.text);
          if (r) {
            reason = r;
            detail = it.text;
          }
        }
      }
      if (items.length > 0) h.onItems(items);
    }
  } catch (err) {
    if (signal.aborted) return;
    reason ??= "network";
    detail ??= String(err);
  }
  if (!signal.aborted) h.onEnd(reason ?? "eof", detail);
}
