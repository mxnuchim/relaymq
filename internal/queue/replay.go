package queue

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

// Rebuilding a queue after a restart.
//
// The write-ahead log (internal/wal) is this package's event stream on disk.
// Two things here turn it back into a queue:
//
//   - Snapshot / Restore capture and reinstate the whole live state, which is
//     what compaction writes so the log does not grow forever.
//   - Apply replays one recorded event on top of that.
//
// Apply treats an event as a FACT, not as a request. It does not call
// Receive or Nack; it sets the message to exactly what the event says
// happened. That is what makes replay deterministic: jitter, the clock and
// the config at replay time cannot change the outcome, because every
// decision they fed into (the backoff, the lease deadline, the attempt
// count, dead or retry) was recorded in the event when it was made.
//
// What replay does NOT reproduce is pruning. Retention and dedupe expiry are
// housekeeping, not message transitions, so they emit no event and leave
// nothing in the log. A replayed queue re-derives them on its next sweep. The
// one visible consequence: an acked message pruned under a short Retention
// that was later lengthened comes back until it ages out under the new
// setting. Stats.Acked is unaffected, because it counts outcomes either way.

// ErrReplay means a recorded event cannot be applied to the state it was
// replayed onto: the log and the state disagree. Replay stops at the first
// one rather than guessing, because a guess would rebuild a queue that never
// existed.
var ErrReplay = errors.New("relaymq: event cannot be replayed")

// Snapshot is a queue's complete live state as plain data.
//
// It holds no config: settings are recorded separately (the log writes them
// as their own record), and the wiring — Clock, Jitter, Events — is never
// persisted. Every time is normalised (UTC, no monotonic reading), so two
// Snapshots describing the same queue compare equal with reflect.DeepEqual
// whether they came from a live queue or from disk.
type Snapshot struct {
	NextID      MessageID      `json:"next_id"`
	PrunedAcked int            `json:"pruned_acked"`
	Messages    []MessageState `json:"messages"`
	Ready       []MessageID    `json:"ready"`
	Delayed     []MessageID    `json:"delayed"`
	Settled     []MessageID    `json:"settled"`
	Dedupe      []DedupeState  `json:"dedupe"`
}

// MessageState is one message inside a Snapshot.
type MessageState struct {
	ID          MessageID `json:"id"`
	Body        []byte    `json:"body"`
	State       State     `json:"state"`
	Attempts    int       `json:"attempts"`
	ConsumerID  string    `json:"consumer_id,omitempty"`
	LeaseUntil  time.Time `json:"lease_until"`
	AvailableAt time.Time `json:"available_at"`
	Cause       Cause     `json:"cause,omitempty"`
	SettledAt   time.Time `json:"settled_at"`
	DedupeKey   string    `json:"dedupe_key,omitempty"`
}

// DedupeState is one remembered dedupe key.
type DedupeState struct {
	Key string    `json:"key"`
	ID  MessageID `json:"id"`
	At  time.Time `json:"at"`
}

// Snapshot captures the queue's live state. Messages are in ID order and
// dedupe keys in key order, so the result does not depend on Go's randomised
// map iteration.
func (q *Queue) Snapshot() Snapshot {
	s := Snapshot{
		NextID:      q.nextID,
		PrunedAcked: q.prunedAcked,
		Messages:    make([]MessageState, 0, len(q.messages)),
		Ready:       slices.Clone(q.ready),
		Delayed:     slices.Clone(q.delayed),
		Settled:     slices.Clone(q.settled),
		Dedupe:      make([]DedupeState, 0, len(q.dedupe)),
	}

	ids := make([]MessageID, 0, len(q.messages))
	for id := range q.messages {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		m := q.messages[id]
		s.Messages = append(s.Messages, MessageState{
			ID:          m.id,
			Body:        cloneBody(m.body),
			State:       m.state,
			Attempts:    m.attempts,
			ConsumerID:  m.consumerID,
			LeaseUntil:  normTime(m.leaseUntil),
			AvailableAt: normTime(m.availableAt),
			Cause:       m.cause,
			SettledAt:   normTime(m.settledAt),
			DedupeKey:   m.dedupeKey,
		})
	}

	for key, e := range q.dedupe {
		s.Dedupe = append(s.Dedupe, DedupeState{Key: key, ID: e.id, At: normTime(e.at)})
	}
	slices.SortFunc(s.Dedupe, func(a, b DedupeState) int {
		switch {
		case a.Key < b.Key:
			return -1
		case a.Key > b.Key:
			return 1
		}
		return 0
	})

	// Empty and nil slices must snapshot identically, or a queue that has
	// emptied its ready list would differ from one that never had one.
	s.Ready = nonNil(s.Ready)
	s.Delayed = nonNil(s.Delayed)
	s.Settled = nonNil(s.Settled)
	return s
}

