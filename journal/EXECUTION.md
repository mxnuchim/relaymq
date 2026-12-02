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
