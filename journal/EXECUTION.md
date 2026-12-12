# EXECUTION — what we did, in order

Append-only, chronological (oldest at top, newest at bottom). One entry per task or meaningful step.
Get the timestamp with: `TZ=Africa/Lagos date '+%Y-%m-%d %H:%M WAT'`

Entry format:

```
## YYYY-MM-DD HH:MM WAT — <short title>
**Goal:** what we were trying to do
**Steps:** numbered list of what was actually executed (commands, edits, decisions)
**Result:** what happened / current state (include failures honestly)
**Files:** files created or changed
**Next:** the obvious next step, if any
```

---

## 2026-10-26 01:36 WAT — Project kickoff, name check, journal + hooks
**Goal:** Validate the product name, set up shared context for future agent sessions.
**Steps:**
1. Searched for "TinyMQ" and "RelayMQ" as existing products.
   - TinyMQ: Evan Miller's 2012 Erlang channel queue (split from Chicago Boss) + a stray Docker image. Small and old, not mainstream.
   - RelayMQ: a hobby project by NathanStangler on GitHub (CLI/Go/C++ clients, 0 stars). Not mainstream.
2. Checked package registries: `relaymq` and `tinymq` both return 404 (free) on crates.io, npm, PyPI.
3. Chose **RelayMQ** as the working name (folder already named relaymq; "Tiny" undersells the UI pillar).
4. Created `journal/` with EXECUTION.md, LEARNINGS.md, INTERFACE.md.
5. Added project hooks in `.claude/settings.json`:
   - `SessionStart` → `.claude/hooks/journal-context.sh` injects the journal into every new session.
   - `Stop` → `.claude/hooks/journal-guard.sh` blocks finishing when ≥3 project files changed since the last EXECUTION entry.
