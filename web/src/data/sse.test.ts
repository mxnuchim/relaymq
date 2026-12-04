import { describe, expect, it } from "vitest";
import { endReasonOf, SSEParser, type SSEItem } from "./sse";

// Feeds `text` to a fresh parser in chunks of `size` characters, so every
// test also proves the parser does not care where the network splits bytes.
function parseInChunks(text: string, size: number): SSEItem[] {
  const p = new SSEParser();
  const out: SSEItem[] = [];
  for (let i = 0; i < text.length; i += size) out.push(...p.push(text.slice(i, i + size)));
  return out;
}

// The exact opening the broker sends (internal/httpapi/stream.go).
const opening = "retry: 2000\n: connected\n\n";

describe("SSEParser", () => {
  const cases: { name: string; input: string; want: SSEItem[] }[] = [
    {
      name: "the broker's opening block gives a retry and a comment, and no event",
      input: opening,
      want: [
        { kind: "retry", ms: 2000 },
        { kind: "comment", text: "connected" },
      ],
    },
    {
      name: "one data line ending in a blank line is one event",
      input: 'data: {"seq":1}\n\n',
      want: [{ kind: "data", data: '{"seq":1}' }],
    },
    {
      name: "a burst of several events in one write is several events, in order",
      input: 'data: {"seq":1}\n\ndata: {"seq":2}\n\ndata: {"seq":3}\n\n',
      want: [
        { kind: "data", data: '{"seq":1}' },
        { kind: "data", data: '{"seq":2}' },
        { kind: "data", data: '{"seq":3}' },
      ],
    },
    {
      name: "CRLF line endings parse the same as LF",
      input: 'data: {"seq":1}\r\n\r\n: ping\r\n\r\n',
      want: [
        { kind: "data", data: '{"seq":1}' },
        { kind: "comment", text: "ping" },
      ],
    },
    {
      name: "a data line without a trailing blank line is not dispatched yet",
      input: 'data: {"seq":1}\n',
      want: [],
    },
    {
      name: "two data lines in one block join with a newline (spec behaviour)",
      input: "data: a\ndata: b\n\n",
      want: [{ kind: "data", data: "a\nb" }],
    },
    {
      name: "event: and id: fields are ignored (the broker never sends them)",
      input: "event: x\nid: 7\ndata: y\n\n",
      want: [{ kind: "data", data: "y" }],
    },
    {
      name: "a non-numeric retry is ignored",
      input: "retry: soon\n\n",
      want: [],
    },
  ];

  for (const c of cases) {
    for (const size of [1, 2, 3, 7, 1000]) {
      it(`${c.name} (chunks of ${size})`, () => {
        const got = parseInChunks(c.input, size);
        expect(got, `parsing ${JSON.stringify(c.input)} in ${size}-char chunks`).toEqual(c.want);
      });
    }
  }

  it("a CR at the end of one chunk and its LF at the start of the next end one line, not two", () => {
    const p = new SSEParser();
    const got = [...p.push("data: x\r"), ...p.push("\n\r"), ...p.push("\n")];
    expect(got, "events after splitting CRLF across chunks").toEqual([{ kind: "data", data: "x" }]);
  });
});

describe("endReasonOf", () => {
  // The three endings, worded exactly as internal/httpapi/stream.go writes them.
  const cases: [string, ReturnType<typeof endReasonOf>][] = [
    ["dropped: this stream fell more than 1024 events behind. Reconnect, then re-read queue state; its seq says which events it already counts.", "dropped"],
    ["the broker is shutting down", "broker-stopping"],
    ["the server is shutting down", "server-stopping"],
    ["ping", null],
    ["connected", null],
  ];
  for (const [comment, want] of cases) {
    it(`the comment "${comment.slice(0, 30)}…" means ${want ?? "nothing about the end"}`, () => {
      expect(endReasonOf(comment)).toBe(want);
    });
  }
});
