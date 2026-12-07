# Concepts — RelayMQ from first principles

Everything here is explained from the ground up, with no assumed knowledge. If a
term appears without being defined, that is a bug in this document.

Companion documents: [ARCHITECTURE.md](ARCHITECTURE.md) (what the code is and
where), [DECISIONS.md](DECISIONS.md) (every choice and its trade-off),
[ROADMAP.md](ROADMAP.md) (what is next).

---

## Contents

1. [What problem does a message queue solve?](#1-what-problem-does-a-message-queue-solve)
2. [The vocabulary, all of it](#2-the-vocabulary-all-of-it)
3. [The lease](#3-the-lease)
4. [The state machine](#4-the-state-machine)
5. [Why a late ack must be refused](#5-why-a-late-ack-must-be-refused)
6. [Concurrency, from the beginning](#6-concurrency-from-the-beginning)
7. [Long polling](#7-long-polling)
8. [Why there are API endpoints at all](#8-why-there-are-api-endpoints-at-all)
9. [The binary, and running it for real](#9-the-binary-and-running-it-for-real)
10. [Surviving a crash: the write-ahead log](#10-surviving-a-crash-the-write-ahead-log)
11. [Watching it live: server-sent events](#11-watching-it-live-server-sent-events)
12. [Seeing it: the UI](#12-seeing-it-the-ui)

---

## 1. What problem does a message queue solve?

Say your API gets a request: "send this user a welcome email." You could send the
email right there in the request handler. But:

- The email provider takes 2 seconds, so your user stares at a spinner.
- The provider is down, so the request fails and the email is lost forever.
- 10,000 people sign up at once, so you make 10,000 simultaneous calls and get
  rate-limited.

So instead you **write the job down somewhere and answer the request
immediately**. Something else picks the job up later and does it. That
"somewhere" is a **queue**, and the thing managing it is a **broker**.

![Without a queue the user waits for the slow thing; with a queue the API answers immediately and a worker does the job later](diagrams/why-a-queue.svg)

That's the entire idea. Everything hard about a broker comes from one question:

> **What if the worker dies halfway through?**

The job is no longer in the queue (someone took it) but it was never finished.
It's just gone. The whole design of RelayMQ is the answer to that one question.

---

## 2. The vocabulary, all of it

| Term | What it actually means |
|---|---|
| **Message** | One job. A blob of bytes (usually JSON) plus the bookkeeping RelayMQ keeps about it. |
| **Queue** | One named list of messages. `emails`, `thumbnails`, `webhooks` — separate lists, separate workers. |
| **Broker** | The program that holds the queues and hands messages out. RelayMQ is a broker. |
| **Producer** | Anything that puts a message in. Your API. |
| **Consumer** | Anything that takes messages out and does the work. Your worker. |
| **Publish** | Producer adds a message. |
| **Receive** | Consumer asks for the next message. |
| **Ack** (acknowledge) | Consumer says "I finished this one, delete it." |
| **Nack** (negative acknowledge) | Consumer says "I couldn't do this one, give it to someone else." |
| **Lease** | The answer to the dead-worker problem. See [§3](#3-the-lease). |
| **Attempt** | How many times a message has been handed to a consumer. |
| **Dead letter** | A message that failed too many times and has been set aside instead of retried forever. |
| **Backoff** | Waiting a bit before retrying, and waiting longer each time. |
| **Jitter** | Randomising that wait slightly, so a thousand failed messages don't all retry at the exact same instant. |
| **FIFO** | First in, first out. A normal queue — the oldest message goes next. |
| **At-least-once delivery** | The guarantee RelayMQ makes: a message will be delivered *at least* once, possibly more. Never silently lost. |
| **Idempotent** | An operation you can safely do twice with the same result. Because delivery is at-least-once, your handlers must be this. |
| **Thread** | One "reading position" in a program — one thing happening at a time. See [§6](#6-concurrency-from-the-beginning). |
| **Concurrency** | Several things in progress at once. |
| **Data race** | Two threads touching the same memory at once, at least one writing. Unpredictably wrong. |
| **Mutex** | A lock. One key to one piece of data. |
| **Goroutine** | Go's cheap lightweight thread. |
| **Channel** | A typed pipe between goroutines, which **blocks** — that's the point. |
| **Actor pattern** | One goroutine owns some data; everyone else sends it work. |
| **Context** | A value carrying "stop now" and "stop by this time" down a call chain. |
| **Long polling** | Asking the server a question it doesn't answer until it has something to say. |
| **Binary** | The single compiled executable file. |

---

## 3. The lease

The naive design is: `Receive` deletes the message and hands it over. Worker
crashes → job gone.

The fix: **`Receive` doesn't delete the message, it lends it out with a
deadline.**

![A lease is a loan with a deadline: ack inside the window and the message is settled; silence past the deadline sends it back to ready](diagrams/lease.svg)

That deadline is the lease. It's how a crash becomes *visible* to the broker —
not through heartbeats or health checks, but through silence.

This is also why delivery is "at least once" and not "exactly once": if the
worker actually finished the job but crashed before acking, the work gets done
twice. That trade-off is deliberate and universal — Kafka, SQS and RabbitMQ all
make it. Doing the job twice is recoverable (you write your handlers to tolerate
it); losing the job isn't.

**Lease extension** is the escape hatch for slow work. A consumer holding a
message can send a heartbeat — "still working" — which pushes the deadline out
by another full lease timeout. Without it, a job that legitimately takes ten
minutes would need a ten-minute lease on the whole queue, which would also mean
ten minutes before a genuinely crashed consumer's work came back.

---

## 4. The state machine

"**State machine**" sounds fancy. It means: the thing is always in exactly one of
a few named conditions, and it can only move along arrows you defined in advance.
The thing with a state here is *each message*.

![The five message states and the transitions between them](diagrams/message-states.svg)

**The arrows are the rules.** There's no arrow from `ready` to `acked`, so acking
a message nobody is holding has to *fail*, not silently succeed.

If you know Redux or zustand: this is a reducer. `(state, action) => newState`,
with illegal combinations rejected — except Go returns an error value instead of
throwing.

### Why failures back off

When a message fails, it doesn't go straight back into circulation. It waits:
1s, then 2s, 4s, 8s... capped at 5 minutes. That's **exponential backoff**, and
it exists so a dependency that is down gets time to recover instead of being
hammered by the same failing job.

**Jitter** randomises each wait within `[d/2, d]` — half the computed delay to
all of it. Without it, 500 messages that failed together would all retry at the
same millisecond and knock over the dependency that was already struggling. That
stampede has a name: a **thundering herd**. The range starts at `d/2` rather than
zero so the first retry is never effectively instant.

### Why a redelivered message goes to the back

If a redelivered message went to the *front* of the queue, one permanently broken
message would be retried forever while everything behind it waited. That's
**head-of-line blocking**. Sending it to the back costs you strict publish
ordering on retries — redelivery order is by re-entry time — and that trade is
worth it.

### Why events

**Every successful state transition emits exactly one `Event`.** Strictly one: a
nack that exhausts the attempts emits `dead_lettered` *alone*, not `nacked`
followed by `dead_lettered`, because only one transition happened.

This matters because **every observability feature is a view of that stream, not
a new mechanism**:

- A live UI of queue activity → render the events as they arrive.
- A per-message timeline → filter the stream by message ID.
- "Why did this die?" → the `Cause` field distinguishes *the worker handed it
  back* from *the worker went silent* from *an operator killed it*.
- Metrics → count event types.
- **Durability** → write the stream to a file and replay it on startup.

None of those need to reach inside the queue and inspect its internals. That is
the difference between observability being designed in and bolted on.

---

## 5. Why a late ack must be refused

Make it concrete. The job is *"refund customer 42, $300."*

![worker-1 hangs past its deadline, worker-2 takes over, worker-1's late ack would mark the job done while worker-2 is still working](diagrams/stolen-lease.svg)

```
10:00:00  worker-1 receives it. Lease until 10:00:30.
10:00:05  worker-1 calls the payment provider. The provider is slow.
10:00:30  lease expires. Broker assumes worker-1 is dead, puts it back.
10:00:31  worker-2 receives it (attempt 2) and starts its own refund call.
10:00:45  worker-1 finally gets a response and calls Ack.
```

Now — suppose the broker accepts worker-1's ack.

**The message is marked acked. Terminal. Gone.** And worker-2 is still mid-flight.
If worker-2 now fails — provider error, crash, anything — **nobody will ever
retry this refund.** There's no message left to retry. The job failed and
vanished silently.

That is precisely the at-least-once guarantee breaking. The entire reason the
lease exists is so that "no ack" means "retry". If an ack can arrive from someone
who isn't the current holder, then the broker can be told "done" about work that
isn't done, and the guarantee is worth nothing.

Secondary damage:

- worker-2's eventual ack fails with `not_leased`, which looks like a broker bug
  to whoever wrote worker-2.
- worker-1's ack carries no real information anyway. It hung for 45 seconds — it
  may have timed out, retried internally, or half-succeeded. The broker has no
  reason to trust a report from a party it already wrote off.

**The principle:** an ack is a *claim about work*, and the broker has to be able
to trust it. It can only trust it from the exact party it handed the work to,
during the window it handed it over for. Ownership plus a deadline is what makes
"done" a meaningful word.

**The to-do-list comparison:** a to-do list stores items and lets anyone tick one
off. It has two states — open and done. A broker needs four: waiting, *someone
specifically is working on it and has until 10:00:30*, done, abandoned. The lease
ownership check is the entire difference. Strip it out and you have a database
table with a status column that nobody can trust under failure.

---

## 6. Concurrency, from the beginning

### What is a thread?

A program is a list of instructions. Something has to read them, one at a time,
top to bottom. That reading position — "where we are in the program right now" —
is a **thread of execution**.

One thread = one thing happening at a time. A thread has its own **stack** (its
local variables and the chain of functions it's currently inside) but **shares
all other memory** with the other threads in the same program. That sharing is
the whole source of difficulty.

```
Thread A:  line 1 → line 2 → line 3 → ...
Thread B:  line 1 → line 2 → line 3 → ...   ← same program, same memory, two readers
```

### What is concurrency? (and why you've never had to care in TypeScript)

**Concurrency** = several things in progress at the same time. **Parallelism** =
several things literally executing in the same instant, on different CPU cores.

Here's the thing that reframes this: **Node.js runs your JavaScript on one
thread.** `await`, promises, callbacks — all of that gives you concurrency (many
operations in flight) without parallelism (only one line of *your* code runs at
any instant). The event loop runs one function to completion, then the next.

Which means in Node this is always safe:

```ts
let count = 0;
function increment() { count = count + 1; }   // can never interleave
```

Nothing can interrupt `increment` halfway. There is no "halfway" visible to
anyone.

**Go is different.** Go runs your code on multiple real OS threads, actually
simultaneously, on different cores. So `count = count + 1` is three machine
operations: read, add, write. Two threads can interleave those.

![Two threads interleaving an increment so one is lost; the same problem inside Receive](diagrams/data-race.svg)

Two increments, final value 1. **One of them vanished.** That's a **data race**:
two threads touching the same memory, at least one writing, with no coordination.
The result isn't just wrong, it's *unpredictably* wrong — it works 999 times and
corrupts on the 1000th.

### Why the state machine is "not safe for concurrent use"

Because `Receive` is exactly that pattern, but worse — five steps across three
data structures:

```go
id := q.ready[0]        // read
q.ready = q.ready[1:]   // write
m := q.messages[id]     // read
m.state = StateLeased   // write
m.attempts++            // read-modify-write
```

Two goroutines running it simultaneously can both read `q.ready[0]`, both get
message 7, and both pop — delivering one job twice and silently skipping message
8. And `map` writes from two goroutines in Go don't even corrupt quietly: the
runtime detects it and **crashes the whole process**.

So why *choose* to leave it unsafe? Because making it safe from the inside means
locks threaded through every method, and then every piece of logic in that file —
the invariants, the state transitions, the backoff maths — has to be read while
also tracking which lock is held where. That file is where all the subtle
correctness lives. It should be readable and testable with zero concurrency in
the picture. Safety is supplied from outside instead, by one mechanism, in one
place.

### What is a mutex?

**Mut**ual **ex**clusion. A key to a room, where the room is some data.

```go
var mu sync.Mutex
mu.Lock()      // take the key — if someone else has it, wait here
count++        // only one goroutine can be here at a time
mu.Unlock()    // give the key back
```

It works. It's also the thing people get wrong, for three reasons:

1. **Nothing connects the lock to the data.** `mu` guards `count` only because
   every programmer remembers to take `mu` before touching `count`. Miss it in
   one place — one new function, six months later — and you have a race that
   shows up in production.
2. **Deadlock.** Two goroutines each holding one lock and waiting for the
   other's. Both wait forever. The program just stops.
3. **It spreads.** As the data grows you either keep one big lock (and lose all
   the parallelism you wanted) or many fine-grained locks (and now you must
   always take them in the same order, forever).

RelayMQ uses exactly one mutex, and it guards one pointer — never queue state.
Three lines of code, one variable, scope you can hold in your head.

### What is a goroutine?

Go's version of a thread, but cheap. An OS thread costs ~1MB of memory and the OS
schedules it. A goroutine starts at ~2KB and **Go's own runtime schedules it**,
multiplexing thousands of goroutines onto a handful of real OS threads.

```go
go doSomething()   // that's it — doSomething now runs independently
```

The practical consequence: you can have 100,000 goroutines. So "give every queue
its own goroutine that just sits there" is a completely reasonable design, where
"give every queue its own OS thread" would not be. Same for "one goroutine per
parked consumer".

### What is a channel?

A **channel** is a typed pipe between goroutines.

```go
ch := make(chan int)   // a pipe that carries ints

ch <- 5                // send: put 5 in
x := <-ch              // receive: take one out
```

**The crucial property is not the data transfer — it's that it blocks.**

- A send on an unbuffered channel waits until some goroutine receives.
- A receive waits until some goroutine sends.

So a channel is simultaneously a way to move a value *and* a way to say "wait
until". That's what makes it a coordination tool and not just a queue.

**Why does a goroutine "wait on" a channel?** Because waiting is how you do
nothing efficiently. The alternative is spinning:

```go
for !somethingReady { }   // burns 100% of a CPU core doing nothing
```

When a goroutine blocks on a channel receive, Go's scheduler **parks** it — takes
it off the thread entirely. It consumes zero CPU. The instant a value arrives,
the scheduler wakes it. That's why long polling is viable here: a consumer
waiting 20 seconds costs about 2KB of memory and no CPU at all, so 10,000 parked
consumers is fine.

**Buffered channels:** `make(chan command, 64)` holds 64 items before sends start
blocking. That's why the actor's command channel has a buffer — short bursts of
callers hand off instantly instead of waiting their turn.

**`select`** waits on several channels at once; whichever is ready first wins.
It's `Promise.race`:

```go
select {
case <-ready:        // a message became available
case <-deadline.C:   // we ran out of time
case <-ctx.Done():   // the client hung up
}
```

**Closing a channel** is the part that makes broadcast work:

| | wakes |
|---|---|
| `ch <- struct{}{}` (send) | exactly **one** waiter; lost entirely if nobody is waiting yet |
| `close(ch)` | **every** waiter, now and later |

![A send wakes one waiter; a close wakes all of them](diagrams/channels.svg)

Which is why the long-poll wakeup is a close, not a send. One message published,
10 parked consumers, and all 10 need to wake and race for it. A send would wake
one and the other nine would sit there for their full 20 seconds.

And the reason it's close-**and-replace**: a closed channel stays closed forever,
so every future receive returns instantly and it stops being a signal. Closing an
already-closed channel also panics. So after each broadcast a fresh channel is
installed for the next round. That swap is what the one mutex guards.

### What is the actor pattern? And why does everyone "send it work"?

Two philosophies for shared data:

- **Shared memory + locks:** everyone can reach the data; discipline keeps them
  from colliding.
- **The actor model:** *nobody* shares the data. One goroutine owns it. Everyone
  else asks the owner to do things.

![Mutex versus actor, and the actor's command loop](diagrams/actor.svg)

The analogy: a bank with one ledger. The mutex approach is "the ledger sits on a
table and whoever holds the key may write in it." The actor approach is "there is
one teller, the ledger is behind the counter, and customers form a line." No two
customers can ever touch the ledger, so there is no rule to break.

That's why everyone sends work rather than doing it: **they have no access.** The
queue object lives inside one goroutine's closure. The only way to affect it is
to hand the owner a job and wait.

The Go proverb for this is: *"Don't communicate by sharing memory; share memory
by communicating."*

The specific trick is what "a job" is — a function:

```go
type command struct {
	run  func(*queue.Queue)   // the work, as a closure
	done chan struct{}        // its private "finished" signal
}
```

So the actor's loop doesn't need a case per operation. It doesn't know what ack
or nack are:

```go
for {
	select {
	case <-ctx.Done():
		return

	case cmd := <-a.commands:
		cmd.run(q)         // whatever the caller wanted
		close(cmd.done)    // tell them it's finished

	case <-ticker.C:
		q.Sweep()          // the time-driven housekeeping
	}
}
```

Three cases, and that's the entire concurrency engine. Adding an operation never
touches it.

Each command carries its **own** `done` channel rather than sharing one, so a
reply can only ever reach the caller waiting for it. And `close(cmd.done)` is the
"close wakes everyone" property again, here for an audience of one.

**Why this is the important bit:** `cmd.run(q)` is the *only* place in the entire
program where a queue method is called. One line. Which means the queue genuinely
is single-threaded no matter how many thousands of HTTP requests arrive at once —
so every invariant in the state machine, every piece of reasoning in `queue.go`,
every test that runs sequentially, stays valid under full load. There is no lock
to forget, because there is no lock. The guarantee is structural: you can't touch
what you can't reach.

A bonus: the sweep ticker is a case in that same loop. Lease expiry needs no
synchronisation at all — it's just another thing the owner does between commands.

### What is a context?

A value passed down a call chain carrying two things: **"stop now"** and **"stop
by this time."**

```go
func (b *Broker) Receive(ctx context.Context, ...)
```

`ctx.Done()` is a channel that gets **closed** when it's time to give up (there's
that pattern a third time). So anything waiting can include it in a `select` and
abandon immediately. The JavaScript equivalent is `AbortController` /
`AbortSignal`, passed into `fetch`.

Why it matters concretely: a worker opens a 20-second long poll, then its process
is killed at second 3. Go's HTTP server notices the connection drop and cancels
that request's context. The `select` inside `ReceiveWait` sees `ctx.Done()` and
returns right then. Without it, a goroutine would sit holding resources for 17
more seconds waiting to write a response to nobody. With thousands of workers
restarting during a deploy, that's the difference between a clean rolling restart
and a pile-up.

The broker's shutdown uses the same mechanism in reverse: everything is created
from one context, and cancelling it tells every actor goroutine to return.

---

## 7. Long polling

Your worker needs to find out when a message is available. Three options:

**1. Push.** The broker opens a connection to the worker and sends it. Needs
every worker to be reachable at a known address, needs connection management on
both sides, breaks behind NAT and autoscalers.

**2. Short polling.** The worker asks every 200ms. Simple, but when the queue is
idle you make 5 pointless requests per second per worker forever, and when a
message arrives it waits up to 200ms for someone to ask. Both numbers get worse
together — poll faster for lower latency, pay more waste.

**3. Long polling.** The worker asks, and **the server simply doesn't answer
until there's something to say**, up to a limit. One request covers 20 seconds of
waiting. Near-zero latency, near-zero waste.

![Short polling makes nine requests to deliver one message and still adds latency; long polling makes one](diagrams/polling.svg)

### What happens after 20 seconds?

```go
if !ok {
	// 204: the request was fine, there is simply nothing to deliver.
	w.WriteHeader(http.StatusNoContent)
	return
}
```

**`204 No Content`.** Empty body. Not an error — "your request was fine, there's
nothing for you." The worker immediately asks again. So a complete consumer is:

```
forever:
    response = POST /receive?consumer=me&wait=20s
    if 204: continue          # nothing right now, ask again
    do the work
    POST /messages/{id}/ack   # or /nack on failure
```

**Why have a timeout at all,** if the point is waiting? Because an HTTP request
that never ends is fragile. Load balancers, reverse proxies and cloud gateways
kill idle connections (often at 30–60s). The client needs periodic evidence the
server is alive rather than silently gone. And a bounded request is one you can
cancel, retry and reason about. RelayMQ caps `wait` at 60 seconds.

### The lost-wakeup race, and why waiting is a loop

The obvious implementation is "check the queue; if empty, wait." But a message
arriving in the gap between the check and the wait is missed, and the worker sits
there until its timeout for no reason. The fix is to **subscribe first**:

```go
for {
	ready := a.readyChan()      // ← subscribe BEFORE checking

	// try to take a message; return it if we got one

	select {
	case <-ready:
		// Something became available. Loop and try to claim it — another
		// consumer may get there first, which is why this is a loop and
		// not a single retry.
	case <-deadline.C:
		return queue.Delivery{}, false, nil   // → 204
	case <-a.closed:
		return queue.Delivery{}, false, ErrShutdown
	case <-ctx.Done():
		return queue.Delivery{}, false, ctx.Err()
	}
}
```

A signal arriving during the check is now already captured.

**Why "loop":** one message is published, the broadcast wakes all 10 parked
consumers, **one wins and nine find an empty queue.** If waking meant returning,
those nine would answer `204` after 3 seconds despite having 17 seconds of
patience left. The loop means "keep trying until *your* deadline", so the only
things that end a wait are a real message, the timeout, shutdown, or the client
hanging up.

---

## 8. Why there are API endpoints at all

**RelayMQ is a separate running program.** It is not a library you import into
your API — it is a process sitting there holding messages, exactly like Postgres
or Redis is a separate process holding data. (It *could* be a library;
`internal/queue` and `internal/broker` are usable directly from Go. But then only
Go programs could use it, and a restart of your API would take the queue with
it.)

Two separate programs, possibly on two different machines, need some way to talk:

| Mechanism | Trade-off |
|---|---|
| Shared file | Fragile, no coordination, doesn't cross machines |
| A database table | You've now built your broker on top of someone else's broker |
| Custom binary TCP protocol | What Kafka and Redis do. Fast and compact — **but you must write and maintain a client library for every language anyone wants to use it from** |
| **HTTP + JSON** | Slower per message, but every language already speaks it, every tool can inspect it, and you can drive the whole thing with `curl` |

HTTP + JSON was chosen because of Pillar 1, **dead-simple setup**. You can use
RelayMQ from TypeScript, Python, Go or Ruby today, with no SDK at all, using
whatever HTTP client you already have. And when something misbehaves you can
reproduce it with one `curl` line — which is why `examples/curl.sh` can
demonstrate the entire system.

### "Is it an API inside an API?"

Yes. And that's completely normal — it's the same shape as every other backing
service you already use.

![Your API is a server to the browser and a client to RelayMQ; workers are clients too](diagrams/topology.svg)

Your API is a *server* to the browser and a *client* to RelayMQ. When your signup
handler wants to queue a welcome email, it does exactly what it would do to
charge a card:

```ts
await fetch("http://localhost:7070/v1/queues/emails/messages", {
  method: "POST",
  headers: { "content-type": "application/json" },
  body: JSON.stringify({ body: { to: "ada@example.com", template: "welcome" } }),
});
// 201 {"id":1} — takes ~1ms, your handler responds to the user now
```

And your worker — a separate process you also wrote — loops on `/receive`.

### Who calls these endpoints?

**Never your end users.** RelayMQ listens on `:7070` and in production you would
never expose that port publicly. Only your own backend processes talk to it, over
your private network or localhost.

The endpoints split cleanly by who they're for:

| Caller | Endpoints |
|---|---|
| **Producers** (your API) | `POST /messages` |
| **Consumers** (your workers) | `POST /receive`, `/ack`, `/nack`, `/extend` |
| **Operators** (you, or the future UI) | `GET /queues`, `GET /queues/{name}`, `GET /dead`, `POST /dead/{id}/requeue`, `PUT /queues/{name}`, `/healthz` |

So the API is not *for* the UI. **The API is the product.** It's how anything uses
RelayMQ. The UI will be one more client of it, reading that last group of
endpoints plus the event stream. The SDK will be a thin TypeScript wrapper over
these same endpoints, talking the exact same HTTP.

---

## 9. The binary, and running it for real

### What is a binary?

`main.go` is text. Nothing can run text. **`go build` compiles it into machine
code** — raw CPU instructions — in a single file the operating system can execute
directly.

```bash
go build -o relaymq ./cmd/relaymq
```

That produces one file, ~8MB, called `relaymq`. That file is the entire product.

| | What you ship | What the machine needs |
|---|---|---|
| Node | your `.js` source + `node_modules` | Node installed, right version |
| Python | your `.py` source + a venv | Python installed, right version, deps |
| **Go** | **one file** | **nothing** |

Go **statically links** everything into that file, including its own runtime —
the garbage collector and the goroutine scheduler are compiled in. There is no
interpreter and no dependency to install. That's why Pillar 1 says "one binary,
zero config": it is literally achievable here in a way it isn't in Node.

### How does it run?

```bash
./relaymq
```

The OS loads the file into memory, jumps to its entry point, and `main()` runs.
It asks the OS for TCP port 7070 and then blocks, accepting connections, until
it's told to stop. The process stays alive — that's what a server *is*, a program
that doesn't exit.

What stops it is a **signal** — the OS's way of tapping a process on the
shoulder. Ctrl-C sends `SIGINT`; `kill`, Docker and systemd send `SIGTERM`.
RelayMQ catches both and shuts down in order: stop accepting new requests → let
in-flight ones finish (up to 10s) → stop the queue goroutines. The other order
would leave live requests talking to dead queues.

### Deploying it

**Cross-compile.** You're on a Mac; your server is Linux. Go compiles for other
platforms from your laptop, no Docker needed:

```bash
GOOS=linux GOARCH=amd64 go build -o relaymq-linux ./cmd/relaymq
```

**On a VPS or EC2 instance,** copy it across and run it under `systemd` so the OS
keeps it alive:

```ini
[Unit]
Description=RelayMQ
After=network.target

[Service]
ExecStart=/usr/local/bin/relaymq --addr=:7070 --data-dir=/var/lib/relaymq
StateDirectory=relaymq
Restart=always
User=relaymq

[Install]
WantedBy=multi-user.target
```

```bash
sudo systemctl enable --now relaymq
```

That gives you: starts on boot, restarts on crash, logs to `journalctl`, and a
`SIGTERM` on `systemctl stop` that triggers the graceful shutdown.

**In Docker,** the whole Dockerfile is:

```dockerfile
FROM scratch
COPY relaymq-linux /relaymq
ENTRYPOINT ["/relaymq", "--data-dir=/data"]
```

```bash
docker run -v relaymq-data:/data -p 7070:7070 relaymq
```

`FROM scratch` means *an empty image* — no OS, no shell, nothing. The static
binary doesn't need any. Final image ~8MB. The `-v` is not optional. A
container's own filesystem disappears with the container, so without a volume
every redeploy starts from an empty broker, which is in-memory with extra steps.

> **The one rule for deploying it:** the data dir must outlive the process.
> `StateDirectory=` in systemd and a named volume in Docker both do that. Two
> brokers must never share one, and the broker refuses to start if another one
> holds it. See [section 10](#10-surviving-a-crash-the-write-ahead-log).

---

## 10. Surviving a crash: the write-ahead log

A process keeps its state in RAM, and RAM is gone the instant the process dies.
A broker whose jobs vanish on restart is not a broker, so every change has to
be written somewhere that survives. The question is *when* to write it, and the
answer is the whole design:

> **Write it down first. Tell anyone it happened second.**

That is what *write-ahead* means. If the broker answers `201 Created` and then
loses power before the message is on disk, it told the producer something false,
and the producer will never retry. Write first, then answer, and the worst a
crash can do is lose a message nobody was told about. That producer saw an
error (or no answer) and retries. At-least-once, again.

### Writing is not the same as being on disk

`write()` does not put bytes on the disk. It copies them into the operating
system's page cache, which is RAM, and returns. The OS flushes them later, when
it feels like it. A power cut before then loses them, even though `write`
"succeeded".

`fsync` is the call that waits until the bytes are on durable storage. It is
slow: about 3ms on this Mac, where Go's `File.Sync` uses the stronger
`F_FULLFSYNC`, which also flushes the drive's own cache. One fsync per operation
would cap a queue at a few hundred operations a second.

### Group commit: sharing the slow part

The trick is that one fsync makes **everything written before it** durable, not
just the last write. So the queue's goroutine works in batches. It takes one
command, then every command already waiting in its channel, runs them all,
calls fsync **once**, and only then answers all of them.

While that fsync is running, new requests queue up in the channel, and they
become the next batch. A single client waits one fsync. A hundred clients share a
handful. In the test suite, 1,000 concurrent publishes took 35 fsyncs. Nothing is
answered before it is on disk, and there is no timer to tune.

### What is in the file

Not a copy of the queue, but **the events**. Every state change already
produces exactly one event (section 4), and those events are the complete
history. So the log *is* the event stream, written down:

```
published  id=1  body={"to":"ada@example.com"}
received   id=1  worker-1  lease until 12:00:30
nacked     id=1  retry at 12:00:32
```

On startup the broker reads the events back and applies each one to an empty
queue, and the queue arrives exactly where it was. Each event is applied as a
*fact* — "message 1 went to delayed until 12:00:32" — rather than re-running
`Nack`, which would roll new random jitter and land somewhere else.

### Torn writes

A crash can land in the middle of a write, leaving half a record at the end of
the file. Every record carries a checksum (CRC32C), so the broker can tell. Half
a record at the very end is a *torn write*. It was never fsynced, so it was
never confirmed, so it is cut off and the broker carries on (and logs that it
did). A bad record **with good records after it** is different: that data was
confirmed, and something damaged it later. The broker refuses to start rather
than quietly lose work it promised to keep.

### Keeping the file from growing forever

Replaying a year of events on every start would be slow. Every so often (at
64 MiB, and on every clean shutdown) the queue writes a **snapshot** of its
current state and starts a fresh, empty log. Startup then reads the snapshot
and the few events after it. The snapshot is written to a temporary file and
then *renamed* into place. A rename is atomic: after a crash there is either
the old file or the new one, never half of one.

### When the disk itself fails

If an fsync returns an error, nobody knows which bytes made it. Worse, on some
systems the OS forgets the error after reporting it once, so a retry can
"succeed" without the data ever arriving (PostgreSQL learned this the hard way
in 2018). The only honest response is to stop. That queue refuses everything
(`503 storage_unavailable`) until the broker is restarted and re-reads what is
really on disk.

---

## 11. Watching it live: server-sent events

Every change to a queue is already an event (section 4), and the log already
writes them all down (section 10). Showing them to a person as they happen is
the next step, and the UI is built on it.

### Three ways to hear about changes

**Polling**: ask "anything new?" every second. Simple, but mostly the answer is
no, and anything that happens between two asks arrives late.

**WebSockets**: a connection both sides can talk on. Powerful, but it is its
own protocol with its own handshake, and a viewer has nothing to say back.

**Server-sent events (SSE)**: an ordinary HTTP request whose response never
ends. The server keeps writing lines to it, and the client reads them as they
come:

```
data: {"queue":"emails","seq":1,"type":"published","message_id":1,...}

data: {"queue":"emails","seq":2,"type":"received","message_id":1,...}

: ping
```

Each event is a `data:` line followed by a blank line. A line starting with `:`
is a comment, which clients ignore; the broker sends `: ping` every 15 seconds
so that proxies do not close a quiet connection. Browsers have SSE built in:

```js
const events = new EventSource("http://localhost:7070/v1/events");
events.onmessage = (e) => console.log(JSON.parse(e.data));
```

If the connection drops, `EventSource` reconnects by itself. One direction, plain
HTTP, nothing to install: that is exactly the shape of "show me what the broker
is doing".

### Only what is on disk

The broker sends an event only after the fsync that makes it durable. Before
then, a crash could erase it, and a viewer would have seen something that, as
far as the broker is concerned, never happened. Waiting costs one fsync, a few
milliseconds.

### Numbering, and catching up

Every event carries a `seq`: 1, 2, 3… within its queue, with no gaps, carried
across restarts and never reused. Two things follow.

A gap in what you received means you missed something. And you can line a
stream up with the queue's state: `GET /v1/queues/emails` reports the `seq` its
counts were taken at. Open the stream first, then read the state, and ignore
streamed events with a `seq` at or below the one the state reported. They are
already counted. Without the number there would be no way to tell which events
the state already includes.

### Nobody waits for the slowest viewer

Each stream has room for 1024 events that have not been sent yet. A viewer that
cannot keep up, on a slow network or in a frozen browser tab, fills it. The
broker could wait for that viewer, but then one stuck tab would slow every
producer and consumer on the broker. Instead that stream is closed with a
comment saying why. `EventSource` reconnects, and the viewer reads the state
again to catch up. Missing a few events on a dashboard is a much smaller
problem than slowing down the work it is showing.

---

## 12. Seeing it: the UI

Open `http://localhost:7070` and the broker shows you itself. The page is a
reader of the event stream from section 11, plus a few API calls. It knows
nothing the API does not tell any other client. This section is about the one
idea that shapes everything on it: **some things the page knows exactly, and
some things it only saw**.

### Exact: the counts

When the page connects, it opens the stream first and then reads each queue's
state. It ignores every streamed event whose `seq` is at or below the one the
state reported, and applies the rest one by one (section 11). From then on,
every event changes the counts in exactly one way:

| Event | Changes |
|---|---|
| published | ready +1 (or delayed +1, if it was published with a delay) |
| received | ready −1, leased +1 |
| acked | leased −1, acked +1 |
| nacked, lease expired | leased −1, then ready +1 or delayed +1 (backoff) |
| dead-lettered | leased −1, dead +1 |
| promoted | delayed −1, ready +1 |
| requeued | dead −1, ready +1 |

So the five numbers at the top of the page are not estimates. They are the
broker's counts as of the last event, kept exact by arithmetic. If an event
goes missing (a gap in `seq`), the page notices, reads the state again, and
says so.

### Observed: the history

A message's *story* is different. The broker does not keep a history (the
write-ahead log is for recovery, section 10). The page builds one from the
events it sees. A message published before the tab opened, and not touched
since, has no story here. The page can count it, but not say when it arrived
or who tried it.

So the page says what it knows and what it does not. "Observed since 09:31"
marks where its history starts. A queue holding messages the tab has never seen
move says how many, and that each will appear the moment something happens to
it. Dead letters are the exception: they come from the broker's own listing,
which is complete, so that tab never needs the warning.

### Catching up after a break

When the stream ends, the page reconnects with a growing wait (2s, then up to
15s, jittered) and shows the countdown. It does the same catch-up as at the
start: stream first, then state, then the events after it. How the stream
ended changes what it says:

- **Fell behind** (`: dropped`): reconnect at once, and say that some events were
  skipped. The counts are exact again a moment later; the history has a hole.
- **The broker restarted:** `/healthz` reports when the process started, so the
  page can tell a restart from a network blip. A durable broker comes back with
  its queues. An in-memory one comes back empty, and the page clears what it
  showed instead of pretending.

### Watching thousands a second

At 2,000 events a second, the counts change on every frame. Nobody can read a
number that changes 60 times a second, so text updates at most ten times a
second. The flow view still moves every frame. Above about 40 tokens a second
on one edge, it stops drawing one dot per message and draws a stream with a
rate on it, and it says when it is showing a sample. The page never falls
behind the broker by trying to draw everything.

### Breaking things on purpose

The **Simulate** button runs producers and consumers inside the page, on a
queue of their own called `sandbox`. They use the same API your code would, so
nothing about them is fake. When you crash one, it really stops and abandons
its lease. Five seconds later you see the broker's real recovery: the lease
expires and the message goes to another consumer. When you slow one down, it
really extends its lease to keep the message. Raise the failure rate, and
messages really back off, retry, and finally land in dead letters, where you
can requeue them.

Closing the tab stops the simulation, and its consumers give back what they
held: the page sends a nack for each one as it closes, so nothing waits for a
lease to run out. If you come back to a `sandbox` full of messages, the page
tells you they are left over from a simulation, not stuck.
