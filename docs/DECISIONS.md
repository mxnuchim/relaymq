# Decisions — every choice, and what it cost

One entry per decision: what was chosen, why, and what was given up. Nothing here
is free; the point of the document is the third column.

`journal/INTERFACE.md` holds UI decisions (D-001…) separately, with their own
`CONFIRMED` / `PROPOSED` status. This file is the engineering record.

---

## Scope

### Go, not Rust · *confirmed 2026-10-27*
Rust is being learned in other projects. Go's goroutines and channels map
directly onto the actor design this broker wants, and the standard library covers
HTTP, JSON and testing with no dependencies.
**Cost:** a garbage collector, and less compile-time help with invalid states —
so correctness has to come from typed states, checked transitions and tests.

### Single node. No clustering, no replication
RelayMQ is for local development and small single-machine deployments. Rivalling
Kafka is an explicit non-goal.
**Cost:** no high availability. If the machine is gone, the broker is gone.

### Standard library only
Zero third-party dependencies today. A dependency must clearly pay for itself and
be justified in `journal/LEARNINGS.md`.
**Cost:** some things are hand-written that a library would give you. Worth it
for a one-binary, audit-in-an-afternoon product.

### Four pillars, and everything serves one
Dead-simple setup · lightweight messaging · first-class observability · immersive
UI. A feature that serves none of them doesn't go in.

---

## The message model

### A lease, not delete-on-receive
`Receive` lends a message out with a deadline instead of removing it. Silence
past the deadline means the consumer is presumed dead and the message comes back.
**Cost:** delivery is at-least-once, not exactly-once. A worker that finished the
job and crashed before acking gets it again. Handlers must be idempotent. This is
the same trade Kafka, SQS and RabbitMQ make — doing work twice is recoverable,
losing it isn't.

### `MessageID` is a `uint64` sequence from 1, not a UUID
Sortable by definition, the cheapest possible map key, and zero dependencies.
Per-queue sequence numbers, like Kafka offsets; a message is identified by
(queue, id).
**Cost:** IDs are only unique within a queue, and they leak volume information.
UUIDv4 was rejected for being unsortable; UUIDv7 would work but would have been
the project's first dependency.

### Zero value of `State` is invalid (`iota + 1`)
An uninitialised message is detectable rather than silently "ready".
**Cost:** none worth mentioning.

### A redelivered message goes to the **back** of the ready queue
One permanently broken message cannot block everything behind it — no
head-of-line blocking. The ready queue stays a plain FIFO slice.
**Cost:** redelivery order is by re-entry time, not publish time.

### Attempts are counted by `Receive`, not by `Nack`
An attempt *is* a delivery. Counting it anywhere else makes a lease expiry and a
nack disagree.
**Cost:** none. It also makes "out of attempts" a single comparison in one place.

### Requeueing a dead message resets its attempt count
Otherwise a revived message would die again on its first hiccup, which is never
what an operator intends when they click requeue.
**Cost:** a message that is requeued repeatedly can be retried indefinitely. That
is a human in the loop, not a runaway.

### The message body is copied in and copied out
Go slices are references into shared memory. Without the copies, a caller reusing
its buffer could mutate queue state from outside.
**Cost:** two copies per message. Cheap, and it removes a whole class of
impossible-to-find bug.

---

## Observability

### Exactly one event per successful transition — never two
A nack that exhausts the attempts emits `dead_lettered` alone, not `nacked` then
`dead_lettered`, because only one transition happened. A failed operation emits
nothing. A deduplicated publish emits nothing.
**Why it matters:** every observability feature is a *view* of this stream rather
than a new mechanism — the live UI, per-message timelines, metrics, the
plain-English "why" text, the long-poll wakeups, and durability. The strictness
is what makes the stress test able to assert `terminal events == messages
published` and have that be a real proof.
**Cost:** you cannot infer "it was nacked" from a dead-letter event alone; that's
what `Cause` is for.

### `Cause` on the events that leave `leased`
Distinguishes *the consumer handed it back* from *the consumer went silent* from
*an operator did it*. A dead letter therefore always explains itself.
**Cost:** one more field.

### `AvailableAt` on events that leave a message delayed
Lets a UI say "retrying in 4s" instead of just "delayed", and lets the readiness
sink tell a receivable message from a scheduled one.
**Cost:** one more field.

### Events are emitted synchronously, inside the transition
Keeps the queue deterministic and the tests exact.
**Cost:** a slow sink would slow the broker. The real sink hands events off to a
buffered channel immediately and does its work elsewhere.

### `Event` is a comparable struct
Every field is a comparable type, so two events can be compared with `==` and
tests can assert on whole event slices.
**Cost:** no slices or maps can ever be added to `Event`. (`Delivery` contains a
`[]byte` and is therefore *not* comparable — a mistake `go vet` caught once, and
the reason `Stats` and `Event` were deliberately built from comparable fields.)

---

## Errors

### Typed sentinel errors, compared with `errors.Is`
`ErrNotFound`, `ErrNotLeased`, `ErrWrongConsumer`, `ErrNotDead`,
`ErrQueueNotFound`, `ErrInvalidName`, `ErrShutdown`. Wrapped with `%w` to add
context without losing identity.
**Cost:** more ceremony than returning a string. Buys: tests assert *which rule
broke*, and the HTTP layer maps error identity to status codes in one switch
instead of sniffing message text.

