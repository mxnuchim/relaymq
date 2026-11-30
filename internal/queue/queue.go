// Package queue implements RelayMQ's single-queue message state machine.
//
// A queue holds messages, and every message is always in exactly one State.
// Messages move between states only along defined transitions:
//
//	                 Receive                 Ack
//	(Publish) ->  Ready  ----------->  Leased  ------>  Acked
//	                ^                    |  |
//	                |   Nack / lease      |  |  Nack or lease expired
//	                +---   expired   -----+  |  AND out of attempts
//	                                         +------->  Dead
//
// The rules ARE the state machine. There is no arrow from Ready to Acked, so
// acking a message nobody holds must fail rather than silently succeed. Every
// method below checks the current state first and returns a sentinel error
// (see errors.go) when the transition is not allowed.
//
// M1a is deliberately sequential: no goroutines, no mutexes, no channels. Call
// the methods in order and you get the same answer every time, which makes the
// state machine testable before concurrency arrives in M1b. A *Queue is
// therefore NOT safe for concurrent use; M1b gives each queue a single owning
// goroutine that other goroutines send commands to (the actor pattern in
// CLAUDE.md), so these methods stay single-threaded even then.
//
// Go concept — internal packages: anything under an "internal" directory can
// only be imported by code rooted in the same module. github.com/you/other
// cannot import github.com/mxnuchim/relaymq/internal/queue even though the
// repo is public. It is a compiler-enforced "not public API yet", which is
// where a design still being learned belongs.
package queue

import (
	"fmt"
	"slices"
	"time"
)

// Defaults applied when the matching Config field is left at its zero value.
const (
	// DefaultLeaseTimeout is how long a consumer may hold a message before the
	// broker assumes it died. LEARNINGS 2026-10-26: too short causes duplicate
	// work, too long makes crash recovery slow.
	DefaultLeaseTimeout = 30 * time.Second

	// DefaultMaxAttempts is how many deliveries a message gets before it is
	// dead-lettered instead of retried.
	DefaultMaxAttempts = 5
)

// Config holds the queue's options.
//
// Every field is optional: the zero value of Config is valid and produces a
// queue with all defaults, so queue.New(queue.Config{}) just works. That is
// Pillar 1 (dead-simple setup) applied to the library itself.
//
// Go concept — zero values: Go has no undefined. Every type has a zero value
// that you get for free (0 for numbers, "" for strings, nil for interfaces,
// slices and maps), and a struct literal fills unset fields with it. So
// Config{MaxAttempts: 3} genuinely has LeaseTimeout == 0, not "missing", which
// is why withDefaults below can treat zero as "use the default".
//
// The brief says no functional-options pattern yet — a plain struct is easier
// to read while learning, and easy to swap later if the option list grows.
type Config struct {
	// LeaseTimeout is how long a Receive'd message stays leased before
	// ExpireLeases will reclaim it. Defaults to DefaultLeaseTimeout.
	LeaseTimeout time.Duration

	// MaxAttempts is the number of deliveries a message gets. Once a message
	// has been delivered this many times, the next Nack or lease expiry sends
	// it to Dead instead of back to Ready. Defaults to DefaultMaxAttempts.
	MaxAttempts int

	// Clock is the queue's source of time. Defaults to the real system clock.
	// Tests inject a fake so lease expiry is deterministic.
	Clock Clock

	// Events receives one event per successful transition. Defaults to a sink
	// that discards them.
	Events EventSink
}

// withDefaults returns a copy of c with every zero field filled in.
//
// Go concept — value receivers: the receiver here is `c Config`, a value, so c
// is a COPY of the caller's struct. Mutating it cannot affect the original,
// which is why this can safely assign to c and return it. A pointer receiver
// (`c *Config`) would mutate the caller's struct in place instead. The rule of
// thumb: pointer receiver when the method must change the thing or the thing is
// large, value receiver otherwise.
func (c Config) withDefaults() Config {
	if c.LeaseTimeout <= 0 {
		c.LeaseTimeout = DefaultLeaseTimeout
	}
	if c.MaxAttempts <= 0 {
		c.MaxAttempts = DefaultMaxAttempts
	}
	if c.Clock == nil {
		c.Clock = systemClock{}
	}
	if c.Events == nil {
		c.Events = noopSink{}
	}
	return c
}