// Restore builds a queue from a snapshot, after checking that the snapshot's
// orderings agree with its messages. A snapshot that fails the check is
// refused rather than repaired: the invariants are what every operation
// relies on, and a queue that silently breaks one would misbehave later, far
// from the cause.
func Restore(cfg Config, s Snapshot) (*Queue, error) {
	q := New(cfg)
	q.nextID = s.NextID
	q.prunedAcked = s.PrunedAcked

	for _, ms := range s.Messages {
		if ms.ID == 0 || ms.ID > s.NextID {
			return nil, fmt.Errorf("restore: message %s is outside 1..%s: %w", ms.ID, s.NextID, ErrReplay)
		}
		if _, dup := q.messages[ms.ID]; dup {
			return nil, fmt.Errorf("restore: message %s appears twice: %w", ms.ID, ErrReplay)
		}
		q.messages[ms.ID] = &message{
			id:          ms.ID,
			body:        cloneBody(ms.Body),
			state:       ms.State,
			attempts:    ms.Attempts,
			consumerID:  ms.ConsumerID,
			leaseUntil:  ms.LeaseUntil,
			availableAt: ms.AvailableAt,
			cause:       ms.Cause,
			settledAt:   ms.SettledAt,
			dedupeKey:   ms.DedupeKey,
		}
	}

	lists := []struct {
		name  string
		ids   []MessageID
		state State
		dst   *[]MessageID
	}{
		{"ready", s.Ready, StateReady, &q.ready},
		{"delayed", s.Delayed, StateDelayed, &q.delayed},
		{"settled", s.Settled, StateAcked, &q.settled},
	}
	for _, l := range lists {
		seen := make(map[MessageID]bool, len(l.ids))
		for _, id := range l.ids {
			m, ok := q.messages[id]
			if !ok || m.state != l.state || seen[id] {
				return nil, fmt.Errorf("restore: %s list holds message %s, which is not a %s message exactly once: %w", l.name, id, l.state, ErrReplay)
			}
			seen[id] = true
		}
		// Every message in the list's state must be in the list. Settled is
		// the exception only in principle; Ack always appends, so it holds
		// there too.
		for id, m := range q.messages {
			if m.state == l.state && !seen[id] {
				return nil, fmt.Errorf("restore: message %s is %s but missing from the %s list: %w", id, l.state, l.name, ErrReplay)
			}
		}
		*l.dst = slices.Clone(l.ids)
	}

	for _, d := range s.Dedupe {
		q.dedupe[d.Key] = dedupeEntry{id: d.ID, at: d.At}
	}
	return q, nil
}

