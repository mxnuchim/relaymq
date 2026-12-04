# Roadmap — where this is, and what is next

Written to be the starting point for a fresh session. Read this, then
[ARCHITECTURE.md](ARCHITECTURE.md), and you have enough to start work without
reading the code first.

---

## Where it is today

Working and tested: the message state machine, actor-based concurrency, the JSON
HTTP API, long polling, exponential backoff with jitter, lease extension,
dead-lettering with cause, publish deduplication, retention, graceful shutdown,
**durability** (a per-queue write-ahead log with group commit, replay on
startup, compaction and crash recovery) and **live events** over SSE.

Everything runs under `go test -race ./...` with zero third-party dependencies.

```bash
gofmt -l .          # must print nothing
go vet ./...        # must be silent
go test -race ./... # must pass
```

### What is deliberately not there

- **A history archive.** The write-ahead log is compacted into a snapshot of
  *live* state, so a pruned acked message is gone from disk as well as from RAM.
  The log is for recovery, not for "what happened to message 7 last week".
- **The UI.** `journal/INTERFACE.md` holds the design decisions; nothing is
  built.
- **An SDK.** The HTTP API is the only client surface.
- **Clustering, replication, multi-node anything.** Explicit non-goals.

---

## 1. Durability — a write-ahead log · *done 2026-12-04*

![Append each event and fsync before confirming; replay the log on startup to rebuild the queue](diagrams/write-ahead-log.svg)

**A write-ahead log (WAL)** means: before you tell anyone a change happened,
write it down somewhere that survives a crash. On restart, read what you wrote
and redo it. The order is the whole point. Confirm only after the bytes are
durable, or `201 Created` is a lie your system can tell without knowing it.

What was built (details in [ARCHITECTURE.md](ARCHITECTURE.md#durability--internalwal),
reasons and costs in [DECISIONS.md](DECISIONS.md#durability)):

- Durable by default at `./relaymq-data`; `--data-dir=memory` opts out.
- One log per queue, owned by the queue's actor. The events are the records:
  `published` now carries the body and dedupe key, `received` and
  `lease_extended` the lease deadline. Config changes are their own record.
- **Group commit**: nothing is confirmed before its fsync, but every command
  waiting in the channel shares one fsync.
- Replay applies each event as a fact (`queue.Apply`), so it is deterministic.
- A torn final record is truncated and reported. Damage anywhere else refuses to
  start and leaves the files alone.
- Compaction by generation files, at 64 MiB and on every clean shutdown.
- A failed fsync takes that queue out of service (`503 storage_unavailable`)
  until restart. The data dir is `flock`ed against a second broker.

Left for later, deliberately:

- **An fsync-interval knob** for people who would trade the last few
  milliseconds for throughput. Nobody has asked; group commit already batches.
- **The data dir lock on Windows** is a no-op today.
- **Retention changes and replay.** Pruning is not logged, so an acked message
  pruned under a short retention that was later lengthened reappears after a
  restart until it ages out again. Harmless, documented, and fixable by logging
  a "retired" record if it ever matters.

---

## 2. Events over SSE · *done 2026-12-04*

**SSE** (server-sent events) is a long-lived HTTP response that streams
`text/event-stream` lines to the client. One-directional, no WebSocket handshake,
and `EventSource` is built into browsers — a good fit for "show me what the
broker is doing".

What was built (details in [ARCHITECTURE.md](ARCHITECTURE.md#live-events--the-hub-and-the-stream),
reasons and costs in [DECISIONS.md](DECISIONS.md#live-events-sse)):

- `GET /v1/events` for every queue, `GET /v1/queues/{name}/events` for one.
  Each event is one `data:` line of JSON; the shape is in the README and is a
  public contract from here on.
- Every event names its `queue` and carries a per-queue `seq` that counts
  without gaps, survives restarts and is never reused. Queue responses report
  the `seq` their stats were taken at.
- Bodies only with `?include_bodies=true`.
- Events are streamed only after they are fsynced.
- A viewer more than 1024 events behind is disconnected with a comment saying
  so; nobody waits for it.
- Heartbeat comments, a write deadline, and streams that end promptly on
  shutdown.

Left for later, deliberately:

- **Resuming from a cursor.** The `seq` is in place. Resume would read the
  missed events back from the wal, which is compacted into a snapshot, so it
  needs either a short retained tail of events or a "too old, re-read state"
  answer. Until then there is no SSE `id:` field, so a browser does not believe
  it can resume.
- **Order across queues.** Each queue's events are ordered; two queues' are not
  comparable. Nothing has needed it.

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
