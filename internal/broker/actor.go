// Package broker wraps the pure queue state machine in goroutines.
//
// internal/queue is deliberately single-threaded and knows nothing about
// concurrency. This package adds exactly one concern on top: safe concurrent
// access. It does that with the actor pattern from CLAUDE.md — each queue is
// owned by one goroutine, and every operation is a command sent to that
// goroutine over a channel. Nothing else ever touches a *queue.Queue, so the
// state machine stays single-threaded even under load, and the race detector
// has nothing to find.
package broker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mxnuchim/relaymq/internal/queue"
	"github.com/mxnuchim/relaymq/internal/wal"
)

// ErrShutdown is returned by every operation once the owning goroutine has
// stopped. It is a distinct sentinel so callers (and the HTTP layer in M2) can
// tell "the broker is going away" apart from "your request was invalid".
var ErrShutdown = errors.New("relaymq: broker is shut down")

// ErrStorage means the write-ahead log could not make a change durable. The
// operation that hit it may have changed the queue in memory, but it was not
// confirmed — and from then on the queue refuses everything, reads included,
// because memory and disk no longer agree. Restarting the broker replays
// what is really on disk.
var ErrStorage = errors.New("relaymq: storage failure; restart the broker to recover from the write-ahead log")

// maxBatch is how many commands one fsync may cover. It matches the command
// channel's buffer, so a full channel drains in one batch.
const maxBatch = 64

// DefaultSweepInterval is how often the actor reclaims expired leases.
const DefaultSweepInterval = time.Second

// command is one unit of work for a queue's owning goroutine.
//
// Each command carries its own reply channel rather than sharing one, which is
// what makes concurrent callers safe: a reply can only ever reach the caller
// that is waiting for it. The channels are buffered with capacity 1 so the
// actor can always deposit a result and move on, even if the caller has
// already given up and walked away — otherwise a timed-out caller would block
// the actor forever.
type command struct {
	// run is executed on the actor goroutine, where exclusive access to the
	// queue is guaranteed. Keeping the operation itself in a closure means the
	// actor loop does not need a case per operation, and adding an operation
	// does not mean touching the loop.
	run func(*queue.Queue)

	// done is closed by the actor once run has returned AND the log covering
	// it is durable. Never before: closing it is the confirmation.
	done chan struct{}

	// err is set before done is closed when the command could not be made
	// durable. It wraps ErrStorage.
	err error
}

// actor owns one queue and serialises all access to it.
type actor struct {
	name     string
	config   QueueConfig
	commands chan *command

	// The fields below belong to the actor goroutine alone, like the queue.

	// log is the queue's write-ahead log, or nil for an in-memory broker.
	log *wal.Log

	// persisted is the encoded config the log last recorded. Compaction
	// writes it into the snapshot. It is kept here rather than read from
	// config above, because config is written by CreateQueue on another
	// goroutine.
	persisted json.RawMessage

	// seq is the last sequence number stamped on one of this queue's events.
	seq uint64

	// pending holds the events of the batch being run. They reach the
	// outside world (Options.Events, the SSE hub) only after commit makes
	// them durable, and are discarded if it fails.
	pending []queue.Event
	publish queue.EventSink

	// compactAt is the wal size that triggers a compaction.
	compactAt int64

	// broken is the first storage failure. Once set, every command is
	// refused without running.
	broken error

	logger *slog.Logger

	// closed is closed when the actor goroutine has stopped. Operations select
	// on it so that a caller never blocks forever on a dead actor.
	closed chan struct{}

	// cancel stops this actor alone. The broker's context stops every actor
	// at shutdown; this one is for deleting a single queue.
	cancel context.CancelFunc

	// deleted is set before cancel when the queue is being deleted. It
	// changes two things: the goroutine closes its log without compacting
	// (the files are about to go), and callers that find the actor closed
	// are told the queue was not found, not that the broker is shutting down.
	deleted atomic.Bool

	// readyMu guards only the ready channel pointer below — never queue state,
	// which belongs to the goroutine alone.
	readyMu sync.Mutex

	// ready is the long-poll wakeup. It is never sent on: it is closed and
	// replaced, so every parked consumer wakes from one signal. A buffered
	// channel would wake only one of them, and a plain send would drop the
	// signal when nobody is listening yet.
	ready chan struct{}
}

// readyChan returns the channel that will be closed the next time a message
// becomes available. Callers must take this BEFORE checking the queue,
// otherwise a message arriving between the check and the wait is missed and
// the consumer parks until its timeout for no reason.
func (a *actor) readyChan() <-chan struct{} {
	a.readyMu.Lock()
	defer a.readyMu.Unlock()
	return a.ready
}

// signalReady wakes every parked consumer.
func (a *actor) signalReady() {
	a.readyMu.Lock()
	defer a.readyMu.Unlock()
	close(a.ready)
	a.ready = make(chan struct{})
}