// Apply replays one recorded event. It emits nothing — the event already
// happened — and returns an error wrapping ErrReplay if the event is not a
// valid transition from the message's current state.
func (q *Queue) Apply(e Event) error {
	if e.Type == EventPublished {
		return q.applyPublished(e)
	}

	m, ok := q.messages[e.MessageID]
	if !ok {
		return replayErr(e, "no such message")
	}

	switch e.Type {
	case EventReceived:
		if m.state != StateReady {
			return replayErr(e, "message is "+m.state.String())
		}
		if len(q.ready) == 0 || q.ready[0] != e.MessageID {
			// Receive always takes the front of the ready list, so the log
			// recording anything else means the ordering has diverged.
			return replayErr(e, "message is not at the front of the ready list")
		}
		q.ready = q.ready[1:]
		m.state = StateLeased
		m.attempts = e.Attempt
		m.consumerID = e.ConsumerID
		m.leaseUntil = e.LeaseDeadline

	case EventLeaseExtended:
		if err := requireHeld(m, e); err != nil {
			return err
		}
		m.leaseUntil = e.LeaseDeadline

	case EventAcked:
		if err := requireHeld(m, e); err != nil {
			return err
		}
		m.state = StateAcked
		m.consumerID = ""
		m.leaseUntil = time.Time{}
		m.settledAt = e.At
		q.settled = append(q.settled, m.id)

	case EventNacked, EventLeaseExpired:
		if err := requireHeld(m, e); err != nil {
			return err
		}
		m.consumerID = ""
		m.leaseUntil = time.Time{}
		q.park(m, e.AvailableAt)

	case EventDeadLettered:
		if err := requireHeld(m, e); err != nil {
			return err
		}
		m.consumerID = ""
		m.leaseUntil = time.Time{}
		m.state = StateDead
		m.cause = e.Cause
		m.settledAt = e.At

	case EventPromoted:
		if m.state != StateDelayed {
			return replayErr(e, "message is "+m.state.String())
		}
		i := slices.Index(q.delayed, m.id)
		if i < 0 {
			return replayErr(e, "message is missing from the delayed list")
		}
		q.delayed = slices.Delete(q.delayed, i, i+1)
		m.state = StateReady
		m.availableAt = time.Time{}
		q.ready = append(q.ready, m.id)

	case EventRequeued:
		if m.state != StateDead {
			return replayErr(e, "message is "+m.state.String())
		}
		m.state = StateReady
		m.attempts = 0
		m.cause = 0
		m.settledAt = time.Time{}
		q.ready = append(q.ready, m.id)

	default:
		return replayErr(e, "unknown event type")
	}
	return nil
}

func (q *Queue) applyPublished(e Event) error {
	if e.MessageID == 0 {
		return replayErr(e, "message ID 0")
	}
	if _, exists := q.messages[e.MessageID]; exists {
		return replayErr(e, "message already exists")
	}
	if e.MessageID > q.nextID {
		q.nextID = e.MessageID
	}

	m := &message{
		id:        e.MessageID,
		body:      []byte(e.Body),
		dedupeKey: e.DedupeKey,
	}
	if e.Body == "" {
		// Publish keeps a nil body nil; an empty string cannot say which it
		// was, and nil is what the HTTP layer would have refused anyway.
		m.body = nil
	}
	q.messages[m.id] = m
	q.park(m, e.AvailableAt)

	// Mirrors PublishWith exactly. Config records are replayed in log order,
	// so DedupeWindow here is the window that was in force at the time.
	if e.DedupeKey != "" && q.cfg.DedupeWindow > 0 {
		q.dedupe[e.DedupeKey] = dedupeEntry{id: m.id, at: e.At}
	}
	return nil
}

// park puts a message into Ready, or into Delayed until availableAt, the same
// way Publish and endLease do. A zero availableAt means "receivable now".
func (q *Queue) park(m *message, availableAt time.Time) {
	if availableAt.IsZero() {
		m.state = StateReady
		q.ready = append(q.ready, m.id)
		return
	}
	m.state = StateDelayed
	m.availableAt = availableAt
	q.delayed = append(q.delayed, m.id)
}

func requireHeld(m *message, e Event) error {
	if m.state != StateLeased {
		return replayErr(e, "message is "+m.state.String())
	}
	if m.consumerID != e.ConsumerID {
		return replayErr(e, fmt.Sprintf("lease is held by %q", m.consumerID))
	}
	return nil
}

func replayErr(e Event, why string) error {
	return fmt.Errorf("replay %s of message %s: %s: %w", e.Type, e.MessageID, why, ErrReplay)
}

// normTime strips the monotonic clock reading and the location, leaving only
// the instant. time.Time's == compares all three, so without this a time read
// from the real clock and the same instant read back from disk would differ.
func normTime(t time.Time) time.Time {
	if t.IsZero() {
		return time.Time{}
	}
	return t.Round(0).UTC()
}

func nonNil(ids []MessageID) []MessageID {
	if ids == nil {
		return []MessageID{}
	}
	return ids
}
