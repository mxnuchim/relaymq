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
	"math/rand"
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

	// DefaultBackoffBase is the first retry delay. Each further attempt
	// doubles it, up to DefaultBackoffMax.
	DefaultBackoffBase = time.Second

	// DefaultBackoffMax caps the retry delay, so a message that keeps failing
	// does not drift to a retry interval measured in hours.
	DefaultBackoffMax = 5 * time.Minute

	// DefaultDedupeWindow is how long a dedupe key is remembered.
	DefaultDedupeWindow = 5 * time.Minute

	// DefaultRetention is how long an acked message stays queryable before
	// the sweep forgets it. Without a retention window the queue would hold
	// every message it has ever settled for the life of the process.
	DefaultRetention = 10 * time.Minute
)

// Page sizes for DeadMessages. A listing is built on the goroutine that owns
// the queue, so an unbounded one would block every producer and consumer on
// that queue while it ran.
const (
	DefaultDeadPageLimit = 100
	MaxDeadPageLimit     = 1000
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

	// BackoffBase is the delay before the second delivery attempt; each
	// further attempt doubles it, capped by BackoffMax. Defaults to
	// DefaultBackoffBase.
	//
	// Set it negative to disable backoff entirely, which makes a nacked
	// message go straight back to Ready. Zero means "use the default".
	BackoffBase time.Duration

	// BackoffMax caps the retry delay. Defaults to DefaultBackoffMax.
	BackoffMax time.Duration

	// Jitter spreads retries out so that a batch of messages failing together
	// does not come back in a synchronised wave — the thundering herd that
	// knocks over the dependency that was already struggling.
	//
	// Defaults to full jitter: a uniform random duration in [d/2, d]. Tests
	// inject the identity function to make backoff exact.
	Jitter func(time.Duration) time.Duration

	// DedupeWindow is how long a publish dedupe key is remembered. A second
	// publish with the same key inside the window returns the first message's
	// ID and enqueues nothing. Defaults to DefaultDedupeWindow; set it
	// negative to disable deduplication.
	DedupeWindow time.Duration

	// Retention is how long an acked message stays queryable before Sweep
	// forgets it. Defaults to DefaultRetention; set it negative to keep acked
	// messages for the life of the process.
	//
	// Only acked messages are pruned. A dead letter is the thing an operator
	// needs to find and requeue, so it stays until they do.
	Retention time.Duration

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
	if c.BackoffBase == 0 {
		c.BackoffBase = DefaultBackoffBase
	}
	if c.BackoffMax <= 0 {
		c.BackoffMax = DefaultBackoffMax
	}
	if c.DedupeWindow == 0 {
		c.DedupeWindow = DefaultDedupeWindow
	}
	if c.Retention == 0 {
		c.Retention = DefaultRetention
	}
	if c.Jitter == nil {
		c.Jitter = fullJitter
	}
	return c
}

