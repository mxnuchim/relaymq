package queue

import "time"

// EventType names a state transition that actually happened.
type EventType uint8

// The transitions the queue reports. As with State, these start at 1 so that
// the zero value is not a valid event type.
const (
	EventPublished     EventType = iota + 1 // (new)  -> Ready
	EventReceived                           // Ready  -> Leased
	EventAcked                              // Leased -> Acked
	EventNacked                             // Leased -> Ready, consumer gave it back
	EventLeaseExpired                       // Leased -> Ready, consumer went silent
	EventDeadLettered                       // Leased -> Dead, out of attempts
	EventPromoted                           // Delayed -> Ready, its timer elapsed
	EventLeaseExtended                      // Leased -> Leased, deadline pushed out
	EventRequeued                           // Dead -> Ready, an operator revived it

	// EventQueueDeleted is not a message transition: it says the whole queue
	// is gone, with every message in it. The broker emits it after deleting a
	// queue, numbered one past the queue's last event, so a viewer that
	// orders by seq sees it last. It is never written to a log (the log is
	// what was deleted) and the state machine never emits it. A queue created
	// later under the same name starts again from seq 1.
	EventQueueDeleted
)

// String makes EventType printable, so a failed event-order assertion reads
// "received" instead of "2".
func (t EventType) String() string {
	switch t {
	case EventPublished:
		return "published"
	case EventReceived:
		return "received"
	case EventAcked:
		return "acked"
	case EventNacked:
		return "nacked"
	case EventLeaseExpired:
		return "lease_expired"
	case EventDeadLettered:
		return "dead_lettered"
	case EventPromoted:
		return "promoted"
	case EventLeaseExtended:
		return "lease_extended"
	case EventRequeued:
		return "requeued"
	case EventQueueDeleted:
		return "queue_deleted"
	default:
		return "invalid"
	}
}

// Cause says why a message left StateLeased. It answers the question a
// dead-letter raises: did the consumer hand this back, did it go silent, or
// did an operator do it by hand? INTERFACE D-007's plain-English "why" text
// is built from this.
type Cause uint8

const (
	// CauseNack: a consumer called Nack.
	CauseNack Cause = iota + 1
	// CauseLeaseExpired: the lease deadline passed with no ack and no nack,
	// so the consumer is presumed dead.
	CauseLeaseExpired
	// CauseManual: an operator acted directly, e.g. draining or killing a
	// message from the API or the UI.
	CauseManual
)

// String makes Cause printable. The zero value means "not applicable", which
// is the case for published, received and acked events.
func (c Cause) String() string {
	switch c {
	case CauseNack:
		return "nack"
	case CauseLeaseExpired:
		return "lease_expired"
	case CauseManual:
		return "manual"
	default:
		return "none"
	}
}

// Event is one record of one state transition.
//
// This is the backbone of Pillar 3 (first-class observability). Per LEARNINGS
// 2026-10-26, every feature that looks like monitoring is a view of this
// stream: the live topology UI, the per-message timeline (INTERFACE D-006),
// the plain-English "why" explanations (D-007), and the metrics counters. None
// of them poll the queue's internals. That is why events are built in M1a
// rather than bolted on later.
//
// Event is deliberately a comparable struct — every field is a comparable type,
// so two Events can be compared with ==, which keeps the tests simple.
type Event struct {
	// Queue and Seq are stamped by the broker, not by the state machine,
	// which neither knows its own name nor needs a counter. A Queue used on
	// its own emits them as zero values.
	//
	// Seq numbers a queue's events 1, 2, 3, ... with no gaps. It survives
	// restarts (the write-ahead log stores it) and is never reused, so it
	// can serve as a cursor. There is no ordering across queues.
	Queue string
	Seq   uint64

	Type       EventType
	MessageID  MessageID
	ConsumerID string
	Attempt    int

	// Cause is set on the events that take a message out of StateLeased —
	// nacked, lease_expired and dead_lettered — and on a manual requeue. It
	// is the zero value elsewhere. It is what makes a dead-letter
	// self-explanatory.
	Cause Cause

	// AvailableAt is when a message will next be deliverable, set only when
	// this event left it in StateDelayed: a publish with a delay, or a nack or
	// lease expiry that went into retry backoff. Zero means "available now".
	// This is what lets the UI say "retrying in 4s" rather than just
	// "delayed".
	AvailableAt time.Time

	// LeaseDeadline is when the lease ends, set only on received and
	// lease_extended. It cannot be derived as At + LeaseTimeout on replay,
	// because Reconfigure can change the timeout between two events, and it is
	// what lets a UI say "lease expires in 12s".
	LeaseDeadline time.Time

	// Body and DedupeKey are set only on published. They are here because the
	// write-ahead log is this event stream on disk (DECISIONS, durability): a
	// replay has to recreate the message, so the event that created it must
	// carry everything it was created with.
	//
	// Body is a string rather than a []byte so that Event stays comparable —
	// a slice field would make == stop compiling. A string is immutable, so
	// sinks cannot alias or corrupt the queue's copy either.
	Body      string
	DedupeKey string

	At time.Time
}

