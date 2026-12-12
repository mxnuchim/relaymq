# LEARNINGS — things we know now so we never solve them twice

Append-only, timestamped. Read before starting work. If a learning turns out wrong, don't delete it: add a new entry that supersedes it and mark the old one `(SUPERSEDED by <date>)`.
Timestamp: `TZ=Africa/Lagos date '+%Y-%m-%d %H:%M WAT'`

Entry format:

```
## YYYY-MM-DD HH:MM WAT — [tag] <title>
**Context:** where this came up
**Learning:** the insight, bug cause, or fact
**Rule going forward:** what to do (or never do) from now on
```

Tags: [concept] [go] [design] [bug] [tooling] [perf] [product]

---

## 2026-10-26 01:36 WAT — [product] Name check
**Context:** Picking a name.
**Learning:** "TinyMQ" = Evan Miller's 2012 Erlang lib; "RelayMQ" = a 0-star hobby repo set (NathanStangler). Neither is mainstream. Both names are free on crates.io, npm, PyPI (checked 2026-10-26).
**Rule going forward:** Use RelayMQ. Reserve the crate/npm names before any public announcement.

## 2026-10-26 01:36 WAT — [concept] The core contract of a job queue (rule SUPERSEDED by 2026-10-27 21:23 WAT for the Go version)
**Context:** First-principles study.
**Learning:** A broker is a state machine per message: `ready → leased (in-flight) → acked`, with branches `leased → ready` (nack or lease expired), `→ delayed` (retry backoff), `→ dead` (max attempts). Everything else (UI, metrics, SDKs) is a view of these transitions.
**Rule going forward:** Model message state as one Rust `enum` with explicit transitions. Every transition emits an event. Never mutate state anywhere else.

## 2026-10-26 01:36 WAT — [concept] At-least-once is the honest default
**Context:** Delivery guarantees.
**Learning:** A worker can finish the job and crash before its ack arrives, so the broker must redeliver and the job runs twice. "Exactly-once delivery" over a network is not achievable in general. Exactly-once *effects* come from idempotent handlers (dedupe keys).
**Rule going forward:** RelayMQ promises at-least-once. Docs and UI must say so plainly. Provide an optional idempotency/dedupe key at publish time.

## 2026-10-26 01:36 WAT — [concept] Leases (visibility timeouts) are how crashes get detected
**Context:** How a broker knows a consumer died.
**Learning:** When a message is delivered it gets a lease deadline. If no ack arrives before then, it goes back to ready. Long jobs extend the lease (heartbeat). Too short a lease → duplicate work; too long → slow recovery.
**Rule going forward:** Default lease 30s, configurable per queue, extendable by the SDK automatically while the handler runs.

## 2026-10-26 01:36 WAT — [concept] Durability is a tradeoff knob: fsync
**Context:** Persistence.
**Learning:** Writing to a file isn't durable until fsync. fsync per message is safe but slow; batching fsync every N ms is fast but can lose the last N ms on power loss. An append-only log (WAL) and a replay on startup is the classic design.
**Rule going forward:** Append-only log + replay. Make the fsync policy explicit (`always` | `interval`) and default to `interval` (~100ms) for a dev-friendly broker.

## 2026-10-26 01:36 WAT — [design] Observability falls out of the event stream
**Context:** Pillar 3.
**Learning:** If every state transition emits an event, the same stream powers the live UI (WebSocket), per-message timelines, metrics counters, and "why" explanations. No separate monitoring stack is needed.
**Rule going forward:** The internal event bus is a first-class module, not an afterthought. UI features read from events. They never poll internal structures.

## 2026-10-27 20:54 WAT — [product] Reserving package names without breaking registry rules
**Context:** Securing `relaymq` before posting publicly.
**Learning:** crates.io is first-come-first-served, but its terms (RFC 3463) prohibit crates that "exist only to reserve a name" with no genuine functionality or development. Squatted names can be removed. Publishes are effectively permanent: versions can be yanked, not edited. npm unpublish is limited after 72h.
**Rule going forward:** Reserve names with a small but real 0.0.1 that links to the public repo and has an honest README ("early development"). Never publish secrets or junk to a registry. Run `--dry-run` first.

## 2026-10-27 21:23 WAT — [go] Message state rules, Go version (supersedes the Rust enum rule)
**Context:** Project switched from Rust to Go.
**Learning:** Go has no enums that carry data, so the compiler won't stop invalid states like a "ready" message holding a stale consumer ID, or an ack on a message that isn't leased. Go also compiles data races without complaint. Correctness has to come from structure, tests and the race detector instead.
**Rule going forward:** Define a typed `State` (`type State uint8` with consts), and change state only through methods that check the current state and return an error on an invalid transition. Exactly one goroutine owns each queue's maps; nobody else touches them. Run every test with `-race`. Write table tests for every transition, including the ack-vs-lease-expiry race.

## 2026-10-27 21:23 WAT — [product] Go needs no package registry name
**Context:** Name reservation after the switch to Go.
**Learning:** Go modules are identified by their repository path (e.g. `github.com/relaymq/relaymq`), and pkg.go.dev indexes them automatically. There is no central name to claim. The crates.io reservation is no longer needed for this project.
**Rule going forward:** Secure the GitHub org `relaymq` (that *is* the Go package name) and the npm name `relaymq` for the TypeScript SDK. Skip crates.io.

## 2026-11-05 12:47 WAT — [go] Module path is github.com/mxnuchim/relaymq (supersedes the org-name note above)
**Context:** Manuchim decided to keep the repo on his personal GitHub account.
**Learning:** A Go module's path is its import path forever. Changing it later means rewriting every import and breaking anyone who depends on it. Personal-account modules are common (e.g. spf13/cobra, mattn/go-sqlite3).
**Rule going forward:** Use `go mod init github.com/mxnuchim/relaymq`. Every import uses that prefix. Don't move the repo without planning the module path change.

## 2026-11-05 18:57 WAT — [go] `go run` does not propagate your program's exit code
**Context:** Verifying that `relaymq <unknown>` exits 2 as intended.
**Learning:** `go run ./cmd/relaymq bogus` printed `exit status 2` to stderr but `$?` was **1**. `go run` is a wrapper process: it reports the child's status as text and exits 1 itself whenever the child is non-zero. Building the binary and running it directly gave the real code, 2.
**Rule going forward:** Never assert exit codes through `go run`. Build to a temp path (or use `go test`) when a test or script depends on the exact code.

## 2026-11-05 18:57 WAT — [go] A subcommand is not a flag, so `flag` is the wrong tool for it
**Context:** Choosing how to parse `relaymq version` with the standard library only.
**Learning:** The stdlib `flag` package parses `-version`-style options and stops at the first non-flag argument; it has no concept of subcommands (you have to hand-dispatch on `flag.Arg(0)` and build a second FlagSet per subcommand anyway). A plain `switch` on `os.Args[1:]` is shorter and clearer for this.
**Rule going forward:** Dispatch subcommands with a switch on `os.Args[1:]`. Reach for `flag` (one `flag.FlagSet` per subcommand) only once a subcommand actually takes options, e.g. `relaymq serve --port 7070`.

## 2026-11-05 19:04 WAT — [go] A struct containing a slice is not comparable, so == will not compile
**Context:** Asserting that Receive returns an empty Delivery: `if d != (Delivery{})`.
**Learning:** Go defines no `==` for slices (only against nil), so any struct with a slice field is non-comparable and `==` on it is a compile error — caught here by `go vet` before `go test`. `Delivery` has a `Body []byte`, so it can never be compared whole. Structs of only comparable fields (numbers, strings, bools, pointers, time.Time) compare fine, which is why `Stats` and `Event` were deliberately defined that way and can be asserted with a single `==`.
**Rule going forward:** Design small result/record structs out of comparable fields only, so tests can assert them with `==`. When a struct must carry a slice, compare field by field and use `bytes.Equal` for the slice. Never reach for `reflect.DeepEqual` just to dodge this.

## 2026-11-05 19:04 WAT — [go] Stub with zero values, not panic("TODO"), when the tests come first
**Context:** Handing over 28 failing tests against unimplemented method bodies.
**Learning:** A `panic` inside a test does not just fail that test — it tears down the whole test binary, so the first stub hit hides every other failure. Stubs returning zero values let all 28 tests run and report real assertion messages, which is what makes the suite usable as a specification. The cost is that a few tests pass for the wrong reason (here `TestReceiveOnEmptyQueue` passes because the stub returns `false` anyway), so a green test against a stub proves nothing until the body exists.
**Rule going forward:** In a test-first handoff, stubs return zero values. Note which tests pass spuriously so nobody reads them as evidence.