6. Added `CLAUDE.md` with project summary and journaling rules.
**Result:** Scaffolding done. No Rust code yet.
**Files:** journal/*, .claude/settings.json, .claude/hooks/*.sh, CLAUDE.md
**Next:** Settle open decisions (protocol, storage, SDK language, scope of v0.1), then M0/M1.

## 2026-10-27 20:54 WAT — Name locked: RelayMQ
**Goal:** Make the name final and plan how to reserve it.
**Steps:**
1. Manuchim confirmed **RelayMQ** as the final name (TinyMQ dropped).
2. Re-checked availability: `relaymq` is free on crates.io, npm, and PyPI. The npm org/scope `@relaymq` and the GitHub org `relaymq` are also free.
3. Checked registry rules: crates.io bans name squatting without genuine development (RFC 3463). Plan is to reserve the names by publishing a real, minimal 0.0.1 tied to the public repo, not an empty placeholder.
**Result:** Name is final. Registration is pending; Manuchim runs it from his own accounts.
**Files:** journal/EXECUTION.md, journal/LEARNINGS.md
**Next:** Create GitHub org/repo, publish crate `relaymq` 0.0.1, publish npm `relaymq` 0.0.1, create npm org `@relaymq`.

## 2026-10-27 21:23 WAT — Language switch: Rust → Go
**Goal:** Pick the implementation language for RelayMQ.
**Steps:**
1. Compared Rust, Go and Erlang for this product (concurrency model, speed to MVP, correctness guarantees, distribution, prior art: NATS, NSQ and Faktory are Go).
2. Manuchim decided: **Go for RelayMQ**. Rust will be learned through separate projects better suited to Rust's strengths.
3. Updated CLAUDE.md (language, Go conventions), LEARNINGS.md (superseded the Rust-enum rule, added Go state rules and the registry note), and the journal guard hook (ignores Go `bin/` and `vendor/`).
**Result:** Project is now Go. All design decisions and milestones carry over unchanged. The crates.io name is no longer needed.
**Files:** CLAUDE.md, journal/EXECUTION.md, journal/LEARNINGS.md, .claude/hooks/journal-guard.sh
**Next:** Create the GitHub org/repo `relaymq/relaymq`, reserve npm `relaymq`, then M0: `go mod init github.com/relaymq/relaymq` and a CLI skeleton.

## 2026-11-05 12:14 WAT — First commit pushed with the full project context
**Goal:** Get everything we have into the repo's first commit.
**Steps:**
1. Manuchim created the GitHub repo `mxnuchim/relaymq` and the npm org `@relaymq`. The plain npm package `relaymq` isn't published yet; publish it once real code exists.
2. Added a `.gitignore` (.DS_Store, bin/, *.log, .relaymq/).
3. Amended the initial commit (which only had README.md) to include CLAUDE.md, journal/, .claude/ and .gitignore, then force-pushed (with lease) to overwrite it.
**Result:** The repo holds all the project context. Still no Go code.
**Files:** .gitignore, journal/EXECUTION.md
**Next:** M0 + M1 using the Claude Code prompt (Go skeleton, then the queue state machine).

## 2026-11-05 12:47 WAT — Repo home and attribution settled
**Goal:** Lock where the code lives and how commits are attributed.
**Steps:**
1. The repo stays at github.com/mxnuchim/relaymq (personal account). The npm org `@relaymq` exists; the plain `relaymq` package isn't published yet.
2. Turned off Claude attribution in commits and PRs (`attribution` set to empty in .claude/settings.json) and added a matching rule to CLAUDE.md.
3. Manuchim to amend the first commit locally to drop the earlier co-author trailer, then force-push.
**Result:** Module path decided: `github.com/mxnuchim/relaymq`.
**Files:** CLAUDE.md, .claude/settings.json, journal/EXECUTION.md, journal/LEARNINGS.md
**Next:** Install Go, then M0 + M1 via Claude Code.

## 2026-11-05 18:57 WAT — M0: Go module and CLI skeleton
**Goal:** First Go code in the repo: a module, a package layout, and a CLI entry point that runs.
**Steps:**
1. Verified the module instead of re-running init: `go.mod` already existed (untracked) with `module github.com/mxnuchim/relaymq` and `go 1.27.3`, matching the LEARNINGS 2026-11-05 12:47 decision. Toolchain is go1.27.3 darwin/arm64.
2. Created `cmd/relaymq/main.go`: standard library only, dispatching on `os.Args` with a switch. `relaymq version` prints `relaymq 0.0.1-dev`; bare `relaymq` prints `broker not implemented yet`; an unknown command prints usage to stderr and exits 2. Skipped the `flag` package deliberately — `version` is a subcommand, not a flag, and `flag` has no view on subcommands. Commented the package/const/visibility/os.Args concepts inline.
3. Created the empty `internal/queue/` directory for M1a.
4. Extended `.gitignore` for Go: `/relaymq`, `*.test`, `coverage.out`, `coverage.html` (`bin/` was already there).
5. Ran the acceptance checks: both CLI paths print correctly, `go vet ./...` clean, `gofmt -l .` clean, `go build ./...` ok. Confirmed the unknown-command exit code is really 2 by running a built binary (see LEARNINGS this date — `go run` hides it).
**Result:** M0 done, all acceptance criteria met. No queue code yet.
**Files:** go.mod (now tracked), cmd/relaymq/main.go, .gitignore
**Next:** M1a — the single-queue state machine in internal/queue. Claude writes types, signatures, stubs and the failing tests; Manuchim implements the bodies.

## 2026-11-05 19:04 WAT — M1a scaffolding: types, signatures and failing tests (handed to Manuchim)
**Goal:** Give Manuchim a complete, compiling skeleton of the single-queue state machine plus a full failing test suite, so he implements the six method bodies himself.
**Steps:**
1. Settled two design forks with Manuchim before writing code:
   - `MessageID` is `uint64`, a per-queue sequence from 1. He asked whether a UUID would work: UUIDv4 is random so it fails the "sortable" requirement; UUIDv7 is time-sortable but needs the project's first dependency (`github.com/google/uuid`). Chose the counter — sortable by definition, zero deps, cheapest map key. IDs are per-queue sequence numbers like Kafka offsets, so M2 identifies a message by (queue, id).
   - A requeued message (nack or lease expiry) goes to the **BACK** of the ready queue, so a poison message cannot block the messages behind it. Trade-off accepted: redelivery order is by re-entry time, not publish time.
2. Wrote six source files in internal/queue, one per concept, each with inline explanations of the Go concept it introduces: id.go (named types), state.go (iota, no real enums), clock.go (implicit interfaces), errors.go (sentinels, %w, errors.Is), event.go (the event contract), queue.go (package doc with the state diagram, Config, Delivery, Stats, message, Queue).
3. Implemented only the non-state-machine plumbing: `New`, `Config.withDefaults`, and the three `String()` methods. Left `Publish`, `Receive`, `Ack`, `Nack`, `ExpireLeases` and `Stats` as stubs returning zero values, with a doc comment each specifying the exact contract (states checked, errors returned, event emitted, invariant to hold).
4. Fixed the event contract to "exactly one event per successful transition" — a nack that exhausts attempts emits EventDeadLettered alone, never EventNacked + EventDeadLettered. Documented it as a table in event.go.
5. Wrote internal/queue/queue_test.go: 28 tests / 41 including subtests, `package queue` (internal test) so assertions can check `q.ready` and `q.messages` directly. Test doubles: `*fakeClock` with Advance, `*recordingSink` with drain. Covers every item on the brief plus body-copy semantics in both directions and the lease-exactly-at-deadline boundary.
6. `go vet` caught a real bug in my own test: `d != Delivery{}` does not compile because Delivery holds a []byte and slices are not comparable. Replaced with field checks. Also tightened two sloppy spots: removed a placeholder assertion, and changed a `t.Logf` that should have been a `t.Errorf` (the expected sweep count was 4; the correct answer is 3).
**Result:** Compiles, `go vet` clean, `gofmt` clean. `go test ./...` fails as intended: 23 tests fail with readable assertion messages, 5 pass. The 5 passing are the plumbing I implemented (`TestConfigExplicitValuesWin`, `TestStateString`, `TestEventTypeString`, `TestMessageIDString`) plus `TestReceiveOnEmptyQueue`, which passes only because the stub already returns false — it is not real evidence yet. Nothing is committed: M1a gets one commit once the bodies are in and the review passes.
**Files:** internal/queue/{id,state,clock,errors,event,queue}.go, internal/queue/queue_test.go
**Next:** Manuchim implements the six method bodies. Then `go test -race ./...`, `go vet ./...`, `gofmt -l .`, Claude reviews, then one M1a commit. After that M1b: wrap the queue in an owning goroutine (actor pattern), a background ticker calling ExpireLeases, and an `Event.Cause` field so a dead-letter says whether it came from a nack or an expiry. Later: `Queue.Name` + `Event.Queue` for M2, lease extension/heartbeat, delayed messages (M3).

## 2026-12-01 00:15 WAT — Housekeeping: shipping mode
**Goal:** Switch the project from teaching mode to shipping mode and commit the pending journal work.
**Steps:**
1. CLAUDE.md: replaced the "primarily a learning project / teaching mode" wording with "Shipping mode: Claude implements, Manuchim reviews", plus the rule that an irreversible or ambiguous decision gets a PROPOSED journal entry, a safest-default choice, and no stop. Pillars, Go conventions, journal rules and git rules unchanged.
2. Committed the three root log pointer files (EXECUTION.md, LEARNINGS.md, INTERFACE.md) together with the pending journal/ changes from the M0 + M1a scaffolding session.
**Result:** Mode switched. Working tree clean before M1a implementation starts.
**Files:** CLAUDE.md, EXECUTION.md, LEARNINGS.md, INTERFACE.md, journal/*
**Next:** M1a — implement the six state machine methods and add Event.Cause.

## 2026-12-01 00:18 WAT — M1a complete: the single-queue state machine works
**Goal:** Implement Publish, Receive, Ack, Nack, ExpireLeases and Stats against the contracts already written in the doc comments, and add Event.Cause.
**Steps:**
1. Implemented the six methods in internal/queue/queue.go. Two internal helpers keep the rules in one place: `leaseHeldBy` is the single gate in front of Ack and Nack (not-found / not-leased / wrong-consumer, in that order), and `endLease` is shared by Nack and ExpireLeases so the dead-letter rule cannot drift between them.
2. Added `Cause` (nack | lease_expired | manual, zero value "none") and the `Event.Cause` field. It is set on EventNacked, EventLeaseExpired and EventDeadLettered, so a dead-letter now says why it died — the gap the M1a scaffolding flagged. Updated the contract table in event.go with a Cause column.
3. `ExpireLeases` collects expired IDs, sorts them, then requeues. Go randomises map iteration order, so without the sort two messages expiring in the same sweep would re-enter the ready queue in a random order (see LEARNINGS this date).
4. Bodies are copied on the way in and on the way out via `cloneBody`, so the queue and its callers never share a backing array.
5. Updated the six event assertions in the existing tests to expect the right Cause, and added `TestCauseString` plus `TestCauseOnlySetOnFailureEvents` (published/received/acked must carry no Cause). No existing test was weakened or deleted.
**Result:** All 30 tests / 43 including subtests pass under `-race`. gofmt clean, go vet clean.
**Files:** internal/queue/{queue,event}.go, internal/queue/queue_test.go
**Next:** M1b — wrap the queue in an owning goroutine (actor pattern), add a Broker for many named queues, a lease-expiry ticker, context shutdown, and a stress test.

## 2026-12-01 00:23 WAT — M1b complete: concurrency via the actor pattern
**Goal:** Make the queue safe under concurrent use without putting locks inside the state machine, add a Broker for many named queues, and prove it with a stress test.
**Steps:**
1. internal/broker/actor.go: one goroutine owns each queue. Every operation is a `command` carrying a closure to run plus its own `done` channel, so a reply can only reach the caller waiting for it. The closure design means the actor loop needs no case per operation and new operations don't touch the loop.
2. The lease-expiry ticker lives on the same goroutine as the queue (default 1s, `Options.SweepInterval`), so expiry needs no extra synchronisation — it is just something the owner does between commands.
3. Long-poll readiness: the actor holds a `ready` channel that is **closed and replaced** rather than sent on, so one signal wakes every parked consumer. The signal comes from the event stream — a `readinessSink` wraps the user's sink and fires on EventPublished, EventNacked and EventLeaseExpired, the three events that end with a message in StateReady. `ReceiveWait` takes the channel BEFORE checking the queue, which closes the lost-wakeup race.
4. internal/broker/broker.go: `Broker` holds a map of name → actor guarded by its own RWMutex. Two levels of ownership — the mutex guards only which queues exist, never queue state, and is never held while waiting on an actor. Publish auto-creates a queue (Pillar 1).
5. Shutdown cancels a derived context and waits for every actor goroutine to exit, so nothing is still running when it returns. It is idempotent, and parked consumers are released with ErrShutdown.
6. Tests: 14 broker tests including the long-poll wake-on-publish, long-poll timeout, caller cancellation, the eight-consumers-one-message race (exactly one winner), ticker-driven expiry, shutdown with no leaked goroutines, and two stress tests.
**Result:** All tests pass under `-race`, repeated with `-count=5`. The stress test settles 480 messages across 8 producers / 12 consumers with random nacks and abandonments: nothing lost, nothing acked twice, no message delivered more than maxAttempts times, and the event counts agree with the stats.
**Files:** internal/broker/{actor,broker,broker_test}.go
**Next:** M2 — the HTTP API on :7070.

## 2026-12-01 00:27 WAT — M2 complete: the HTTP API
**Goal:** Make the broker usable over HTTP, with no framework.
**Steps:**
1. internal/httpapi/server.go: routes with net/http's Go 1.22 method patterns (`"POST /v1/queues/{name}/messages"`), so a wrong method on a known path returns 405 for free. Handlers only decode, call the broker, and encode.
2. Wire types are separate structs from the internal ones, so renaming a Go field can never change the JSON. Message bodies are `json.RawMessage`, so any JSON value round-trips unchanged — object, array, string, number, bool, null.
3. One `writeError` maps sentinels to codes in a single place: ErrQueueNotFound → 404 queue_not_found, queue.ErrNotFound → 404 message_not_found, ErrWrongConsumer → 409 wrong_consumer, ErrNotLeased → 409 not_leased, ErrInvalidName/bad input → 400 invalid_request, ErrShutdown → 503 shutting_down. Unknown errors log and return a generic 500 rather than leaking internals.
4. `DisallowUnknownFields` on request decoding, so `{"consumer_id":...}` fails loudly instead of acting on an empty consumer. 1 MiB body cap.
5. Long-poll: `?wait=20s` parsed as a duration and capped at 60s (clamped, not rejected — a shorter wait is still correct). 204 on timeout, 200 with the delivery otherwise.
6. cmd/relaymq: no args now starts the broker. `--addr` beats `RELAYMQ_ADDR` beats `:7070`. `signal.NotifyContext` handles SIGINT/SIGTERM; shutdown stops the HTTP server first and the queues second, so requests already in flight are not failed by a dead queue. No WriteTimeout on the server, deliberately — it would cut off a long-polling receive mid-wait.
7. `delay_ms`, `dedupe_key` and the extend endpoint are part of the route table and request shape but return 501 until M3. Refusing is deliberate: silently ignoring a requested delay would deliver a message the caller asked to hold back.
8. 23 httptest tests (38 with subtests) covering every endpoint, the full error mapping table, both long-poll paths, the late-ack-after-stolen-lease conflict, dead-lettering, and arbitrary JSON body round-tripping.
**Result:** All tests pass under `-race`. Also smoke-tested the real binary: publish → long-poll receive → ack → 409 on a stale ack → queue listing, then a clean SIGTERM shutdown.
**Files:** internal/httpapi/{server,server_test,testlog_test}.go, cmd/relaymq/main.go
**Next:** M3 — delayed messages, retry backoff, dead-letter endpoints, lease extend, dedupe.

## 2026-12-01 00:38 WAT — M3 complete: reliability features
**Goal:** Delayed messages, retry backoff, dead-letter endpoints, lease extend and publish dedupe.
**Steps:**
1. Added `StateDelayed` (appended, so existing state numbers did not shift) and `Stats.Delayed`. A delayed message sits in a `delayed` slice, so a sweep costs time proportional to the messages actually waiting, not to every message the queue has ever seen.
2. `PublishWith(body, PublishOptions{Delay, DedupeKey})` — `Publish` now delegates to it, so no existing caller changed. A delayed publish starts in StateDelayed; `PromoteDelayed` moves it to Ready once its timer elapses, in timer-then-ID order so delivery stays reproducible.
3. Retry backoff: exponential doubling from `BackoffBase` (default 1s) capped at `BackoffMax` (default 5m), with full jitter (uniform in [d/2, d]) to stop a batch of failures coming back as a synchronised wave. Doubling runs in a loop that stops at the cap rather than `base << n`, so a large attempt count cannot overflow. Nack and lease expiry both route through it, so a nacked message goes to Delayed, not straight to Ready. A negative `BackoffBase` disables it.
4. `Jitter` is an injectable `func(time.Duration) time.Duration`, so tests assert exact delays with the identity function. The result is clamped after jitter too — a caller-supplied Jitter is not trusted to respect the cap, and a test proves a hostile one cannot exceed it.
5. `Extend(id, consumer)` pushes a lease out by another full timeout and returns the new deadline. It accepts and rejects exactly what Ack does, via the same `leaseHeldBy` gate.
6. Dedupe: `dedupe map[string]dedupeEntry` with a 5m default window, half-open (a key lasts strictly less than the window). A deduplicated publish performs no transition, so it emits no event and returns the original ID. `Sweep` prunes stale keys so the map cannot grow for the life of the process.
7. Dead-letter access: `DeadMessages()` lists StateDead messages oldest-first with attempts, cause and died-at; `RequeueDead(id)` sends one back to Ready and **resets attempts to 0**, because a requeue that kept attempts at the limit would die on its first failure and be pointless.
8. `Sweep()` replaces the actor ticker's `ExpireLeases` call and does all three time-driven jobs, promoting before expiring so a backoff that just elapsed is deliverable this pass rather than next.
9. Three new event types — EventPromoted, EventLeaseExtended, EventRequeued — plus `Event.AvailableAt`, so a nack event says *when* the retry comes back, not just that it was delayed. The one-event-per-transition invariant holds throughout.
10. HTTP: `delay_ms` and `dedupe_key` now work (the M2 501s are gone), `extend` returns 200 with the new deadline, and `GET /v1/queues/{name}/dead` plus `POST /v1/queues/{name}/dead/{id}/requeue` were added. A deduplicated publish answers 200 (nothing created) instead of 201, with `"deduplicated":true`; an ordinary publish response is still exactly `{"id":n}`. `ErrNotDead` maps to 409 not_dead. Queue config gained backoff_base_ms, backoff_max_ms and dedupe_window_ms.
**Result:** 114 tests (166 with subtests) pass under `-race`, repeated with `-count=3`. gofmt and vet clean.
**Files:** internal/queue/{queue,state,event,errors}.go, internal/queue/reliability_test.go, internal/broker/{actor,broker,broker_test}.go, internal/httpapi/{server,server_test}.go
**Next:** README quickstart, examples/curl.sh, final summary.

## 2026-12-01 00:40 WAT — Finish: README, example script, verification
**Goal:** Make the project usable by someone who has never seen it, and verify the docs actually work.
**Steps:**
1. Rewrote README.md: a 60-second quickstart (build, publish, long-poll receive, ack, check stats), a plain-English explanation of leases / at-least-once / late acks / backoff / dead-lettering with the state diagram, a full API reference including the error-code table, configuration, and the package layout.
2. examples/curl.sh: the whole flow against a live broker — happy path with a heartbeat, nack and redelivery with attempt 2, dead-lettering, requeue, an abandoned lease taken over by another consumer, the refused late ack, dedupe, and a delayed publish. It checks /healthz first and prints a usable message if no broker is running, and uses a per-run queue name so repeated runs start clean.
3. Ran the script against a real binary. It exposed a misleading demo step: the "late ack" case was returning `not_leased` rather than `wrong_consumer`, because an expired lease goes into backoff and nobody else had picked the message up yet. Restructured it so another consumer long-polls until the broker re-offers the message, which produces the real `wrong_consumer` conflict, and then shows the rightful holder still being able to ack.
4. Re-ran every README quickstart command verbatim against the running binary and confirmed the documented output, then confirmed a clean SIGTERM shutdown.
**Result:** 114 tests (166 with subtests) pass under `-race`; gofmt and vet clean. The quickstart and the example script are both verified working, not just written.
**Files:** README.md, examples/curl.sh
**Next:** Prompt 2 — recommended order is durability (WAL + replay), then the event stream over SSE, then the UI, then the SDK. Reasoning in the session summary.

## 2026-12-02 18:23 WAT — Documentation, and closing the known gaps
**Goal:** Record the whole design in writing Manuchim can come back to, then close every gap from the M3 summary except persistence (which is the next milestone).

**Steps:**

*Documentation*
1. `docs/` holds four documents. `CONCEPTS.md` is the whole system from first principles with nothing assumed: what a queue is for, the vocabulary, the lease, the state machine, why a late ack must be refused, threads and concurrency and data races, mutexes, goroutines, channels (including why a close broadcasts and a send does not), the actor pattern, contexts, long polling, why there is an HTTP API at all, and what a binary is and how to deploy one. `ARCHITECTURE.md` is the code: four layers, the file map, the real source from each layer, and one request traced end to end. `DECISIONS.md` is every choice with its cost in the third column. `ROADMAP.md` is the handoff — where this is, what is deliberately missing, and the four next steps with design sketches.
2. Twelve hand-written SVG diagrams in `docs/diagrams/`, using the INTERFACE.md tokens and carrying their own background so they read on both light and dark GitHub. No build step. Each was validated as XML and the complex ones were rendered and looked at.
3. README gained a Documentation section linking the four; its API reference was updated for the endpoint changes below.

*Gaps*
4. **PUT reconfigures, forward-only** (Manuchim decided this; it supersedes the earlier PROPOSED create-or-get). `Queue.Reconfigure` replaces the tunable settings and carries the wiring (Clock, Events) over; `Broker.CreateQueue` runs it as a command on the owning goroutine, which is what makes it race-free without any new locking — the config is read by that same goroutine. In-flight leases keep the deadline their consumer was promised and messages in backoff keep their scheduled time. A test asserts exactly that, and a second asserts the next delivery does get the new timeout.
5. **Retention.** `Config.Retention` (default 10m, negative disables) prunes acked messages during the sweep. Dead letters are never pruned — they are what an operator needs to find. Pruning walks a `settled` slice kept in ack order, which is retention order, so a pass is proportional to what expired rather than to every message ever seen. `Stats.Acked` keeps a `prunedAcked` tally, so it stays a count of outcomes and `published == acked + dead` still holds; without that the stress test's central assertion would have quietly become false.
6. **Dead-letter pagination.** `DeadMessages(DeadQuery) DeadPage` with `limit` (default 100, max 1000), an `after` cursor and opt-in `include_bodies`. Only the entries on the page are copied. This mattered more than it looks: the listing is built on the goroutine that owns the queue, so the old unbounded version would have stalled every producer and consumer on that queue while it copied 50,000 payloads.
7. **Readiness narrowed.** The sink now signals only when `AvailableAt` is zero, i.e. the transition really left the message receivable. A table test covers all twelve event shapes, and also asserts every event still reaches the real sink regardless of the wakeup decision.
8. **cmd/relaymq is tested.** `run` now takes its context, args, environment and both output streams, and returns an exit code; `main` is five lines around it. Tests cover the version subcommand, the three usage-error paths, an eight-case flag/env precedence table, a listen failure against a held port, and the full lifecycle — serve, answer /healthz, cancel, and assert the logs appear in the right order and the listener is really gone.
9. Four existing tests asserted behaviour that deliberately changed. None was weakened: the two create-or-get tests were replaced with stricter reconfigure tests (including the forward-only guarantee), the dead-letter test now checks both that bodies are absent by default and present when asked for, and the config test gained the new field. Two new paging tests and a bad-parameter test were added alongside.

**Result:** 131 tests (206 with subtests) pass under `-race`, counted rather than estimated. gofmt and vet clean. `examples/curl.sh` was run against a live binary and its output read — the full flow works, including the real 409 wrong_consumer. Reconfigure, pagination, the 400 on a bad limit, retention and every README quickstart command were also exercised against the running broker by hand, and a SIGTERM shutdown logged in the right order.

**Files:** docs/ (5 markdown + 12 SVG), README.md, examples/curl.sh, internal/queue/{queue.go,reliability_test.go}, internal/broker/{actor.go,broker.go,broker_test.go}, internal/httpapi/{server.go,server_test.go}, cmd/relaymq/{main.go,main_test.go}

**Next:** Durability — a write-ahead log of the event stream plus replay on startup. Then SSE, the UI, the SDK. See docs/ROADMAP.md.

## 2026-12-04 09:28 WAT — Durability, part 1: replayable events, snapshots and the log format
**Goal:** Milestone 4 (durability). First half: make the queue rebuildable from its own event stream, and build the on-disk log. Decisions taken with Manuchim before starting: durable by default at `./relaymq-data` (`--data-dir=memory` opts out), and group commit instead of interval fsync.
**Steps:**
1. Widened `queue.Event`: `Body` and `DedupeKey` on published, `LeaseDeadline` on received and lease_extended. Body is a `string` so `Event` stays comparable. Five existing tests compared whole events with `==` and failed as expected; each had the new fields added to its expected value, which makes it stricter (it now pins the body and the deadline too). None was weakened.
2. The event printer used in those failures printed got and want as identical lines when only the new fields differed — a failure message contradicting itself. `describeEvent` now prints every field.
3. `internal/queue/replay.go`: `Apply(Event)` replays an event as a fact (no jitter, clock or config re-decided), refusing impossible transitions with `ErrReplay`; `Snapshot()` / `Restore()` capture and reinstate the whole live state, with invariant checks.
4. Property test: 200 seeded runs of 300 random operations (every event type plus reconfigures; about 5,000 config steps and 39,000 events in total). A queue rebuilt from the log, and one restored from a mid-run snapshot plus the rest of the log, must equal the original exactly. Mutation-checked: three deliberate bugs in `Apply` each failed 319–393 of the 400 subtests.
5. `internal/wal`: per-queue generation files, framed records with CRC32C over length and payload, torn-tail truncation versus mid-file refusal, crash-safe compaction by generation, a poisoned log after any failed write or fsync, and a file seam for fault injection. Mutation-checked the mid-file branch.
**Result:** queue and wal packages green under `-race`; gofmt and vet clean.
**Files:** internal/queue/{event,queue,replay,replay_test,queue_test,reliability_test}.go, internal/wal/{wal,wal_test}.go
**Next:** wire it into the broker (group-commit actor loop, Open/replay, ErrStorage), then the binary, HTTP 503, docs.

## 2026-12-04 09:42 WAT — Durability, part 2: broker, binary, verification, docs (milestone complete)
**Goal:** Finish milestone 4. Wire the log into the broker, make the binary durable by default, verify against a live broker including `kill -9`, and keep docs/ true.
**Steps:**
1. **Group-commit actor loop** (`internal/broker/actor.go`): run one command plus everything already waiting (up to 64), fsync once, then close every `done`. Commands became pointers so `err` reaches the caller (I caught a by-value bug before running; see LEARNINGS). After the first storage failure every command on that queue gets `ErrStorage` without running. Compaction runs on the actor past 64 MiB and on clean shutdown.
2. **Broker** (`broker.go`): `Open` locks the data dir with `flock` and rebuilds every queue (snapshot, then config and event records via `Restore`/`Reconfigure`/`Apply`) before its goroutine starts. `New` stays in-memory and panics if given a DataDir rather than silently ignoring it. A durable queue's directory and first config record are fsynced before the queue exists; reconfigures log a config record inside the same command. Queue names are capped at 100 bytes (hex directory names must fit 255) in memory too. A directory whose creation was never confirmed is removed on Open.
3. **HTTP:** `ErrStorage` → `503 storage_unavailable`. Every time on the wire is now UTC: replayed times are UTC, live ones were in the server's zone, so a field changed format across a restart. New table test for the whole error mapping (there was none); new test pinning UTC output, run in a non-UTC zone, and confirmed to fail on all three fields without the fix.
4. **Binary:** `--data-dir` / `RELAYMQ_DATA_DIR` / `relaymq-data`, with `memory` to opt out and an explicitly empty value refused. Recovery happens before listening; a corrupt log exits 1 naming the queue, the byte offset and what to do. Recovered queues and any torn-tail truncation are logged. `TestAddrPrecedence` kept every case and now reads `resolveConfig(...).addr`. Tests that start the broker get a temp data dir, so none writes into the package.
5. **A flaky 5.9s test** turned out to be `http.Server.Shutdown` waiting on a `StateNew` connection parked by the default Transport, not the broker. The test client now disables keep-alives: 0.04–0.09s across 30 runs.
6. **Live verification** with the built binary and a scratch data dir:
   - `examples/curl.sh` exposed a pre-existing race (an unacked revived lease racing the abandoned one), so the demo showed `not_leased` instead of `wrong_consumer`. Fixed by acking the revived message. Three consecutive runs then showed the real 409 `wrong_consumer` followed by the holder's 204.
   - `kill -9` with a held lease, a dead letter and ready messages, then restart. Stats identical; the dead letter listed with its body and cause; the wrong consumer's ack → 409, the holder's → 204; next ID continued at 5.
   - Three confirmed publishes (201 each), `kill -9`, restart: ready went 5 → 8.
   - Appended 12 bytes of half-frame: restart logged the truncation of exactly 12 bytes and kept every message.
   - Flipped a byte in the first record: exit 1, error names the queue, file and byte 8, the files are byte-for-byte untouched.
   - One apparent loss turned out to be my script's (a fixed sleep plus a hidden curl status); the contiguous IDs in the wal proved it. Logged in LEARNINGS.
7. **Docs:** DECISIONS gained a Durability section (10 entries), and the Retention entry's claim that "the log holds the history" was corrected, since compaction keeps live state only. ARCHITECTURE: new file map with real line counts, the real group-commit loop, a Durability section, startup order, the end-to-end request now including the fsync, and the three levels of durability tests. ROADMAP: §1 marked done with what was deliberately left out, plus three decisions the SSE step now has to make (no queue name on events, bodies in events, no global sequence). CONCEPTS: new §10 on fsync, group commit, torn writes, compaction and fsyncgate; the deploy section now uses `--data-dir` with systemd `StateDirectory` and a Docker volume instead of "don't deploy this". README, the WAL diagram text and .gitignore updated.
**Result:** `gofmt -l .` prints nothing, `go vet ./...` silent (also for GOOS=windows on the broker), `go test -race -count=3 ./...` passes. 162 top-level tests (886 including subtests) pass, counted from `go test -json`, up from 131 (206). No existing test was weakened or deleted: five event assertions gained the new fields, and one precedence test now reads the addr field of the combined config.
**Files:** internal/broker/{actor,broker,durable_test,lock_unix,lock_other}.go, internal/httpapi/{server,server_test}.go, cmd/relaymq/{main,main_test}.go, examples/curl.sh, docs/{ARCHITECTURE,CONCEPTS,DECISIONS,ROADMAP}.md, docs/diagrams/write-ahead-log.svg, README.md, .gitignore, journal/{EXECUTION,LEARNINGS}.md, plus the part-1 files above.
**Next:** Step 2, events over SSE. Start with the three questions ROADMAP §2 now lists. No INTERFACE.md changes this milestone: no visual decision was made.

## 2026-12-04 10:04 WAT — Decisions confirmed; SSE milestone started
**Goal:** Record Manuchim's review of the durability milestone and the SSE design choices, then build step 2 (events over SSE).
**Steps:**
1. Manuchim confirmed the two API-visible changes from milestone 4: every time on the wire is UTC, and queue names are capped at 100 bytes. Both are marked confirmed in docs/DECISIONS.md.
2. Manuchim confirmed the four SSE choices recommended before the build, recorded in a new "Live events (SSE)" section of docs/DECISIONS.md: events name their queue; bodies are opt-in with `include_bodies=true`; every event carries a per-queue sequence number that survives restarts, while resume-from-cursor is deferred; a viewer that falls behind is disconnected, not waited for.
**Result:** decisions recorded before any code.
**Files:** docs/DECISIONS.md, journal/EXECUTION.md
**Next:** stamp `Queue`/`Seq` in the actor and persist Seq in the wal, add a fan-out hub that publishes only committed events, then the SSE endpoints.

## 2026-12-04 10:16 WAT — Live events over SSE (milestone complete)
**Goal:** Step 2 of the roadmap. Stream every committed event to viewers over SSE, with the four choices Manuchim confirmed at 10:04.
**Steps:**
1. **Numbering** (`queue/event.go`, `broker/actor.go`): `Event` gained `Queue` and `Seq`. The actor's `stampSink` sets them before the wal sees the event. The seq is saved in every wal record and snapshot (`wal.Snapshot.Seq`, `Compact(..., seq)`). On replay a record without a seq (logged before today) is numbered in order, and a gap is `ErrCorrupt`.
2. **Publishing after the commit:** events collect in the actor's `pending` slice and are handed to `teeSink{opts.Events, hub}` only after the batch's fsync succeeds. A failed batch's events are never seen. This also changes `Options.Events`, which now sees only durable events; its doc comment says so.
3. **The hub** (`broker/hub.go`): a mutex, a set of subscriptions and non-blocking sends. A full buffer (1024 by default, `Options.SubscriberBuffer`) removes and closes that subscription with `Dropped()` set. `Broker.Shutdown` closes the hub. `Broker.Subscribe` validates the name but does not require the queue to exist.
4. **Seq in queue state:** new `Broker.Snapshot` reads stats and seq in one actor command. GET, PUT and list responses carry `seq`. I fixed a latent race in `QueueConfigOf` (it read `a.config` without the lock).
5. **SSE endpoints** (`httpapi/stream.go`): `GET /v1/events` and `GET /v1/queues/{name}/events`, plus `include_bodies`. The stream opens with `retry: 2000` and `: connected`. Each event is one `data:` line (no `event:`, no `id:`, and the message is `message_id`). Each burst gets one flush. There are `: ping` heartbeats every 15s and a 10s write deadline. The last line is a comment naming the reason: dropped, broker stopping, or server stopping. `CloseStreams` is registered with `RegisterOnShutdown` in the binary.
6. **Tests.** `broker/hub_test.go` has 10 tests:
   - seq per queue with no gaps, and filtering
   - an invalid name, and a slow subscriber dropped while a fast one keeps everything
   - only durable events streamed, snapshot seq, and seq across a clean restart, a crash, and a crash with compactions
   - legacy records numbered, a gap refusing to start, and shutdown ending subscriptions

   `httpapi/stream_test.go` has 7 tests: wire fields, headers and UTC; the per-queue filter; compacted bodies only on published; 400s; heartbeats; three endings with their reason; and seq in GET, PUT and list. `cmd/relaymq` gained a test that shutdown with a stream open is prompt. Mutation checks:
   - publishing before the commit fails `TestOnlyDurableEventsAreStreamed`
   - leaving seq out of the shutdown compaction fails `TestSeqCarriesOnAcrossRestarts`
   - removing `RegisterOnShutdown` fails the binary test at 10.5s

   The slow-viewer HTTP test first passed vacuously (its reader drained the socket); see LEARNINGS.
7. **Live verification** with the built binary on a scratch data dir:
   - **Demo with streams open.** Ran `examples/curl.sh` with a `curl -N` stream on all queues and one on `emails`. The all-queues stream got 21 events for the demo queue, seq 1–21 with no gaps. GET on that queue reported seq 21. The `emails` stream stayed silent during the demo, as it should.
   - **Per-queue stream with bodies.** A pretty-printed body published to `emails` arrived on one line with the body compacted. The all-queues stream got the same event without a body.
   - **Shutdown with streams open.** SIGTERM with three streams open stopped in 27ms (from the log timestamps), and every stream ended with `: the server is shutting down`.
   - **Restart.** GET still reported seq 21, and the next publish streamed as seq 22.
   - **Quickstart.** Reran the README quickstart in memory mode with a stream open. Its output is now in the README. That also fixed the sample GET output, which was already missing `retention_ms`.
8. **Docs:**
   - DECISIONS: six implementation entries under Live events (post-commit publishing; bare `data:` lines; `message_id`; heartbeat and write deadline; shutdown ending streams; watching a queue that doesn't exist yet).
   - ROADMAP: §2 marked done, with resume-from-cursor and cross-queue order left for later.
   - ARCHITECTURE: a new "Live events" section, plus the file map with real line counts, the routes, and the shutdown note.
   - CONCEPTS: a new §11 on SSE.
   - README: a Live events API section with every field, `seq` on queues, and a "watch it live" quickstart step.
**Result:** `gofmt -l .` prints nothing, `go vet ./...` is silent, and `go test -race -count=3 ./...` passes. Counted from `go test -json`: 180 top-level tests (912 including subtests) pass, up from 162 (886). No existing test was weakened or deleted. The wal tests now also assert that seq round-trips and that snapshot seq is 41.
**Files:**
- broker: internal/broker/{actor,broker,hub,hub_test}.go
- httpapi: internal/httpapi/{server,stream,stream_test}.go
- queue and wal: internal/queue/event.go, internal/wal/{wal,wal_test}.go
- binary: cmd/relaymq/{main,main_test}.go
- docs: docs/{ARCHITECTURE,CONCEPTS,DECISIONS,ROADMAP}.md, README.md
- journal: journal/{EXECUTION,LEARNINGS}.md
**Next:** Step 3, the UI, built on this stream. Before building, settle the PROPOSED decisions in journal/INTERFACE.md that matter (state colours D-004, fonts). No INTERFACE.md change this milestone: no visual decision was made.

## 2026-12-04 10:56 WAT — m6.1 UI foundation: embedded and served at /
**Goal:** Milestone 6 (the UI), phase 1: decisions, the web/ scaffold, tokens and fonts, the motion system, embedding and serving, the dev proxy, the frontend gate, and an app shell with the connection indicator.
**Steps:**
1. Read CLAUDE.md, the journal, ROADMAP/ARCHITECTURE/DECISIONS/CONCEPTS, the README and the SSE handler. Asked Manuchim the four opening questions once; he chose the recommended option for each. Recorded them as D-011 in INTERFACE (state colours and Geist confirmed; D-003 settled) and in a new "The UI" section of DECISIONS (Vite + React + TS strict; committed bundle; served at `/`).
2. Two findings from the code shaped the design, now in DECISIONS and LEARNINGS: `EventSource` drops the comment lines that say why a stream ended, so the client parses SSE over `fetch`; and the browser's 6-connections-per-host limit means simulated consumers must not long-poll (built in m6.6).
3. `web/`: Vite 8, React 19.3, TypeScript 6 (strict, `noUncheckedIndexedAccess`), ESLint 10 with typescript-eslint strict and react-hooks, Vitest 5, Playwright 1.65, Motion 14 (lazy). Geist and Geist Mono are bundled from `@fontsource-variable` (normal weights only).
4. Tokens have one source, `web/src/tokens/tokens.ts`. `scripts/gen-tokens.mjs` generates `tokens.css`, and a test fails if the committed CSS is stale. The motion system went into INTERFACE as D-012; D-013–D-016 cover the shell, state glyphs, the connection pill and the focus ring.
5. Data layer, written now because the shell's connection pill needs it:
   - an SSE parser and a fetch transport (`sse.ts`), with a test table run at five chunk sizes;
   - the pure batch reducer (`reducer.ts`), the store with rAF batching (`store.ts`) and the ring buffer;
   - the live client running the catch-up protocol (`client.ts`), and the API client.
   Their fixture-driven tests are m6.2.
6. Go:
   - `internal/ui` embeds `dist/` and serves it: content types (Go has no `.woff2`), immutable caching for hashed assets, `no-cache` for the shell, a strict CSP with `connect-src 'self'`, GET and HEAD only.
   - `cmd/relaymq` routes `/v1/` and `/healthz` to the API and everything else to the UI.
   - `/healthz` gained `started_at` (PROPOSED in DECISIONS).
   - `web/go.mod` keeps `./...` out of `node_modules`, which ships a `.go` file.
7. Gate: `make gate` runs `go-gate` and `ui-gate`. `ui-gate` is typecheck, lint, vitest, `check-stale.sh` (a fresh build diffed against `internal/ui/dist`; run twice, it matched both times, so the build is deterministic), and `check-bundle` (gzipped initial JS against a 150 KB budget).
8. Verified the dev proxy does not buffer SSE: an event published to `:7070` arrived through `:5173` 35ms later.
9. Playwright drives the real binary: global setup builds `./cmd/relaymq`, and a fixture starts a broker per test on a free port with a scratch data dir. The smoke test loads `/`, checks the pill goes live, the empty state shows, a published queue appears in the rail, and the console shows no errors, so no CSP violations. I looked at both screenshots: Geist renders, the layout holds at 1440px, and nothing is clipped.
**Result:**
- `make gate` green.
- Go: 931 tests pass (183 top-level, 748 subtests), counted from `go test -json`, up from 912; none weakened. New tests: `TestHandlerServesTheApp` (9 cases), `TestContentSecurityPolicyAllowsOnlyTheBroker`, `TestRoutesSendEachPathToTheAPIOrTheUI` (7 cases), and `started_at` assertions in `TestHealthz`.
- Vitest: 83 tests pass.
- Playwright: 1 test passes.
- Initial JS is 95.4 KB gzipped, plus 3.5 KB CSS. Motion's feature bundle (33.1 KB) loads lazily.
- Measured contrast on `#121212`: dead 4.99, delayed 6.29, inflight 6.52, acked 7.37, ready 12.64, muted 5.43. Dead text fails on surface-3 (4.23), so it is never placed there.
**Files:**
- Go: Makefile, cmd/relaymq/{main,main_test}.go, internal/ui/{ui,ui_test}.go, internal/ui/dist/ (built), internal/httpapi/{server,server_test}.go
- web/: config, scripts, src/{data,tokens,ui,styles}, e2e
- docs: README.md, docs/DECISIONS.md, .gitignore
- journal: journal/{INTERFACE,EXECUTION,LEARNINGS}.md
**Next:** m6.2: record real fixtures from the broker, then table-driven reducer and sync tests (gaps, duplicates, reconnect, dropped, both kinds of restart), the dev-only event inspector, and tools/loadgen.

## 2026-12-04 11:08 WAT — m6.2 live data layer: recorded fixtures, event inspector, load generator
**Goal:** Milestone 6 phase 2: prove the data layer against the real broker. Record fixtures, test the reducer and the catch-up protocol with them, add the dev-only event inspector and a load generator, and check recovery end to end in a browser.
**Steps:**
1. `tools/fixtures` (stdlib) starts the real binary and records six scenarios into `web/fixtures/*.json`: the curl walkthrough, a tab opened mid-run, a graceful (SIGTERM) restart, a `kill -9` restart, an in-memory restart, and a real `dropped` ending. Each holds the raw SSE bytes, snapshots marked at byte offsets, and how the stream ended. Before taking the final snapshot, `settle()` waits for a quiet stream and checks nothing arrived after it. `make fixtures` re-records them.
2. `web/src/data/replay.testutil.ts` replays a fixture through the real parser and reducer. `reducer.test.ts` asserts, as sentences:
   - every fixture ends with counts exactly equal to the broker's final snapshot;
   - applying the events in one batch or one by one gives the same state;
   - the curl demo is right event by event;
   - the protocol: events at or below the snapshot seq are skipped, a gap marks the queue stale and resyncs it, a duplicate is ignored, and events that arrive before the snapshot are buffered;
   - restarts: a durable restart keeps the queues; an in-memory restart removes them, or resets one whose seq went backwards;
   - purity, and the step cap.
3. Fixing what the fixtures found:
   - The restart toast claimed "queues came back from disk" even after an in-memory restart. The reducer now records `lastCatchUp` (what was removed or reset), and the toast is worded from it.
   - A lease expiry no longer counts as the consumer being "seen".
4. `store.test.ts` covers the store (batching, flush listeners, hidden-tab timer), the ring and `reconnectDelay`. `ConnectionPill.test.ts` covers every phase's label and countdown.
5. The dev-only event inspector (`EventInspector.tsx`; toggle with the backtick key) adds pause, a text filter, a type filter and counters, over a new `VirtualList` primitive. It is lazy-loaded behind `import.meta.env.DEV`. Grepping confirms the production build contains none of it.
6. `tools/loadgen` is stdlib only and uses only the public API. It runs producers and consumers with nack and abandon rates. `make load` runs it.
7. The number ticker sliced a digit mid-roll. Added 1.2em cells and a mask fade.
8. `web/e2e/recovery.spec.ts` runs against the real binary:
   - `examples/curl.sh` with the UI open: every queue's on-screen counts equal `GET /v1/queues`.
   - SIGTERM, then a restart: the pill shows Reconnecting with an "Ns" countdown, then Live, then a "Broker restarted" toast, and the counts equal the API.
   - The same for `kill -9`.
   - With no broker, the UI shows the unreachable state.
   I looked at the screenshots. Reconnecting shows a "2s" countdown with the last known counts. After the restart, the counts match and the toast copy is accurate.
**Result:**
- `make gate` green.
- Go: 931 tests pass (183 top-level), counted from `go test -json`. That is unchanged; the tools have no tests of their own, and the fixtures are their check.
- Vitest: 138 tests pass, up from 83.
- Playwright: 5 tests pass (smoke, curl counts, SIGTERM, SIGKILL, unreachable).
- loadgen with the defaults (4 queues, 800 messages/s, 24 consumers per queue) measured about 2,442 events/s against a durable broker, above the 2,000 events/s budget.
- Initial JS is 95.6 KB gzipped, plus 3.5 KB CSS.
**Files:**
- tools/{fixtures,loadgen}/main.go
- Makefile
- web/fixtures/*.json
- web/src/data/{reducer,state}.ts, {reducer,store}.test.ts, replay.testutil.ts
- web/src/ui/App.tsx, primitives/{VirtualList.tsx,NumberTicker.module.css}, views/{EventInspector.tsx,ConnectionPill.test.ts}
- web/e2e/recovery.spec.ts
- internal/ui/dist (rebuilt)
- docs/DECISIONS.md
- journal/{EXECUTION,LEARNINGS}.md
**Next:** m6.3 Overview and topology: queue cards with sparklines, an SVG node layer and a particle canvas, aggregation above the caps, a reduced-motion version, and wiring the empty state's "Start a simulation".

## 2026-12-04 14:02 WAT — m6.3 overview and the live flow view
**Goal:** Milestone 6 phase 3: the overview page (totals, queue cards with sparklines) and the live topology from D-002: publishers → queues → consumers, with every message that moves drawn moving, bounded under load, and a real reduced-motion version.
**Steps:**
1. Pure modules in `web/src/ui/topology/`, each tested:
   - `geometry` (cubic curves);
   - `easing` (CSS cubic-bezier solved as browsers do, and a closed-form spring);
   - `layout` (lanes, nodes, trays and edges at any width from 900px);
   - `select` (which consumers a lane shows, in a stable order);
   - `sampler` (per-edge one-second rates, with 1-in-N sampling above 40/s);
   - `particles` (a pooled field capped at 120);
   - `choreo` (what each of the nine event types looks like).
2. `engine.ts` paints tokens, lease and backoff rings, and streams on one canvas, outside React. It takes events from the store's flush listener and runs a frame loop only while something moves. With reduced motion it spawns nothing and steps once a second. `Topology.tsx` renders the nodes as HTML (real links and focus) over an SVG of the edges.
3. The overview: a totals strip, the Flow panel, and redesigned queue cards. Each card has a 60-second sparkline that glides, rates in words, and a footer only when the tab cannot vouch for something (leases taken before it opened). New primitive: `Sparkline`.
4. Design decisions written as PROPOSED: D-017 (the overview and cards), D-018 (the flow view and the language of tokens), D-019 (numbers update at most 10 times a second; motion every frame).
5. `web/e2e/overview.spec.ts`:
   - the curl.sh walkthrough at 1280, 1440 and 1920px, checking that nothing is clipped and that there are no console errors;
   - real load from `tools/loadgen` (now built in global setup), first light (tokens on the canvas), then heavy (a streaming edge with its rate, and the "showing a sample" note);
   - reduced motion (rates instead of tokens).
   I looked at every screenshot and fixed what they showed:
   - the publish rate disagreed between the node and the edge, so both now read one counter;
   - arrivals looked queued at the consumer, so tokens get a longer fade tail;
   - retries landed on the countdown text, so they now bounce into the backoff ring;
   - the flow was clipped at 1280px, because the layout measured the element it sized;
   - tickers rolled under reduced motion, so they now snap;
   - a due backoff read "0s", so it now reads "now".
6. `web/e2e/perf.spec.ts` (`make perf`). It measures:
   - frame times from requestAnimationFrame;
   - events/s, counted from the broker's seq;
   - first paint;
   - Chrome's script, style and layout time;
   - an optional CPU profile;
   - heap after a forced GC through a soak.
   The first reading was 51.7fps. The profile showed rendering, not script. Two fixes followed: the sparkline slide moved from an SVG `<g>`, which repaints every frame, to an HTML wrapper, which composites; and React views are notified at most every 100ms (`VIEW_NOTIFY_MS`), with the canvas still drawing every frame.
7. The heavy-load e2e test first found nothing streaming. The cause: a durable broker fsyncs each receive and ack, so 2 consumers per queue manage about 13 messages/s each. The test now uses a 24-consumer fleet. In LEARNINGS.
**Result:**
- `make gate` green.
- Go: 931 tests pass (183 top-level), counted from `go test -json`; unchanged.
- Vitest: 176 tests pass, up from 138.
- Playwright: 8 tests pass.
- Measured with `make perf`, under loadgen's defaults against a durable broker on the same machine:
  - **60-second run:** 2,544 events/s. 58.4fps; p50 16.7ms, p95 16.8ms, p99 33.4ms, worst 66.6ms; 22 of 3,504 frames over 33ms. Main thread busy 431ms per second (script 132, style 37, layout 13). First paint 56ms.
  - **Before the two fixes,** at about 2,580 events/s: 51.7fps and 736ms/s busy.
- 1-minute memory soak (the 10-minute soak is m6.7): heap 23.9MB peak in both halves, flat after the caps fill.
- Initial JS is 104.9 KB gzipped (budget 150).
- Known remaining cost: the reducer's copy-on-write copies each touched queue's message map (up to 5,000 tracks) once per flush, about 40ms/s under this load. It is the top script item. Left for m6.7.
**Files:**
- web/src/ui/topology/*
- web/src/ui/primitives/{Sparkline.tsx,Sparkline.module.css,NumberTicker.module.css}
- web/src/ui/views/{Overview,QueueCard}.{tsx,module.css}
- web/src/ui/{live.ts,reducedMotion.ts}
- web/src/data/{store.ts,store.test.ts}
- web/e2e/{overview,perf}.spec.ts, web/e2e/{broker,global-setup,recovery.spec}.ts
- internal/ui/dist (rebuilt)
- docs/DECISIONS.md
- journal/{EXECUTION,LEARNINGS,INTERFACE}.md
**Next:**
- m6.4: the queue page, with a virtualized message list, the inspector drawer (timeline and plain-English "why"), the "Observed since" notice, the payloads toggle, and jump-to-ID.
- "Start a simulation" in the empty state stays unwired until the simulator lands in m6.6.
- Still owed in m6.7: the full 10-minute soak, and reaching a strict 60fps.

## 2026-12-04 14:19 WAT — m6.4 queue page, message drawer, jump to a message
**Goal:** Milestone 6 phase 4 (D-006, D-007): the queue page, the message inspector, the "Observed since" notice, the payloads toggle, and jump to a message by ID.
**Steps:**
1. `web/src/data/explain.ts`, pure and tested against the recorded curl.sh stream:
   - a sentence and a label for every step;
   - a "where it stands now" sentence;
   - `formatDuration` and `formatClock`;
   - `lastConsumer`;
   - `wholeSeconds`, one rounding rule shared by every countdown.
   The sentences name the scheduled backoff and the lease that was given, not the measured gaps: an earlier draft's "held it for 1.7s" and "backoff ended after 825ms" were true but misleading.
2. New selectors:
   - `trackedCounts`;
   - `messagesByIdDesc`, a stable order, so rows don't jump while being read;
   - `unseenMessages`;
   - `ago`.
3. `Countdown`, a drain bar: one CSS animation per deadline, transform only, stepped once a second under reduced motion.
4. `MessageDrawer`: the Now box, facts, the "What happened" timeline and the body. It also handles the unknown-message state, heading focus on open, and closing on Escape.
5. `QueuePage`:
   - the header (settings chips, state bar, counts, the payloads switch);
   - the "Observed since" notice;
   - the Messages | Dead letters tabs (dead is a placeholder until m6.5);
   - the filter chips and the virtualized list;
   - the consumers panel;
   - the drawer.
6. `web/src/data/jump.ts` (16 tests on real fixtures, including two queues whose IDs overlap) and the `JumpTo` dialog (⌘K, Ctrl+K or `/`). The app routes `#/q/...` to the queue page.
7. `web/e2e/queue.spec.ts` runs curl.sh against a real broker. It follows message 2's whole story (nack, backoff, redelivery, dead letter, requeue, ack), the abandoned message's expired lease, and the scheduled message's countdown. It also covers the filter chips, Escape, jump-to by bare ID and by `queue/ID`, a bad ID, opening a row with only the keyboard, and an unknown queue. Screenshots at 1280, 1440 and 1920 px.
8. Fixes found by that test and by reviewing the screenshots:
   - **`useStore` showed stale values whenever a selector read a prop.** On an unknown queue's page it showed the previous queue. It now takes a deps array, checked by `react-hooks/exhaustive-deps`. All call sites were updated, and a jsdom test was added. In LEARNINGS.
   - **The countdown bar jumped each second,** because its animation's inputs were recomputed. They are now frozen per deadline. In LEARNINGS.
   - **The drawer's fade rode the slow spring** and looked translucent. The fade is now a short tween.
   - **The Now line said 53s while the bar said 54s.** Both now use one rounding rule.
   - **Finished messages showed no consumer.** The row and the Now line now name who held it last.
   - **The consumer column stretched across a 1920px screen.** It is now capped.
   - **The shortcut hint said ⌘K everywhere.** It now says Ctrl K off a Mac.
   - **The fixture loader broke under jsdom.** In LEARNINGS.
**Result:**
- `make gate` green (exit 0).
- Go: 931 tests pass, counted from `go test -json`; unchanged.
- Vitest: 216 tests pass, up from 176.
- Playwright: 9 tests pass, up from 8.
- Initial JS is 112.5 KB gzipped (budget 150), up from 104.9.
- Screenshots reviewed: the drawer at 1280, 1440 and 1920, the countdown, and the jump-to error.
**Files:**
- web/src/data/{explain,jump}.ts and their tests, web/src/data/{selectors.ts,replay.testutil.ts}
- web/src/ui/primitives/Countdown.{tsx,module.css}
- web/src/ui/views/{QueuePage,MessageDrawer,JumpTo}.{tsx,module.css}
- web/src/ui/{App.tsx,live.ts,live.test.tsx}, and every `useStore` caller
- web/eslint.config.js, web/e2e/queue.spec.ts
- internal/ui/dist (rebuilt)
- journal/{EXECUTION,LEARNINGS,INTERFACE}.md
**Next:**
- m6.5, dead letters:
  - a paged list (`limit` and `after`);
  - bodies on demand;
  - optimistic requeue that rolls back with a toast.

## 2026-12-04 16:15 WAT — m6.5 dead letters: paged, live, bodies on demand, optimistic requeue
**Goal:** Milestone 6 phase 5: the dead-letters tab. It shows the broker's listing, paged with `limit` and `after`; bodies on demand, cached; and an optimistic requeue that rolls back with a toast.
**Steps:**
1. **A recorded `dead-letters` fixture** (`tools/fixtures`). 70% of deliveries are nacked, with two attempts each, so 133 messages die. It records:
   - the broker's dead-letter pages (50 per page, without bodies, then with bodies);
   - one requeue (204);
   - a second requeue of the same message (409 `not_dead`), each placed where it arrived in the stream.

   The test helper `replay` now returns these API answers alongside the events.
2. **`web/src/data/dead.ts`**, a pure reducer that covers:
   - pages merged by ID;
   - live `dead_lettered` and `requeued` events, from anyone;
   - a `gone` set, so a page read before a requeue cannot resurrect the row;
   - optimistic requeue with rollback, correct in either order of event and answer;
   - a bodies cache that survives a reset.

   It has 25 tests, all on the recording.
3. **`DeadLetters.tsx`.** Each row shows:
   - the cause in words;
   - attempts and dedupe key;
   - time since it died;
   - a Body disclosure;
   - Requeue.

   Around the rows:
   - "Load 50 more";
   - live arrivals;
   - toasts for refusals and for "already requeued";
   - keyboard focus that moves to the next row after a requeue;
   - empty, error and loading states.

   The queue page's dead tab now renders it.
4. **`web/e2e/dead.spec.ts`** runs against a real broker. It kills exactly 130 messages through the API, rather than a timed load, and then checks:
   - paging and bodies;
   - a real requeue, followed through to the broker's count;
   - a forced 500 that rolls the row back;
   - a real 409 race (the message requeued out of band mid-request);
   - focus after requeue;
   - the empty state, and a new dead letter appearing live.
5. **Fixes:**
   - AnimatePresence `popLayout` injects a `<style>` element. Our CSP blocks it, and the row's exit then never finished, so the tab uses the default mode with `layout`. In LEARNINGS.
   - A page-wide role lookup matched "Requeue message 4" against 40–49. In LEARNINGS.
   - The broker emits `requeued` before it answers the request. In LEARNINGS.
   - The first workload was timed loadgen, which killed only 30 messages when the whole suite ran in parallel, so the setup is now a fixed count.
6. **e2e setup stalls.** Several e2e runs sat for 5–37 minutes at about 0% CPU before any test ran, and once the tests timed out with "broker did not start". Two wrong guesses came first: macOS checking new binaries, then `go build`. Timing each global-setup step put 1,150s on a 1s build. `pmset -g log` then showed the laptop asleep on battery for exactly that long. So long runs now go under `caffeinate -i`, and global setup builds to a stable path and logs each step's wall time. In LEARNINGS, superseding the m6.3 "headless stall" explanation. While testing, I briefly created an empty `internal/ui/embed.go` with a mistaken `touch`; it broke one build and was deleted.
7. **Screenshot review fixes:**
   - "1 attempts" now reads "1 attempt" in the settings chip;
   - the explanation says "its only attempt" when there is one;
   - a zero dead count is muted, not red;
   - the "Observed since" notice no longer appears on the dead tab, where its "not in the list below" was untrue.
**Result:**
- `make gate` green (exit 0).
- Go: 931 tests pass, counted from `go test -json`; unchanged.
- Vitest: 241 tests pass, up from 216.
- Playwright: 11 tests pass, up from 9: the full suite in 27.4s, run under `caffeinate -i`.
- Initial JS: 115.4 KB gzipped (budget 150).
- Screenshots reviewed: the dead tab at 1280, 1440 and 1920 with a body open, and the empty state.
**Files:**
- tools/fixtures/main.go, web/fixtures/dead-letters.json
- web/src/data/{dead.ts,dead.test.ts,replay.testutil.ts}
- web/src/ui/views/{DeadLetters.tsx,DeadLetters.module.css,QueuePage.tsx}
- web/e2e/{dead.spec.ts,global-setup.ts}
- internal/ui/dist (rebuilt)
- journal/{EXECUTION,LEARNINGS,INTERFACE}.md
**Next:**
- m6.6, failure simulation in the browser (D-008; a new D-entry supersedes D-009). It includes:
  - a sandbox queue;
  - `sim-*` consumers drawn from a pool of at most 3 requests;
  - crash and slow-worker actions;
  - a nack on `pagehide`;
  - wiring for the Simulate and "Start a simulation" buttons.

## 2026-12-07 09:34 WAT — m6.6: failure simulation in the browser
**Goal:** Make it possible to break things on purpose and watch the broker recover (pillar 4). Build it as a simulation that runs in the tab, through the public API, on a sandbox queue (D-024, superseding D-009).
**Steps:**
1. **`web/src/sim/pool.ts`.** A request pool with at most 3 in flight. Settling work (ack, nack, extend) goes before publishes, and publishes before receives. Three, because the event stream holds one of the browser's six connections to the broker and the UI's own fetches need the rest (LEARNINGS 2026-12-04 10:56).
2. **`web/src/sim/engine.ts`.** The simulation, pure apart from the injected api, clock and random:
   - a token-bucket producer, which never makes up more than a quarter second after a throttled tab wakes;
   - consumers `sim-1…sim-N` that ask with `wait=0` on a 250–500ms jittered tick, and at once after finishing a job;
   - ±25% work time, and a fail percentage that nacks;
   - crash: abandon the lease and stop asking;
   - slow: work 2.5 leases, extending every half lease;
   - restart, and resizing that nacks what removed consumers held;
   - stop, which nacks everything held, including abandoned leases;
   - a synchronous `pagehide()` that nacks with `keepalive`;
   - a lost lease is let go and counted, not retried;
   - five network failures in a row stop it, with a reason;
   - view rebuilds at most every 100ms, and at least every 500ms so the achieved rates decay.

   The sandbox queue is created with a 5s lease, 3 attempts and 1–8s backoff, only if it does not exist.
3. **`web/src/sim/record.ts` and `session.ts`.** The run's record in localStorage: a heartbeat every 2s while running; a goodbye on pagehide with how many leases were given back; a back-forward-cache return that says the run stopped. A page load classifies the record as nothing, running in another tab, or ended. Settings persist.
4. **UI.**
   - `SimPanel` docks as a third grid column with scenarios, sliders, the consumer list with Slow/Crash/Restart, totals, and the leftover notice (also on the overview).
   - A `Slider` primitive.
   - `SimChip` makes a simulated consumer on the flow a button that opens a top-layer popover menu.
   - The top-bar Simulate button toggles the panel and shows "Simulating" while running; "Start a simulation" on the empty state starts one.
   - The rail hides beside the panel below 1500px, and the flow's minimum width drops from 900 to 840.
   - The drawer and the toasts move left by the panel's width.
5. **Tests.**
   - 32 Vitest tests: pool ×4, engine ×20 against a fake broker with real lease rules (fake timers, seeded random), record ×8.
   - `web/e2e/sim.spec.ts` (2 tests) runs against a real broker:
     - start from the empty state, and the sandbox has a 5s lease;
     - a scenario, then a slider moved by keyboard;
     - crash `sim-1` from the flow with the keyboard only, then wait for the broker's own `lease_expired` for `sim-1` on the event stream;
     - restart, then slow `sim-2` with the mouse, then wait for `lease_extended` from `sim-2`;
     - Stop gives every lease back within 1.5s (the lease is 5s);
     - Escape closes the panel;
     - a second tab refuses to start a second run;
     - leaving the page returns the leases within 2s;
     - a new page explains the leftovers, and "Drain it" empties the sandbox.
6. **Fixes along the way (four in LEARNINGS):**
   - the menu closed on any scroll, which a pointer click causes;
   - "Failed to fetch" errors that were only the fixture tearing the broker down after the first failure;
   - fake-timer tests hanging on a two-round-trip `start()`;
   - an expected 404 logged as a console error, so start now reads the queue list.
7. **Screenshot review** at 1280, 1440 and 1920, the open menu, and the leftover notice:
   - consumers were pushed off the flow at 1280 and clipped at 1440 when the panel opened, so the rail is now hidden beside it and the flow's minimum width lowered;
   - worker status was truncated, so it now uses shorter words on a second line;
   - the menu screenshot had been taken mid-fade.

**Result:**
- `make gate` green (exit 0).
- Go: 931 tests, unchanged; no Go code changed.
- Vitest: 273 tests pass, up from 241.
- Playwright: 13 tests pass, up from 11: the full suite in 24.3s, run under `caffeinate -i` and on mains power.
- Initial JS: 124.1 KB gzipped (budget 150), up 8.7 KB for the simulator. It could be lazy-loaded in m6.7 if needed.

**Files:**
- web/src/sim/{pool,engine,record,session}.ts, plus their tests and fakeBroker.testutil.ts
- web/src/ui/{sim.ts,App.tsx,App.module.css}
- web/src/ui/views/{SimPanel.tsx,SimPanel.module.css,Overview.tsx,MessageDrawer.module.css}
- web/src/ui/primitives/{Slider.tsx,Slider.module.css,toast.tsx}
- web/src/ui/topology/{SimChip.tsx,SimChip.module.css,Topology.tsx,Topology.module.css,layout.ts}
- web/e2e/sim.spec.ts
- internal/ui/dist (rebuilt)
- journal/{EXECUTION,LEARNINGS,INTERFACE}.md

**Next:** m6.7:
- audits: motion, keyboard, axe, contrast, VoiceOver, reduced motion;
- the 60s performance run and the 10-minute soak, on mains power under caffeinate;
- strict 60fps (the reducer's map copying);
- screenshots;
- docs: README, ARCHITECTURE, ROADMAP §3, CONCEPTS §12;
- dependency records in DECISIONS;
- then the final report.

## 2026-12-07 09:41 WAT — m6.7 in progress: performance measured, docs written, audits prepared
**Goal:** m6.7: polish, measurement and docs (plan in the m6 brief). This entry marks the halfway point while the 10-minute soak runs.
**Steps so far:**
1. **Profiled 20s run on mains power:** 60.0 fps at 2,567 events/s; p95 and p99 16.8ms; no frame over 33ms; first paint 44ms.
   - The hottest function is the reducer's copy-on-write `queue()`, about 27ms of main thread per second. It copies a queue's message and consumer maps once per flush.
   - Left as it is, and documented in ARCHITECTURE as the first place to look if the budget tightens. Rewriting the reducer's immutability this late is not worth the risk now that the budget is met.
   - The 58.4 fps recorded in m6.3 was very likely on battery (see LEARNINGS 2026-12-04 16:15). Not proven, since that run's power source was not logged.
2. **Full 60s run (`make perf`, under `caffeinate -i`, mains power):**
   - 59.9 fps at 2,534 events/s;
   - p50 16.7ms; p95 and p99 16.8ms; worst frame 33.4ms; 3 of 3,598 frames over 33ms;
   - first paint 48ms;
   - main thread: 90ms of script, 32ms of style and 10ms of layout per second; 329ms of tasks per second in all.

   The 10-minute soak is running.
3. **Docs.**
   - CONCEPTS §12 "Seeing it: the UI": exact counts against observed history, catching up, throttled numbers, honest simulation.
   - ARCHITECTURE: a UI section, a new diagram `docs/diagrams/ui-data-flow.svg`, and file map entries.
   - ROADMAP §3 marked done, with what was built, the measured numbers and what was left out.
   - README: the UI in the intro and the quickstart ("Open http://localhost:7070", Simulate), the layout table, and the perf row (plug in, `caffeinate -i`).
   - The README screenshot (`docs/images/ui.png`) is still to come.
4. **Audits prepared.**
   - `tokens.test.ts` gained 8 contrast checks for D-024's tinted fills, compositing each `rgba` fill onto its surface. All pass.
   - `web/e2e/a11y.spec.ts`: axe (WCAG 2.0–2.2 A and AA) on every screen and overlay; every Tab stop on screen with a focus indicator; no transform animation under reduced motion, spinners excepted per D-012.
   - Not run yet, so they do not compete with the soak for CPU.

**Next:**
- the soak result;
- run the audits and fix what they find;
- measure dependency sizes for DECISIONS;
- the README screenshot and a final screenshot review;
- the closing m6.7 entry and the final report.

## 2026-12-07 09:58 WAT — m6.7 done: audits, measurement, docs. Milestone 6 complete
**Goal:** Finish m6.7 (polish, measurement and docs) and close milestone 6.
**Steps since 09:41:**
1. **10-minute soak** at about 2,500 events/s, mains power, `caffeinate -i`. The JS heap peaked at 24.9MB in the first five minutes and at 24.9MB in the second five, so memory is flat.
2. **Audits run, and what they fixed** (D-025, three LEARNINGS):
   - axe, WCAG 2.0–2.2 A and AA, on 8 states: the empty state, overview, queue page, drawer, dead letters with a body open, the jump dialog with an error, the running simulation panel, and the canvas menu.
     - Contrast failures were fades caught mid-way; the helper now waits for animations.
     - `scrollable-region-focusable`: the curl line takes a Tab stop.
     - `label-content-name-mismatch` on the queue node, the dead tray and the sim chips: names are now built from visible text.
   - Keyboard: every Tab stop is on screen and shows a focus ring.
   - Reduced motion: no transform changes in any running animation. Fixed the halo (script animation), the flow dots (transition) and the menu's `@starting-style`.
   - Contrast: 8 new token pairs for D-024's tinted fills, composited onto their surfaces. All pass.
   - VoiceOver: not possible from here. Left for Manuchim, with what to listen for, in the final report.
3. **Dependency sizes measured** from the production sourcemap and recorded in DECISIONS (PROPOSED):
   - react-dom about 64KB gzipped; react about 2.5KB plus scheduler about 1KB;
   - motion about 13KB initial and about 33KB lazy;
   - fonts: Geist Latin 28.7KB, Geist Mono Latin 22.6KB woff2.
4. **Screenshots.**
   - Reviewed at 1280, 1440 and 1920 for overview, queue and drawer, dead letters and the simulation.
   - Found and fixed one bug: in the simulation panel at 1600px, a consumer's name broke mid-word ("sim-" / "1") once its tally grew. Name and tally now stay whole and wrap as units.
   - README image `docs/images/ui.png`: 1600×960, Flaky running beside a real queue, taken with finite animations settled.
5. **One test updated, not weakened:** `overview.spec.ts` matched the queue node's name as `^demo: `. The computed name is now `demo : …` (a space between flex children), so the pattern allows spacing before the colon.

**Result:**
- **Gates green:** gofmt clean, vet silent, `go test -race`: 931 Go tests (unchanged), Vitest 281, Playwright 16 of 16, stale check passes.
- **Budgets, all met:**
  - 59.9 fps at 2,534 events/s over 60s; p95 16.8ms, worst 33.4ms;
  - memory flat over 10 minutes (24.9MB peak in both halves);
  - first paint 48ms;
  - initial JS 124.2KB gzipped (budget 150KB), CSS 9.1KB, Motion 33.1KB lazy.

**Files:**
- `docs/images/ui.png` (new);
- `web/e2e/a11y.spec.ts` (new);
- `web/src/ui/views/SimPanel.module.css`, `ConnectionPill.tsx`;
- `web/src/ui/primitives/CopyCommand.tsx`;
- `web/src/ui/topology/Topology.tsx`, `Topology.module.css`, `SimChip.tsx`, `SimChip.module.css`;
- `web/src/tokens/tokens.test.ts`, `web/e2e/overview.spec.ts`;
- `internal/ui/dist`;
- the docs from 09:41 (README, ARCHITECTURE, CONCEPTS, ROADMAP, DECISIONS, `docs/diagrams/ui-data-flow.svg`).

**Next:**
- Manuchim reviews the PROPOSED decisions: INTERFACE D-010, D-012 to D-025, and the m6 entries in DECISIONS.
- Manuchim runs a VoiceOver spot check.
- Deferred: the reducer's per-flush map copy (about 27ms/s at 2,500 events/s) is the first place to look if the frame budget tightens.

## 2026-12-07 09:59 WAT — m6.7 committed and pushed; milestone 6 closed
**Goal:** Land m6.7 on main.
**Steps:** Wrote the closing entries (this file 09:58, LEARNINGS ×3, INTERFACE D-025), added the root pointer lines, committed everything as `ac74c47` (m6.7, authored by mxnuchim, no attribution) and pushed it.
**Result:** `main` matches `origin/main`. Working tree clean. Final report given to Manuchim.
**Files:** `EXECUTION.md`, `LEARNINGS.md`, `INTERFACE.md` (root pointers, written after the 09:58 entry).
**Next:** Manuchim reviews the PROPOSED decisions (INTERFACE D-010, D-012 to D-025; DECISIONS m6 entries) and runs a VoiceOver spot check.

## 2026-12-12 08:48 WAT — A startup banner, so you can see the broker is running
**Goal:** Manuchim couldn't tell the broker had started: the only output was a `level=INFO msg="relaymq listening"` line. He asked for something friendlier.
**Steps:**
1. Added `cmd/relaymq/banner.go`:
   - `isTerminal` (stdlib `ModeCharDevice`);
   - `newStyle` (xterm-256 orange, off with `NO_COLOR` or `TERM=dumb`);
   - `appURL` (prints `localhost` for every-interface addresses, and the real port);
   - `printBanner`.
2. `run()`:
   - At a terminal, prints the banner instead of the "listening" line, folds the in-memory warning into it, and says "Stopping…" and "Stopped." on Ctrl-C.
   - Anywhere else, the log lines are unchanged.
3. Fixed a bug found on the way: "listening" was printed before the port was bound. It now calls `net.Listen` first, then `srv.Serve(ln)`. See LEARNINGS.
4. Tests:
   - 5 new tests for the URL rules, the banner content, the in-memory warning, colour switches, and terminal detection;
   - `TestListenFailureExitsWithAnError` now also checks that no "listening" is printed.
5. Checked by hand:
   - under a pseudo-terminal (`script`), the banner and Ctrl-C lines are right, with correct escape codes;
   - with stderr to a file, the output is exactly the four old log lines.
6. README:
   - the quickstart shows the banner;
   - Configuration explains terminal output against log output, and `NO_COLOR`;
   - removed a stray empty header row above the configuration table.

**Result:** gofmt clean, vet silent; `go test -race ./...` runs 936 tests (was 931), 0 failing. The web UI is unchanged.
**Files:** `cmd/relaymq/banner.go` (new), `cmd/relaymq/banner_test.go` (new), `cmd/relaymq/main.go`, `cmd/relaymq/main_test.go`, `README.md`.
**Next:** Manuchim reviews D-026 and carries on with hands-on testing.

## 2026-12-12 08:49 WAT — Startup banner committed and pushed
**Goal:** Land the banner change on main.
**Steps:** Committed as `9cff340` (authored by mxnuchim, no attribution) and pushed.
**Result:** `main` matches `origin/main`.
**Files:** none beyond the 08:48 entry. The root pointer files were written after that entry, which is why this one exists. Next time, write the root pointers before the journal entry.
**Next:** Manuchim tries the banner (`go build -o relaymq ./cmd/relaymq && ./relaymq`) and reviews D-026.

## 2026-12-12 09:06 WAT — Queues can be deleted; the sandbox can be removed after a simulation
**Goal:** Manuchim: "I started a simulation, but now I can't leave and go back to the root screen where I saw that there were no queues." The sandbox queue lived on in the data dir, and the API had no way to remove a queue.
**Steps:**
1. **Broker.**
   - `Broker.DeleteQueue`: stops just that queue's goroutine (a per-actor cancel), renames its directory to `<hex>.deleted`, fsyncs the parent, removes the files, and emits `queue_deleted` at last seq + 1.
   - Open removes leftover tombstones.
   - Callers racing a delete get 404, not "shutting down". Long-polls are answered at once. Publishes retry into a fresh queue.
   - New `queue.EventQueueDeleted` and an exported `wal.SyncDir`.
2. **API.** `DELETE /v1/queues/{name}` returns 204, or 404 if unknown.
3. **UI data.**
   - `queue_deleted` drops the queue and its seq, so a new queue by that name starts clean.
   - This also works mid-resync and when the delete lands between a catch-up snapshot and its buffered events.
   - Message steps are now typed `MessageEventType`.
4. **Simulator.**
   - `removeQueue()`: only while stopped; treats 404 as done; resets the totals.
   - Workers record which lease they abandoned when they crashed.
5. **Panel.** "Remove sandbox queue" once stopped, and "Remove it" on the leftover notice. Removing closes the panel and toasts. Crash wording is now honest (D-027).
6. **A flaky e2e test made robust.** The crash step retries until sim-1 really held a lease. See LEARNINGS.
7. **Docs.** README API reference (DELETE, `queue_deleted`, seq per lifetime); DECISIONS "Queues can be deleted" (PROPOSED).

**Result:**
- gofmt clean, vet silent, `go test -race`: 947 Go tests (was 936). 11 are new: 9 broker, 1 HTTP, 1 stream.
- Vitest: 290 (was 281).
- Playwright: 17 of 17, including the new "removing the sandbox takes the broker back to no queues". The sim spec passed 4 runs in a row.
- Stale check passes. Initial JS is 124.8KB gzipped.

**Files:**
- Go:
  - `internal/broker/{broker,actor}.go`, `internal/broker/delete_test.go` (new);
  - `internal/queue/event.go`, `internal/wal/wal.go`;
  - `internal/httpapi/server.go` and its tests.
- Web:
  - `web/src/data/{types,state,reducer,api}.ts`, `web/src/sim/engine.ts`, `web/src/sim/fakeBroker.testutil.ts`;
  - `web/src/ui/views/{SimPanel.tsx,SimPanel.module.css,EventInspector.tsx}`, `web/src/ui/topology/choreo.ts`, `web/src/ui/primitives/Icon.tsx`;
  - tests: `reducer.test.ts`, `engine.test.ts`, `e2e/sim.spec.ts`;
  - `internal/ui/dist`.
- Docs: `README.md`, `docs/DECISIONS.md`.

**Next:**
- Manuchim reviews D-027 and the DECISIONS entry.
- Then the npm question he asked mid-task: shipping RelayMQ through npm (the client SDK and the broker binary).

## 2026-12-12 09:44 WAT — m7: the npm package (`npm install relaymq`)
**Goal:** Manuchim: "I want users to be able to say npm install relaymq and use it in their typescript project". Then "start m7. Push to github when done and validated".

**Steps:**
1. **Broker.**
   - `version` became a `var`, so builds can stamp it with `-ldflags -X`.
   - The `relaymq listening` log line gained `url=` with the real port.
   - New test: `TestTheListeningLineCarriesTheRealURL`.
2. **`npm/relaymq`.** The package, ESM-only, for Node 20.19 and newer:
   - `src/client.ts`: `RelayMQ` with publish, receive, queues, createQueue, deleteQueue, deadLetters, requeue and health. Uses only fetch.
   - `src/consume.ts`: the worker loop. Concurrency, lease extension at half the remaining time, ack on return, nack on throw, a lost lease aborting `job.signal`, waiting for a missing queue, backoff with jitter, graceful `stop()`.
   - `src/broker.ts`: `startBroker()` and `binaryPath()`.
   - `bin/relaymq.js`: the `npx relaymq` launcher, with signal handling (see LEARNINGS).
   - `src/errors.ts`: the error classes.
3. **Distribution.** `npm/scripts/build.mjs`:
   - cross-compiles a static binary into six platform packages, `@relaymq/{darwin,linux,win32}-{arm64,x64}`, each with `os` and `cpu`, listed in the main package's `optionalDependencies`;
   - checks that the list matches;
   - packs every tarball into `npm/dist/tarballs`.
4. **`examples/node`.** A worker, a producer, and a demo that starts its own broker. The demo runs 20 jobs, and expects 18 acked and 2 dead letters.
5. **`npm/scripts/smoke.mjs`.** Installs the packed tarballs into a copy of `examples/node`, then:
   1. runs `npx relaymq version`;
   2. runs `npx relaymq`, checks `/healthz` and the UI, and checks it exits 0 on SIGTERM;
   3. typechecks under NodeNext, bundler and node10 resolution;
   4. runs the demo;
   5. loads the package from CommonJS;
   6. runs a worker and a producer as separate processes.

   Two runs failed on the way and were fixed: `npx --no` swallowing flags, and TS 6 refusing node10 (see LEARNINGS).
6. **Makefile.** New targets `npm-deps`, `npm-gate` (typecheck and tests), `npm-build` (with `HOST=1` for this machine only) and `npm-smoke`. `make gate` now includes `npm-gate`.
7. **Docs.**
   - README: a "From Node and TypeScript" section, the `url=` field, and "Developing the npm package".
   - ROADMAP: §4 marked built, with what was built.
   - ARCHITECTURE: a section on the npm package, and the file map.
   - DECISIONS: a new "The npm package" section, with 9 PROPOSED entries:
     - the platform packages;
     - the SIGINT launcher;
     - ESM-only;
     - fetch-only;
     - consume semantics;
     - the `url=` line;
     - the dependencies (typescript 24 MB, vitest 3.3 MB, @types/node 2.7 MB; none ship);
     - private until publish;
     - (with the earlier SDK entry pointing to it).

**Result:**
- `make gate` passes:
  - gofmt clean and vet silent;
  - 948 Go tests (was 947);
  - Vitest 290;
  - npm 32 (11 client, 11 consume, 10 broker and launcher);
  - stale check passes, and initial JS is 124.8 KB gzipped.
- Playwright: 17 of 17.
- `build.mjs` for all six targets earlier in the session: the main package is about 13 KB packed (14.6 KB with its README). Each platform package is about 3.0 MB packed and 7–7.7 MB unpacked. The Linux binaries are static, and the exec bit survives packing.
- `npm-smoke` passes all six checks on darwin-arm64. npm skipped the five unpublished optional platform packages without error.
- Not done:
  - publishing, which needs Manuchim's npm account;
  - a licence;
  - a release workflow.

  The packages are marked `"private": true` until then.

**Files:**
- `cmd/relaymq/{main.go,main_test.go}`;
- `npm/relaymq/**` (package.json, package-lock.json, tsconfigs, src, bin, test, README);
- `npm/scripts/{build,smoke}.mjs`;
- `examples/node/**`;
- `Makefile`, `.gitignore`;
- `README.md`, `docs/{ROADMAP,ARCHITECTURE,DECISIONS}.md`.

**Next:** discuss publishing with Manuchim:
- the npm account and the `@relaymq` scope;
- a licence;
- 2FA, and the publish order (platforms first);
- a GitHub Actions release on tag, with provenance.

## 2026-12-12 09:44 WAT — m7 addendum: the launcher was ignored by git
**Goal:** Commit m7 completely.
**Steps:** A dry-run `git add` showed that `npm/relaymq/bin/relaymq.js` was hidden by the repo-wide `bin/` ignore rule. Added `!npm/relaymq/bin/` to `.gitignore`. See LEARNINGS.
**Result:** The launcher is now included. No code changed, so the earlier gate result stands.
**Files:** `.gitignore`, `journal/LEARNINGS.md`, `LEARNINGS.md`.
**Next:** Commit and push m7.

## 2026-12-12 10:02 WAT — npm release prep
**Goal:** Get everything ready for Manuchim's first `npm publish`, and for releases from CI after that. He has created the npm account (with 2FA) and the `relaymq` organisation, and chose MIT. Nothing is published: that is his step.
**Steps:**
- `LICENSE` (MIT, "Copyright (c) 2026 Manuchim"). `"license": "MIT"` and `LICENSE` in `files`. `"private": true` removed.
- `build.mjs`:
  - platform manifests get `publishConfig.access: public`, because scoped packages default to restricted;
  - it writes `npm/dist/build.json` (version, commit, dirty, hostOnly).
- `npm/scripts/publish.mjs` (with `--dry-run`):
  - order: the platform packages first, then relaymq;
  - it refuses a host-only, stale, other-version or dirty build, and a dirty tree;
  - it skips versions already on the registry, so it can be rerun;
  - prereleases go to the `next` tag.
- `npm/scripts/version.mjs` sets the version in package.json and the lockfile.
- `.github/workflows/release.yml`, on a `v*` tag:
  - checks the tag against the version, and npm ≥ 11.5.1;
  - runs `go-gate`, `npm-gate`, `npm-build` and `npm-smoke`;
  - runs `publish.mjs` through trusted publishing (OIDC, `id-token: write`), with no token.
- **The first gate run failed in `npm ci`** (see LEARNINGS, this timestamp). The fix: platform `optionalDependencies` are added only to a staged published copy, `npm/dist/relaymq`. They are removed from the source package.json and the lockfile.
- Docs:
  - README: a "Releasing" section, and "Licence";
  - DECISIONS: MIT CONFIRMED by Manuchim; the release process PROPOSED; a cost note on the optional deps;
  - ARCHITECTURE: the file map, and the staged copy;
  - ROADMAP §4: the release prep.
**Result:**
- `caffeinate -i make gate`: exit 0.
  - Go packages all ok.
  - Vitest 290 of 290.
  - The stale check passes. Initial JS is 124.8 KB gzipped.
  - npm: 32 of 32.
- A fresh `npm ci --dry-run` from package.json and the lockfile alone: exit 0. It was EUSAGE before the fix.
- `make npm-build HOST=1` then `make npm-smoke`: all six checks pass on darwin-arm64.
- The packed relaymq has license MIT, no scripts or devDependencies, and the six pins at 0.1.0. Each platform tarball has LICENSE, bin, package.json and README.
- `publish.mjs --dry-run` refuses the HOST=1 build.
- Commit 8753ea6. A full `make npm-build` from it:

  | Package | Packed | Unpacked |
  |---|---|---|
  | relaymq | 15.1 KB | 47.3 KB |
  | each platform package | 2.9–3.3 MB | 7.0–7.7 MB |

  `build.json` shows dirty false and hostOnly false.
- `node npm/scripts/publish.mjs --dry-run` ran all seven, platforms first, "tag latest and public access (dry-run)". Nothing was uploaded.
- YAML parses. The workflow has not run yet: it only runs on a tag.
**Files:**
- `LICENSE`, `.github/workflows/release.yml`;
- `npm/scripts/{build,publish,version}.mjs`;
- `npm/relaymq/package{,-lock}.json`;
- `README.md`, `docs/{ARCHITECTURE,DECISIONS,ROADMAP}.md`.
**Next:**
1. Manuchim runs `npm login`, `make npm-build` and `node npm/scripts/publish.mjs`.
2. Add the trusted publisher (mxnuchim/relaymq, release.yml) on each of the seven packages.
3. Set "require 2FA, disallow tokens".
4. Later releases go through `version.mjs` and a tag.

## 2026-12-12 10:18 WAT — relaymq 0.1.0 published; the post-publish race closed
**Goal:** Check Manuchim's first publish, and fix why his first `npx relaymq@0.1.0 version` said the broker was not installed.
**Steps:**
- Manuchim ran `npm login`, `make npm-build`, `publish.mjs --dry-run` and `publish.mjs`. All seven packages went out, platforms first.
- The registry check showed every version listed, but the relaymq tarball still 404 (see LEARNINGS, this timestamp). It became downloadable about 20 seconds later.
- His npx cache entry `8ea77456b89e9fbb` holds relaymq without `@relaymq`. I left it for him to remove.
- A clean install from the registry, with a scratch npm cache, works end to end.
- `publish.mjs` now waits, up to 15 minutes, for each platform tarball before publishing relaymq, then for relaymq's own.
- `broker.ts`: the not-installed message now covers a release minutes old, and `npm cache npx rm`.
- Docs:
  - README: "On npm as relaymq since 0.1.0";
  - ROADMAP §4: published;
  - DECISIONS: the wait.
**Result:**
- `make npm-gate`: 32 of 32.
- `node --check` passes on publish.mjs.
- HEAD of both 0.1.0 tarballs returns 200.
**Files:** `npm/scripts/publish.mjs`, `npm/relaymq/src/broker.ts`, `README.md`, `docs/{ROADMAP,DECISIONS}.md`.
**Next:**
- Trusted publishing on each of the seven packages, then "require 2FA, disallow tokens".
- The broker.ts message ships with the next release (0.1.1).

## 2026-12-12 10:29 WAT — staged releases
**Goal:** Make the release workflow fit the trusted publisher Manuchim set up ("npm stage publish" only), and give him a fast way to configure the other six packages.
**Steps:**
- Read `npm help stage` and `npm help trust` (see LEARNINGS, this timestamp).
- `npm/scripts/registry.mjs`: one platform list (`TARGETS`, `PLATFORM_PACKAGES`), `published()` and `downloadable()`. `build.mjs` and `publish.mjs` import it.
- `publish.mjs --stage` runs `npm stage publish` from each built package directory, with no download waits. It ends by saying to run `approve.mjs`.
- `npm/scripts/approve.mjs <version> [--dry-run]`:
  - finds every stage id first;
  - approves the platforms, waits until each can be downloaded, then approves relaymq;
  - skips packages that are already public.
- `release.yml`:
  - installs npm@11 and checks that `npm stage` exists;
  - stages instead of publishing;
  - writes the approve command to the job summary.
- Docs: README "Releasing"; DECISIONS (CI stages, Manuchim approves); the ARCHITECTURE file map.
**Result:**
- `approve.mjs 0.1.0 --dry-run` reports all seven "already public".
- `npm stage publish --dry-run` in `npm/dist/platforms/darwin-x64` packed the same shasum as the published 0.1.0 tarball (8629a9ee…), then refused the existing version, as expected.
- `make npm-gate`: 32 of 32. The workflow YAML parses.
- `make npm-build HOST=1` works after the refactor.
- Not yet exercised: a real staged upload and a real approval. Both wait for 0.1.1.
**Files:** `npm/scripts/{registry,approve,publish,build}.mjs`, `.github/workflows/release.yml`, `README.md`, `docs/{DECISIONS,ARCHITECTURE}.md`.
**Next:**
1. Manuchim sets up trusted publishing (stage only) and publishing access on the other six.
2. Release 0.1.1 before 2026-12-14 09:24 UTC, to validate the trusted publishers.

## 2026-12-12 10:39 WAT — release 0.1.1 prepared
**Goal:** Prepare the first release through the workflow: stage from CI, then approve with 2FA. It also validates the trusted publishers before their 2026-12-14 09:24 UTC deadline. Manuchim has configured all seven: stage-only, plus publishing access.
**Steps:**
- `version.mjs 0.1.1`.
- `CHANGELOG.md` (0.1.0, 0.1.1).
- `examples/node/README.md`: the tarball names now read the version instead of hard-coding 0.1.0.
- `make gate`.
- Commit 26f7cbb, "release 0.1.1".
- A rehearsal of `release.yml`'s steps in a fresh `git clone` (macOS, not the Linux runner):
  1. the tag check;
  2. `go-gate`;
  3. `npm-gate`, with a fresh `npm ci`;
  4. `npm-build` of all six;
  5. `npm-smoke`;
  6. `publish.mjs --stage --dry-run`.
**Result:**
- `make gate`: exit 0 (Vitest 290, npm 32).
- The rehearsal passed every step:
  - `build.json`: 0.1.1, commit 26f7cbb, dirty false;
  - the smoke test: "relaymq 0.1.1 works as installed";
  - the working tree stayed clean (0 entries);
  - the dry run staged all seven, platforms first;
  - the built `broker.js` has the new message.
- Not run: the workflow itself, on Ubuntu, with OIDC. It starts when `v0.1.1` is pushed, which is Manuchim's call.
**Files:** `npm/relaymq/package{,-lock}.json`, `CHANGELOG.md`, `examples/node/README.md`.
**Next:**
1. Manuchim pushes `v0.1.1`, and the workflow stages the release.
2. He runs `approve.mjs 0.1.1`.
3. Check the stage-list parsing, the trusted publisher validation, and a scratch-cache install.

## 2026-12-12 10:59 WAT — the v0.1.1 run failed; Linux SIGTERM orphan fixed
**Goal:** Find and fix why release run 48958948709 failed.
**Steps:**
- Manuchim pasted the log: the smoke test said "npx relaymq exited null on SIGTERM".
- Read npm's `run-script` and `libnpmexec`. Tried dash locally, which did not reproduce it.
- The smoke test now checks that the broker stops, prints the process tree, and adds a GitHub annotation.
- `.github/workflows/ci.yml`: gates, a host build and the smoke test on Linux, on every push to main and every PR.
- CI run 48960248466 showed the orphan (see LEARNINGS, this timestamp).
- The launcher now watches its parent under npm. Two tests were added, 32 → 34.
- `CHANGELOG.md` 0.1.1: the fix.
**Result:**
- `make gate`: exit 0. Vitest 290; npm 34 of 34.
- The new "under npm" test fails against the old launcher and passes with the fix.
- `make npm-smoke` passes on darwin-arm64.
- The Linux result comes from CI after this push.
- Nothing has been staged or published. npm has 0.1.0 only. The tag `v0.1.1` still points at 26f7cbb, without the fix.
**Files:**
- `npm/relaymq/bin/relaymq.js`, `npm/relaymq/test/broker.test.ts`;
- `npm/scripts/smoke.mjs`;
- `.github/workflows/ci.yml`;
- `CHANGELOG.md`.
**Next:**
1. CI goes green on Linux.
2. With Manuchim's OK, move `v0.1.1` to the fixed commit (nothing was published from it), which reruns the release.
3. Then `approve.mjs 0.1.1`.

## 2026-12-12 11:06 WAT — 0.1.1 staged
**Goal:** Rerun the release with the Linux fix.
**Steps:**
- With Manuchim's OK, moved `v0.1.1` from 26f7cbb to 3c1509e and force-pushed the tag. Nothing had been staged or published from 26f7cbb.
- CI run 48960691228 on 3c1509e was green on Linux, including the smoke test's check that SIGTERM to npx stops the broker.
- Release run 48960988089 passed every step and staged all seven.
**Result:**
- `npm view relaymq@0.1.1` gives 404, and `latest` is still 0.1.0: nothing is public.
- `npm stage list relaymq --json` shows one entry: `actor` "GitHub Actions", `actorType` "trusted automation", `status` "validating".
- `approve.mjs 0.1.1 --dry-run` found a stage id for all seven. The parsing works on the real shape, now recorded in its comment.
**Next:**
- Manuchim runs `approve.mjs 0.1.1`.
- Then check a scratch-cache install, and that the trusted publishers no longer show "Pending validation".

## 2026-12-12 11:13 WAT — relaymq 0.1.1 public
**Goal:** Verify the first release made through the workflow.
**Steps:** Manuchim ran `approve.mjs 0.1.1` and approved all seven. I checked the result from a scratch npm cache.
**Result:**
- `latest` is 0.1.1 on relaymq and on each platform package checked: darwin-arm64, linux-x64 and win32-x64.
- Each has `dist.attestations.provenance` (`https://slsa.dev/provenance/v1`).
- `npx --yes relaymq@0.1.1 version` prints "relaymq 0.1.1".
- `npm install relaymq@0.1.1` added 2 packages (relaymq and darwin-arm64).
- The installed launcher has the parent watch, and `broker.js` has the new message.
- publish, then consume, against `startBroker()`: "got ada@example.com".
- ROADMAP §4 updated.
- Not checked by me: whether the trusted publisher pages still say "Pending validation". They need Manuchim's login.
**Next:** Manuchim chooses what follows: confirming the PROPOSED decisions, a Docker image, the UI gate in Linux CI, GitHub Releases from the CHANGELOG, or something else.

## 2026-12-12 11:30 WAT — Docker image; payflow, a project to try RelayMQ on
**Goal:** Two things Manuchim asked for:
- a Docker image of the broker;
- a test project, a simple payment gateway, built without relaymq, with steps for him to add it himself, by npm and by Docker.
**Steps (Docker):**
- `cmd/relaymq/healthcheck.go`: `relaymq healthcheck [--addr] [--timeout]` asks `/healthz` and exits 0 or 1. Tests: healthURL cases, ok/503/wrong-body/nothing-listening, RELAYMQ_ADDR, usage errors. Usage text updated.
- `Dockerfile`: a golang:1.27-alpine build on $BUILDPLATFORM that cross-compiles, then `FROM scratch`.
  - It runs as user 65532, with `/data` owned by that user.
  - `ENV RELAYMQ_ADDR=:7070 RELAYMQ_DATA_DIR=/data`, `VOLUME /data`.
  - `HEALTHCHECK` is `relaymq healthcheck`. OCI labels are set.
- `.dockerignore` is an allow-list.
- `tools/docker/smoke.sh` checks:
  - the version;
  - healthy, `/healthz` and the UI;
  - after a publish, `docker stop` exits 0 with "relaymq stopped";
  - a new container on the same volume still has ready=1.
- `make docker` and `make docker-smoke`.
- `ci.yml` gets a `docker` job: the smoke test, then an arm64 cross-build.
- `release.yml` gets a `docker` job (needs publish):
  - the smoke test on the release image;
  - a buildx amd64+arm64 push to ghcr.io (`<v>`, `<major.minor>`, `latest`), with provenance (mode=max) and an SBOM, using GITHUB_TOKEN.
- Docs: README "With Docker" (run, Compose, the uid and bind-mount note, tags) and the healthcheck under Configuration; DECISIONS "The Docker image" (3 PROPOSED); ARCHITECTURE; ROADMAP.
**Steps (payflow, /Users/mxnuchim/Documents/payflow, its own git repo, commit 580b7f5):**
- No dependencies at run time; Node 22.18 runs the TypeScript. `devDependencies`: typescript and @types/node, for editors.
- A fake bank: slow, a 15% outage rate, idempotent by key, and test cards for approved, declined and always-erroring.
- A flaky merchant webhook endpoint: 25% of deliveries get a 500, and it counts duplicates by event id.
- The API charges the card and delivers the webhook inline, on purpose.
- `gateway.ts` makes one attempt per call. `api-client.ts` and the `/internal` routes are there for a worker.
- `simulate.ts` reports API latency, final statuses, and what the bank and merchant saw.
- `ADDING-RELAYMQ.md`: Part A (npm), seven steps; Part B (Docker).
**Result:**
- **Go:** gofmt and vet clean; `go test -race ./cmd/...` ok; `make go-gate` ok.
- **healthcheck against a real broker:** "healthy", exit 0; after SIGTERM, "connection refused", exit 1.
- **Docker:** not built locally (no Docker on this Mac). It depends on CI run da44921, still pending when this was written.
- **payflow, before RelayMQ** (a scratch copy; typecheck ok): `simulate 20` gave
  - API median 1000 ms, slowest 1609 ms;
  - 15 succeeded, 3 failed (bank 503), 2 declined;
  - 3 webhooks lost.
- **payflow, after the guide's steps**, applied verbatim to the scratch copy with relaymq 0.1.1 from npm (typecheck ok). Broker on :7077 in memory, two workers, one killed with `kill -9` at +2.5 s, `simulate 30`:
  - API median 66 ms, slowest 80 ms;
  - 27 succeeded, 2 declined, 1 failed (the 0119 card, after 5 attempts);
  - all 30 webhooks delivered;
  - the bank answered 2 repeat requests without charging again, and the merchant got 1 duplicate (ignored);
  - both queues: acked 30, dead 0;
  - all settled in 34.4 s, mostly the killed worker's 15 s lease plus the 0119 backoffs.
- These numbers are quoted in the guide.
**Files:** `cmd/relaymq/{healthcheck.go,healthcheck_test.go,main.go}`, `Dockerfile`, `.dockerignore`, `tools/docker/smoke.sh`, `Makefile`, `.github/workflows/{ci,release}.yml`, `README.md`, `docs/{DECISIONS,ARCHITECTURE,ROADMAP}.md`. payflow is outside this repo.
**Next:**
1. The Docker CI result.
2. Manuchim works through ADDING-RELAYMQ.md.
3. The image reaches ghcr.io with the next release (0.1.2). Its package may need setting to public once.

## 2026-12-12 11:39 WAT · payflow in Docker; release 0.1.2 prepared
**Goal:** answer "can I run payflow on a new computer with only Docker, RelayMQ and all?" and make the answer yes.
**Steps:**
- **Docker CI:** read the public Actions page. "Run 5 of ci" (da44921, the image) and "Run 6 of ci" (dce3f27) completed successfully. That covers the image smoke test and the arm64 cross-build.
- **payflow** (its own repo, ~/Documents/payflow, commit 51b6080):
  - `Dockerfile`: node:24-alpine. It runs `npm ci --omit=dev --omit=optional`, or `npm install` when there is no lockfile yet, since payflow has no dependencies before the guide. The client needs no broker binary.
  - `compose.yaml`: relaymq (`ghcr.io/mxnuchim/relaymq:0.1`), world, api, and `simulate` (profile `tools`).
    - `world` and `api` have wget health checks; api waits for relaymq and world to be healthy.
    - `init: true`, so `docker stop` is immediate.
    - The failure rates are passed through from the shell (an empty value falls back to config's default).
  - `simulate.ts` exits 1 if payments are still unsettled after 2 minutes, so CI catches a missing worker.
  - `.github/workflows/compose.yml`: `docker compose up --build --wait`, then `docker compose run --rm simulate 30`.
  - Guide: part B now points to the 0.1.2 image, and a new part C covers the worker service, the run, and the experiments as Docker commands.
  - The worker's consumer name is now `worker-<host>-<pid>`. Inside containers every pid is the same (1, or a small number under init), so a name built from the pid alone would make every worker look like one consumer in the UI.
- **RelayMQ 0.1.2:** version bumped with `version.mjs`, CHANGELOG entry (the image, `relaymq healthcheck`), README tags note updated.
**Result:**
- `make gate` exit 0 (npm 34 tests).
- The guide's worker, as now written, passes `tsc` in the scratch copy.
- **Not verified:** payflow's Compose setup has not run anywhere; there is no Docker here. Its CI will check it once payflow is on GitHub and the 0.1.2 image exists. Until then, `ghcr.io/mxnuchim/relaymq:0.1` does not exist, so `docker compose up` fails at the pull.
**Files:** `npm/relaymq/package.json`, `npm/relaymq/package-lock.json`, `CHANGELOG.md`, `README.md`; payflow is outside this repo.
**Next:**
1. Manuchim's OK to push `v0.1.2`. Release run, then `approve.mjs 0.1.2`.
2. Make the ghcr.io package public, once, in its GitHub package settings.
3. Manuchim creates a GitHub repo for payflow and pushes it; its compose CI is the first real Docker run of payflow.

## 2026-12-12 11:57 WAT · relaymq 0.1.2 public; payflow without Docker, rehearsed as a new computer
**Goal:** publish 0.1.2 (Manuchim said "yes push the tag", then "lets publish 0.1.2"). Then drop Docker from payflow ("I don't care about it") and make it run on a new computer.
**Steps:**
- **Release:**
  - Tag `v0.1.2` (9ae5e5e) pushed with Manuchim's OK.
  - "Run 3 of release" completed successfully at about 11:50. The publish job staged all seven packages: the `approve.mjs 0.1.2 --dry-run` output listed seven stage ids. The docker job pushed the image.
  - Manuchim approved. His first `npx relaymq@0.1.2` failed with ETARGET (see LEARNINGS, same time). Fixed in `registry.mjs`, `approve.mjs` and `publish.mjs`.
- **payflow:**
  - 4c76daa removed the Dockerfile, .dockerignore, compose.yaml and the compose CI. The guide is back to the npm steps only, with the headings promoted. The worker is back to `worker-${process.pid}`, byte-identical to the version tested with 0.1.1.
  - `simulate.ts` keeps its exit code 1 when payments are still unsettled.
  - d0e0c74 adds "On a new computer" to the README: Node 22.18+, and the `.ts` error older versions give; get the folder; the ports and how to move them.
**Result:**
- **0.1.2 from an empty npm cache:** `npx relaymq@0.1.2 version` prints "relaymq 0.1.2". `healthcheck` against nothing listening exits 1 with "connection refused".
- **New-computer rehearsal:** a fresh `git clone` of payflow and an empty npm cache, on the default ports.
  - Before RelayMQ, `simulate` (20 payments): 17 succeeded, 2 declined, 1 failed; 7 webhooks lost.
  - Then `npm install relaymq` added 5 packages (relaymq 0.1.2 with darwin-arm64, plus the dev dependencies).
  - Guide steps 3–5 were extracted from the markdown and applied verbatim. `tsc` ok.
  - Ran `npx relaymq`, world, api, and two workers; one worker was killed with `kill -9` at +2.5 s; then `simulate 30`:
    - API median 75 ms, slowest 126 ms;
    - 27 succeeded, 2 declined, 1 failed (the 0119 card);
    - 30 webhooks delivered;
    - the bank answered 2 repeat requests without charging again;
    - the merchant failed 10 deliveries, all retried;
    - both queues: acked 30, dead 0;
    - settled in 24.2 s.
  - The broker stopped gracefully. No test process left running; no port left listening.
- `downloadable()` against 0.1.2 returns in 1.7 s. The metadata check is true for 0.1.2 and false for a version that doesn't exist (9.9.9).
**Files:** `npm/scripts/{registry,approve,publish}.mjs`, `docs/ROADMAP.md`. payflow is outside this repo.
**Next:**
- Manuchim puts payflow on the new computer: a GitHub repo he creates, or a git bundle.
- The ghcr.io image is still private until made public; not needed now.

## 2026-12-12 12:07 WAT · payflow without a queue: the failure experiments
**Goal:** Manuchim asked for steps to observe payflow without queues, and whether I had done it. Before this I had only run the plain simulation; the failure cases had never been tried.
**Steps:** in ~/Documents/payflow, with no RelayMQ, on the default ports:
- one payment by hand;
- the world stopped 0.4 s into a burst of 30 and restarted 3 s later;
- the API killed with `kill -9` 0.6 s into a burst of 30, then restarted.
**Result:**
- **One payment:** 201 after 0.59 s.
- **Plain runs of 20:** median 1000–1079 ms; 1–4 payments failed per run; 3–7 webhooks lost per run.
- **Bank outage:** all 30 payments failed and all 30 webhooks were lost. Nothing retries them.
- **API crash:** none of the 30 customers got an answer. The bank had made charges anyway: 22 approved in the first run, 2 in the second, depending on timing. The merchant heard about 3 and 0. After the restart the API had 0 payments, so customers were charged with no record anywhere in payflow.
- **Bug found:** the simulator crashed with a stack trace whenever the API, bank or merchant was unreachable.
  - Fixed: it counts customers with no answer (and why) and stops waiting with a reason. It reports the bank or merchant as "not reachable", and exits 1.
  - Re-run: all three scenarios now print a report. `tsc` ok.
- README "See it for yourself": five steps (the normal run, one timed payment, the three counts, the bank going down, the API crashing).
- payflow 932b617. `~/Documents/payflow.bundle` rebuilt and verified.
**Files:** none in this repo; payflow only.
**Next:** Manuchim runs it on the new computer.

## 2026-12-12 12:21 WAT · payflow: one command
**Goal:** Manuchim: "I said I want a simple project. why two commands for world and api". Make payflow one command.
**Steps:** (payflow f362902)
- `src/start.ts` replaces `world.ts`. `npm start` runs the bank and the merchant in-process, and the API as a child process that is restarted 1 s after it dies. The `world` and `api` scripts are gone.
- Outages on demand replace stopping processes and restarting them with env vars:
  - `POST /outage` (optional `{"seconds":n}`, default 30) and `DELETE /outage`, on the bank (every charge gets 503) and on the merchant (every webhook gets 500).
  - `outageSeconds()` in `lib/http.ts` validates the length.
- `POST /internal/crash` on the API exits the process mid-work, so the crash experiment needs no quick Ctrl-C.
- **README:** a "Run it" section with the two commands. "See it for yourself" now uses curl for the outages and the crash.
- **README, corrected:** a queue does not fix the API-crash case. Payments live in the API's memory, so a crash loses them even with RelayMQ; a real gateway saves to a database first. "Lost on a crash" is no longer listed as something the guide fixes. My chat message before this one had wrongly said the jobs would save step 5.
- **Guide step 6:** four terminals (npx relaymq, npm start, worker, simulate).
- **Guide 7.5:** a 10 s bank outage by curl. It notes that a charge's 5 attempts give about 15 s of retries.
- **Guide 7.6:** dead letters with a 300 s merchant outage, ended by `DELETE`.
**Result:**
- **Without a queue, `npm start`:**
  - the normal run of 20: 16 succeeded, 2 failed, 2 declined; 5 webhooks lost;
  - a 10 s bank outage: all 20 failed;
  - a crash 0.5 s into 30 payments: all 30 got no answer; the API restarted with 0 payments while the bank's charges went from 18 to 44; the merchant heard of none;
  - SIGINT to npm start's processes: nothing left running, no port listening.
- **The guide on a fresh clone** (empty npm cache, relaymq 0.1.2, code extracted verbatim; tsc ok):
  - step 6, 30 payments: 27 succeeded, 2 declined, 1 failed (0119); 30 webhooks delivered; 23.1 s;
  - 7.5, a 10 s bank outage, 30 payments: the same 27/2/1, all delivered, 25.6 s;
  - 7.6: 5 dead letters after 65 s; the outage ended and all 5 requeued (204 each); all delivered; both queues at dead 0;
  - cleanup: nothing left running.
- `~/Documents/payflow.bundle` rebuilt.
**Files:** none in this repo; payflow only.