/*
The contract every transition must follow. Exactly ONE event per successful
transition — never two. In particular, a nack that exhausts the attempts
emits EventDeadLettered alone, not EventNacked followed by EventDeadLettered,
because only one transition happened (Leased -> Dead).

	Transition                        Type               ConsumerID         Attempt         Cause
	--------------------------------------------------------------------------------------------------------
	(new)    -> Ready    (Publish)         EventPublished      ""                 0               -
	(new)    -> Delayed  (Publish w/delay) EventPublished      ""                 0               -
	Ready    -> Leased   (Receive)         EventReceived       receiving consumer new attempt no. -
	Leased   -> Acked    (Ack)             EventAcked          acking consumer    attempts so far -
	Leased   -> Leased   (Extend)          EventLeaseExtended  the lease holder   attempts so far -

	(Published carries Body and DedupeKey; received and lease_extended carry
	LeaseDeadline. Every other event leaves those fields zero.)

	Lsd -> Ready/Delayed (Nack)            EventNacked         nacking consumer   attempts so far nack
	Lsd -> Ready/Delayed (ExpireLeases)    EventLeaseExpired   the lease holder   attempts so far lease_expired
	Leased   -> Dead     (either)          EventDeadLettered   the lease holder   attempts so far whichever applies
	Delayed  -> Ready    (Sweep)           EventPromoted       ""                 attempts so far -
	Dead     -> Ready    (RequeueDead)     EventRequeued       ""                 0 (reset)       manual

A nack or a lease expiry lands in Delayed rather than Ready whenever the
queue has a retry backoff configured, which is the default. AvailableAt on
that event says when the message comes back.

At is always Config.Clock.Now() read at the moment of the transition.

Failed operations emit nothing: an ack by the wrong consumer changes no
state, so it is not a transition and produces no event.

A dead-letter therefore always says why it died: Cause distinguishes a
consumer that handed the message back (nack) from one that went silent
(lease_expired) from an operator action (manual).

A deduplicated publish performs no transition — it returns the original
message's ID and changes nothing — so it emits no event.
*/

// EventSink receives events as they happen.
//
// The method is Emit, not Publish, to keep it clearly distinct from
// Queue.Publish — one puts a message into the queue, the other reports that
// something happened.
//
// M1a calls Emit synchronously, inside the method doing the transition. That
// keeps the queue deterministic and easy to test. It also means a slow sink
// would slow the broker down, so M1b's real sink will hand events to a
// buffered channel immediately and do its work on another goroutine.
type EventSink interface {
	Emit(Event)
}

// noopSink throws events away, and is the default when Config.Events is nil.
// It exists so that queue code can always call q.cfg.Events.Emit(...) without
// a nil check: a nil interface value in Go panics when you call a method on it,
// so "no sink" is represented by a sink that does nothing, not by nil.
type noopSink struct{}

func (noopSink) Emit(Event) {}