// readinessSink forwards events to the real sink and turns the ones that make
// a message receivable into a long-poll wakeup. Using the event stream for
// this rather than a separate notification path is the point of the design in
// LEARNINGS 2026-10-26: anything that needs to know what the queue did reads
// the events.
type readinessSink struct {
	inner  queue.EventSink
	signal func()
}

func (s readinessSink) Emit(e queue.Event) {
	s.inner.Emit(e)

	switch e.Type {
	case queue.EventPublished, queue.EventNacked, queue.EventLeaseExpired:
		// These leave the message either Ready or Delayed, and only a Ready
		// one is worth waking anybody for. AvailableAt is set when and only
		// when the transition left the message waiting on a timer, so a zero
		// value means it is receivable right now.
		//
		// The asymmetry matters: signalling when nothing is ready costs a
		// parked consumer one cheap re-check, while failing to signal when
		// something IS ready costs it a full long-poll timeout. When in
		// doubt, signal.
		if e.AvailableAt.IsZero() {
			s.signal()
		}
	case queue.EventPromoted, queue.EventRequeued:
		// A delay elapsed, or an operator revived a dead message: in both
		// cases something became receivable.
		s.signal()
	}
}

// actorSetup is everything newActor needs beyond the queue's identity.
type actorSetup struct {
	sweep time.Duration

	// events receives each event after the batch that produced it has been
	// committed.
	events queue.EventSink

	// log is nil for an in-memory queue.
	log       *wal.Log
	compactAt int64
	logger    *slog.Logger
}

// built is what newActor's build callback returns: the queue, the encoded
// config the log last recorded for it, and the last event Seq it reached.
type built struct {
	q         *queue.Queue
	persisted json.RawMessage
	seq       uint64
}

// newActor starts the owning goroutine for one queue.
//
// build makes the queue, given the sink it must emit into. It is a callback because the
// sink has to exist before the queue does (the queue keeps it in its
// config), and for a recovered queue building it means replaying the log —
// which has to finish before the goroutine starts taking commands.
//
// The returned actor stops when ctx is cancelled, at which point its goroutine
// compacts and closes the log, returns, and `closed` is closed. The sweep
// ticker lives on the same goroutine as the queue, so lease expiry needs no
// extra synchronisation: it is just another thing the owner does between
// commands.
func newActor(ctx context.Context, name string, setup actorSetup, build func(queue.EventSink) (built, error)) (*actor, error) {
	if setup.sweep <= 0 {
		setup.sweep = DefaultSweepInterval
	}
	if setup.events == nil {
		setup.events = discardSink{}
	}
	if setup.logger == nil {
		setup.logger = slog.New(slog.DiscardHandler)
	}

	ctx, cancel := context.WithCancel(ctx)
	a := &actor{
		name:   name,
		cancel: cancel,
		// A small buffer lets short bursts of callers hand off without
		// blocking. It is not a work queue: back-pressure is intended once it
		// fills, because the actor is the only thing that can do the work.
		commands:  make(chan *command, maxBatch),
		closed:    make(chan struct{}),
		ready:     make(chan struct{}),
		log:       setup.log,
		compactAt: setup.compactAt,
		logger:    setup.logger,
		publish:   setup.events,
	}

	// The queue emits into stampSink, which numbers each event, appends it
	// to the log and holds it until the commit. The readiness wakeup fires
	// straight away, before the commit; that is safe because a woken
	// consumer's own Receive is confirmed only by a later commit, which
	// covers the publish that woke it.
	b, err := build(readinessSink{inner: stampSink{a}, signal: a.signalReady})
	if err != nil {
		cancel()
		return nil, err
	}
	a.persisted, a.seq = b.persisted, b.seq

	go a.loop(ctx, b.q, setup.sweep)
	return a, nil
}

