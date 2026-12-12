# Architecture — what the code is, and where

Read [CONCEPTS.md](CONCEPTS.md) first if the words *lease*, *actor*, *channel* or
*long polling* are not yet solid. This document assumes them and shows the code.

---

## The shape of it

Four layers, each knowing only the one below it. Beside layer 2 sits
`internal/wal`, the write-ahead log. Only the broker uses it, and it knows
nothing about concurrency either. The web UI ([below](#the-ui--internalui-and-web))
is a client of layer 3, served by the binary but outside the layers.

![cmd/relaymq over internal/httpapi over internal/broker over internal/queue](diagrams/layers.svg)

Why layered this way: the bottom layer has **no goroutines, no locks, no network
and no clock** (the clock is handed to it). That makes it completely
deterministic — call the methods in order, get the same answer every time. All
the genuinely hard reasoning lives there, where it is trivial to test.
Concurrency is a separate, thin layer on top that contains no queue logic at all.

## The file map

```
cmd/relaymq/main.go          CLI entry, flags, recovery, graceful shutdown 244

internal/queue/              ← layer 1: pure state machine
  state.go      the five states + String()                              46
  id.go         MessageID (a uint64, counts from 1)                     33
  clock.go      Clock interface, so tests control time                  31
  errors.go     the error values callers can get back                   54
  event.go      the event model and the transition contract            201
  queue.go      the state machine itself                              1011
  replay.go     Apply, Snapshot, Restore: rebuilding after a restart   366
  queue_test.go              state-machine tests                      1105
  reliability_test.go        backoff, delay, dedupe, DLQ tests         993
  replay_test.go             replay property test, refusals            350

internal/wal/                ← beside layer 2: the write-ahead log
  wal.go        framing, torn-tail recovery, compaction, poisoning     750
  wal_test.go                round trip, every tail case, crash steps  456

internal/broker/             ← layer 2: concurrency (and durability wiring)
  actor.go      one goroutine owning one queue, group commit, seq      442
  broker.go     named queues, Open/recovery, long polling              928
  hub.go        fan-out of committed events to live subscribers        116
  lock_unix.go  flock on the data dir                                   39
  broker_test.go             concurrency and stress tests             1066
  durable_test.go            restart, crash images, fsync failure      619
  hub_test.go                seq, filtering, dropping, durability      284

internal/httpapi/            ← layer 3: the wire
  server.go     routes, JSON shapes, error mapping                     648
  stream.go     the SSE endpoints                                      219
  server_test.go             endpoint and error-mapping tests         1372
  stream_test.go             stream format, endings, heartbeats        397

internal/ui/                 ← serves the web UI, embedded
  ui.go         index.html with the CSP, hashed assets, cache headers   97
  dist/         the built app (committed; `make ui-check` keeps it honest)

web/                         ← the UI's source (Node only to change it)
  src/data/     pure data layer: stream parser, client, reducer, store
  src/sim/      the failure simulator: pool, engine, record, session
  src/ui/       React views, the flow canvas, primitives, the router
  src/tokens/   design tokens, the one source for colours, type, motion
  e2e/          Playwright, each test against the real binary
  fixtures/     streams recorded from the real broker, for the tests

npm/relaymq/                 ← the npm package: client, startBroker(), launcher
  src/client.ts   RelayMQ: publish, receive, queues, dead letters        244
  src/consume.ts  the worker loop: leases extended, ack/nack, stop()     241
  src/broker.ts   startBroker(), and finding the platform's binary       141
  src/errors.ts, http.ts, types.ts   the error classes, fetch, the shapes
  bin/relaymq.js  `npx relaymq`: runs the binary, passes signals on       39
  test/           32 tests, against a freshly built Go binary
npm/scripts/                 build.mjs (cross-compile and pack), smoke.mjs,
                             publish.mjs (platforms first, then relaymq; --stage for CI),
                             approve.mjs (makes a staged release public, with 2FA),
                             version.mjs, registry.mjs (the platform list, registry checks)
.github/workflows/release.yml  on a v* tag: gates, build, smoke, stage on npm; then the Docker image to ghcr.io
.github/workflows/ci.yml       on every push: gates, npm smoke, Docker smoke, arm64 cross-build
Dockerfile, .dockerignore    the image: the binary on scratch (cmd/relaymq/healthcheck.go is its HEALTHCHECK)
tools/docker/smoke.sh        builds the image and runs it as a user would
examples/node/               a worker, a producer and a demo, in TypeScript

tools/loadgen/               a load fleet for the UI's performance budgets
tools/fixtures/              records the fixtures in web/fixtures

docs/                        this documentation
examples/curl.sh             the whole flow against a live broker
journal/                     the project's memory across sessions
```

`internal/` is a Go rule, not a convention: nothing outside this module can
import those packages. It is a compiler-enforced "not a public API yet", which is
where a design still settling belongs.

---

## Layer 1 — `internal/queue`, the state machine

### The data

```go
type message struct {
	id       MessageID
	body     []byte
	state    State
	attempts int

	// consumerID and leaseUntil are only meaningful while state is
	// StateLeased. Clear consumerID when leaving StateLeased so a Ready
	// message can never hold a stale consumer ID.
	consumerID string
	leaseUntil time.Time

	availableAt time.Time  // when a Delayed message becomes Ready
	cause       Cause      // how it reached a terminal state
	settledAt   time.Time
	dedupeKey   string
}
```

```go
type Queue struct {
	cfg    Config
	nextID MessageID

	// The map answers "give me message 7"; the ordered slices below answer
	// "which message is next". Go randomises map iteration order, so ordering
	// must never come from ranging over this map.
	messages map[MessageID]*message

	ready   []MessageID  // the FIFO queue itself, oldest first
	delayed []MessageID  // waiting on a timer
	dedupe  map[string]dedupeEntry
}
```

Two data structures, two jobs. The **map** is for lookup by ID (`Ack(7, ...)`
needs to find message 7 instantly). The **slice** is for order (which one goes
next). You need both, and keeping them in sync is what the invariants protect:

> `ready` contains exactly the IDs of messages in `StateReady`, each exactly
> once, in the order they should be delivered. Only `Receive` removes from it;
> `Publish`, `endLease`, `PromoteDelayed` and `RequeueDead` append to it.

That comment is load-bearing. If a message ends up in `ready` twice it gets
delivered to two workers at once; if it ends up in neither it is lost. Every test
in `queue_test.go` ultimately checks that invariant from a different angle.

### The public surface

```go
func New(cfg Config) *Queue
func (q *Queue) Publish(body []byte) MessageID
func (q *Queue) PublishWith(body []byte, opts PublishOptions) (MessageID, bool)
func (q *Queue) Receive(consumerID string) (Delivery, bool)
func (q *Queue) Ack(id MessageID, consumerID string) error
func (q *Queue) Nack(id MessageID, consumerID string) error
func (q *Queue) Extend(id MessageID, consumerID string) (time.Time, error)
func (q *Queue) ExpireLeases() int
func (q *Queue) PromoteDelayed() int
func (q *Queue) Sweep() SweepResult
func (q *Queue) Stats() Stats
func (q *Queue) DeadMessages(opts DeadQuery) DeadPage
func (q *Queue) RequeueDead(id MessageID) error
func (q *Queue) Reconfigure(cfg Config) Config
```

### `Receive`, in full

```go
func (q *Queue) Receive(consumerID string) (Delivery, bool) {
	if len(q.ready) == 0 {
		return Delivery{}, false
	}

	id := q.ready[0]
	q.ready = q.ready[1:]        // pop the front — FIFO

	m := q.messages[id]
	now := q.cfg.Clock.Now()

	m.state = StateLeased
	m.attempts++                  // an attempt IS a delivery
	m.consumerID = consumerID
	m.leaseUntil = now.Add(q.cfg.LeaseTimeout)

	q.cfg.Events.Emit(Event{
		Type: EventReceived, MessageID: id,
		ConsumerID: consumerID, Attempt: m.attempts, At: now,
	})

	return Delivery{
		ID: id, Body: cloneBody(m.body),
		Attempt: m.attempts, LeaseDeadline: m.leaseUntil,
	}, true
}
```

Three things worth noticing:

1. **`q.cfg.Clock.Now()`, never `time.Now()`.** The clock is an interface the
   queue is handed. Tests inject a fake they can fast-forward, so a test for
   "what happens when a 30-second lease expires" runs instantly instead of
   sleeping.
2. **`cloneBody`** — Go slices are references into shared memory. Handing out
   `m.body` directly would let a consumer modify the broker's copy of the
   message. Two copies (one in, one out) buys immunity.
3. **It emits exactly one event.**

### The ownership check

All of `Ack`, `Nack` and `Extend` need the identical rule — *you may only act on
a message you personally currently hold* — so it lives in one helper:

```go
func (q *Queue) Ack(id MessageID, consumerID string) error {
	m, err := q.leaseHeldBy("ack", id, consumerID)
	if err != nil {
		return err
	}
	// ... mark acked, emit EventAcked
}
```

It can fail three ways, and each gets a distinct **sentinel error** — a pre-made
error value in a package variable, like the standard library's `io.EOF`:

```go
var (
	ErrNotFound      = errors.New("relaymq: message not found")
	ErrNotLeased     = errors.New("relaymq: message is not leased")
	ErrWrongConsumer = errors.New("relaymq: message is leased by a different consumer")
	ErrNotDead       = errors.New("relaymq: message is not dead")
)
```

Callers check with `errors.Is(err, ErrWrongConsumer)` rather than matching on the
message text, which would break the moment anyone reworded it. Methods wrap them
with `%w` to add context while staying comparable: `fmt.Errorf("ack %d: %w", id,
ErrNotLeased)` prints `ack 7: relaymq: message is not leased` and `errors.Is`
still returns true. The TypeScript analogue is `class NotLeasedError extends
Error` + `instanceof`, with `%w` playing the role of `new Error(msg, { cause })`.

`ErrWrongConsumer` is the one that matters most —
[CONCEPTS §5](CONCEPTS.md#5-why-a-late-ack-must-be-refused) explains why.

### Where failure is handled

One function handles every way a lease can end — a nack, or an expiry — so the
two paths cannot drift apart:

```go
func (q *Queue) endLease(m *message, holder string, cause Cause, now time.Time) {
	m.consumerID = ""
	m.leaseUntil = time.Time{}

	// attempts was incremented by Receive, so "attempts >= MaxAttempts" means
	// this delivery was the last one the message was entitled to.
	if m.attempts >= q.cfg.MaxAttempts {
		m.state = StateDead
		m.cause = cause
		// ... emit EventDeadLettered
		return
	}

	// A failed delivery waits out a backoff before the next attempt, so a
	// dependency that is down gets time to recover instead of being hammered.
	if backoff := q.backoffFor(m.attempts); backoff > 0 {
		m.state = StateDelayed
		m.availableAt = now.Add(backoff)
		q.delayed = append(q.delayed, m.id)
		event.AvailableAt = m.availableAt
	} else {
		m.state = StateReady
		q.ready = append(q.ready, m.id)   // the BACK of the queue
	}
	q.cfg.Events.Emit(event)
}
```

And the backoff itself:

```go
func (q *Queue) backoffFor(attempts int) time.Duration {
	if q.cfg.BackoffBase < 0 {
		return 0
	}

	// Doubling in a loop that stops at the cap, rather than base << n, so a
	// large attempt count cannot overflow the shift.
	d := q.cfg.BackoffBase
	for i := 1; i < attempts && d < q.cfg.BackoffMax; i++ {
		d *= 2
	}
	if d > q.cfg.BackoffMax {
		d = q.cfg.BackoffMax
	}

	// Clamp after jitter too: a caller-supplied Jitter is not trusted to
	// respect the cap.
	if jittered := q.cfg.Jitter(d); jittered < d {
		d = jittered
	}
	// ...
}
```

### The event model

```go
type Event struct {
	Type        EventType   // published, received, acked, nacked,
	                        // lease_expired, dead_lettered, promoted,
	                        // lease_extended, requeued
	MessageID   MessageID
	ConsumerID  string
	Attempt     int
	Cause       Cause       // nack | lease_expired | manual
	AvailableAt time.Time   // set only when the message went Delayed
	At          time.Time
}

type EventSink interface { Emit(Event) }
```

`event.go` carries the full transition→event contract as a comment, and the rule
is strict: **exactly one event per successful transition, never two.** A failed
operation changes no state, so it is not a transition and emits nothing. A
deduplicated publish likewise emits nothing.

The default sink throws events away (`noopSink`) so queue code can always call
`q.cfg.Events.Emit(...)` without a nil check — calling a method on a nil
interface value panics in Go, so "no sink" is a sink that does nothing, not
`nil`.

---

## Layer 2 — `internal/broker`, concurrency

### The actor

```go
type command struct {
	// run is executed on the actor goroutine, where exclusive access to the
	// queue is guaranteed.
	run  func(*queue.Queue)
	done chan struct{} // closed once run has returned AND it is durable
	err  error         // set before done closes if it could not be made durable
}

type actor struct {
	name     string
	config   QueueConfig
	commands chan *command   // buffered 64; pointers, so err reaches the caller

	log    *wal.Log // nil for an in-memory broker; owned by the goroutine
	broken error    // first storage failure; then every command is refused

	closed chan struct{}

	// readyMu guards only the ready channel pointer below — never queue state,
	// which belongs to the goroutine alone.
	readyMu sync.Mutex

	// ready is the long-poll wakeup. It is never sent on: it is closed and
	// replaced, so every parked consumer wakes from one signal.
	ready chan struct{}
}
```

The whole engine. It is a **group commit**: take one command, then everything
already waiting behind it, run them all, fsync once, then confirm them all.

```go
for {
	select {
	case <-ctx.Done():
		return // deferred: compact and close the log

	case cmd := <-a.commands:
		batch = append(batch[:0], cmd)
	drain:
		for len(batch) < maxBatch { // take whatever is already waiting
			select {
			case next := <-a.commands:
				batch = append(batch, next)
			default:
				break drain
			}
		}
		for i := range batch {
			if a.broken == nil {
				batch[i].run(q)
			}
		}
		err := a.commit(q) // one fsync for the whole batch; maybe compact
		for i := range batch {
			batch[i].err = err
			close(batch[i].done) // the confirmation
		}

	case <-ticker.C:
		// One pass does all the time-driven work: promote delayed
		// messages, reclaim expired leases, forget stale dedupe keys.
		q.Sweep()
		_ = a.commit(q)
	}
}
```

While one fsync is in flight, new commands pile up in the buffered channel and
become the next batch, so a lone caller waits one fsync and a crowd shares a
few. With no log (`--data-dir=memory`) `commit` returns immediately and this is
the old loop.

Callers go through one door, `do`, which also handles a dead actor and a
cancelled caller:

```go
func (a *actor) do(ctx context.Context, fn func(*queue.Queue)) error {
	cmd := command{run: fn, done: make(chan struct{})}

	// Offer the command. A closed actor must lose this race deterministically,
	// so `closed` is checked first: without that, select would pick randomly
	// between a buffered send and a closed channel and a shut-down broker
	// would sometimes accept work.
	select {
	case <-a.closed:
		return ErrShutdown
	default:
	}
	// ... send, then wait on cmd.done / a.closed / ctx.Done()
}
```

So a broker operation is a one-liner:

```go
b.onQueue(ctx, name, func(q *queue.Queue) error {
	return q.Ack(id, consumerID)
})
```

### Readiness, derived from events

Nothing tells the broker "a message became available". It reads that off the
event stream:

```go
func (s readinessSink) Emit(e queue.Event) {
	s.inner.Emit(e)

	switch e.Type {
	case queue.EventPublished, queue.EventNacked, queue.EventLeaseExpired:
		// These leave the message either Ready or Delayed. Only signal when
		// it is actually receivable now: AvailableAt is set when and only
		// when the transition left it waiting on a timer.
		if e.AvailableAt.IsZero() {
			s.signal()
		}
	case queue.EventPromoted, queue.EventRequeued:
		// A delay elapsed, or an operator revived a dead message.
		s.signal()
	}
}
```

The queue has no idea long polling exists. It just reports what it did, and this
layer derives "someone should wake up" from that. That is the payoff for the
one-event-per-transition rule.

### Long polling

```go
for {
	ready := a.readyChan()      // subscribe BEFORE checking

	// try to take a message; return it if we got one

	select {
	case <-ready:
		// Something became available. Loop and try to claim it — another
		// consumer may get there first, which is why this is a loop and
		// not a single retry.
	case <-deadline.C:
		return queue.Delivery{}, false, nil
	case <-a.closed:
		return queue.Delivery{}, false, ErrShutdown
	case <-ctx.Done():
		return queue.Delivery{}, false, ctx.Err()
	}
}
```

### The broker

A map of name → actor, plus resolution of per-queue config over the defaults.
`CreateQueue` creates or reconfigures; `Publish` auto-creates on first use.
`Shutdown` cancels the derived context, releases parked consumers and waits for
every goroutine to exit.

`New` is in-memory only. `Open` is the durable constructor: it locks the data
dir, then rebuilds **every** queue it finds before returning, so a damaged log
fails startup instead of a request. Creating a queue on a durable broker writes
and fsyncs its directory and first config record before the queue exists for
anyone.

---

## Durability — `internal/wal`

![Append each event and fsync before confirming; replay the log on startup to rebuild the queue](diagrams/write-ahead-log.svg)

The log is the event stream on disk. Each queue's actor tees its events into its
own `wal.Log` before anything else sees them:

```go
sink := teeSink{a.log, opts.Events}              // log first
q := queue.New(cfg{Events: readinessSink{inner: sink, ...}})
```

**On disk:**

```
relaymq-data/
  LOCK                                 flock'd while a broker runs
  queues/6a6f6273/                     "jobs" in hex
    0000000000000003.snap              JSON: config + queue.Snapshot
    0000000000000003.wal               "RMQWAL1\n" then frames:
                                       [u32 len][u32 crc32c(len‖payload)][JSON]
```

A record is either an event (times as unix nanoseconds, the body as base64) or a
config. **Startup** reads the newest snapshot, then applies each wal record after
it:

```go
q, _ := queue.Restore(cfg, snap.State)           // or queue.New on generation 0
for _, r := range records {
	if r.Config != nil { q.Reconfigure(decode(r.Config)); continue }
	if err := q.Apply(*r.Event); err != nil { ... } // ErrReplay: refuse to start
}
```

`Apply` sets the message to what the event recorded: the attempt count, the
lease deadline, `AvailableAt`, dead or not. It never re-runs `Nack` or
`Receive`, so jitter, the clock and the config cannot make replay disagree with
what happened.

**Recovery rules.** A torn final record (a cut-short header or payload, a CRC
failure on the very last frame, a zero-filled tail) is truncated and reported.
It was never confirmed. Anything else is `ErrCorrupt` and the broker refuses
to start, leaving the file untouched.

**Compaction** happens on the actor when the wal passes 64 MiB, and on clean
shutdown. It writes snapshot K+1 to a `.tmp`, fsyncs it, renames it into place
(the commit point), fsyncs the directory, starts wal K+1, then deletes
generation K. A crash between any two steps leaves a complete generation.

**Failure.** A failed write or fsync poisons the log. That queue answers every
operation with `ErrStorage` (HTTP 503) until restart, because after a failed
fsync no one knows what reached the disk.

---

## Live events — the hub and the stream

Every committed event reaches every viewer that wants it. Three pieces, one per
layer.

**Numbering, in the actor.** The actor wraps the sink it gives the queue in a
`stampSink`, which sets `Event.Queue` and `Event.Seq` (the queue's counter plus
one) before the wal sees the event. Because the actor is the only goroutine
that emits for its queue, the counter needs no lock. The counter is saved in
every snapshot and in every wal record, so recovery picks up where it left off;
a record logged before seq existed is numbered on replay, and a gap is
`ErrCorrupt`.

**Publishing after the commit.** The stamped event also goes into the actor's
`pending` slice. `commit` fsyncs the batch and only then hands `pending` to the
hub:

```go
err := a.sync(q)
if err == nil {
	for _, e := range a.pending {
		a.publish.Emit(e) // teeSink{opts.Events, hub}
	}
}
// on failure: never durable, so never seen
clear(a.pending)
a.pending = a.pending[:0]
```

**The hub** (`broker/hub.go`) is a mutex and a set of subscriptions, each with
a buffered channel (1024 by default). `Emit` does a non-blocking send to each;
a subscriber whose buffer is full is removed and its channel closed, with
`Dropped()` reporting why. The lock is never held while waiting, so the slowest
viewer costs a queue nothing. Channels are closed only under the same lock that
guards sends, which is what makes "send on a closed channel" impossible.

**The stream** (`httpapi/stream.go`) subscribes, writes `retry: 2000` and a
`: connected` comment, and then loops on four things: an event (written along
with everything else already buffered, then flushed once), the heartbeat
ticker, `CloseStreams`, and the client going away. When the subscription's
channel closes, the last line is a comment saying whether the viewer fell
behind or the broker stopped.

```
retry: 2000
: connected

data: {"queue":"jobs","seq":7,"type":"received","message_id":3,"consumer":"w1",
       "attempt":1,"lease_deadline":"2026-12-04T09:13:34Z","at":"2026-12-04T09:13:04Z"}

: ping
```

(One line on the wire; wrapped here.) `GET /v1/queues/{name}` reports the `seq`
its stats were taken at, read in the same actor command, so a viewer that opens
the stream first and then reads state can skip events with a seq at or below
it.

---

## Layer 3 — `internal/httpapi`, the wire

```go
mux.HandleFunc("GET  /healthz",                                s.handleHealth)
mux.HandleFunc("GET  /v1/queues",                              s.handleListQueues)
mux.HandleFunc("PUT  /v1/queues/{name}",                       s.handlePutQueue)
mux.HandleFunc("GET  /v1/queues/{name}",                       s.handleGetQueue)
mux.HandleFunc("POST /v1/queues/{name}/messages",              s.handlePublish)
mux.HandleFunc("POST /v1/queues/{name}/receive",               s.handleReceive)
mux.HandleFunc("POST /v1/queues/{name}/messages/{id}/ack",     s.handleAck)
mux.HandleFunc("POST /v1/queues/{name}/messages/{id}/nack",    s.handleNack)
mux.HandleFunc("POST /v1/queues/{name}/messages/{id}/extend",  s.handleExtend)
mux.HandleFunc("GET  /v1/queues/{name}/dead",                  s.handleListDead)
mux.HandleFunc("POST /v1/queues/{name}/dead/{id}/requeue",     s.handleRequeueDead)
mux.HandleFunc("GET  /v1/events",                              s.handleEvents)
mux.HandleFunc("GET  /v1/queues/{name}/events",                s.handleQueueEvents)
```

Two deliberate choices.

**Separate wire types.** The JSON shapes are their own structs, not the internal
ones:

```go
// Wire types. These are the API contract, kept separate from the internal
// types on purpose: renaming a Go field must not change the JSON.
```

**One error mapping, in one place.** Every handler passes its error to
`writeError`, which owns the whole translation:

| Go error | HTTP | code |
|---|---|---|
| `ErrQueueNotFound` | 404 | `queue_not_found` |
| `queue.ErrNotFound` | 404 | `message_not_found` |
| `ErrWrongConsumer` | 409 | `wrong_consumer` |
| `ErrNotLeased` | 409 | `not_leased` |
| `ErrNotDead` | 409 | `not_dead` |
| `ErrInvalidName` | 400 | `invalid_request` |
| `ErrShutdown` | 503 | `shutting_down` |
| anything else | 500 | `internal` (and logged) |

This is the dividend on sentinel errors: the mapping is a switch on identity, not
string-sniffing, and no handler has to think about status codes.

---

## Layer 4 — `cmd/relaymq`, the binary

`--addr` beats `RELAYMQ_ADDR` beats `:7070`, and `--data-dir` beats
`RELAYMQ_DATA_DIR` beats `relaymq-data` (`memory` turns persistence off). The
broker is opened, which means every queue is recovered, **before** the listener
starts: a data dir that cannot be read stops the process with exit code 1 and a
message saying which queue and what to do, and no request is ever served from a
half-recovered broker. One non-obvious detail:

```go
srv := &http.Server{
	Addr: *addr, Handler: api.Handler(),
	ReadHeaderTimeout: 10 * time.Second,
}
// no WriteTimeout: it would cut off a long-polling receive mid-wait
```

Shutdown order is **HTTP first, then the broker**: stop accepting new requests →
let in-flight ones finish → stop the queue goroutines. The other order would
leave live requests talking to dead queues. An event stream is a request that
never finishes, so `srv.RegisterOnShutdown(api.CloseStreams)` ends every stream
as the HTTP shutdown begins; without it, shutdown with a viewer open waited the
full 10-second grace period.

The wiring lives in `run(args, env, stdout, stderr) int` so it is testable
without building a process; `main` is three lines that call it and exit with its
status.

---

## The UI — `internal/ui` and `web/`

The UI is a client like any other: it reads `/v1/events` and calls the public
API, and the broker has no code for it beyond serving its files. It is a
static React app, built by Vite into `internal/ui/dist`. That directory is
committed and embedded with `go:embed`, so `go build` still makes the whole
product with no Node installed.

![the browser reads the stream, folds events into one store, and renders views and a canvas from it](diagrams/ui-data-flow.svg)

### Serving it

`cmd/relaymq` puts a prefix check in front of the API's mux: `/v1/…` and
`/healthz` go to the API, unchanged, and everything else to `internal/ui`.
That handler serves `index.html` at `/` with a strict Content-Security-Policy
(`connect-src 'self'`, no inline script or style), and hashed assets with a
year-long immutable cache. The app uses hash routes (`#/q/emails/m/42`), so
the server never has to guess whether a path is an app route or a missing file.

### The data layer (`web/src/data`): pure, and tested on real recordings

```
sse.ts        incremental text/event-stream parser: data, comments, retry
client.ts     the connection: fetch + ReadableStream, reconnect with jittered
              backoff (2s → 15s), catch-up (stream first, then snapshots,
              then events above each snapshot's seq), restart detection
reducer.ts    (state, events) → state. Exact counts per queue; observed message
              tracks (capped at 5,000 a queue); inferred consumers; 60s series
store.ts      holds the state; batches events per animation frame (250ms
              timers in a hidden tab); notifies views at most every 100ms
selectors.ts  derived values for views; explain.ts the plain-English "why";
              jump.ts the ⌘K resolver; dead.ts the dead-letter list's reducer
```

The reducer is copy-on-write per flush: the first event of a frame that touches
a queue copies that queue's maps once, and the rest of the frame mutates the
copy. Views can therefore compare states by identity. This copying is the
reducer's largest cost under load (about 27ms per second at 2,500 events/s),
and it is the first place to look if the budget ever tightens.

The tests replay streams recorded from the real binary by `tools/fixtures`
(`web/fixtures/*.json`), including restarts, a `kill -9`, and a real `dropped`
ending, rather than event sequences written by hand.

### Views (`web/src/ui`)

React components read the store through `useStore(select, deps)`, a
`useSyncExternalStore` wrapper whose `deps` array is checked by the
`react-hooks/exhaustive-deps` lint rule, so a selector can never close over a
stale prop. The flow view is the exception to "everything is React": nodes and
edges are HTML and SVG, but every moving token is painted on one canvas by
`topology/engine.ts`, which takes events straight from the store's flush
listener. Layout, choreography, the particle field and the 1-in-N sampler are
pure modules with their own tests.

### The simulator (`web/src/sim`)

Failure simulation runs in the tab against the `sandbox` queue, through the
public API, so what you see is the broker's real behaviour.

```
pool.ts     at most 3 requests in flight; settle > publish > receive
engine.ts   token-bucket producer; sim-N consumers polling with wait=0 on a
            jittered tick; crash (abandon the lease), slow (extend it);
            stop and pagehide nack what is held (keepalive on pagehide)
record.ts   a localStorage heartbeat, so another tab or the next visit can
            tell "running elsewhere" from "left over"
session.ts  the one Simulation for the tab, wired to the browser
```

Three requests, and no long polls, because the browser allows six
connections per host over HTTP/1.1. The event stream holds one, and the UI's
own fetches need the rest.

### Testing it

| | |
|---|---|
| `npm test` | Vitest: the parser, reducer, store, selectors, layout and simulator, mostly on recorded fixtures or fake timers. |
| `npx playwright test` | Each test starts the real binary on a free port with its own data dir. Covers the curl walkthrough, the queue page and drawer, dead letters, recovery from SIGTERM and `kill -9`, and simulation. Every test fails on any console error. |
| `make perf` | 60s at ≥2,000 events/s from `tools/loadgen`, frame times from `requestAnimationFrame`, and a 10-minute JS heap soak through the Chrome DevTools Protocol. |

---

## The npm package — `npm/relaymq`

A second client of the public API, like the UI, and the way a Node project
gets the broker without Go.

```
relaymq                  the client (fetch only) + bin/relaymq.js + relaymq/broker
  optionalDependencies → @relaymq/darwin-arm64   bin/relaymq     (os: darwin, cpu: arm64)
                         @relaymq/linux-x64      bin/relaymq     (os: linux,  cpu: x64)
                         … six in all; npm installs the one that matches
```

The `optionalDependencies` exist only in the published copy, which
`npm/scripts/build.mjs` stages in `npm/dist/relaymq`. Kept out of
`npm/relaymq/package.json`, they stay out of its lockfile, so `npm ci` works
before the platform packages are on the registry.

The two ways to start the binary find it in the same way:
- `bin/relaymq.js`, the `npx relaymq` launcher;
- `startBroker()`.

Both use `RELAYMQ_BINARY` if it is set. Otherwise they resolve
`@relaymq/<platform>-<arch>/bin/relaymq` with `createRequire`.

`startBroker()` runs the binary with `--addr 127.0.0.1:0 --data-dir memory`.
It waits for the `relaymq listening … url=` line on stderr, then hands back a
client already pointed at that URL. It keeps reading stderr afterwards, so
the broker never blocks on a full pipe.

`consume()` runs one loop per concurrency slot. Each loop long-polls `receive`
for 20 s, runs the handler, and arms one timer per job that calls `extend` at
half the remaining lease. When a call says the lease is gone (404 or 409), the
job's `AbortSignal` fires. `stop()` aborts the polls, but not the handlers, and
resolves when the last running job settles.

The tests (`vitest`) build the Go binary once, in `globalSetup`. Every test then
runs against a real broker: nothing is mocked.

## One request, end to end

`POST /v1/queues/emails/receive?consumer=worker-1&wait=20s`

![The request descending through httpapi, broker, actor and queue, and the response coming back](diagrams/request-path.svg)

1. **mux** matches the route, pulls `emails` from the path.
2. **handler** reads `consumer`, parses `wait` (capped at 60s), calls
   `broker.ReceiveWait`.
3. **broker** finds the actor for `emails`, subscribes to its ready channel, then
   sends it a command.
4. **actor goroutine** runs `q.Receive("worker-1")`.
5. **queue** pops `ready[0]`, sets state `Leased`, increments attempts, sets the
   deadline, emits `EventReceived`, returns a copy of the body.
6. **actor** has drained any other waiting commands into the same batch; it
   fsyncs the log once, which makes this `received` event durable, and only then
   closes `done`. A lease that a crash could forget is never handed out.
7. Back up through the actor → broker → handler, which writes
   `{"id":1,"body":{...},"attempt":1,"lease_deadline":"..."}`.

If the queue was empty, step 5 returns nothing and the broker parks on the ready
channel until a publish fires `signalReady`, the deadline hits, or the client
disconnects.

---

## Testing

```bash
go test -race ./...
```

`-race` is Go's race detector: it instruments memory access and fails the test
run if two goroutines touch the same memory unsafely. Every test runs under it.

The one that matters most is the **stress test** in `broker_test.go`: 8 producers
and 12 consumers that randomly ack, nack or abandon, then asserts that every
message settles as acked or dead exactly once — nothing lost, nothing
double-acked, none delivered past the attempt limit, and the event counts agree
with the stats. That last check is only possible because of the
one-event-per-transition rule.

Others worth knowing about: the stolen-lease race, long-poll wake / timeout /
cancel, eight consumers racing for one message with exactly one winner, shutdown
with no leaked goroutines, and the full error-mapping table.

Durability is tested at three levels:

- **`replay_test.go`** — the property the log depends on. 200 seeded random
  histories (every event type, plus reconfigures) are each rebuilt from their
  log, and again from a mid-run snapshot plus the rest of the log. Both must
  equal the original exactly.
- **`wal_test.go`** — exact round trip (including a non-UTF-8 body), every torn
  tail shape versus mid-file damage, the directory as a crash would leave it
  between each compaction step, and a poisoned log after an injected fsync
  failure.
- **`durable_test.go`** — whole brokers. A *crash image* is a copy of a running
  broker's data dir: every confirmed write has been fsynced and nothing else
  has, so the copy is what a power cut would leave. Restarts from a clean
  shutdown and from a crash image must rebuild leases, backoffs, dead letters,
  dedupe keys, config and the ID sequence exactly. Also: concurrent publishes
  share fsyncs, a failed fsync fails that operation and every later one, and a
  second broker on the same dir is refused.