// Delivery is what a consumer gets from Receive: everything it needs to do the
// work and then ack, and nothing about the queue's internals.
type Delivery struct {
	ID MessageID

	// Body is a copy of the published payload. Mutating it cannot corrupt the
	// queue's own state.
	Body []byte

	// Attempt is which delivery this is, counting from 1. Attempt > 1 means
	// this message has been redelivered, i.e. a previous consumer nacked it or
	// let its lease expire.
	Attempt int

	// LeaseDeadline is when this lease expires. Ack before then or the message
	// goes back to Ready (or Dead) for someone else.
	LeaseDeadline time.Time
}

// Stats counts messages by state. A struct rather than a map[State]int so the
// field names are checked at compile time and a typo cannot silently read zero.
// Delayed joins this struct in M3.
type Stats struct {
	Ready  int
	Leased int
	Acked  int
	Dead   int
}

// message is the queue's private record of one message. It is unexported, and
// no pointer to it ever leaves the package, so nothing outside this file can
// change a message's state behind the state machine's back. Consumers see a
// Delivery instead.
type message struct {
	id       MessageID
	body     []byte
	state    State
	attempts int

	// consumerID and leaseUntil are only meaningful while state is
	// StateLeased. Clear consumerID when leaving StateLeased so a Ready
	// message can never hold a stale consumer ID — the exact invalid state
	// LEARNINGS 2026-10-27 warns Go's compiler will not catch for you.
	consumerID string
	leaseUntil time.Time
}

// Queue is a single message queue.
//
// Not safe for concurrent use — see the package doc.
type Queue struct {
	cfg    Config
	nextID MessageID

	// messages holds every message this queue has ever seen, including Acked
	// and Dead ones, because Stats reports them and the per-message timeline
	// in INTERFACE D-006 will need them. Nothing prunes it in M1a; retention
	// is an M4 concern once persistence exists.
	//
	// Go concept — slices vs maps: a map is an unordered key/value table with
	// O(1) lookup by key, so it answers "give me message 7". A slice is an
	// ordered, growable list, so it answers "which message is next". Those are
	// two different questions, which is why this type holds both: the map for
	// lookup, the slice below for order. A map in Go has NO defined iteration
	// order (it is deliberately randomised), so ordering can never come from
	// ranging over messages.
	messages map[MessageID]*message

	// ready holds the IDs of the Ready messages in delivery order, oldest
	// first. It is the FIFO queue itself.
	//
	// Invariant to maintain: ready contains exactly the IDs of messages whose
	// state is StateReady, each exactly once, in the order they should be
	// delivered. Only Receive removes from it; only Publish, Nack and
	// ExpireLeases append to it. Redelivered messages go on the BACK, so one
	// message that always fails cannot block the messages behind it.
	ready []MessageID
}

// New builds a queue, filling in any option left at its zero value.
//
// Go concept — constructors: Go has no `new X()` keyword or class constructor.
// The convention is a plain function named New (or NewThing) that returns a
// pointer to a ready-to-use value. Returning *Queue rather than Queue matters:
// the methods below mutate the queue, so callers must all share one instance
// rather than copying a struct around.
func New(cfg Config) *Queue {
	return &Queue{
		cfg: cfg.withDefaults(),

		// Maps must be made before use. The zero value of a map is nil, and
		// writing to a nil map panics (reading from one is fine and returns
		// the zero value). Slices are friendlier: ready stays nil here,
		// because append works on a nil slice and allocates on first use.
		messages: make(map[MessageID]*message),
	}
}

