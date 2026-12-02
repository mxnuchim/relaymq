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
	"errors"
	"sync"
	"time"

	"github.com/mxnuchim/relaymq/internal/queue"
)

// ErrShutdown is returned by every operation once the owning goroutine has
// stopped. It is a distinct sentinel so callers (and the HTTP layer in M2) can
// tell "the broker is going away" apart from "your request was invalid".
var ErrShutdown = errors.New("relaymq: broker is shut down")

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

	// done is closed by the actor once run has returned.
	done chan struct{}
}

// actor owns one queue and serialises all access to it.
type actor struct {
	name     string
	config   QueueConfig
	commands chan command

	// closed is closed when the actor goroutine has stopped. Operations select
	// on it so that a caller never blocks forever on a dead actor.
	closed chan struct{}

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

// newActor starts the owning goroutine for one queue.
//
// The returned actor stops when ctx is cancelled, at which point its goroutine
// returns and `closed` is closed. The sweep ticker lives on the same goroutine
// as the queue, so lease expiry needs no extra synchronisation: it is just
// another thing the owner does between commands.
func newActor(ctx context.Context, name string, cfg queue.Config, sweep time.Duration, events queue.EventSink) *actor {
	if sweep <= 0 {
		sweep = DefaultSweepInterval
	}
	if events == nil {
		events = discardSink{}
	}

	a := &actor{
		name: name,
		// A small buffer lets short bursts of callers hand off without
		// blocking. It is not a work queue: back-pressure is intended once it
		// fills, because the actor is the only thing that can do the work.
		commands: make(chan command, 64),
		closed:   make(chan struct{}),
		ready:    make(chan struct{}),
	}

	cfg.Events = readinessSink{inner: events, signal: a.signalReady}
	q := queue.New(cfg)

	go func() {
		// Closing `closed` on the way out is what unblocks any caller that is
		// waiting, and what makes later sends fail fast instead of hanging.
		defer close(a.closed)

		ticker := time.NewTicker(sweep)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return

			case cmd := <-a.commands:
				cmd.run(q)
				close(cmd.done)

			case <-ticker.C:
				// One pass does all the time-driven work: promote delayed
				// messages, reclaim expired leases, forget stale dedupe keys.
				q.Sweep()
			}
		}
	}()

	return a
}

// do runs fn on the actor goroutine and waits for it to finish.
//
// This is the only way into the queue. It returns ErrShutdown rather than
// blocking if the actor is gone, and respects ctx so a caller with a deadline
// (an HTTP request, say) can stop waiting.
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

	select {
	case a.commands <- cmd:
	case <-a.closed:
		return ErrShutdown
	case <-ctx.Done():
		return ctx.Err()
	}

	// Wait for it to run. Once the command is accepted the actor will always
	// run it, so this only ever unblocks early for a dying actor or a cancelled
	// caller.
	select {
	case <-cmd.done:
		return nil
	case <-a.closed:
		return ErrShutdown
	case <-ctx.Done():
		return ctx.Err()
	}
}