## 2026-11-05 19:04 WAT — [tooling] gofmt reformats code blocks inside doc comments
**Context:** An ASCII state diagram in the internal/queue package doc kept being reported by `gofmt -l`.
**Learning:** Since Go 1.19 gofmt also formats doc comments, including re-indenting the tab-indented blocks it treats as code. Hand-aligned ASCII art gets shifted. It is not a warning — the file is simply "unformatted" until gofmt rewrites it.
**Rule going forward:** Write the comment, then run `gofmt -w` and keep what it produces. Check diagrams still line up afterwards with `gofmt -d` rather than fighting it.

## 2026-11-05 19:05 WAT — [tooling] Two Stop hooks guard the journal, and they disagree on where it lives
**Context:** Finishing the M0 + M1a session. The project hook passed, then a second hook blocked the stop anyway.
**Learning:** There are two Stop hooks in play. The project's own `.claude/hooks/journal-guard.sh` checks `journal/EXECUTION.md` and was satisfied. A separate global hook, `~/.claude/hooks/work-logs.sh` (outside this repo, so it applies to every project), looks for `EXECUTION.md`, `LEARNINGS.md` and `INTERFACE.md` at the **repository root** and cannot see `journal/`. Updating the journal correctly therefore still blocked the session.
**Rule going forward:** Keep the canonical log in `journal/` as CLAUDE.md specifies, and keep three thin pointer files at the repo root so the global hook resolves. Never fork the content into two real copies — a second copy will drift and a future session will not know which is true. If the duplication becomes annoying, the fix is to edit the global hook to look in `journal/` first, not to move the journal.

## 2026-12-01 00:18 WAT — [go] Randomised map iteration can leak into user-visible ordering
**Context:** Implementing `ExpireLeases`, which finds expired leases by ranging over the `messages` map.
**Learning:** Go deliberately randomises map iteration order, so when two messages expire in the same sweep, appending them to the ready queue straight from the range loop gives a different delivery order on each run. The state machine would still be correct but no longer reproducible, and the FIFO-order test would flake intermittently rather than fail outright — the worst kind of bug to find later.
**Rule going forward:** Never let map iteration order reach anything observable. Collect into a slice, sort it (`slices.Sort`, since MessageID is an ordered type), then act. Ordering comes from the `ready` slice or from sorted IDs, never from ranging a map.

## 2026-12-01 00:18 WAT — [design] One helper per rule, shared by every caller of that rule
**Context:** Ack and Nack both validate a lease; Nack and ExpireLeases both decide requeue-vs-dead-letter.
**Learning:** Those are two rules with two callers each. Written inline they would be four copies, and the dead-letter branch is exactly the kind of thing that drifts: a later change to Nack silently disagrees with ExpireLeases, and the tests pass because each is tested separately. `leaseHeldBy` and `endLease` make the rule exist once.
**Rule going forward:** When two operations share a decision, extract it before writing the second copy. For this state machine specifically: any new operation that ends a lease calls `endLease`, and any new operation that needs a held lease calls `leaseHeldBy`.

## 2026-12-01 00:23 WAT — [go] Broadcast to many waiters by closing a channel, not by sending
**Context:** Waking every long-polling consumer when a message becomes available.
**Learning:** A buffered `chan struct{}` with a non-blocking send wakes exactly one waiter and silently drops the signal when nobody is parked yet. Neither is what a long-poll needs: eight idle consumers must all re-check the queue, and a publish that arrives a microsecond before a consumer parks must not be lost. Closing a channel is the only broadcast primitive Go has — every receiver sees it, immediately and repeatedly. So the actor keeps a `ready chan struct{}`, closes it to signal, and replaces it with a fresh one for the next round. A tiny mutex guards the pointer swap only, never queue state.
**Rule going forward:** For one-to-many wakeups use close-and-replace. Take the channel BEFORE the condition check, so a signal between check and wait is not lost. For one-to-one handoff a buffered send is fine.

## 2026-12-01 00:23 WAT — [go] A select with a ready channel and a closed channel picks randomly
**Context:** `actor.do` must refuse work once the actor is gone, not accept it.
**Learning:** Go's select chooses uniformly at random among ready cases. With a buffered command channel and an already-closed `closed` channel, both are ready, so a shut-down broker would accept roughly half the work sent to it — and that work would never run. The fix is a non-blocking pre-check of `closed` with a `default`, before the real select.
**Rule going forward:** When one select case must win, check it first in its own non-blocking select. Never rely on case order: select is random, not top-to-bottom.

## 2026-12-01 00:23 WAT — [go] Give each goroutine its own rand.Rand
**Context:** Consumers in the stress test choose randomly whether to ack, nack or abandon.
**Learning:** math/rand's top-level functions are safe for concurrent use but share one global source, so the sequence a goroutine sees depends on scheduling and a failure cannot be reproduced. Sharing one `*rand.Rand` across goroutines is worse: it is not safe at all and the race detector flags it.
**Rule going forward:** In concurrent tests, give each goroutine `rand.New(rand.NewSource(seed))` with a seed derived from its index. Reproducible, and race-free.

## 2026-12-01 00:23 WAT — [design] PROPOSED: PUT on a queue is create-or-get, not reconfigure
**Context:** `Broker.CreateQueue` on a queue that already exists.
**Learning:** Reconfiguring a live queue means mutating config that the owning goroutine is actively reading, and it raises a question with no obvious answer: what happens to messages already leased under the old timeout, or to a message on attempt 4 when the limit drops to 2? The safest default is for creation to be idempotent and never silently change a running queue's behaviour.
**Rule going forward:** `CreateQueue` creates if missing and otherwise returns the existing config with `created=false`; M2's PUT maps that to 201 vs 200. Marked PROPOSED — Manuchim decides whether reconfiguration is wanted later. If it is, it needs an explicit path and a decision about in-flight messages.

## 2026-12-01 00:27 WAT — [go] Don't set WriteTimeout on a server that long-polls
**Context:** Hardening http.Server for the broker.
**Learning:** `WriteTimeout` covers the whole period from the end of the request headers to the end of the response write, so it includes the time a long-polling receive spends parked waiting for a message. With `WriteTimeout: 15s` and `?wait=20s`, the connection dies before the handler can answer. `ReadHeaderTimeout` is the one that is safe to set: it only bounds how long a client may dawdle sending headers.
**Rule going forward:** On this server set `ReadHeaderTimeout` and leave `WriteTimeout` unset. Long-poll duration is bounded by `httpapi.MaxReceiveWait` instead, which keeps the cap in the handler where it belongs.

## 2026-12-01 00:27 WAT — [design] Refuse an unimplemented option, never ignore it
**Context:** `delay_ms` and `dedupe_key` are part of the M2 publish shape but only work from M3.
**Learning:** The tempting move is to accept and ignore them so the shape is "stable". But ignoring `delay_ms` means a caller who asked to hold a message back gets it delivered immediately, and nothing says so. That is a silent correctness bug in the caller's system, not in ours. A 501 with a clear message is honest and costs the caller one line.
**Rule going forward:** An accepted-but-ignored field is a bug. Either implement it or refuse the request with 501 and say which field.

## 2026-12-01 00:38 WAT — [go] Zero cannot mean both "unset" and "disabled"
**Context:** `BackoffBase: 0` has to mean "use the default 1s", but a user also needs a way to turn backoff off.
**Learning:** The usual `if cfg.X == 0 { cfg.X = Default }` pattern leaves no room for "deliberately off", because the zero value is already taken by "not specified". Using a negative value for "disabled" solves it, but then the broker's config resolution has to stop treating "not positive" as unset — `firstDuration` would silently replace -1 with the default and quietly re-enable the feature. That needed a second helper, `firstSignedDuration`, which only skips exact zeros.
**Rule going forward:** When a knob needs an explicit "off", negative means off, zero means unset, and every layer that resolves defaults must distinguish the two. A test asserts the negative survives resolution end to end.

## 2026-12-01 00:38 WAT — [design] Full jitter should not start at zero
**Context:** Choosing the jitter formula for retry backoff.
**Learning:** The commonly quoted "full jitter" is `random(0, d)`, which can return close to zero and turn the first retry into an immediate one — exactly what the backoff exists to prevent. Using `random(d/2, d)` keeps retries meaningfully spaced while still breaking up synchronised waves.
**Rule going forward:** Jitter in [d/2, d]. The function is injectable, so a caller who wants the textbook version can supply it, and the result is clamped to BackoffMax regardless of what the function returns.

## 2026-12-01 00:38 WAT — [design] Requeueing a dead message must reset its attempt count
**Context:** `RequeueDead` for the dead-letter endpoint.
**Learning:** A message is dead because `attempts >= MaxAttempts`. Sending it back to Ready without touching attempts means the very next failure dead-letters it again, so the operator's requeue accomplishes nothing and looks like a bug in the broker. Resetting attempts to 0 is what makes the operation mean "try this again properly".
**Rule going forward:** A manual requeue resets attempts and clears the recorded cause. A test asserts the revived message survives a failure instead of dying immediately.