// fullJitter returns a uniform random duration in [d/2, d].
//
// Halving rather than scaling from zero keeps retries meaningfully spaced: a
// delay that can land arbitrarily close to zero turns the first retry into an
// immediate one, which is the opposite of what a backoff is for.
func fullJitter(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	half := d / 2
	//nolint:gosec // Spreading retries is not a security decision.
	return half + time.Duration(rand.Int63n(int64(half)+1))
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
type Stats struct {
	Ready   int
	Leased  int
	Acked   int
	Dead    int
	Delayed int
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

	// availableAt is when a Delayed message becomes Ready. Only meaningful in
	// StateDelayed.
	availableAt time.Time

	// cause and settledAt record how and when a message reached a terminal
	// state, so the dead-letter listing can explain each entry.
	cause     Cause
	settledAt time.Time

	// dedupeKey is kept on the message so that requeueing or expiring it can
	// be traced back, and so a listing can show it.
	dedupeKey string
}

// Queue is a single message queue.
//
// Not safe for concurrent use — see the package doc.
type Queue struct {
	cfg    Config
	nextID MessageID

	// messages holds every message this queue has ever seen, including Acked
	// and Dead ones, because Stats reports them, the dead-letter listing reads
	// them and the per-message timeline in INTERFACE D-006 will need them.
	// Nothing prunes it; retention is an M4 concern once persistence exists.
	//
	// The map answers "give me message 7"; the ordered slices below answer
	// "which message is next". Go randomises map iteration order, so ordering
	// must never come from ranging over this map.
	messages map[MessageID]*message

	// ready holds the IDs of the Ready messages in delivery order, oldest
	// first. It is the FIFO queue itself.
	//
	// Invariant: ready contains exactly the IDs of messages in StateReady,
	// each exactly once, in the order they should be delivered. Only Receive
	// removes from it; Publish, endLease, PromoteDelayed and RequeueDead
	// append to it. Redelivered messages go on the BACK, so one message that
	// always fails cannot block the messages behind it.
	ready []MessageID

	// delayed holds the IDs of messages waiting on a timer — a publish delay
	// or a retry backoff. Sweep scans it, so promotion costs time
	// proportional to the number of waiting messages rather than to every
	// message the queue has ever seen.
	//
	// Invariant: delayed contains exactly the IDs of messages in
	// StateDelayed, each exactly once. Only PromoteDelayed removes from it;
	// Publish and endLease append to it.
	delayed []MessageID

	// settled holds the IDs of acked messages in the order they were acked,
	// which is also retention order. Pruning therefore only has to look at
	// the front of this slice instead of scanning every message.
	//
	// Invariant: settled contains exactly the IDs of messages in StateAcked
	// that have not yet been pruned, each exactly once, oldest first.
	settled []MessageID

	// prunedAcked counts messages dropped by retention, so Stats keeps
	// reporting a cumulative tally of outcomes rather than a count of records
	// that happen to still be in memory.
	prunedAcked int

	// dedupe maps a publish dedupe key to the message it first created.
	// Entries older than Config.DedupeWindow are pruned by Sweep.
	dedupe map[string]dedupeEntry
}

// dedupeEntry remembers which message a dedupe key produced, and when, so the
// key can both be matched and expired.
type dedupeEntry struct {
	id MessageID
	at time.Time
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
		dedupe:   make(map[string]dedupeEntry),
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

// PublishOptions are the per-message options for a publish.
type PublishOptions struct {
	// Delay holds the message in StateDelayed for this long before it can be
	// delivered. Zero or negative publishes it immediately.
	Delay time.Duration

	// DedupeKey, when set, makes this publish idempotent for the length of
	// Config.DedupeWindow: a second publish with the same key returns the
	// first message's ID and enqueues nothing. It is how a producer that
	// retries a failed HTTP request avoids queueing the job twice.
	DedupeKey string
}

// Publish adds a new Ready message to the back of the queue and returns its
// ID. The body is copied, so the caller may reuse or modify its slice
// afterwards without affecting the queued message.
//
// Emits EventPublished with Attempt 0 and an empty ConsumerID.
func (q *Queue) Publish(body []byte) MessageID {
	id, _ := q.PublishWith(body, PublishOptions{})
	return id
}

// PublishWith is Publish with a delay and/or a dedupe key. The second result
// reports whether the publish was deduplicated, in which case the returned ID
// is the message the key already refers to and nothing was enqueued.
func (q *Queue) PublishWith(body []byte, opts PublishOptions) (MessageID, bool) {
	now := q.cfg.Clock.Now()

	if opts.DedupeKey != "" && q.cfg.DedupeWindow > 0 {
		if entry, ok := q.dedupe[opts.DedupeKey]; ok && now.Sub(entry.at) < q.cfg.DedupeWindow {
			// No transition happened, so no event is emitted.
			return entry.id, true
		}
	}

	q.nextID++
	id := q.nextID

	m := &message{
		id:        id,
		body:      cloneBody(body),
		state:     StateReady,
		dedupeKey: opts.DedupeKey,
	}
	q.messages[id] = m

	event := Event{
		Type:      EventPublished,
		MessageID: id,
		Body:      string(body),
		DedupeKey: opts.DedupeKey,
		At:        now,
	}

	if opts.Delay > 0 {
		m.state = StateDelayed
		m.availableAt = now.Add(opts.Delay)
		q.delayed = append(q.delayed, id)
		event.AvailableAt = m.availableAt
	} else {
		q.ready = append(q.ready, id)
	}

	if opts.DedupeKey != "" && q.cfg.DedupeWindow > 0 {
		q.dedupe[opts.DedupeKey] = dedupeEntry{id: id, at: now}
	}

	q.cfg.Events.Emit(event)
	return id, false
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

		LeaseDeadline: m.leaseUntil,
		At:            now,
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
	m.settledAt = now
	q.settled = append(q.settled, id)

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
// If the message still has attempts left it goes into retry backoff
// (StateDelayed) and becomes Ready again once that delay elapses; with backoff
// disabled it goes straight back to Ready, on the BACK of the queue. If it has
// already been delivered Config.MaxAttempts times it goes to Dead instead. The
// attempt count is NOT incremented here — Receive owns that, since an attempt
// is a delivery.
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
		case StateDelayed:
			s.Delayed++
		}
	}
	// Acked is a tally of outcomes, not of records still held, so messages
	// dropped by retention still count. Otherwise the total would shrink
	// under the caller and "published == acked + dead" would stop holding.
	s.Acked += q.prunedAcked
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
		m.cause = cause
		m.settledAt = now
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

	eventType := EventNacked
	if cause == CauseLeaseExpired {
		eventType = EventLeaseExpired
	}

	event := Event{
		Type:       eventType,
		MessageID:  m.id,
		ConsumerID: holder,
		Attempt:    m.attempts,
		Cause:      cause,
		At:         now,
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
		q.ready = append(q.ready, m.id)
	}

	q.cfg.Events.Emit(event)
}

