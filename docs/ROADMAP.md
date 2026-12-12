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
startup, compaction and crash recovery), **live events** over SSE, **the
web UI**, served by the binary at `/`, and **the npm package** (`relaymq`): the
broker for six platforms plus a TypeScript client, built and tested but not yet
published.

The Go code runs under `go test -race ./...` with zero third-party
dependencies. The UI (`web/`) has its own gate, `make ui-gate`, the npm package
(`npm/relaymq`) has `make npm-gate`, and `make gate` runs all three.

```bash
gofmt -l .          # must print nothing
go vet ./...        # must be silent
go test -race ./... # must pass
```

### What is deliberately not there

- **A history archive.** The write-ahead log is compacted into a snapshot of
  *live* state, so a pruned acked message is gone from disk as well as from RAM.
  The log is for recovery, not for "what happened to message 7 last week".
- **History from before a tab opened.** The UI knows exact counts, but a
  message's story only from the moment the tab saw it. See section 3.
- **Clients for other languages.** The npm package is the only SDK; anything
  else talks HTTP, which is the whole API.
- **A Docker image on Docker Hub.** The image is built and published to
  ghcr.io (2026-12-12); Docker Hub would need its own account and token.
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

## 3. The UI · *done 2026-12-07*

**Why third:** it is a view over that stream and needs nothing new from the
broker. In the end it needed one additive field: `started_at` in `/healthz`.

What was built (code in [ARCHITECTURE.md](ARCHITECTURE.md#the-ui--internalui-and-web),
reasons in [DECISIONS.md](DECISIONS.md#the-ui), the idea in
[CONCEPTS.md](CONCEPTS.md#12-seeing-it-the-ui), every visual decision in
`journal/INTERFACE.md` D-011 to D-024):

- **One binary still.** The built app is embedded and served at `/`. Node is
  needed only to change the UI, never to build or run RelayMQ.
- **A live data layer** that keeps exact counts from the event stream, catches
  up after a gap, a drop or a restart, and says which it was.
- **The overview:** totals, a live flow view (publishers → queue → consumers,
  with retries and dead letters as places) and a card per queue.
- **A queue page:** its settings, the messages this tab has seen, and a
  drawer with each message's timeline in plain English. ⌘K jumps to any
  message by id.
- **Dead letters:** paged, live, bodies on demand, optimistic requeue.
- **Failure simulation:** producers and consumers in the tab on a `sandbox`
  queue. Crash or slow a consumer from the flow and watch the broker recover.

Measured on a 2020 M1 MacBook Pro (MacBookPro17,1) on mains power: 60 fps at about 2,500
events/s, initial JS 124 KB gzipped (budget 150), first paint under 50 ms.
The 10-minute memory soak is recorded in `journal/EXECUTION.md`.

Left out, deliberately:

- **Pausing a queue and restarting the broker from the UI** (in the original
  D-008). Neither has a broker endpoint, and adding them for a demo would grow
  an API the north star keeps small. A real restart is one `Ctrl-C` away, and
  the UI explains one when it happens.
- **History from before the tab opened.** The broker keeps none (the log is
  compacted). Resuming from a cursor (section 2) would cover short breaks.
- **Named producers.** Producers are anonymous on the wire, so the flow shows
  one "Publishers" node per queue.
- **Requeue all.** No broker endpoint, and row by row from a browser it could
  only partly succeed.

Still `PROPOSED` and waiting for Manuchim: D-012 to D-024 in INTERFACE, and the
UI entries in DECISIONS marked so.

---

## 4. The SDK · *built and published 2026-12-12 (relaymq 0.1.0, 0.1.1, 0.1.2)*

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

### What was built (m7)

The `relaymq` npm package (`npm/relaymq`), which carries both halves:

- **The broker**, as `npx relaymq`. The Go binary is cross-compiled for macOS,
  Linux and Windows on arm64 and x64, and each lands in its own package
  (`@relaymq/darwin-arm64`, …) that npm installs only on a matching machine,
  as esbuild does. About 3 MB packed each; no install script, no download.
- **The client**, `new RelayMQ()`: the surface above, plus queues, dead letters,
  requeue, deletion, and `receive()` for doing it by hand. It uses only
  `fetch`, so it runs in Node, Bun, Deno, browsers and edge runtimes.
- **`startBroker()`** from `relaymq/broker`: a throwaway in-memory broker on a
  free port, for tests and scripts.

The three things it had to get right:

1. Lease extension runs at half the remaining lease, from the deadline the
   broker returned, with a 100 ms floor.
2. Return acks, throw nacks, and the error is reported to `onError`.
3. A lost lease aborts `job.signal` with a `LeaseLostError`, and the job is
   neither acked nor nacked: the broker already gave it away.

The open question was answered with an option: `concurrency` (default 1).
One job at a time is the honest default for a background worker, and a pool is
one number away.

Tested by 32 tests against the real binary (`make npm-gate`), and end to end by
`make npm-smoke`. That installs the packed tarballs into a copy of
`examples/node`, then:

- runs `npx relaymq`;
- typechecks under three module resolutions;
- runs the demo;
- loads the package from CommonJS;
- runs a worker and a producer as separate processes.

**Left:** publishing, which needs an npm account, a licence and a release
workflow.

**Release prep (2026-12-12).** Manuchim created the npm account and the
`relaymq` organisation, and chose MIT. Built:

- `LICENSE`;
- `npm/scripts/publish.mjs`, which publishes the platform packages first, then
  relaymq;
- `npm/scripts/version.mjs`;
- `.github/workflows/release.yml`, which publishes on a `v*` tag through
  trusted publishing.

What remains is the first publish by hand, then trusted publishing on each
package.

**Published (2026-12-12 10:16 WAT).** Manuchim published 0.1.0 by hand: all
seven packages. A clean install from the registry works: `npx relaymq@0.1.0
version`, and `publish` → `consume` against `startBroker()`.

**0.1.1 (2026-12-12), the first release through the workflow.**
- A `v0.1.1` tag made GitHub Actions stage all seven packages through trusted
  publishing, and Manuchim approved them with 2FA.
- Each package carries SLSA provenance.
- Its Linux smoke test found, and 0.1.1 fixes, a broker left running after
  SIGTERM to `npx relaymq` (see CHANGELOG).
- `ci.yml` now runs the gates and the smoke test on Linux for every push.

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