## 2026-12-01 00:38 WAT — [process] Assert on every scripted edit, or it fails silently
**Context:** A batch of scripted edits to queue.go where the Queue struct change did not apply.
**Learning:** Several `str.replace` calls in one script, without asserting the target was found, meant one stale pattern (gofmt had reflowed the comment it anchored on) silently did nothing. The build then failed with ten confusing "undefined field" errors pointing at the consequences rather than the cause, and I had to go looking for which edit had not landed.
**Rule going forward:** Every scripted replacement asserts its anchor exists before replacing, and the file is written once at the end so a failed assertion leaves the file untouched. Anchor on code, not on reflowable prose comments.

## 2026-12-01 00:40 WAT — [process] Run the example script, do not just write it
**Context:** examples/curl.sh was written to demonstrate the late-ack conflict.
**Learning:** The script read correctly and the broker behaved correctly, but the step labelled "this is the rule that stops two workers both marking one job done" actually printed `not_leased`, not `wrong_consumer`. An expired lease now goes into retry backoff first, so for a couple of hundred milliseconds nobody holds the message and a late ack is refused for the duller reason. The demo was technically passing and pedagogically wrong, and only running it showed that.
**Rule going forward:** Every example in the README or examples/ is executed against a real broker before it is committed, and the actual output is read — not just the exit code. A doc that is subtly wrong is worse than no doc.

## 2026-12-02 18:23 WAT — [design] Retention would have silently broken the stress test's main assertion
**Context:** Adding `Config.Retention` so acked messages do not accumulate for the life of the process.
**Learning:** `Stats()` counted messages by walking the map, so pruning an acked message also decremented `Stats.Acked`. The stress test's central claim — that every published message ends up acked or dead exactly once — compares `Acked + Dead` against the number published. With pruning, that total would start shrinking under the test, and the strongest correctness assertion in the project would have become unreliable in a way that looks like flakiness rather than a design mistake.
**Rule going forward:** `Stats` is a tally of *outcomes*, not of records still in memory. A pruned ack is counted in `prunedAcked` and added back. Any future retention (dead letters, after persistence) must do the same. More generally: before making state disappear, check what was counting it.

## 2026-12-02 18:23 WAT — [design] The actor pattern is what made reconfiguration a non-problem
**Context:** PUT on an existing queue had been left as create-or-get, logged PROPOSED, because mutating config that a live goroutine is reading raised questions nobody had answered.
**Learning:** There was no race to solve. The config lives inside the queue, the queue lives inside one goroutine, and every operation reaches it as a command on that goroutine's channel. A reconfigure is just one more command, so it cannot interleave with an operation reading those settings. The only real question left was semantic — what happens to messages already in flight — and "forward-only" answers it: a consumer has already been told when its lease ends, and moving that deadline underneath it would make the promise a lie.
**Rule going forward:** When something looks like it needs new synchronisation, check whether it can be expressed as a command on the owning goroutine first. And separate "is this safe?" from "what should it mean?" — here the first question had no content and was hiding the second.

## 2026-12-02 18:23 WAT — [design] A listing endpoint runs on the queue's own goroutine, so its cost is everyone's cost
**Context:** `GET /dead` returned every dead message with its full body, in one response.
**Learning:** The obvious complaint is the response size. The real problem is where the work happens: building that listing is a command on the goroutine that owns the queue, so while it copies 50,000 payloads, every publish, receive and ack on that queue is queued behind it. A single operator curling a debug endpoint could stall a production queue. Paging and opt-in bodies are not politeness, they are a throughput property.
**Rule going forward:** Any new read endpoint is bounded before it ships — a page size and a cursor — and copies only what it returns. When adding anything to the actor's command path, ask what it costs the callers waiting behind it, not just the caller asking for it.

## 2026-12-02 18:23 WAT — [process] Write the test assertion as a sentence first
**Context:** A new test for forward-only reconfiguration.
**Learning:** I wrote `if got := after.Sub(before); got > -time.Minute == false`, which is a double negative wrapped in operator precedence. It failed, and the failure message ("not shorter than the old one") contradicted the delta it printed (-59m59s, which is obviously shorter), so the test looked like it had found a bug in the code rather than in itself. Several minutes went to reading the implementation before reading the assertion.
**Rule going forward:** State the condition the way you would say it out loud — "the new deadline must be far earlier" — then write that, and make the failure message print the number alongside what was expected of it. An assertion you have to parse is an assertion that will mislead you under pressure.