// backoffFor returns how long to hold a message that has been delivered
// `attempts` times without success.
//
// Exponential with a cap, then jittered: base, 2*base, 4*base, ... up to
// BackoffMax. A negative BackoffBase disables it, which sends retries straight
// back to Ready.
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
	if d > q.cfg.BackoffMax {
		d = q.cfg.BackoffMax
	}
	if d < 0 {
		return 0
	}
	return d
}

// Extend pushes a leased message's deadline out by another full lease timeout,
// and returns the new deadline.
//
// This is the heartbeat a long-running handler sends to say "still working".
// Without it the only way to hold a message for ten minutes would be a
// ten-minute lease on the whole queue, which would also mean ten minutes
// before a crashed consumer's work came back.
//
// It accepts and rejects exactly what Ack does, for the same reasons: only the
// consumer actually holding the lease may extend it.
//
// Emits EventLeaseExtended.
func (q *Queue) Extend(id MessageID, consumerID string) (time.Time, error) {
	m, err := q.leaseHeldBy("extend", id, consumerID)
	if err != nil {
		return time.Time{}, err
	}

	now := q.cfg.Clock.Now()
	m.leaseUntil = now.Add(q.cfg.LeaseTimeout)

	q.cfg.Events.Emit(Event{
		Type:       EventLeaseExtended,
		MessageID:  id,
		ConsumerID: consumerID,
		Attempt:    m.attempts,

		LeaseDeadline: m.leaseUntil,
		At:            now,
	})
	return m.leaseUntil, nil
}

// SweepResult reports what one maintenance pass did.
type SweepResult struct {
	LeasesExpired int
	Promoted      int
	DedupePruned  int

	// Retired counts acked messages dropped because their retention window
	// elapsed.
	Retired int
}

// Sweep runs every time-driven task: promote delayed messages whose timer has
// elapsed, reclaim expired leases, and forget stale dedupe keys.
//
// Promotion runs before expiry so that a message whose backoff just elapsed is
// Ready for this pass rather than the next one.
func (q *Queue) Sweep() SweepResult {
	return SweepResult{
		Promoted:      q.PromoteDelayed(),
		LeasesExpired: q.ExpireLeases(),
		DedupePruned:  q.pruneDedupe(),
		Retired:       q.pruneSettled(),
	}
}