// ---------------------------------------------------------------------------
// The state machine.
//
// Each operation validates the current state, makes the change, keeps the
// `ready` invariant true, and emits exactly one event per successful
// transition (see the contract table in event.go). Time is read only through
// q.cfg.Clock.Now().
// ---------------------------------------------------------------------------

// Publish adds a new Ready message to the back of the queue and returns its
// ID. The body is copied, so the caller may reuse or modify its slice
// afterwards without affecting the queued message.
//
// Emits EventPublished with Attempt 0 and an empty ConsumerID.
func (q *Queue) Publish(body []byte) MessageID {
	q.nextID++
	id := q.nextID

	q.messages[id] = &message{
		id:    id,
		body:  cloneBody(body),
		state: StateReady,
	}
	q.ready = append(q.ready, id)

	q.cfg.Events.Emit(Event{
		Type:      EventPublished,
		MessageID: id,
		At:        q.cfg.Clock.Now(),
	})
	return id
}

// Receive leases the oldest Ready message to consumerID and returns it. It
// reports false if no message is Ready.
//
// On success the message becomes Leased, its attempt count increases by one,
// and its lease deadline is set to now + Config.LeaseTimeout. The returned
// Delivery carries a copy of the body.
//
// Emits EventReceived with the new attempt number. Emits nothing when it
// returns false, since no state changed.
func (q *Queue) Receive(consumerID string) (Delivery, bool) {
	if len(q.ready) == 0 {
		return Delivery{}, false
	}

	id := q.ready[0]
	q.ready = q.ready[1:]

	m := q.messages[id]
	now := q.cfg.Clock.Now()

	m.state = StateLeased
	m.attempts++
	m.consumerID = consumerID
	m.leaseUntil = now.Add(q.cfg.LeaseTimeout)

	q.cfg.Events.Emit(Event{
		Type:       EventReceived,
		MessageID:  id,
		ConsumerID: consumerID,
		Attempt:    m.attempts,
		At:         now,
	})

	return Delivery{
		ID:            id,
		Body:          cloneBody(m.body),
		Attempt:       m.attempts,
		LeaseDeadline: m.leaseUntil,
	}, true
}

// Ack marks a leased message as done: Leased -> Acked. Acked is terminal.
//
// It returns ErrNotFound if no such message exists, ErrNotLeased if the
// message is not currently leased (Ready, already acked, dead, or its lease
// expired and it went back to Ready), and ErrWrongConsumer if it is leased to
// a different consumer. That last case is the one that matters most: it is a
// late ack arriving after the lease expired and another consumer picked the
// message up. Accepting it would mark work done that someone else is still
// doing.
//
// Emits EventAcked on success, and nothing on any error.
func (q *Queue) Ack(id MessageID, consumerID string) error {
	m, err := q.leaseHeldBy("ack", id, consumerID)
	if err != nil {
		return err
	}

	now := q.cfg.Clock.Now()
	m.state = StateAcked
	m.consumerID = ""
	m.leaseUntil = time.Time{}

	q.cfg.Events.Emit(Event{
		Type:       EventAcked,
		MessageID:  id,
		ConsumerID: consumerID,
		Attempt:    m.attempts,
		At:         now,
	})
	return nil
}

// Nack hands a leased message back: the consumer could not do the work.
//
// If the message still has attempts left it goes back to Ready, on the BACK of
// the queue. If it has already been delivered Config.MaxAttempts times it goes
// to Dead instead. The attempt count is NOT incremented here — Receive owns
// that, since an attempt is a delivery.
//
// Returns the same errors as Ack, for the same reasons.
//
// Emits exactly one event: EventNacked when it goes back to Ready, or
// EventDeadLettered when it dies. Never both.
func (q *Queue) Nack(id MessageID, consumerID string) error {
	m, err := q.leaseHeldBy("nack", id, consumerID)
	if err != nil {
		return err
	}
	q.endLease(m, consumerID, CauseNack, q.cfg.Clock.Now())
	return nil
}

