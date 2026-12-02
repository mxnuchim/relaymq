# Roadmap — where this is, and what is next

Written to be the starting point for a fresh session. Read this, then
[ARCHITECTURE.md](ARCHITECTURE.md), and you have enough to start work without
reading the code first.

---

## Where it is today

Working and tested: the message state machine, actor-based concurrency, the JSON
HTTP API, long polling, exponential backoff with jitter, lease extension,
dead-lettering with cause, publish deduplication, retention, graceful shutdown.

Everything runs under `go test -race ./...` with zero third-party dependencies.

```bash
gofmt -l .          # must print nothing
go vet ./...        # must be silent
go test -race ./... # must pass
```

### What is deliberately not there

- **Persistence.** Everything is in memory. A restart loses every message. This
  is step 1 below and it is the only gap that stops RelayMQ being usable for its
  stated purpose.
- **The UI.** `journal/INTERFACE.md` holds the design decisions; nothing is
  built.
- **An SDK.** The HTTP API is the only client surface.
- **Clustering, replication, multi-node anything.** Explicit non-goals.

---

## 1. Durability — a write-ahead log

**Why first:** a broker that loses jobs isn't a broker. It is also the change
most likely to disturb the state machine's internals, so doing it before the UI
and the SDK means those get built against the final shape instead of being
rewritten.

**Why it is cheap here:** every state transition already emits exactly one event,
and the events already *are* the complete history. The log is the event stream
written to disk.

![Append each event and fsync before confirming; replay the log on startup to rebuild the queue](diagrams/write-ahead-log.svg)

**A write-ahead log (WAL)** means: before you tell anyone a change happened,
write it down somewhere that survives a crash. On restart, read what you wrote
and redo it. The order is the whole point — confirm only after the bytes are
durable, or `201 Created` is a lie your system can tell without knowing it.

Sketch:

- A new `EventSink` implementation that appends each event to an append-only file
  and `fsync`s. It plugs into the seam that already exists.
- The body is not in the event today. Either widen the published event to carry
  it, or write a separate record — decide early, it shapes the file format.
- Replay on startup: apply events in order to rebuild `messages`, `ready`,
  `delayed` and `dedupe`.
- Compaction, so the log doesn't grow forever: periodically write a snapshot of
  live state and truncate everything older.
- Retention gets simpler the moment this lands: RAM holds what is live, the log
  holds the history.

Open questions to settle first: fsync per event or batched (durability vs
throughput); one log per broker or one per queue; what happens on a corrupt tail
(truncate and carry on, or refuse to start).

---

## 2. Events over SSE

**Why second:** small, the `EventSink` seam already exists, and it forces the
event payload to become a stable wire format. Better to settle that before the UI
depends on it.

**SSE** (server-sent events) is a long-lived HTTP response that streams
`text/event-stream` lines to the client. One-directional, no WebSocket handshake,
and `EventSource` is built into browsers — a good fit for "show me what the
broker is doing".

Sketch:

- `GET /v1/events` streaming all events; `GET /v1/queues/{name}/events` for one
  queue.
- A fan-out sink: the broker keeps a set of subscribers, each with a buffered
  channel. A subscriber that falls behind gets dropped rather than slowing the
  broker — decide and document that policy.
- The JSON event shape is a public contract from this point on. Name the fields
  as carefully as the rest of the API.
- Replay-from-cursor is worth considering now even if it ships later, because it
  affects the shape.

---

## 3. The UI

**Why third:** it is a view over that stream and needs nothing new from the
broker.

`journal/INTERFACE.md` already holds the design decisions, tokens and component
rules. Several are `PROPOSED` rather than `CONFIRMED` — settle the ones that
matter before building, because they are cheap to change now and expensive later.

The four pillars name this one "immersive": live topology, a per-message
lifecycle timeline, and interactive failure simulation — the ability to kill a
consumer or expire a lease from the UI and watch what the broker does. That last
part is what makes it a teaching tool rather than a dashboard.

---

## 4. The SDK

**Why last:** it is a client of a now-stable HTTP API, so every day it waits is a
day of API churn it doesn't have to absorb. Its main job — automatic lease
extension while a handler runs — depends on the `extend` endpoint, which already
exists.

The target surface, from `CLAUDE.md`'s "zustand, not redux" north star:

```ts
import { RelayMQ } from "relaymq";

const relaymq = new RelayMQ("http://localhost:7070");

// producing
await relaymq.publish("emails", { to: "ada@example.com", template: "welcome" });

// consuming
relaymq.consume("emails", async (job) => {
  await sendEmail(job.body);   // the lease is extended automatically while this runs
});                             // returns → ack. throws → nack.
```

Three things it must get right:

1. **Automatic lease extension.** A background timer calls `extend` at roughly
   half the lease interval while the handler is running, and stops the moment it
   settles. This is the single reason to use the SDK over `fetch`.
2. **Ack on return, nack on throw.** No ceremony in the common path.
3. **Honest failure.** If extension fails, the handler should learn about it —
   its lease is gone and anything it does afterwards may be duplicate work.

Open: whether `consume` manages its own concurrency (a worker pool) or hands one
job at a time to the caller.

---

## Working agreements

From `CLAUDE.md`, repeated here because they are easy to lose between sessions:

- **Gate before every commit:** `gofmt -l .` empty, `go vet ./...` clean,
  `go test -race ./...` passing.
- **Never weaken or delete an existing test to make it pass.** Fix the code.
- One commit per milestone, plain descriptive message, authored by Manuchim. No
  AI attribution of any kind.
- Standard library only unless a dependency clearly pays for itself, justified in
  `journal/LEARNINGS.md`.
- **Every state transition emits exactly one event.** All observability comes
  from events. This invariant is what makes durability, SSE and the UI cheap —
  do not break it.
- Journal entries per milestone (`EXECUTION.md`) and per bug or decision
  (`LEARNINGS.md`). Timestamps from
  `TZ=Africa/Lagos date '+%Y-%m-%d %H:%M WAT'` — never guessed.