// pruneSettled forgets acked messages whose retention window has passed.
//
// Only acked messages are pruned. Dead letters stay until an operator deals
// with them: they are the whole point of the dead-letter queue, and dropping
// one silently would lose the only record that work failed.
//
// Pruning is a prefix scan, not a full one. settled is in ack order, which is
// retention order, so the expired entries are always at the front and the
// first message still inside its window ends the pass.
func (q *Queue) pruneSettled() int {
	if q.cfg.Retention <= 0 {
		return 0
	}

	now := q.cfg.Clock.Now()
	cut, pruned := 0, 0
	for _, id := range q.settled {
		m, ok := q.messages[id]
		if ok && now.Sub(m.settledAt) < q.cfg.Retention {
			break
		}
		if ok {
			delete(q.messages, id)
			q.prunedAcked++
			pruned++
		}
		cut++
	}
	q.settled = q.settled[cut:]
	return pruned
}

// Reconfigure replaces the queue's tunable settings and returns the resolved
// config. Zero fields take their defaults, exactly as they do at creation.
//
// Forward-only: the new settings govern decisions made from here on. A message
// already leased keeps the deadline it was given, and a message already in
// backoff keeps the time it was scheduled for. Nothing is recomputed
// retroactively, because a consumer has already been told when its lease ends
// and moving that deadline underneath it would turn that promise into a lie.
//
// Clock, Jitter and Events are wiring rather than settings, so they carry over
// unless the caller supplies a Jitter of its own.
func (q *Queue) Reconfigure(cfg Config) Config {
	cfg.Clock = q.cfg.Clock
	cfg.Events = q.cfg.Events
	if cfg.Jitter == nil {
		cfg.Jitter = q.cfg.Jitter
	}
	q.cfg = cfg.withDefaults()
	return q.cfg
}

// Config returns the queue's resolved configuration.
func (q *Queue) Config() Config { return q.cfg }

// PromoteDelayed moves every Delayed message whose time has come to Ready, and
// returns how many it moved.
//
// As with lease expiry, a timer exactly equal to now has not elapsed.
func (q *Queue) PromoteDelayed() int {
	now := q.cfg.Clock.Now()

	due := make([]MessageID, 0, len(q.delayed))
	stillWaiting := q.delayed[:0:0]

	for _, id := range q.delayed {
		m, ok := q.messages[id]
		// A message can leave StateDelayed only through this method, but the
		// guard keeps the slice self-correcting rather than trusting it.
		if !ok || m.state != StateDelayed {
			continue
		}
		if now.After(m.availableAt) {
			due = append(due, id)
			continue
		}
		stillWaiting = append(stillWaiting, id)
	}

	// Promote in timer order, falling back to ID, so delivery order is
	// reproducible when several timers elapse in the same pass.
	slices.SortFunc(due, func(a, b MessageID) int {
		am, bm := q.messages[a], q.messages[b]
		if am.availableAt.Before(bm.availableAt) {
			return -1
		}
		if am.availableAt.After(bm.availableAt) {
			return 1
		}
		return int(a) - int(b)
	})

	for _, id := range due {
		m := q.messages[id]
		m.state = StateReady
		m.availableAt = time.Time{}
		q.ready = append(q.ready, id)

		q.cfg.Events.Emit(Event{
			Type:      EventPromoted,
			MessageID: id,
			Attempt:   m.attempts,
			At:        now,
		})
	}

	q.delayed = stillWaiting
	return len(due)
}

// pruneDedupe forgets keys whose window has passed, so the map does not grow
// for the life of the process.
func (q *Queue) pruneDedupe() int {
	if q.cfg.DedupeWindow <= 0 {
		return 0
	}

	now := q.cfg.Clock.Now()
	pruned := 0
	for key, entry := range q.dedupe {
		if now.Sub(entry.at) >= q.cfg.DedupeWindow {
			delete(q.dedupe, key)
			pruned++
		}
	}
	return pruned
}