// ExpireLeases reclaims every leased message whose deadline has passed,
// and returns how many it moved.
//
// This is how the broker notices a consumer died: a crashed consumer sends no
// ack and no nack, it just goes quiet, so the only evidence is the deadline
// passing. Each expired message goes back to Ready if it has attempts left, or
// to Dead if it does not — the same branch as Nack.
//
// A deadline exactly equal to now has NOT passed: expiry needs now to be
// strictly after leaseUntil.
//
// Emits one EventLeaseExpired per message returned to Ready and one
// EventDeadLettered per message that died, with ConsumerID set to the consumer
// that held the lease.
func (q *Queue) ExpireLeases() int {
	now := q.cfg.Clock.Now()

	// Collect before mutating. Map iteration order in Go is randomised, so the
	// expired IDs are sorted before being requeued: without that, two messages
	// expiring in the same sweep would re-enter the ready queue in a random
	// order and delivery would stop being reproducible.
	var expired []MessageID
	for id, m := range q.messages {
		if m.state == StateLeased && now.After(m.leaseUntil) {
			expired = append(expired, id)
		}
	}
	slices.Sort(expired)

	for _, id := range expired {
		m := q.messages[id]
		q.endLease(m, m.consumerID, CauseLeaseExpired, now)
	}
	return len(expired)
}

// Stats counts the messages in each state. It never mutates anything.
func (q *Queue) Stats() Stats {
	var s Stats
	for _, m := range q.messages {
		switch m.state {
		case StateReady:
			s.Ready++
		case StateLeased:
			s.Leased++
		case StateAcked:
			s.Acked++
		case StateDead:
			s.Dead++
		}
	}
	return s
}

// ---------------------------------------------------------------------------
// Internal helpers
// ---------------------------------------------------------------------------

// leaseHeldBy resolves id and checks that consumerID really holds its lease.
// It is the single gate in front of Ack and Nack, so both reject the same
// things for the same reasons and report them identically.
func (q *Queue) leaseHeldBy(op string, id MessageID, consumerID string) (*message, error) {
	m, ok := q.messages[id]
	if !ok {
		return nil, fmt.Errorf("%s %s: %w", op, id, ErrNotFound)
	}
	if m.state != StateLeased {
		return nil, fmt.Errorf("%s %s: %w (state is %s)", op, id, ErrNotLeased, m.state)
	}
	if m.consumerID != consumerID {
		return nil, fmt.Errorf("%s %s: %w (held by %q, not %q)", op, id, ErrWrongConsumer, m.consumerID, consumerID)
	}
	return m, nil
}

// endLease takes a leased message out of StateLeased after a failure: back to
// Ready if it has attempts left, to Dead if it does not. Nack and ExpireLeases
// share it so the dead-letter rule cannot drift between them.
//
// It emits exactly one event. holder is passed in rather than read from the
// message because the message's own consumerID is cleared here.
func (q *Queue) endLease(m *message, holder string, cause Cause, now time.Time) {
	m.consumerID = ""
	m.leaseUntil = time.Time{}

	// attempts was incremented by Receive, so "attempts >= MaxAttempts" means
	// this delivery was the last one the message was entitled to.
	if m.attempts >= q.cfg.MaxAttempts {
		m.state = StateDead
		q.cfg.Events.Emit(Event{
			Type:       EventDeadLettered,
			MessageID:  m.id,
			ConsumerID: holder,
			Attempt:    m.attempts,
			Cause:      cause,
			At:         now,
		})
		return
	}

	m.state = StateReady
	q.ready = append(q.ready, m.id)

	eventType := EventNacked
	if cause == CauseLeaseExpired {
		eventType = EventLeaseExpired
	}
	q.cfg.Events.Emit(Event{
		Type:       eventType,
		MessageID:  m.id,
		ConsumerID: holder,
		Attempt:    m.attempts,
		Cause:      cause,
		At:         now,
	})
}

// cloneBody copies a payload so the queue and its callers never share a
// backing array. A nil body stays nil.
func cloneBody(body []byte) []byte {
	if body == nil {
		return nil
	}
	return append([]byte(nil), body...)
}