### A late ack is refused with `wrong_consumer`
See [CONCEPTS §5](CONCEPTS.md#5-why-a-late-ack-must-be-refused). Accepting it
would let the broker be told "done" about work that isn't done, which breaks the
at-least-once guarantee entirely.
**Cost:** consumers must handle a 409 as a normal outcome, not a bug.

---

## Time and retries

### The clock is injected (`Clock` interface); queue logic never calls `time.Now()`
Tests fast-forward a fake clock, so lease expiry and backoff are tested
deterministically and instantly.
**Cost:** one interface and a field. The sweep *ticker* still runs on real time,
so a fake clock can't drive it — tests call `Sweep()` directly.

### Exponential backoff, capped, then jittered — jitter uniform in `[d/2, d]`
1s, 2s, 4s… up to 5 minutes. Jitter stops a batch of messages that failed
together from returning in a synchronised wave and knocking over the dependency
that was already struggling.
**Why `[d/2, d]` and not `[0, d]`:** jitter starting at zero would make the first
retry effectively immediate, which defeats the backoff.
**Cost:** retry timing is not exactly predictable, so tests inject the identity
function when they need exact numbers.

### Backoff doubles in a loop rather than `base << n`
A large attempt count cannot overflow the shift.
**Cost:** a few iterations instead of one instruction. Irrelevant.

### Jitter output is clamped after the fact
A caller-supplied `Jitter` function is not trusted to respect the cap.
**Cost:** none.

### Negative duration means "disabled"; zero means "use the default"
Zero cannot mean both "unset" and "off", and config is resolved through several
layers (queue default → broker default → per-queue override).
**Cost:** a slightly surprising convention, so `firstSignedDuration` exists to
make sure a negative survives resolution rather than being treated as unset.

---

## Concurrency

### The state machine is deliberately not safe for concurrent use
No goroutines, no locks, no network, no clock inside `internal/queue`.
**Why:** that package holds all the subtle correctness. It should be readable and
testable with zero concurrency in the picture.
**Cost:** it cannot be used directly from multiple goroutines — which is exactly
what the layer above is for.

### Actor pattern over a mutex: one goroutine owns each queue
Everyone else sends it work. `cmd.run(q)` is the only place in the program that
calls a queue method, so the queue is single-threaded even under full load.
**Why not a mutex:** nothing connects a lock to the data it guards except
programmer discipline; locks spread, and they deadlock. Here the guarantee is
structural — you cannot touch what you cannot reach.
**Cost:** every operation costs a channel round-trip, and one queue's throughput
is bounded by one goroutine. For a local-first broker that is the right trade.
Exactly one mutex remains, guarding one channel pointer.

### Commands are closures, not an enum of operations
The actor loop has three cases and doesn't know what ack or nack are. Adding an
operation never touches it.
**Cost:** slightly more indirection to read the first time.

### Each command carries its own reply channel, buffered with capacity 1
A reply can only reach the caller waiting for it, and a caller who has given up
can't block the actor forever.
**Cost:** one tiny allocation per operation.

### The readiness broadcast is close-and-replace, never a send
A send wakes exactly one waiter and is lost entirely when nobody is parked yet. A
close wakes every waiter at once.
**Cost:** a mutex around the pointer swap, and the need to never close twice.

### Subscribe to the wakeup *before* checking the queue
Otherwise a message arriving between the check and the wait is missed and the
consumer parks until its timeout for nothing.
**Cost:** none. It is purely an ordering discipline.

### `do` pre-checks `closed` in a non-blocking select
Go's `select` chooses *randomly* among ready cases, so without the pre-check a
shut-down broker would sometimes accept work.
**Cost:** three extra lines.

### Expiry collects IDs, sorts them, then acts
Go randomises map iteration order, so ordering must never come from ranging a
map — it would leak into user-visible delivery order and make tests flaky.
**Cost:** a sort per sweep over the expired set only.

### The sweep runs on the actor's own goroutine
Lease expiry, delayed promotion and dedupe pruning need no synchronisation at
all — just another thing the owner does between commands.
**Cost:** a long sweep delays commands. Sweeps are O(leased + delayed), not O(all
messages), for this reason.

---

## The HTTP layer

### HTTP + JSON, not a custom binary protocol
Kafka and Redis define their own wire protocols: fast and compact, but they must
then write and maintain a client library for every language. HTTP + JSON means
any language can use RelayMQ today with no SDK, and `curl` can drive the whole
thing.
**Cost:** more bytes and more latency per message. Pillar 1 wins.

### Separate wire types from internal types
Renaming a Go field must not change the JSON.
**Cost:** a little duplication in `server.go`.

### One error-mapping table, in `writeError`
Handlers return errors; one switch turns error identity into a status and a
stable machine-readable `code`.
**Cost:** none.

### An empty receive answers `204 No Content`
The request was fine; there was nothing to deliver. Not an error.
**Cost:** clients must treat 204 as normal, which the docs and the example both
show.

### `wait` is capped at 60 seconds, and there is no `WriteTimeout`
Long polling needs a long-lived request, but an unbounded one is killed by
proxies and gives the client no evidence the server is alive. A `WriteTimeout`
would cut off a long poll mid-wait.
**Cost:** a consumer must re-issue its poll at least every 60 seconds.

### Shutdown drains HTTP first, then stops the queues
The other order leaves in-flight requests talking to dead queues.
**Cost:** shutdown takes as long as the longest in-flight request, bounded at
10 seconds.

### `PUT /v1/queues/{name}` reconfigures, forward-only · *decided 2026-12-02*
A PUT on an existing queue applies the new config to decisions made from then on.
Already-leased messages keep their existing deadline; messages already in backoff
keep their scheduled time. Nothing is recomputed retroactively.
**Why this is safe:** the config lives inside the owning goroutine, so a
reconfigure is just another command in the same queue of commands. No lock, no
race — the actor pattern pays for itself again.
**Cost:** two messages in flight at the same moment can be governed by different
settings. That is the honest meaning of "forward-only" and it is documented on
the endpoint.
*Supersedes the earlier `PROPOSED` create-or-get behaviour.*

---

## Retention

### Acked messages are pruned after a retention window; dead messages are kept · *decided 2026-12-02*
`Config.Retention` (default 10 minutes) controls how long a settled *acked*
message stays queryable. Dead letters are never pruned automatically — they are
the thing an operator needs to inspect and requeue. Setting `Retention` negative
disables pruning entirely.
**Why:** without this, memory grows for the lifetime of the process. With it,
"what happened to message 7?" stops being answerable after the window.
**Cost:** history is lost at the window boundary. Raise `Retention` if you need
longer recall.
*Corrected 2026-12-04:* this entry used to say that once the log was on disk "the
log holds the history". It does not. The write-ahead log is compacted into a
snapshot of **live** state (see Durability below), so an acked message that
retention has pruned is gone from disk too after the next compaction. The log is
for recovery, not an archive. A long-lived history is a separate feature.

### Dead-letter listing is paginated and omits bodies by default · *decided 2026-12-02*
`GET /dead?limit=100&after=<id>` returns a page and a cursor. Bodies are included
only with `include_bodies=true`.
**Why:** the old behaviour returned every dead message with its full body in one
response. At 50,000 dead letters that is a ~100MB response built inside the
actor's goroutine — which means **every worker on that queue stalls** until the
copy finishes. One operator curling a debug endpoint could take the queue down.
**Cost:** clients must follow a cursor. `limit` is capped at 1000.

---

## Deduplication

### Publish dedupe over a time window, half-open
A second publish with the same `dedupe_key` inside the window returns the first
message's ID and enqueues nothing, so a retrying *producer* can't create two
jobs.
**Cost:** it is a window, not a permanent guarantee — the key is forgotten after
`dedupe_window_ms` (default 5 minutes) and a publish after that creates a new
message. Keys are pruned by the sweep.

### A deduplicated publish answers `200`, not `201`
Nothing was created.
**Cost:** none; the response also carries `"deduplicated": true`.

---

## Shape of the Go API

### A plain `Config` struct, not functional options
`queue.New(queue.Config{})` with every field zero is valid and produces working
defaults — Pillar 1 applied to the library itself.
**Cost:** adding a required option is a breaking change. Easy to swap later if
the option list grows.

### `internal/` packages
Nothing outside this module can import them: a compiler-enforced "not a public
API yet".
**Cost:** the Go packages can't be consumed by other projects until they're
deliberately promoted out of `internal/`.

### Stubs return zero values, never `panic("TODO")`
A panic aborts the whole test binary on the first test; zero values let every
test fail with a readable message.
**Cost:** none. (A process rule, kept here because it shaped how the first
milestone was built.)

---

## Durability

### Durable by default, at `./relaymq-data` · *decided with Manuchim 2026-12-04*
With no `--data-dir` / `RELAYMQ_DATA_DIR`, the broker persists to `relaymq-data`
beside wherever it was started. `--data-dir=memory` turns persistence off and
logs a warning at startup. An explicitly empty `--data-dir=` is refused rather
than guessed at.
**Why:** a broker that loses jobs on restart is not a broker, and the zero-config
path is the one most people take — so it has to be the safe one.
**Cost:** a first run quietly creates a folder. Two brokers started in the same
folder would share it, which is why the data dir is locked (below).

### Group commit: confirm only after fsync, batch the fsyncs · *decided with Manuchim 2026-12-04*
Each queue's actor runs one command, then every command already waiting in its
channel (up to 64), then fsyncs **once** and only then confirms them all. While
that fsync runs, the next batch piles up.
**Why:** `201 Created` must mean the message survives a power cut, so nothing is
confirmed before its fsync. But one fsync per operation would cap a queue at a
few hundred operations a second — on macOS `File.Sync` is `F_FULLFSYNC`, about
3ms here. Batching keeps the guarantee and recovers the throughput: in the test
suite, 1,000 concurrent publishes took 35 fsyncs.
**Cost:** a single sequential client pays one fsync of latency per operation
(~3–5ms on this machine). There is no "fast but lossy" knob — deliberately, until
someone needs one. Supersedes the 2026-10-26 journal rule to default to a 100ms
fsync interval.

### One log per queue, owned by its actor · *name cap confirmed by Manuchim 2026-12-04*
`relaymq-data/queues/<hex of the queue name>/` holds that queue's snapshot and wal.
**Why:** the actor already owns the queue, so it owns the log too. Appends,
fsyncs and compaction all happen on one goroutine with no lock, and compaction
cannot race an append because there is nobody else to append. Hex names keep
any queue name (`a/b`, `..`) inside the data dir, and keep `Jobs` and `jobs`
distinct on a case-insensitive filesystem.
**Cost:** N queues means N files and N fsync streams instead of one shared one.
Queue names are capped at 100 bytes so the hex directory name fits a 255-byte
path component; the cap applies in memory too, so nothing breaks when you turn
durability on.

### The log is the event stream; `Event` grew to carry what replay needs
`published` now carries `Body` and `DedupeKey`; `received` and `lease_extended`
carry `LeaseDeadline`. Config changes are logged as their own record.
**Why:** a second description of the queue would have to be kept in sync with
the first; the events already were the history. `LeaseDeadline` cannot be
derived as `At + LeaseTimeout`, because a reconfigure can change the timeout
between two events. `Body` is a `string`, not a `[]byte`, so `Event` stays
comparable.
**Cost:** every sink now sees every payload. Pruning (retention, dedupe expiry)
is not a transition, emits nothing and is not logged; replay re-derives it on
the next sweep. One visible consequence: an acked message pruned under a short
`Retention` that was later lengthened comes back after a restart until it ages
out again.

### Replay applies events as facts, not as operations
`Queue.Apply` sets a message to what the event says happened; it never calls
`Nack` or `Receive` again.
**Why:** re-running an operation would re-roll its jitter, re-read the clock and
re-read the config. Applying the recorded outcome makes replay deterministic.
Impossible transitions are refused with `ErrReplay` instead of being guessed
around.
**Cost:** the replay code is a second implementation of each transition, so it
can drift from the live one. A property test pins them together: 200 seeded
random histories, each rebuilt from its log and from a mid-run snapshot, must
equal the original exactly.

### A torn tail is truncated; damage anywhere else refuses to start
**Why:** a crash mid-append leaves a partial final record, and that record was
never confirmed (confirmation follows fsync), so dropping it loses nothing. It
is logged with its size. Damage *before* the last record hit data a client was
told was safe, so silently dropping it would lose confirmed work. The broker
exits with the file, the byte offset, and what to do, and leaves the files
untouched.
**Cost:** one ambiguous case. A corrupted length field near the end that claims
more bytes than the file has looks the same as a torn write, and is treated as
one. The CRC covers the length, which catches it whenever the claimed payload
fits.

### Compaction by generation files, on the actor
Snapshot K+1 is written to a temp file, fsynced and renamed into place (the
commit point), then wal K+1 is started and generation K deleted. It runs when the
wal passes 64 MiB and on every clean shutdown.
**Why:** a crash at any step leaves at least one complete generation and the
highest snapshot wins, so no sequence numbers are needed. Shutting down with a
compaction makes the next start read one file.
**Cost:** the queue pauses while its snapshot is written, the same trade as the
dead-letter listing.

### A failed fsync poisons the queue until restart → `503 storage_unavailable`
After a failed write or fsync, that queue refuses every operation, reads
included. Other queues carry on.
**Why:** after a failed fsync the kernel may already have dropped the dirty
pages and cleared the error, so a retry that "succeeds" proves nothing (the 2018
PostgreSQL "fsyncgate"). Memory now holds changes that may not be on disk, so
nothing it reports can be trusted. Restarting replays what really is on disk.
**Cost:** one bad disk write takes a queue out of service until someone restarts
the broker. The producer whose publish failed must assume it may or may not have
happened — at-least-once, as always.

### The data dir is locked with `flock`
**Why:** with a default path, starting two brokers in the same folder is easy,
and they would interleave appends and corrupt every log. The kernel releases a
`flock` when the process dies however it dies, so a crash never leaves a stale
lock to clean up by hand.
**Cost:** Unix only. On other platforms the lock is a no-op.

### Every time on the wire is UTC · *confirmed by Manuchim 2026-12-04*
**Why:** a time replayed from the log is UTC; one read from the live clock was in
the server's zone. Without this, `lease_deadline` changed format across a
restart.
**Cost:** API output changed from the server's offset (`+01:00`) to `Z`. Same
instants; any RFC 3339 parser reads both.

---

## Live events (SSE)

The four choices below were recommended before the build and confirmed by
Manuchim on 2026-12-04. How they were built is recorded beneath them.

### Every event names its queue · *confirmed 2026-12-04*
`Event` gains a `Queue` field.
**Why:** one stream carries every queue, and before this an event could not say
where it came from. A string field keeps `Event` comparable.
**Cost:** a few bytes per event in memory and on the wire. The write-ahead log
does not store it, because each queue has its own log.

### Bodies are left out of the stream unless asked for · *confirmed 2026-12-04*
`?include_bodies=true` puts each published message's body in its event.
**Why:** the same rule as the dead-letter listing. Watching what a broker does
rarely needs every payload, and a browser tab receiving all of them is the
expensive default.
**Cost:** a viewer that wants payloads must ask, and must reconnect to change
its mind.

### Every event carries a per-queue sequence number · *confirmed 2026-12-04*
`Event.Seq` counts 1, 2, 3… within each queue, survives restarts, and is never
reused. Resuming a stream from a cursor is **not** built yet; the number exists
now because adding it later would change the event format.
**Why:** it is what a resumable cursor needs. It also lets a client fetch a
queue's state, which reports the seq it was taken at, and then ignore events it
has already counted.
**Cost:** there is still no order *across* queues. Two events from different
queues cannot be put in the order they happened.

### A viewer that falls behind is disconnected · *confirmed 2026-12-04*
Each stream has a bounded buffer. When it is full, that stream is closed with a
comment saying why, and `EventSource` reconnects on its own.
**Why:** the alternative is waiting for the slowest browser tab, which would
slow every producer and consumer on the broker.
**Cost:** a slow viewer misses events while it reconnects. It can fetch the
current state again, which is why that state reports its seq.

How it was built (2026-12-04). These are implementation choices, made while
building, and are recorded so they can be questioned:

### Events are streamed only after their fsync
The actor numbers each event as the queue emits it, but hands it to the streams
only after the batch it belongs to has been fsynced. If the fsync fails, the
batch's events are thrown away unseen.
**Why:** a viewer must never see an event that a crash then erases. Worse, that
event's seq would be handed out again after the restart to a different event,
and seq would stop meaning anything.
**Cost:** a stream lags the operation by one fsync, about 3ms on macOS.

### Each event is a bare `data:` line, with no `event:` and no `id:`
**Why:** without an `event:` name, a browser's `onmessage` receives every event
and switches on the JSON `type`. With names, it would need one
`addEventListener` per type, and an event type with no listener is dropped
silently, which is a bad way to learn a new type was added. There is no `id:`
because `EventSource` would send it back as `Last-Event-ID` on reconnect, which
promises a resume the server does not do yet.
**Cost:** nothing yet. When resume is built, `id:` is the field it will use.

### The message is `message_id`, not `id`
**Why:** in an event, `id` could mean the event (whose number is `seq`) or the
message. `id` is also an SSE field name. Elsewhere in the API a message's id is
`id` because there the object *is* the message.
**Cost:** one name differs between the event and the delivery for the same
message.

### Heartbeat comments every 15 seconds, and a 10-second write deadline
An idle stream sends `: ping`. Every write must finish within 10 seconds.
**Why:** proxies close connections that stay quiet, and a write to a client
that vanished without closing its socket is how the server finds out. The
deadline stops a client that stopped reading from pinning a handler, and with
it the server's shutdown.
**Cost:** a few bytes every 15 seconds per viewer.

### Shutdown ends every stream at once
`http.Server.Shutdown` waits for active requests, and a stream never finishes
by itself. The binary registers `CloseStreams` with `RegisterOnShutdown`, and the
broker's own shutdown also ends every subscription. Either way the stream's last
line is a comment saying why.
**Why:** without it, every shutdown with a viewer open waited out its whole
grace period and then reported an error.
**Cost:** none.

### A stream may watch a queue that does not exist yet
`GET /v1/queues/{name}/events` validates the name but does not require the queue.
**Why:** queues are created by their first publish, so a viewer opened first
should see that publish. The REST endpoints answer 404 because they report
state, and an absent queue has none.
**Cost:** a typo in the name gives a quiet stream rather than an error.

---

## The UI

The first three entries were recommended at the start of milestone 6 and
confirmed by Manuchim on 2026-12-04. The rest are implementation choices, made
while building, and recorded so they can be questioned.

### Vite + React + TypeScript (strict), no Next.js · *confirmed 2026-12-04*
The UI is a static single-page app built by Vite. It is React 19, with
TypeScript in strict mode. Motion handles layout and shared-element
transitions, and particles are drawn by hand on a canvas.
**Why:** the page is one screen fed by one event stream. It needs no server
rendering and no server-side routing. Next.js would need either a Node server,
which breaks pillar 1, or a static export, which gives nothing Vite does not.
**Cost:** React itself is about 60 KB gzipped of the bundle, where a
hand-written DOM layer would be smaller but much slower to build well.

### The built bundle is committed and embedded · *confirmed 2026-12-04*
`web/` builds into `internal/ui/dist`. That directory is committed, and the
binary embeds it with `go:embed`.
**Why:** a plain `go build` must keep producing the whole product with no Node
installed. Pillar 1 applies to contributors too.
**Cost:** built files show up in diffs, and the committed copy can drift from
the source. `make ui-check` rebuilds into a temporary directory and fails if
the result differs from what is committed.

### The UI is served at `/`; the API stays at `/v1` · *confirmed 2026-12-04*
**Why:** opening `localhost:7070` should show the UI, with no path to remember.
**Cost:** the root path is no longer free for anything else. Unknown `/v1/…`
paths must still be answered by the API, never by the app; a test pins this.

### The UI reads the event stream with `fetch`, not `EventSource`
The client parses `text/event-stream` itself (`web/src/data/sse.ts`) and runs
its own reconnect loop.
**Why:** the broker explains why a stream ended in a comment line (`: dropped:
…`, `: the broker is shutting down`), and `EventSource` throws comments away.
Without them the UI cannot tell "you fell behind, resync at once" from "the
broker is restarting, wait". Owning the loop also gives the UI a countdown to
show and the same jittered backoff the broker uses for retries.
**Cost:** about 80 lines of parser and a test table, instead of a built-in.

### `/healthz` reports `started_at` · *PROPOSED*
`GET /healthz` returns `{"status":"ok","started_at":"<UTC>"}`. The value is
fixed for the life of the process.
**Why:** `seq` carries on across restarts, so a reconnecting client cannot tell
from it whether the broker restarted. The UI compares `started_at` across
connections and says "broker restarted" rather than "reconnected".
**Cost:** one field. It is additive, so existing clients are unaffected.

### One origin: a prefix check routes `/v1/` and `/healthz` to the API, everything else to the UI
**Why:** Go's patterns `GET /` and `/v1/` conflict in one `ServeMux`. Routing by
prefix in front of the API's mux leaves every API answer exactly as it was,
404s and 405s included, and makes it impossible for a mistyped API path to be
answered with the app's HTML. A test pins both.
**Cost:** an unknown `/v1/...` path still gets the mux's plain-text 404 rather
than the JSON error envelope. It always did.

### The app's HTML carries a strict Content-Security-Policy
`connect-src 'self'`, and everything else is `'self'` or `'none'`.
**Why:** "no network calls except to the broker" stops being a promise and
becomes something the browser enforces. A dependency that tried to reach a CDN
or send telemetry would be refused. A Go test fails if any source other than
`'self'`, `'none'` or `data:` appears in the policy.
**Cost:** no inline `<style>` or `<script>` anywhere in the app. React sets
styles through the DOM, which the policy allows.

### `web/` carries a `go.mod`
**Why:** some npm packages ship `.go` files (`flatted` does). Without a module
boundary, `go vet ./...` and `go test ./...` descend into `web/node_modules`
and run on third-party code.
**Cost:** one explanatory file that contains no Go.

### The UI's tests replay real recorded streams · *PROPOSED*
**Why:** a hand-written event sequence tests the reducer against our beliefs
about the broker, not against the broker. `tools/fixtures` starts the real
binary, drives it through the public API, and records the raw SSE bytes, the
snapshots taken along the way, and how each stream ended, into
`web/fixtures/*.json`. Six scenarios: the curl walkthrough, a tab opened
mid-run, a graceful restart, a `kill -9` restart, an in-memory restart, and a
real `dropped` ending (forced with a 2 KB socket receive buffer under load).
**Cost:** about 1.2 MB of JSON in the repo, and the fixtures must be
re-recorded (`make fixtures`) after any change to the event format.

### `tools/loadgen` measures the UI's budgets · *PROPOSED*
**Why:** "60fps at 2,000 events/s" means nothing unless anyone can produce
2,000 events/s again. `tools/loadgen` is a stdlib-only producer and consumer
fleet that uses only the public HTTP API, with nack and abandon rates so the
load includes retries and expired leases. `make load ARGS="-for 60s"`.
**Cost:** a second small binary in the module, never shipped in `relaymq`.

### The flow view draws motion on one canvas, outside React · *PROPOSED*
**Why:** at 2,000 events/s, a DOM element or a React render per token would
cost layout and reconciliation for every event. The nodes and edges are HTML
and SVG, re-rendered only when the layout changes, so text, links and focus
stay real. Everything that moves (tokens, lease and backoff rings, streams) is
painted on one canvas by `web/src/ui/topology/engine.ts`, which takes events
straight from the store's flush listener and runs a frame loop only while
something is moving. The choreography, layout, sampler and particle field are
pure modules with their own tests.
**Cost:** what the canvas draws is invisible to the accessibility tree, so
every fact it shows also exists as text (counts, rates, the lane labels).

### Views are notified at most every 100 ms; the canvas every frame · *PROPOSED*
**Why:** measured. Re-rendering every count on every flush under 2,500
events/s held the page at 51.7 fps. With view notifications throttled to
`VIEW_NOTIFY_MS` (and the sparkline slide moved to an HTML element), it ran
at 59.1 fps with p95 16.8 ms. The reducer still runs every frame, the first
change after a quiet spell still renders on the next frame, and the last
notification always carries the latest state. INTERFACE D-019 records the
visible side.
**Cost:** under load, numbers lag the canvas by up to 100 ms.

### Failure simulation runs in the browser, through the public API · *PROPOSED*
The Simulate panel runs producers and consumers in the page, against a queue
called `sandbox`, using the same HTTP API as any client
(`web/src/sim`). This replaces INTERFACE D-009, which put a playground inside
the broker.
**Why:** the broker stays free of demo code, so the binary is the product and
nothing else (pillar 1). And the demo cannot lie. A crashed consumer really
abandons a lease, and the redelivery on screen is the broker's real recovery,
read back from the same event stream as everything else. Simulations touch
only `sandbox`, so they can never ack real work. The simulator creates that
queue with a 5s lease and 1–8s backoff so failures play out in seconds, and
leaves an existing `sandbox` as it is.
**Cost:** a simulation lives only as long as its tab. Closing the tab stops it.
Its leases are given back with `fetch` `keepalive` nacks on `pagehide`, and
the next visit explains what was left in `sandbox`. Pausing a queue and
restarting the broker, both in the original D-008, are not offered: neither has
an endpoint, and adding them for a demo would grow the API.

### The simulator holds at most three requests and never long-polls · *PROPOSED*
**Why:** over HTTP/1.1 a browser opens at most six connections to one host,
and the event stream holds one for good. Simulated consumers that long-polled
would each pin a connection for up to 20 seconds, and the UI's own fetches
would queue behind them. So every simulator request goes through one pool of
three (acks, nacks and extends first, then publishes, then receives), and
idle consumers ask with `wait=0` every 250–500ms, jittered.
**Cost:** an idle simulated consumer picks up new work up to half a second
late, and the simulator makes more requests than long-polling would. At most
about 30 a second when idle, all on localhost.

### Every UI dependency, with its reason and measured size · *PROPOSED*
Go stays standard library only. The UI has five runtime dependencies and
eleven development ones, with no UI kit, no CSS-in-JS, no state library and no
virtualisation library.

The sizes were measured on 2026-12-07 from a source-mapped production build.
Each package's share of a chunk's raw bytes is applied to that chunk's gzip
size. The whole initial JS is 124.2 KB gzipped, against a 150 KB budget.

| Runtime | Version | Ships | Why |
|---|---|---|---|
| `react-dom` | 19.3.1 | ~64 KB gz, initial | Rendering. The cost recorded under "Vite + React" above. |
| `react` | 19.3.1 | ~2.5 KB gz (+1 KB `scheduler`) | As above. |
| `motion` | 14.14.0 | ~13 KB gz initial (`m`, `AnimatePresence`, `LazyMotion`); ~33 KB gz lazy (`domMax`, loaded after first paint) | Springs, exit animations and layout (FLIP) transitions, with `reducedMotion="user"` honoured in one place. Writing FLIP and exit-before-unmount by hand is the code this replaces. |
| `@fontsource-variable/geist` | 5.3.0 | 28.7 KB woff2 for Latin, plus other scripts only if a page uses them (`unicode-range`) | The confirmed UI face (D-011), bundled so the app makes no font request beyond the broker. |
| `@fontsource-variable/geist-mono` | 5.3.0 | 22.6 KB woff2 for Latin, as above | The confirmed mono face, for ids, counts and code. |

| Development (none of it ships) | On disk | Why |
|---|---|---|
| `vite`, `@vitejs/plugin-react` | 2.7 MB | Build and dev server with a streaming proxy to the broker. |
| `typescript` | 24 MB | Strict types (`noUncheckedIndexedAccess`). |
| `eslint`, `typescript-eslint`, `eslint-plugin-react-hooks` | 7.7 MB | Lint, including `exhaustive-deps` on `useStore`, which caught a stale-selector bug class (LEARNINGS 2026-12-04). |
| `vitest` | 3.0 MB | Unit tests, with the same transform as the build. |
| `@testing-library/react`, `jsdom` | 12.4 MB | The few hook tests that need a DOM. |
| `@playwright/test` | 60 KB (+ a Chromium download) | End-to-end and performance tests against the real binary. |
| `@axe-core/playwright` | 64 KB | The accessibility audit (`e2e/a11y.spec.ts`). |

**Cost:** `web/node_modules` is 198 MB. It is needed only to change the UI,
never to build or run RelayMQ, because the built bundle is committed.

---

### Queues can be deleted: `DELETE /v1/queues/{name}` · *PROPOSED*
Added 2026-12-12. Manuchim started a simulation from an empty broker and could
not get back to "No queues yet". The `sandbox` queue had been saved to the data
dir, and nothing could remove it, not even a restart.
**What it does:** removes the queue and every message in it, then emits a
`queue_deleted` event numbered one past the queue's last event. A consumer
holding a lease gets `404` when it settles, and one long-polling the queue gets
`404` at once. A publish that races the delete is retried into a fresh queue,
because a publish never says "not found". A later queue with the same name
starts again at `seq` 1. `seq` is therefore unique per queue *lifetime*, and
`queue_deleted` marks where a lifetime ends.
**Durability:** the queue's directory is renamed to `<hex>.deleted` and the
rename is fsynced before the delete is confirmed. Only then are the files
removed. Open never loads a `.deleted` directory, and removes any it finds. A
crash at any point leaves the queue either whole or gone. A half-removed log
would read as corrupt and stop the next start.
**Why not hide the sandbox in the UI instead:** that would show a broker
different from the real one (pillar 3). Deleting a queue is also a basic
operation that every broker offers. It adds one route, and the rest of the API
is unchanged.
**Cost:** the delete holds the broker's queue-map lock while the queue's
goroutine stops, which the broker otherwise avoids. The wait is bounded: the
batch in progress, then closing the log with no compaction. Deleting a queue is
as rare as creating one, which also does disk work under that lock. The UI
offers deletion only for `sandbox`, after a simulation has stopped. Deleting
real queues from the UI would need a confirmation step, and is left for when
someone asks for it.

## The npm package

### `npm install relaymq` carries the broker, through one package per platform · *PROPOSED*
Six packages, `@relaymq/{darwin,linux,win32}-{arm64,x64}`. Each holds one
static Go binary (`CGO_ENABLED=0`, `-trimpath -s -w`, the version stamped
with `-X main.version`) and declares `os` and `cpu`. The main package lists all
six as `optionalDependencies`, so npm installs only the one that matches the
machine and skips the rest. This is how esbuild, swc and turbo ship native
code.

**Rejected:**
- A `postinstall` that downloads the binary. It breaks offline and
  `--ignore-scripts` installs, and it is a network call at install time that
  this project would have to host.
- One package holding every binary. That is about 45 MB for every install.

**Cost:**
- Six packages to publish in step, platform packages first.
- `bin/relaymq.js` is a Node launcher around the binary, not the binary itself,
  because npm's `bin` must be inside the main package.
- An unpublished optional dependency is skipped silently, which is why
  `make npm-smoke` installs the tarballs and checks that the broker really runs.
- The `optionalDependencies` are added by `build.mjs` to the published copy
  only. They are not in `npm/relaymq/package.json`, because npm cannot lock a
  package that is not on the registry yet, and `npm ci` then refuses the
  lockfile. (Added 2026-12-12: the m7 commit had them there, and `make gate`
  failed on a fresh clone.)

### The launcher ignores SIGINT · *PROPOSED*
On Ctrl-C the terminal sends SIGINT to the whole process group, which includes
the broker. If the launcher forwarded it as well, the broker would see two, and
its second SIGINT means "force quit". So the launcher ignores SIGINT, forwards
SIGTERM and SIGHUP, and exits with the broker's code.

### ESM only, Node 20.19 or newer · *PROPOSED*
Node 20.19 and 22.12 can `require()` an ES module, so CommonJS callers are
served without a second build. `make npm-smoke` checks `require("relaymq")`.
`typesVersions` covers TypeScript's old `node10` resolution for
`relaymq/broker`. Node 18 is out of support.

### The client is `fetch` and nothing else · *PROPOSED*
There are no runtime dependencies and no Node-only APIs in `relaymq`.
`relaymq/broker` is the one entry that spawns processes. So the client runs
anywhere `fetch` does, and a custom `fetch` can be passed in.

### `consume()` semantics · *PROPOSED*
- Concurrency defaults to 1.
- The lease is extended at half the remaining time, from the broker's
  `lease_deadline`, never sooner than 100 ms apart.
- Return acks and throw nacks.
- A 404 or 409 on extend or settle means the lease is gone. The handler's
  `job.signal` aborts with `LeaseLostError`, and nothing is settled.
- A missing queue is waited for, every second.
- Connection errors back off from 500 ms to 10 s with jitter.
- `stop()` waits for the jobs that are running.

**Assumes** the client's clock is within a few seconds of the broker's, since
the deadline is an absolute time. This holds on one machine, which is the
product.

### The listening log line carries the real URL · *PROPOSED*
`msg="relaymq listening" … url=http://127.0.0.1:54321`. With `--addr :0` the
port is only known after the bind, and `startBroker()` reads it from this line.
It is additive: the `addr` field is unchanged.

### The npm package's dependencies · *PROPOSED*
There are no runtime dependencies. The development dependencies are below; none
of them ship.

| Development | Version | On disk | Why |
|---|---|---|---|
| `typescript` | 6.0.3 | 24 MB | Builds `dist/` and its `.d.ts` files, with strict types. |
| `vitest` | 5.1.2 | 3.3 MB | Tests, which build and run the real Go binary. |
| `@types/node` | 26.6.12 | 2.7 MB | Types for `relaymq/broker` and the launcher. |

`npm/relaymq/node_modules` is 64 MB, and it is needed only to work on the
package.

### `"private": true` until the first publish · *PROPOSED* (done 2026-12-12: see the next two entries)
Every package is marked private, so a stray `npm publish` fails. The marks come
off once three things exist:
- an npm account or organisation for the `@relaymq` scope;
- a licence (the repository has no LICENSE file yet);
- a release workflow.

`relaymq` and `@relaymq/client` were both unclaimed on the registry when
checked during m7 (2026-12).

### MIT licence · *CONFIRMED by Manuchim, 2026-12-12*
`LICENSE` at the repository root, and `"license": "MIT"` on all seven npm
packages. `build.mjs` copies the file into each tarball. MIT is the usual
licence for developer tools (esbuild, Vite and BullMQ use it). Until a licence
existed, nobody could legally use the code.

With the licence and an `@relaymq` organisation on npm in place, the
`"private": true` marks are gone.

### Releases: the first by hand, then from a version tag · *PROPOSED*
- `npm/scripts/publish.mjs` publishes the six platform packages first, then
  `relaymq`. In the other order, an install in between would get a relaymq
  with no broker, because npm skips a missing optional dependency silently.
  - It refuses a host-only build, a build of another commit or version, and a
    dirty working tree. A version can never be published twice.
  - Versions already on the registry are skipped, so it can be rerun after a
    failure.
  - Prerelease versions go to the `next` dist-tag, so `npm install relaymq`
    never gets one.
- `npm/scripts/version.mjs` sets the shared version: seven numbers in
  `package.json`, and the same in `package-lock.json`. It edits the lockfile
  directly, because `npm install` would try to fetch the unpublished platform
  packages.
- **0.1.0 is published by hand**, by Manuchim with his 2FA. npm's trusted
  publishing is configured on each package's settings page, so the package has
  to exist first.
- **After that, `.github/workflows/release.yml` publishes on a `v*` tag.**
  - It checks the tag against the version, runs the Go and npm gates, builds
    all six platforms, and runs the install smoke test on Linux.
  - It publishes through trusted publishing: no npm token is stored anywhere,
    and npm attaches provenance itself.
  - The UI gate is not run there. The UI bundle is committed, so it was gated
    before the tag.
- Once trusted publishing works, each package's publishing access can be set
  to "Require two-factor authentication and disallow tokens".
- **Superseded in part, 2026-12-12: CI stages, and Manuchim approves.**
  - The trusted publishers allow `npm stage publish` only, as npm's settings
    page and docs recommend. Manuchim set the first one up that way.
  - So the workflow runs `publish.mjs --stage`. That uploads all seven, and
    none is public.
  - `npm/scripts/approve.mjs <version>` approves them with his 2FA:
    platforms first, then relaymq once each platform can be downloaded.
  - A pushed tag, or a stolen GitHub token, can never put a version in front
    of users without a human's 2FA.
  - The cost is a few minutes per release. npm offers to skip 2FA for five
    minutes, which covers all seven approvals.
- `publish.mjs` publishes relaymq only once every platform tarball can be
  downloaded, and then waits for relaymq's own. The registry lists a new
  version at once, but serves its tarball minutes later. (Added 2026-12-12,
  after 0.1.0: see LEARNINGS.)

## The Docker image

### One static binary on `scratch` · *PROPOSED*
- `Dockerfile`: a Go build stage, then `FROM scratch` with `/relaymq` and an
  empty `/data`. About 8 MB.
  - The build stage runs on the builder's platform and cross-compiles
    (`CGO_ENABLED=0`), so arm64 needs no emulation.
  - `.dockerignore` is an allow-list: `go.mod`, `cmd/` and `internal/`. The UI
    bundle is committed in `internal/ui/dist`.
- It runs as user 65532. `ENV RELAYMQ_ADDR=:7070 RELAYMQ_DATA_DIR=/data`,
  `VOLUME /data`. The broker is PID 1, and `docker stop`'s SIGTERM is its
  graceful shutdown.
- **Rejected: a distroless or Alpine base.** The broker needs no libc, CA
  bundle, timezone data or shell. Scratch has nothing to patch.
- **Cost:** no shell, so no `docker exec … sh` for debugging. A bind-mounted
  host directory must be writable by 65532.

### `relaymq healthcheck` · *PROPOSED*
A subcommand that asks `/healthz` at `--addr` or `RELAYMQ_ADDR` (loopback
when no host is given) and exits 0 or 1. It is the image's `HEALTHCHECK`,
because scratch has no curl. It means Compose's `service_healthy` works with
no setup. Stdlib only. It skips any proxy from the environment, because the
broker is local.

### Published to ghcr.io from the release tag · *PROPOSED*
- `release.yml`'s `docker` job runs after the npm job succeeds:
  - it runs `tools/docker/smoke.sh` on the amd64 image;
  - it builds linux/amd64 and linux/arm64;
  - it pushes `ghcr.io/mxnuchim/relaymq:<version>`, `:<major.minor>` and
    `:latest`, with provenance and an SBOM. Prereleases get only their own tag.
- It uses the workflow's own `GITHUB_TOKEN` (`packages: write`): no secret to
  store.
- **Unlike npm, there is no staging.** The image is public as soon as it is
  pushed, if the package is public. The tests and the smoke test run first.
- **The first push creates the package** on GitHub. Its visibility may need
  setting to public once, in the package's settings.
- **Not Docker Hub (yet):** that would need an account, a token stored as a
  secret, and the `relaymq` name there.
- `ci.yml` runs the same smoke test, and an arm64 cross-build, on every push.

## Proposed, not yet built

### The SDK surface · *PROPOSED* (built: see "The npm package")
```ts
await relaymq.publish("emails", { to: "ada@example.com" });

relaymq.consume("emails", async (job) => {
  await sendEmail(job.body);        // lease auto-extended while this runs
});                                  // ack on return, nack on throw
```
A tiny surface over the existing HTTP API: publish, consume, and automatic lease
extension while a handler runs (which is what the `extend` endpoint exists for).
Ack on return, nack on throw, so the common path has no ceremony at all — the
zustand-vs-redux north star from `CLAUDE.md`.
**Open:** whether `consume` manages its own concurrency or hands that to the
caller. See [ROADMAP.md](ROADMAP.md).