// DeadMessage is one dead-lettered message, as reported to an operator.
type DeadMessage struct {
	ID MessageID

	// Body is set only when DeadQuery.IncludeBodies was true.
	Body      []byte
	Attempts  int
	Cause     Cause
	DeadSince time.Time
	DedupeKey string
}

// DeadQuery bounds a dead-letter listing.
type DeadQuery struct {
	// After returns only messages with an ID greater than this one, so a
	// client pages by passing back the previous page's NextAfter. Zero starts
	// at the beginning.
	After MessageID

	// Limit caps the page size. Zero means DefaultDeadPageLimit; anything
	// above MaxDeadPageLimit is clamped to it.
	Limit int

	// IncludeBodies fills in each entry's Body. Off by default: the body is
	// the largest part of a message, and the common case is finding out what
	// died rather than reading it.
	IncludeBodies bool
}

// DeadPage is one page of dead-lettered messages.
type DeadPage struct {
	Messages []DeadMessage

	// NextAfter is the After value for the next page, or zero when this page
	// is the last one.
	NextAfter MessageID

	// Total is how many dead messages the queue holds altogether.
	Total int
}

// DeadMessages lists dead-lettered messages, oldest first, one page at a time.
//
// This is the dead-letter queue: not a separate queue, just the messages in
// StateDead. Keeping them in place means a requeue needs no transfer and the
// message keeps its ID and its history.
//
// Paging and the opt-in bodies are not politeness. This runs on the goroutine
// that owns the queue, so the cost of building the answer is paid by every
// producer and consumer waiting behind it: an unbounded listing of 50,000 dead
// letters with their payloads would stall the whole queue while it copied.
// Only the entries on the page are copied.
func (q *Queue) DeadMessages(query DeadQuery) DeadPage {
	limit := query.Limit
	if limit <= 0 {
		limit = DefaultDeadPageLimit
	}
	if limit > MaxDeadPageLimit {
		limit = MaxDeadPageLimit
	}

	ids := make([]MessageID, 0)
	for id, m := range q.messages {
		if m.state == StateDead {
			ids = append(ids, id)
		}
	}
	// Go randomises map iteration order, so the order has to be imposed here.
	slices.Sort(ids)

	page := DeadPage{Messages: make([]DeadMessage, 0), Total: len(ids)}
	for _, id := range ids {
		if id <= query.After {
			continue
		}
		if len(page.Messages) == limit {
			page.NextAfter = page.Messages[limit-1].ID
			break
		}

		m := q.messages[id]
		entry := DeadMessage{
			ID:        m.id,
			Attempts:  m.attempts,
			Cause:     m.cause,
			DeadSince: m.settledAt,
			DedupeKey: m.dedupeKey,
		}
		if query.IncludeBodies {
			entry.Body = cloneBody(m.body)
		}
		page.Messages = append(page.Messages, entry)
	}
	return page
}

// RequeueDead sends a dead-lettered message back to Ready with a fresh attempt
// count, so an operator can retry work once the underlying problem is fixed.
//
// The attempt count is reset deliberately: a message requeued with attempts
// still at the limit would die again on its first failure, which makes the
// requeue pointless.
//
// Emits EventRequeued with CauseManual.
func (q *Queue) RequeueDead(id MessageID) error {
	m, ok := q.messages[id]
	if !ok {
		return fmt.Errorf("requeue %s: %w", id, ErrNotFound)
	}
	if m.state != StateDead {
		return fmt.Errorf("requeue %s: %w (state is %s)", id, ErrNotDead, m.state)
	}

	now := q.cfg.Clock.Now()
	m.state = StateReady
	m.attempts = 0
	m.cause = 0
	m.settledAt = time.Time{}
	q.ready = append(q.ready, id)

	q.cfg.Events.Emit(Event{
		Type:      EventRequeued,
		MessageID: id,
		Cause:     CauseManual,
		At:        now,
	})
	return nil
}

// cloneBody copies a payload so the queue and its callers never share a
// backing array. A nil body stays nil.
func cloneBody(body []byte) []byte {
	if body == nil {
		return nil
	}
	return append([]byte(nil), body...)
}