## 2026-12-04 09:42 WAT — [design] Durability: fsync per event or batched → group commit (supersedes the 2026-10-26 fsync rule)
**Context:** Durability milestone, open question 1. The 2026-10-26 rule said to default to an ~100ms fsync interval. The brief said a confirmation must follow durable bytes. Manuchim chose group commit.
**Learning:** The choice looked like durability *versus* throughput, but that was a false trade. One fsync makes everything written before it durable, so the actor can run every command already waiting in its channel, fsync once, then confirm them all. While that fsync runs, the next batch fills the buffered channel by itself. The batch size adapts to the load, so there is no timer to tune and no window in which a confirmed write can be lost. Measured: on this Mac a bare fsync is ~3ms p50 and ~11ms max (Go's `File.Sync` is `F_FULLFSYNC` on darwin), and 1,000 concurrent publishes took 35 fsyncs in one test run. The cost is one fsync of latency for a single sequential client.
**Rule going forward:** Confirm only after fsync, always. To make the disk faster, batch inside the owner's loop; never confirm early. The interval rule from 2026-10-26 is superseded. If a "fast but lossy" knob is ever wanted, it must be opt-in and named for what it gives up.

## 2026-12-04 09:42 WAT — [design] Durability: one log per queue, not one per broker
**Context:** Durability milestone, open question 2.
**Learning:** A single broker-wide log would need a lock (every queue's goroutine appends to it), and compaction would need a consistent cut across all queues, which means sequence numbers per queue to stop a snapshot double-applying events written during it. Per-queue logs need none of that. The actor already owns the queue, so it owns the log, and nothing can append between taking a snapshot and retiring the old file, because the only appender is busy compacting. The actor pattern removed the hard part again, as it did for reconfiguration (2026-12-02).
**Rule going forward:** Persisted state follows the same ownership as in-memory state: one owner per queue. Queue directory names are the queue name in hex. Never use a user-supplied string as a path component, both because of `..` and `/` and because macOS's default filesystem is case-insensitive.

## 2026-12-04 09:42 WAT — [design] Durability: truncate a torn tail, refuse on damage anywhere else
**Context:** Durability milestone, open question 3.
**Learning:** The two kinds of damage mean different things. A partial final record is what a crash mid-append leaves. It was never fsynced, so it was never confirmed, and dropping it loses nothing a client was promised. A bad record with good records after it hit data that *was* confirmed, so carrying on would silently lose acknowledged work, and refusing is the only honest answer. One case is ambiguous: a corrupted length field near the end that runs past EOF looks exactly like a torn write. Putting the length under the CRC catches it whenever the claimed payload fits. A record whose checksum is valid but whose JSON won't decode is refused, not truncated: the checksum proves those are the bytes that were written.
**Rule going forward:** Recovery may discard only what was never confirmed. When the evidence can't separate "never confirmed" from "confirmed and damaged", refuse, leave the files untouched, and say which file, which byte offset and what the operator can do.

## 2026-12-04 09:42 WAT — [go] time.Time round-trips as the same instant but not as an equal value
**Context:** Making replayed events compare equal to the originals.
**Learning:** `==` on `time.Time` compares the wall time, the monotonic reading *and* the `*Location` pointer. A time from `time.Now()` carries a monotonic reading and `Local`; the same instant read back from JSON or from unix nanoseconds has neither. So the instants match but the values aren't equal, and `Event` (compared with `==` throughout the tests) would stop comparing. It also leaked into the API: a live `lease_deadline` printed `+01:00` while a replayed `dead_since` printed `Z`.
**Rule going forward:** Persist times as unix nanoseconds and decode them to UTC. Normalise with `t.Round(0).UTC()` before comparing state. Render every time on the wire as UTC. (The one unrepresentable instant is exactly the unix epoch, because 0 encodes the zero time.)

## 2026-12-04 09:42 WAT — [go] Body must not be a JSON string
**Context:** The published event now carries the message body, as a `string` so `Event` stays comparable.
**Learning:** `encoding/json` silently replaces invalid UTF-8 in a `string` with U+FFFD. A binary payload written to disk as a JSON string would come back altered, with no error. The on-disk record therefore uses `[]byte`, which encodes as base64, and the wal test round-trips a non-UTF-8 body.
**Rule going forward:** Payload bytes are `[]byte` in anything that serialises, even when the in-memory type is a string.

## 2026-12-04 09:42 WAT — [systems] A failed fsync poisons the log; never retry it (fsyncgate)
**Context:** Deciding what the broker does when `Sync` returns an error.
**Learning:** After a failed fsync, Linux (and others) may already have dropped the dirty pages and cleared the error, so a second fsync can return success while the data never reached the disk. PostgreSQL found this in 2018. Retrying gives false confidence. And the queue's memory already holds the change, so memory and disk disagree.
**Rule going forward:** The first write or fsync failure poisons that queue's log. Every later operation on that queue, reads included, gets `ErrStorage` (HTTP 503) until restart, which replays what is really on disk. Other queues keep working.

## 2026-12-04 09:42 WAT — [go] A command sent by value cannot carry its result back
**Context:** Group commit needs to tell each caller whether its batch's fsync succeeded.
**Learning:** I added `err` to `command`, set `batch[i].err` in the actor, and closed `done`. But `commands` was a `chan command`, so the actor held a *copy*. The caller's `err` would have stayed nil forever and a failed fsync would have reported success. I caught it reading the code back before running anything. The fsync-failure test would have caught it too.
**Rule going forward:** If the receiver of a channel message must write a result the sender reads, send a pointer, or reply on a channel. The `close(done)` happens-before `<-done`, which makes the pointer write safe to read.

## 2026-12-04 09:42 WAT — [go] http.Server.Shutdown can wait 5 seconds for a connection that never sent a request
**Context:** A restart test took 0.07s or 5.9s, at random. The fsync benchmark had already ruled out the disk (11ms max).
**Learning:** `Server.Shutdown` waits for active connections. It counts a connection in `StateNew` (accepted, no request read yet) as active until it is 5 seconds old. The default `http.Transport` sometimes dials a spare connection while waiting for an idle one, then parks it unused, so the server sees a `StateNew` connection and Shutdown stalls 5 seconds. The broker was fine; the test client caused it. Real clients can cause the same 5-second wait on a real shutdown, which is still inside the 10s grace.
**Rule going forward:** Tests that start and stop servers use a client with `DisableKeepAlives: true`. A delay of almost exactly 5 seconds in shutdown means look for a `StateNew` connection before blaming the code.

## 2026-12-04 09:42 WAT — [process] Verifying a live broker: wait for /healthz, and never hide curl's status
**Context:** A kill -9 check showed one message fewer than expected. It looked like lost data.
**Learning:** It wasn't. The wal held contiguous IDs, and the "missing" publish had never reached the broker. `sleep 0.5` was not long enough for the restarted broker to recover and listen, and `curl -s -o /dev/null` hid the refused connection. Reading the wal records directly settled it in a minute; the ID sequence was the proof.
**Rule going forward:** In verification scripts, wait with `until curl -sf …/healthz`, never a fixed sleep, and print every request's status code. When something looks lost, check whether the ID sequence has a gap before suspecting the storage.

## 2026-12-04 09:42 WAT — [process] examples/curl.sh had a latent race between two lapsing leases
**Context:** The first run of the example against a durable broker showed `not_leased` where the demo promises `wrong_consumer`.
**Learning:** The requeue step had worker-3 receive the revived message and never ack it, so its lease lapsed about when the deliberately abandoned message's did. Which one the next consumer got depended on the sweep tick and on jitter, so the demo was flaky before durability; the fsync latency just made the bad order likelier. The fix also makes the demo better: worker-3 acks the revived message, which shows the requeue working end to end.
**Rule going forward:** A demo that relies on a lease expiring has to make sure no other lease is about to lapse. Run the example several times after any change that shifts timing.

## 2026-12-04 10:15 WAT — [design] Stream an event only after its fsync, or seq stops meaning anything
**Context:** The actor numbers events as the queue emits them, and the obvious place to fan them out to viewers was the same sink.
**Learning:** An event emitted but not yet fsynced can be erased by a crash. A viewer would then have seen something that never happened, and after the restart the same seq would be handed to a different event. The actor now collects the batch's events in `pending` and publishes them only after `sync` succeeds; on failure they are dropped unseen. `TestOnlyDurableEventsAreStreamed` fails if the publish moves before the commit (checked by mutation).
**Rule going forward:** Anything observable outside the actor (responses, streams, the user's event sink) happens after the batch's fsync, never before.

## 2026-12-04 10:15 WAT — [go] A streaming handler holds up every server shutdown, in tests too
**Context:** Wiring SSE into the binary and into httptest servers.
**Learning:** `http.Server.Shutdown` waits for active requests, and `httptest.Server.Close` waits for every handler to return. A stream's handler never returns on its own, so both wait: the binary took the full 10s grace and then reported an error (I confirmed this by removing the wiring and watching `TestShutdownIsPromptWithAnEventStreamOpen` fail at 10.5s). The fix is `srv.RegisterOnShutdown(api.CloseStreams)`, which runs as Shutdown begins, and in tests calling `CloseStreams` before `srv.Close()`.
**Rule going forward:** Every long-lived handler must select on a server-owned "done" channel as well as `r.Context()`. The request context is not cancelled by `Shutdown`, only by the client leaving.

## 2026-12-04 10:15 WAT — [process] Testing a slow consumer means actually not reading, and outrunning the socket buffers
**Context:** The HTTP test for "a viewer that falls behind is disconnected" kept seeing a healthy stream.
**Learning:** The test's background reader drained the socket as fast as events arrived, so the viewer was never slow. Even with the reader paused, the kernel's socket buffers (several MiB on loopback) absorb small events, so the handler never blocks and the subscription buffer never fills. The test now pauses its reader after the opening block, sets `SubscriberBuffer: 2`, and publishes 24 bodies of 900 KiB (about 21 MiB); 16 was enough on this Mac but with little margin for Linux's larger buffers.
**Rule going forward:** To test back-pressure over TCP, stop the reader explicitly and send more bytes than the socket buffers can hold. Counting events is not enough; count bytes.

## 2026-12-04 10:15 WAT — [go] A config read outside the actor was a data race the race detector had not hit yet
**Context:** Adding `Snapshot` to the broker, I reread `QueueConfigOf`.
**Learning:** It read `a.config` without holding `b.mu`, while a reconfigure writes it under the lock. No test happened to interleave them, so `-race` never reported it. It now reads under `b.mu.RLock`. The new `Snapshot` reads the stats and the seq in one actor command, so the two always describe the same moment.
**Rule going forward:** Actor fields are read either inside an actor command or under the lock that guards their writes. A clean `-race` run proves only the interleavings it happened to see.

## 2026-12-04 10:56 WAT — [web] EventSource throws away the comment that says why a stream ended
**Context:** Designing the UI's stream client for m6.
**Learning:** The broker ends every stream with a comment line naming the reason (`: dropped: …`, `: the broker is shutting down`, `: the server is shutting down`). `EventSource` silently discards comment lines and only fires `error`, so a client built on it cannot tell "you fell behind, resync now" from "the broker is restarting, wait". It also gives no control over the reconnect delay, so there is no countdown to show.
**Rule going forward:** The UI reads `/v1/events` with `fetch` and a `ReadableStream`, through its own SSE parser (`web/src/data/sse.ts`). Its tests run every case at several chunk sizes, including a `\r\n` split across two chunks.

## 2026-12-04 10:56 WAT — [web] A browser allows six connections per host, and the stream is one of them
**Context:** Planning failure simulation, where the browser plays producers and consumers.
**Learning:** Over HTTP/1.1, which is what the broker speaks (Go serves HTTP/2 only over TLS, and browsers do not use h2c), Chrome opens at most 6 connections to one host. The event stream holds one forever. Five simulated consumers each long-polling `receive?wait=20s` would take every other slot, and the UI's own fetches (dead letters, snapshots, resyncs) would queue behind them, so the app would freeze for no visible reason.
**Rule going forward:** In-browser simulation never long-polls. It uses `wait=0` and a request pool capped at 3 in flight, which leaves two connections for the UI.

## 2026-12-04 10:56 WAT — [go] `./...` walks into web/node_modules
**Context:** Adding a Node project under the Go module.
**Learning:** Go skips directories that start with `.` or `_` and those named `testdata`, but not `node_modules`. The npm package `flatted` ships a `.go` file, so `go list ./...` picked up `github.com/mxnuchim/relaymq/web/node_modules/flatted/golang/pkg/flatted`, and the gate would have vetted and tested third-party code. A nested `go.mod` is a module boundary that `./...` does not cross.
**Rule going forward:** `web/go.mod` stays, with a comment saying why. The Makefile's gofmt check uses `git ls-files '*.go'`, so it only ever sees our own files.

## 2026-12-04 10:56 WAT — [process] A cleanup `rm -rf "$tmp"` is refused by the safety check, so design it out
**Context:** The stale-bundle check built into `mktemp -d` and removed it in a trap.
**Learning:** The harness refuses an `rm -rf` whose target is a shell variable it cannot resolve, and it also refused a later heredoc-heavy command it could not parse (containing `$$` and backticks), even though that one deleted nothing. Neither command ran at all.
**Rule going forward:** Do not delete in scripts when a tool can overwrite instead. The stale check builds into a fixed, gitignored `web/.stale-check/dist`, which Vite empties itself. Write files that contain Makefile `$$` or backticks with the Write tool, not a shell heredoc.

## 2026-12-04 10:56 WAT — [web] requestAnimationFrame stops in a hidden tab, and an rAF-batched inbox then grows without bound
**Context:** Batching incoming events into one React render per frame.
**Learning:** Browsers pause rAF entirely in background tabs, but the stream keeps delivering. With rAF as the only flush trigger, a tab left in the background at 2,000 events/s would accumulate an unbounded inbox and then apply it all in one enormous frame when it came back.
**Rule going forward:** The store flushes on rAF when the page is visible and on a 250ms timer when `document.hidden`. Every buffer in the data layer has a stated cap (`MAX_PENDING`, `MAX_TRACKS_PER_QUEUE`, the 10,000-event ring).

## 2026-12-04 11:08 WAT — [go] A real `dropped` ending needs the reader to be slow at the socket, not in user space
**Context:** Recording a fixture in which the broker drops a slow SSE subscriber.
**Learning:** Reading slowly from a normal connection does not reliably trigger a drop: the kernel's receive buffer (hundreds of KB on macOS) absorbs the backlog, so the broker's per-subscriber buffer never fills. Setting `SO_RCVBUF` to 2048 on the dialled connection before the request makes TCP back-pressure reach the broker within a second under loadgen. A second trap: after `http.ReadResponse`, the body is chunked, so the raw bytes must be read through `res.Body` (the chunked decoder), not the `bufio.Reader` underneath, or the fixture contains chunk-size lines.
**Rule going forward:** To test back-pressure, shrink the socket buffer (`tools/fixtures`, the `dropped` scenario). Always read HTTP bodies through `res.Body`.

## 2026-12-04 11:08 WAT — [web] After an in-memory restart, "your queues came back" is a lie
**Context:** The toast shown when the client notices the broker restarted.
**Learning:** The first version always said the queues came back from disk. A memory-mode broker restarts empty: its snapshot lacks queues the tab knew, or reports a lower `seq` for a queue that was recreated. The recorded `memory-restart` fixture caught it, because the reducer test asserted the queues were removed while the toast copy claimed they were intact.
**Rule going forward:** The reducer records what each catch-up removed or reset (`conn.lastCatchUp`), and the restart notice is worded from that record, never assumed. Every message the UI shows about state must come from state.

## 2026-12-04 11:08 WAT — [web] `contain: strict` gives an element zero height unless its parent sizes it
**Context:** The dev event inspector's virtualized list rendered no rows.
**Learning:** `contain: strict` includes size containment, so the element's height no longer comes from its content. Inside a flex column with no explicit size, it collapsed to 0px, the virtualizer computed zero visible rows, and nothing rendered, with no error.
**Rule going forward:** `VirtualList` takes a `style` prop; callers give it a definite size (`flex: 1; min-height: 0` in a flex column, or a fixed height). If a virtual list is empty, check its measured height first.

## 2026-12-04 12:45 WAT — [web] A CSS transform on an SVG element repaints; on an HTML element it composites
**Context:** The first frame-rate measurement of the overview under 2,500 events/s was 51.7fps. The CPU profile was dominated by `(program)`, Chrome's own rendering work, not by script.
**Learning:** The sparklines slid by animating `transform` on an SVG `<g>`. Chrome does not composite transforms on SVG child elements, so every sparkline repainted its whole SVG on every frame, forever. The same animation on an HTML `<div>` wrapping the SVG runs on the compositor. Separately, notifying React on every flush at 60Hz cost about 140ms/s of script, style and layout for numbers nobody can read that fast. With both fixed: 59.1fps, p95 16.8ms, and main-thread work fell from 736 to 408ms/s.
**Rule going forward:** Animate HTML elements only, never SVG children. Views are notified at most every `VIEW_NOTIFY_MS` (100ms), and only the canvas gets every frame. `make perf` with `RELAYMQ_PERF_PROFILE=1` prints the hottest functions, and the perf spec reports Chrome's script, style and layout milliseconds per second. Measure before guessing.

## 2026-12-04 12:45 WAT — [web] `animation-fill-mode: both` freezes the transform that hover wants to change
**Context:** Cards and consumer chips enter with a rise animation, and lift on hover.
**Learning:** With `both` (or `forwards`), the finished animation keeps applying its final keyframe's `transform`. That overrides the `:hover` transform, so the lift silently never happens. `backwards` applies the first keyframe during the stagger delay, which is all the entry needs, and lets go when the animation ends.
**Rule going forward:** Entry animations on anything interactive use `animation-fill-mode: backwards`.

## 2026-12-04 12:45 WAT — [web] Measuring an element whose size you set from the measurement locks in the first guess
**Context:** At 1280px the flow view's consumer column was clipped off the right edge.
**Learning:** The topology measured its stage with a ResizeObserver and set the stage's `min-width` from the layout. The first layout used a 1,032px guess, so the stage became 1,032px, the observer reported 1,032px, and the layout never shrank to the 984px it actually had. The e2e check passed anyway, because it compared the panel to the window, not the nodes to the panel.
**Rule going forward:** Measure the container (the scroller), never the thing sized from the measurement. Layout tests assert that the last node fits inside its panel.

## 2026-12-04 12:45 WAT — [go] Against a durable broker, one consumer does about 13 messages a second
**Context:** An e2e test drove 600 messages/s with 2 consumers per queue and expected busy delivery edges. Run alone against a memory broker, loadgen kept up easily.
**Learning:** A durable broker answers each receive and each ack only after its fsync (DECISIONS, "Group commit"). On macOS that is `F_FULLFSYNC`, so one sequential consumer pays two fsyncs per message and manages about 13 a second. With 24 consumers per queue, group commit batches them and 600/s is easy. This is the documented cost of the design, not a bug, but it makes "the consumer is slow" look like "the UI shows nothing".
**Rule going forward:** Load tests against a durable broker use a realistic consumer fleet (24 per queue). When throughput looks wrong, first check whether the broker is durable or in memory.

## 2026-12-04 12:45 WAT — [web] A headless Chromium stall under heavy machine load looks like a hung page
**Context:** One e2e run failed with `page.goto` waiting 147s for the load event. The trace showed the HTML served in 3ms and the CSS and JS requests never answered.
**Learning:** The broker was not at fault: 400 concurrent asset requests against a fresh binary all answered in under a second. The same suite passed in 33s right after. The machine's load average was 9 at the time.
**Rule going forward:** Before debugging a hung e2e page, check the trace's network log and hit the server directly. Do not run perf measurements and other heavy work at the same time.

## 2026-12-04 14:19 WAT — [web] A cached selector that reads a prop keeps showing the old prop's value
**Context:** The queue e2e test opened `#/q/no-such-queue` right after viewing a real queue. The page kept the real queue's name, counts and messages. Earlier, switching the drawer from message #3 to #5 showed #3's "Done" for a moment, then went blank.
**Learning:** `useStore` caches a selector's result until the store's state object changes. `useStore((st) => st.queues.get(queue))` closes over the `queue` prop. When only the prop changes, the state hasn't, so the cache returned the old queue. Its optional `key` argument existed for exactly this, but nothing made anyone pass it. Fourteen call sites read a prop or the time, and only three passed a key. One more stale value was in the top bar's events/s, which only updated when the store did.
**Rule going forward:** `useStore(select, deps, isEqual?)` takes a deps array, like `useMemo`. ESLint checks it: `react-hooks/exhaustive-deps` with `additionalHooks: "^useStore$"`. I checked that the rule fails a missing `queue`. Any new store hook that caches on state must take deps in the second position, so the lint rule can see them.

## 2026-12-04 14:19 WAT — [web] Changing a running CSS animation's duration or keyframe variable makes it jump
**Context:** The lease and backoff countdown bars each drain with one linear CSS animation. Its `--from` (the fraction left) and `animation-duration` (the time left) were recomputed on every one-second render.
**Learning:** When a running animation's duration changes, the browser recomputes its progress as elapsed time over the new duration. When a custom property used in its keyframes changes, the keyframes change under it. Either way the bar jumps once a second.
**Rule going forward:** Freeze an animation's inputs when it mounts (`useState(() => …)`), and key the element on what should restart it (here, the deadline).

## 2026-12-04 14:19 WAT — [web] Under vitest's jsdom environment, `import.meta.url` is not a `file:` URL
**Context:** The first component test that loaded a recorded fixture failed with `ENOENT: /fixtures/late-join.json`.
**Learning:** `new URL("../../fixtures/x.json", import.meta.url)` works in the node environment. Under jsdom, the module URL resolves against the jsdom page, so the path loses its directory.
**Rule going forward:** Test helpers resolve files from `process.cwd()` (vitest's root, `web/`), not from `import.meta.url`.

## 2026-12-04 16:15 WAT — [web] AnimatePresence `mode="popLayout"` breaks under our CSP, and the exit never finishes
**Context:** In the dead-letters e2e test, a requeued row left the accessibility tree but its element stayed in the DOM, so `toHaveCount(0)` timed out. Once the hang was fixed, the console showed "Applying inline style violates … style-src 'self'".
**Learning:** `popLayout` takes the leaving element out of flow by injecting a `<style>` element with its measured size and position. The page's Content Security Policy (`style-src 'self'`, set by the Go server) blocks injected style elements. Setting `element.style` from script is CSSOM and allowed, so ordinary Motion animations are fine. `popLayout` also needs its direct child to forward a ref to the DOM node; a function component that drops `ref` (a plain prop in React 19) leaves the measurement empty.
**Rule going forward:** Don't use `mode="popLayout"`. Use the default mode with `layout` on the siblings: the row leaves first, then the gap closes with transform animation. Every e2e test asserts no console errors, which is how CSP violations surface.

## 2026-12-04 16:15 WAT — [web] Playwright's `getByRole` name matching is a substring match
**Context:** `getByRole("button", { name: "Requeue message 4" })` found nothing usable on a page that also had "Requeue message 40" to "49".
**Learning:** A string `name` matches case-insensitively as a substring unless `exact: true` is given. Scoped locators (inside one row) hid this until a page-wide lookup was made.
**Rule going forward:** Page-wide role lookups by a name that ends in a number use `exact: true`, or are scoped to the row's test id.

## 2026-12-04 16:15 WAT — [web] The broker emits an event before it answers the request that caused it
**Context:** A test folded the recorded stream "up to the requeue's 204" and expected the requeued message to still be dead. It was already gone.
**Learning:** The broker publishes `requeued` on the queue's goroutine before the HTTP handler writes 204. So a stream reader can see the event before the requester sees its answer. The UI must handle both orders: event first, then answer; or answer first, then event. The dead-letter reducer is tested for both.
**Rule going forward:** In fixtures, line API answers up with the moment a request was sent (the mark before it), not the moment it was answered. In the UI, an action's answer and its event may arrive in either order.

## 2026-12-04 16:15 WAT — [env] A laptop asleep on battery looks exactly like a hung test run
**Context:** Several e2e runs this afternoon "hung" for 5 to 37 minutes at about 0% CPU, before any test started. Once, tests failed with "broker did not start". I suspected macOS checking new binaries (syspolicyd), then `go build`. Timing global setup's steps put 1,149.88s on `go build ./cmd/relaymq`, which takes about 1s from a shell.
**Learning:** `pmset -g log` showed the Mac on battery, entering sleep at 15:50:31 for 1,154 seconds. Every process stops, so wall-clock time passes while nothing runs. A foreground `sleep 20` also "took" over 2 minutes. The m6.3 entry "A headless Chromium stall under heavy machine load" (12:45) was very likely the same thing. This supersedes its explanation.
**Rule going forward:**
- Run long unattended commands (the gate, e2e, perf) under `caffeinate -i`.
- When a run is slow at near-zero CPU, check `pmset -g log | grep -E " Sleep | Wake "` before debugging code.
- e2e global setup logs each step's wall time to `web/.stale-check/e2e/setup.log`, and warns past 30s.
- Never record performance numbers from a run that spanned a sleep.

## 2026-12-07 09:34 WAT — [web] A menu that closes on every scroll closes under a pointer click
**Context:** The simulated consumer's menu opened from the keyboard and worked. Opened with a mouse click, it vanished before an item could be clicked. Playwright reported "element is not stable", then "not visible".
**Learning:** The menu hid itself on any `scroll` event, caught in the capture phase so that it covered every scroller. A pointer click on an item first scrolls whatever is needed to bring the item into view (Playwright does this, and so do real pages with scroll anchoring or smooth scrolling). That scroll closed the menu before the click landed. The keyboard path never scrolled.
**Rule going forward:** An anchored popup follows its anchor on scroll (re-place it in a rAF) and closes only once the anchor has left the viewport. Never close on scroll alone.

## 2026-12-07 09:34 WAT — [web] A native popover escapes paint containment, but brings UA styles that centre it
**Context:** The flow's stage uses `contain: layout paint`, and its panel has `overflow: hidden`, so a menu drawn inside a lane was clipped at the bottom lane.
**Learning:** An element with `popover` is drawn in the top layer when shown: no ancestor's clipping, containment or transform applies, and its containing block is the viewport. It also gives light dismiss and Escape for free. The UA stylesheet sets `inset: 0; margin: auto` on popovers, which centres them, so a popover placed by script needs `inset: auto; margin: 0` before its `left` and `top` mean anything.
**Rule going forward:** Popups anchored inside clipped or contained regions use `popover="auto"` positioned from the anchor's rect, with the UA inset and margin reset. Closing restores focus to the anchor when focus would otherwise be left nowhere.

## 2026-12-07 09:34 WAT — [test] "Failed to fetch" after a test failed was the fixture killing the broker
**Context:** The first simulation e2e run showed a "Simulation stopped: the broker stopped answering" toast, and a logged run caught five `TypeError: Failed to fetch` in 200ms. The trace's network log had no failed simulator request.
**Learning:** The failures came after the test had already failed (the menu bug above, then a 60s timeout). When a test ends, its fixtures are torn down, and the broker fixture SIGKILLs the broker while the page is still open. The simulation then did exactly what it should: five network failures in a row, then stop and say so. The error-context snapshot is captured late enough to show that.
**Rule going forward:** When a failed browser test shows a disconnected or stopped state, compare its timestamps with the test's first error before debugging it. The first error is the bug; what follows it may be teardown.

## 2026-12-07 09:34 WAT — [test] Awaiting a call that makes several faked round trips hangs forever
**Context:** Every simulator engine test timed out at 5s, then at 60s with a longer timeout. `start()` was awaited after `advanceTimersByTimeAsync(5)`.
**Learning:** The fake broker answers each call after a faked `setTimeout`. `start()` makes two round trips when the queue is new (list, then create), so advancing time by one latency resolves the first and leaves the second waiting on a timer that will never fire on its own. Awaiting it then blocks the test forever.
**Rule going forward:** With fake timers, await an async call through a helper that steps time until the promise settles (`settle()` in `engine.test.ts`), never by advancing a guessed amount first.

## 2026-12-07 09:34 WAT — [web] The browser logs every 4xx fetch response as a console error, even when the code expects it
**Context:** Starting a simulation asked `GET /v1/queues/sandbox` and created the queue on 404. The test that asserts no console errors failed on "Failed to load resource: 404".
**Learning:** Chrome logs a failed resource load for any 4xx or 5xx response, whether or not the page handles it. The e2e rule "no console errors" therefore also forbids expected 404s.
**Rule going forward:** Where "not found" is an expected answer, ask a question whose answer is a 200: here, the queue list. Expected refusals that cannot be avoided (a forced 500, a 409 race) are filtered by status in that test only.

## 2026-12-07 09:58 WAT — [web] An aria-label that replaces visible text fails Label in Name
**Context:** axe flagged `label-content-name-mismatch` on the flow's queue node, its dead tray and the simulated consumer chips. Each had a helpful `aria-label` ("emails: 8 ready, …") that did not start with the words on screen.
**Learning:** `aria-label` replaces the element's content as its accessible name. A voice-control user says the words they see ("click emails"), and if the name does not contain them, nothing matches. A longer, better-worded label is worse than the plain visible text. Computed names also put spaces between flex children ("emails : 8 ready , …"), so a test that matches a name needs `\s*` around punctuation.
**Rule going forward:** Never put an `aria-label` on an element with visible text. Build the name from the visible content plus `sr-only` spans for what the eye gets from layout. Match names in tests with patterns that ignore spacing around punctuation.

## 2026-12-07 09:58 WAT — [test] axe measures colour contrast mid-animation
**Context:** The first axe run failed colour contrast on text that passes when it is at rest (checked in `tokens.test.ts`).
**Learning:** axe reads the computed colours at the moment it runs. Text that is fading in has a lower opacity then, so its contrast is lower. Entering panels and toasts were caught partway through.
**Rule going forward:** Before an axe check, wait for the page's finite animations to finish (`document.getAnimations()` with a finite end time, then `.finished`). Infinite ones (the live dot, spinners) are left running.

## 2026-12-07 09:58 WAT — [web] Reduced-motion gaps hide in `@starting-style`, script animations and plain transitions
**Context:** The CSS had a `prefers-reduced-motion` block for every keyframe animation, and the screens looked still. A check that lists `document.getAnimations()` and compares transforms between keyframes still found three moving things.
**Learning:**
- An `@starting-style` rule is the start of a transition, so a transform in it slides even when the element's own animation is switched off.
- An animation started from script (`element.animate`, here the connection halo) ignores the stylesheet's media query.
- A `transition` on a property that changes (the flow's dots) is an animation too, and needs its own `transition: none`.
**Rule going forward:** Test reduced motion by listing running animations and transitions under the emulated preference, not by looking. Every script-started animation checks `matchMedia('(prefers-reduced-motion: reduce)')` itself.

## 2026-12-12 08:48 WAT — [go] "listening" was logged before the port was bound
**Context:** While adding the startup banner. `run()` logged "relaymq listening" inside the goroutine, then called `srv.ListenAndServe()`.
**Learning:** `ListenAndServe` binds and serves in one call, so anything printed before it is printed before the bind succeeds. With the port taken, the output said "listening" and then "listen on :7070: address already in use". Calling `net.Listen` first and then `srv.Serve(ln)` makes the announcement true, and lets it print the real port (`:0`). `Serve` closes the listener when it returns, even when `Shutdown` ran before it started, so nothing leaks.
**Rule going forward:** Bind with `net.Listen` before announcing a server, then hand the listener to `Serve`. `TestListenFailureExitsWithAnError` now checks that a failed bind never says "listening".

## 2026-12-12 08:48 WAT — [go] Detecting a terminal with only the standard library
**Context:** The banner must appear only for a person, not in log files, and Go is stdlib-only here (no `golang.org/x/term`).
**Learning:** `os.File.Stat()` on a TTY reports `os.ModeCharDevice`. A regular file and a pipe do not. It cannot tell a serial port from a terminal, but a wrong answer only changes how the output looks. To test a TTY by hand on macOS, `script -q out.txt ./relaymq` runs the program under a pseudo-terminal and records its output, escape codes included.
**Rule going forward:** Choose human or machine output with `isTerminal(stderr)` (in `cmd/relaymq/banner.go`). Respect `NO_COLOR` and `TERM=dumb`. Verify a TTY's output with `script` and `cat -v`.

## 2026-12-12 09:06 WAT — [go] Deleting a durable queue: rename to a tombstone, fsync, then remove
**Context:** Adding `DELETE /v1/queues/{name}`. A queue is a directory holding its log.
**Learning:** `os.RemoveAll` deletes file by file. A crash midway leaves part of the log, and the next Open would read it as corrupt and refuse to start: a failed delete would take the whole broker down. Renaming the directory is atomic. Renaming it to `<hex>.deleted`, which is not valid hex and so never loaded, and fsyncing the parent directory makes the delete durable in one step. The files can then be removed at leisure, and Open removes any leftovers.
**Also:** a request racing a delete must not be told "the broker is shutting down". The actor now records why it stopped (`deleted`), so callers get `ErrQueueNotFound` (404). A publish, whose command never ran, retries into a fresh queue.
**Rule going forward:** Any multi-file removal on disk goes through an atomic rename to a name startup ignores, with the parent directory fsynced, before the files are removed.

## 2026-12-12 09:06 WAT — [test] "Check it is busy, then act" in a browser test races the app
**Context:** The simulation e2e test failed once in three runs: no `lease_expired` from the crashed sim-1.
**Learning:** The test waited for the panel to say "Working on #N", then crashed sim-1. The panel updates up to 500ms late, and pressing through the menu takes a few hundred ms more, so a job of 1.5–2.5s could finish in between. sim-1 then crashed holding nothing, so there was no lease to expire. The panel hid this, because it always said "abandoned its lease".
**Rule going forward:** When a test needs a precondition at the moment of an action, check the action's real result afterwards and retry if needed, instead of trusting a check made before it. Make the UI say what actually happened, which also gives the test something to read.

## 2026-12-12 09:44 WAT — [node] `removeAllListeners("exit")` silently removed someone else's waiter
**Context:** `startBroker()` in `npm/relaymq/src/broker.ts`. Every test using it hung at `stop()`.
**Learning:** After the broker was ready, the code called `child.removeAllListeners("exit")` to drop its own early-exit handler. That also removed the listener `stop()` had added to learn the process had ended, so `stop()` never resolved. Node gives no warning: the event fires, and nobody is listening.
**Rule going forward:** Remove only listeners you added, by reference (`off(event, fn)`). Never `removeAllListeners` on an emitter you share with other code.

## 2026-12-12 09:44 WAT — [node] A launcher must not forward SIGINT to the process it runs
**Context:** `npm/relaymq/bin/relaymq.js` runs the Go broker as a child process for `npx relaymq`.
**Learning:** Ctrl-C makes the terminal send SIGINT to the whole foreground process group: npx, the launcher, and the broker. A launcher that also forwarded SIGINT made the broker see two, and the broker treats a second SIGINT as "force quit", which skipped the graceful drain and compaction. SIGTERM and SIGHUP come from a single sender (systemd, a supervisor, a closed terminal), so those must be forwarded.
**Rule going forward:** A wrapper process ignores SIGINT, forwards SIGTERM and SIGHUP, and exits with the child's code, or `128 + signal number`.

## 2026-12-12 09:44 WAT — [npm] `npx --no pkg --flag` hands `--flag` to npm, not to the package
**Context:** The smoke test ran `npx --no relaymq --addr 127.0.0.1:0` (with `--no` meaning "never prompt to install"). npm 11 warned "Unknown cli config --addr", and the broker got `127.0.0.1:0` as a command.
**Learning:** With an npm option before the package name, npm keeps parsing the options that follow as its own. The plain form, `npx relaymq --addr …`, passes everything after the package name through, and it does not prompt when the package is installed locally. `npx --no -- relaymq --addr …` also works.
**Rule going forward:** Document and test `npx relaymq <flags>`. If an npx option is needed, end npm's options with `--`.

## 2026-12-12 09:44 WAT — [ts] TypeScript 6 refuses `moduleResolution: "node10"` without opting in
**Context:** The smoke test typechecks the installed package under NodeNext, bundler and node10 resolution, because old CommonJS projects still use node10.
**Learning:** TypeScript 6 reports error TS5107 for `node10`, which is deprecated and is removed in 7.0, unless `"ignoreDeprecations": "6.0"` is set. Users on TS 5 are unaffected. `typesVersions` in `package.json` is what makes `relaymq/broker` resolve under node10.
**Rule going forward:** Keep the node10 check, with `ignoreDeprecations`, while TypeScript 6 is current. Drop it, and `typesVersions`, once 7 makes node10 impossible.

## 2026-12-12 09:44 WAT — [git] A bare `bin/` in .gitignore ignores every `bin` directory, at any depth
**Context:** Before the m7 commit, a dry run (`git add -A -n`) listed every new file except `npm/relaymq/bin/relaymq.js`, the `npx relaymq` launcher. The package would have been committed without its entry point. Tests still passed, because they run from the working tree.
**Learning:** In .gitignore, a pattern without a leading or middle slash matches at any level. So `bin/`, meant for a top-level build output, also matched `npm/relaymq/bin/`. `!npm/relaymq/bin/` re-includes it. This works because none of its parent directories is ignored.
**Rule going forward:** Run `git add -A -n` before committing new directories, and check that nothing expected is missing. Anchor ignore rules meant for the top level (`/bin/`).

## 2026-12-12 10:02 WAT — [npm] `npm ci` refuses a lockfile that cannot lock unpublished optionalDependencies
**Context:** m7 listed the six `@relaymq/<platform>` packages in `npm/relaymq/package.json` as `optionalDependencies`, before any of them was on the registry. `make gate` passed on this Mac. With the release prep, the lockfile became newer than `node_modules`, so `make npm-deps` ran `npm ci`, and it failed with EUSAGE: "Missing: @relaymq/darwin-arm64@ from lock file". The m7 commit's own package.json and lockfile fail in the same way in an empty directory.
**Learning:**
- `npm install` cannot resolve a package that is not published, so it leaves no lock entry for it. `npm ci` then treats package.json and the lockfile as out of sync, even though the dependencies are optional.
- The gate passed locally only because `npm-deps` skips `npm ci` when `node_modules` is newer than the lockfile. A fresh clone, and every CI run, would have failed.
- Publishing 0.1.0 would not fix it: each release bumps the pins to platform versions that are published only after CI has tested them.
**Fix:** The pins are not in the source package.json. `npm/scripts/build.mjs` adds them to a staged copy (`npm/dist/relaymq`), which is what gets packed and published. It also drops `scripts` and `devDependencies` from that copy. `build.mjs` refuses a source package.json that lists `optionalDependencies`.
**Rule going forward:** Never put a not-yet-published package in a package.json that has a lockfile. Test `npm ci` from an empty directory, with only package.json and the lockfile, after changing either. A passing local gate proves nothing about a fresh clone when it skips the install step.

## 2026-12-12 10:18 WAT — [npm] A just-published version is listed before it can be downloaded, and npx caches what it got
**Context:** Manuchim published 0.1.0 with `publish.mjs`. Each package printed "Your package is being processed and may take a few minutes to become available." His immediate `npx relaymq@0.1.0 version` installed relaymq without `@relaymq/darwin-arm64`, and the launcher said the broker was not installed.
**Learning:**
- At 10:16 WAT, `npm view` already listed all seven at 0.1.0. But a HEAD of `registry.npmjs.org/relaymq/-/relaymq-0.1.0.tgz` was 404 while the platform tarballs were 200, and the relaymq tarball turned 200 about 20 seconds later.
- npm skips an optional dependency it cannot fetch, without an error. So an install during that window gets relaymq without its broker.
- npx then keeps that install in `~/.npm/_npx/<key>`, here `8ea77456b89e9fbb`, and reuses it on later runs. The install stays broken after the registry catches up, until the entry is removed: `npm cache npx ls`, then `npm cache npx rm <key>`.
- Publishing the platform packages first is necessary, but not enough.
- A fresh install with a separate npm cache, after the tarballs were up, worked: `npx relaymq@0.1.0 version`, then `npm install relaymq` (2 packages), then publish and consume against `startBroker()`.
**Rule going forward:**
- `publish.mjs` waits until every platform tarball can be downloaded before it publishes relaymq, and waits for relaymq's tarball before it says "Try it".
- The launcher's not-installed message names this cause and the npx cache fix.
- After any release, test from a scratch cache (`npm_config_cache=<tmp>`), never from the cache that did the publishing.

## 2026-12-12 10:29 WAT — [npm] Trusted publishers can be limited to staging, and `npm trust` configures them in bulk
**Context:** Manuchim added the trusted publisher to `@relaymq/darwin-arm64` on npmjs.com. It came up with permissions "npm stage publish" and "npm dist-tag", not "npm publish", and with "Pending validation: publish once before Dec 14, 2026, 9:24 AM UTC". The release workflow ran a plain `npm publish`, which that configuration would refuse.
**Learning (from `npm help stage` and `npm help trust`, npm 11.19.1):**
- `npm stage publish` uploads a version that is not public. `npm stage approve <id>` publishes it, and asks for 2FA. npm recommends trust relationships that allow staging only.
- A staged version takes its number, so it cannot be staged or published again until it is approved or rejected. Its dist-tag is fixed when it is staged.
- The short-lived OIDC tokens can run `npm stage publish` and `npm publish`, but not `npm stage list` or `npm stage approve`. So approval always happens on a maintainer's machine.
- `npm trust github <pkg> --file release.yml --repo owner/repo --allow-stage-publish --yes` creates the relationship from the CLI. It needs 2FA, which the browser page can skip for five minutes. There is one relationship per package. `npm trust list` needs 2FA too.
- The `--json` shape of `npm stage list` is not documented. It printed `[]` with nothing staged.
- Every package also lists a `0.0.0-stage` version, created about 2.5 minutes before 0.1.0. We did not publish it. `latest` is 0.1.0.
**Rule going forward:**
- CI only stages (`publish.mjs --stage`). `approve.mjs` makes a release public: platforms first, then relaymq once they can be downloaded.
- `approve.mjs` reads stage ids defensively, and stops with the raw JSON if it cannot. Check its output on the first real staged release (0.1.1).
- That release must happen before 2026-12-14 09:24 UTC, or the pending trusted publishers lapse. This assumes staging counts as the validating publish; confirm on the package page afterwards.

## 2026-12-12 10:59 WAT — [npm/linux] SIGTERM to npx orphans the command on Linux: npm's `sh -c` is dash, which stays and dies
**Context:** The v0.1.1 release run (48958948709) failed its smoke test: "npx relaymq exited null on SIGTERM, want 0". It passed on macOS.
**Learning:**
- npm runs `npx` commands and `npm run` scripts as `sh -c '<cmd>' args` (`libnpmexec`, `@npmcli/run-script`). Its signal manager forwards SIGINT and SIGTERM to that child. If the child dies of the signal, npm re-raises the signal on itself, so npx exits "killed by SIGTERM" (code null).
- On macOS, `sh` is bash, which replaces itself with a single command, so the signal reaches our launcher. On Ubuntu, `sh` is dash.
- The tree the smoke test printed on the CI run (48960248466) shows dash stays in between: npm exec → `sh -c 'relaymq'` → node launcher → broker. dash dies of the SIGTERM. The launcher never sees it, and the broker keeps serving. This is a real Linux bug, in 0.1.0 too, for anything that stops `npx relaymq` by PID (process managers, `kill`). Ctrl-C was unaffected, because it signals the whole process group.
- Setting `npm_config_script_shell=/bin/dash` on macOS did not reproduce it. macOS's dash replaced itself as well, so a local check proved nothing.
- On my Mac, npx's own exit status was intermittent: 143 once, and 0 in 18 later tries. So npx's exit status is npm's behaviour, not a contract.
- Node's `process.ppid` is live: it read 30209, then 1 after the parent exited.
**Fix:**
- `bin/relaymq.js`: when `npm_lifecycle_event` is set (it is under npx, `npm exec` and `npm run`), the launcher polls `process.ppid` every 500 ms. If the parent changes, it sends the broker SIGTERM, a graceful stop.
- Not outside npm, so `relaymq &` from a shell that then exits keeps its broker. A test covers that too.
- Tests reproduce the Linux shape on any OS with `sh -c '… & echo $!; wait'`, then SIGKILL the shell. The test fails against the old launcher (a timeout, broker orphaned).
- The smoke test now checks that the broker stops. It accepts npx exiting with 0 or "SIGTERM". It also checks that `node_modules/.bin/relaymq` exits 0 on SIGTERM. On a failure it prints the process tree, and as a GitHub annotation.
**Rules going forward:**
- A wrapper's exit status is not proof that what it wrapped stopped: check the thing itself (does the port still answer?).
- Anything that runs under npm must not rely on receiving signals sent to npm.
- Test on Linux before tagging. `ci.yml` now runs the gates and the smoke test on every push to main.
- Unsigned GitHub API calls are limited to 60 an hour. Poll a run once a minute, not every 20 seconds: I ran out mid-wait. Annotations are public; job logs need a sign-in.

## 2026-12-12 11:57 WAT · ETARGET right after a release: npm's metadata cache
**Problem:** `approve.mjs 0.1.2` printed "relaymq 0.1.2 is public. Try it". Manuchim ran `npx relaymq@0.1.2 version` about 10 s later, then again 15 s after that. Both failed: "npm error code ETARGET … No matching version found for relaymq@0.1.2". About 35 s after that, `npm view relaymq@0.1.2` on the same Mac, through his own cache, answered 0.1.2, and a scratch cache saw it too.
**Root cause (likely; not reproduced):**
- npm install keeps the registry's metadata for a package for up to 5 minutes (the registry's `max-age`), honouring HTTP caching. `npm view` asks the registry again every time, which is why it saw 0.1.2.
- `approve.mjs` had itself asked npm about relaymq (`npm view relaymq@0.1.2`, to skip what is already public) minutes before approving. So the cache could hold metadata without 0.1.2.
- A lagging registry edge would give the same error. Either way, the script's wait only checked the tarball, not the metadata an install reads.
**Fix:**
- `registry.mjs` `downloadable()` now also waits until the abbreviated metadata lists the version. That is the document npm install fetches: the same URL, with `Accept: application/vnd.npm.install-v1+json`.
- The "try it" lines in `approve.mjs` and `publish.mjs` now say `npx --prefer-online …`, which revalidates the cache.
**Also seen:** relaymq and every @relaymq package list a version `0.0.0-stage`, created at 09:10:18Z, 77 s before 0.1.0 was published by hand. It is npm's, not ours: we never published it. `latest` is unaffected (0.1.2). Left alone.
**Rule going forward:**
- A release isn't installable until the abbreviated metadata lists it and the tarball is served.
- Right after a release, try it with `--prefer-online`.
- On ETARGET in the first minutes, retry with `--prefer-online` before suspecting the publish.