// loop is the actor goroutine.
//
// Group commit: it runs one command, then every command already waiting in
// the channel (up to maxBatch), then makes the whole batch durable with ONE
// fsync, and only then confirms each of them. While that fsync is in flight,
// new commands pile up in the channel and become the next batch. A lone
// caller therefore waits one fsync, and a hundred concurrent callers share a
// handful instead of queueing behind a hundred. No confirmed change is ever
// lost, and there is no timer to tune (LEARNINGS 2026-12-04).
func (a *actor) loop(ctx context.Context, q *queue.Queue, sweep time.Duration) {
	// Closing `closed` on the way out is what unblocks any caller that is
	// waiting, and what makes later sends fail fast instead of hanging.
	defer close(a.closed)
	defer a.stop(q)

	ticker := time.NewTicker(sweep)
	defer ticker.Stop()

	// Commands are pointers: err is written here and read by the caller,
	// which a copy sent through the channel would silently lose.
	batch := make([]*command, 0, maxBatch)
	for {
		select {
		case <-ctx.Done():
			return

		case cmd := <-a.commands:
			batch = append(batch[:0], cmd)
		drain:
			for len(batch) < maxBatch {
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
			err := a.commit(q)
			for i := range batch {
				batch[i].err = err
				close(batch[i].done)
			}

		case <-ticker.C:
			if a.broken != nil {
				continue
			}
			// One pass does all the time-driven work: promote delayed
			// messages, reclaim expired leases, forget stale dedupe keys.
			// Nobody waits on it, but its events still go through the same
			// commit so they are durable before the next batch confirms
			// anything that depends on them.
			q.Sweep()
			_ = a.commit(q)
		}
	}
}

// commit makes everything run since the last commit durable, and compacts the
// log once it has grown past its threshold. It returns nil or an error
// wrapping ErrStorage; after the first failure it keeps returning that.
//
// Only after a successful commit are the batch's events published. Events
// from a failed commit are dropped: they were never confirmed, and after a
// restart they will not exist.
func (a *actor) commit(q *queue.Queue) error {
	err := a.sync(q)
	if err == nil {
		for _, e := range a.pending {
			a.publish.Emit(e)
		}
	}
	// On failure the batch was never durable, so its events are dropped
	// unseen. Either way, clear the references so the backing array does not
	// pin event bodies.
	clear(a.pending)
	a.pending = a.pending[:0]
	return err
}

func (a *actor) sync(q *queue.Queue) error {
	if a.broken != nil {
		return a.broken
	}
	if a.log == nil {
		return nil
	}
	if err := a.log.Sync(); err != nil {
		return a.fail(err)
	}
	if a.compactAt > 0 && a.log.Size() > a.compactAt {
		// Compaction runs here, on the actor, which is what makes it
		// consistent for free: no event can be appended while the snapshot
		// is taken. The cost is that the queue pauses for the length of one
		// snapshot write — the same trade as the dead-letter listing.
		if err := a.log.Compact(a.persisted, q.Snapshot(), a.seq); err != nil {
			return a.fail(err)
		}
	}
	return nil
}

func (a *actor) fail(err error) error {
	a.broken = fmt.Errorf("%w (queue %q: %v)", ErrStorage, a.name, err)
	a.logger.Error("write-ahead log failed; queue is refusing all operations until restart", "queue", a.name, "err", err)
	return a.broken
}

// recordConfig appends a config record and remembers it for the next
// snapshot. It must run on the actor goroutine, inside a command, so the
// commit that follows makes it durable before the caller is told.
func (a *actor) recordConfig(raw json.RawMessage) {
	a.persisted = raw
	if a.log != nil {
		a.log.AppendConfig(raw)
	}
}

// stop compacts and closes the log on a clean shutdown, so the next start
// reads one snapshot instead of replaying the whole history.
func (a *actor) stop(q *queue.Queue) {
	if a.log == nil {
		return
	}
	if a.broken == nil && !a.deleted.Load() {
		if err := a.log.Compact(a.persisted, q.Snapshot(), a.seq); err != nil {
			a.logger.Error("compaction on shutdown failed; the log is intact and will be replayed", "queue", a.name, "err", err)
		}
	}
	if err := a.log.Close(); err != nil && a.broken == nil {
		a.logger.Error("closing the write-ahead log failed", "queue", a.name, "err", err)
	}
}

// stampSink is where the queue's events enter the actor. It runs on the actor
// goroutine, inside a command or a sweep, so it touches actor state freely.
type stampSink struct{ a *actor }

func (s stampSink) Emit(e queue.Event) {
	a := s.a
	a.seq++
	e.Queue, e.Seq = a.name, a.seq
	if a.log != nil {
		a.log.Emit(e)
	}
	a.pending = append(a.pending, e)
}

// teeSink sends every event to two sinks, in order.
type teeSink struct{ first, second queue.EventSink }

func (t teeSink) Emit(e queue.Event) {
	t.first.Emit(e)
	t.second.Emit(e)
}

// do runs fn on the actor goroutine and waits for it to finish.
//
// This is the only way into the queue. It returns ErrShutdown rather than
// blocking if the actor is gone, and respects ctx so a caller with a deadline
// (an HTTP request, say) can stop waiting.
func (a *actor) do(ctx context.Context, fn func(*queue.Queue)) error {
	cmd := &command{run: fn, done: make(chan struct{})}

	// Offer the command. A closed actor must lose this race deterministically,
	// so `closed` is checked first: without that, select would pick randomly
	// between a buffered send and a closed channel and a shut-down broker
	// would sometimes accept work.
	select {
	case <-a.closed:
		return a.closedErr()
	default:
	}

	select {
	case a.commands <- cmd:
	case <-a.closed:
		return a.closedErr()
	case <-ctx.Done():
		return ctx.Err()
	}

	// Wait for it to run. Once the command is accepted the actor will always
	// run it, so this only ever unblocks early for a dying actor or a cancelled
	// caller.
	select {
	case <-cmd.done:
		return cmd.err
	case <-a.closed:
		return a.closedErr()
	case <-ctx.Done():
		return ctx.Err()
	}
}

// closedErr is what a caller is told when the actor has stopped: the queue
// was deleted (a 404, the same as a queue that never existed), or the broker
// is shutting down.
func (a *actor) closedErr() error {
	if a.deleted.Load() {
		return fmt.Errorf("queue %q: %w", a.name, ErrQueueNotFound)
	}
	return ErrShutdown
}
