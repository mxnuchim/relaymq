package broker

import (
	"sync"
	"sync/atomic"

	"github.com/mxnuchim/relaymq/internal/queue"
)

// DefaultSubscriberBuffer is how many events a subscriber may fall behind by
// before it is disconnected.
const DefaultSubscriberBuffer = 1024

// hub fans committed events out to live subscribers: the SSE streams.
//
// Every queue's actor calls emit from its own goroutine, so the subscriber
// set is guarded by a mutex. The lock is held only to hand each subscriber
// its event with a non-blocking send — never while waiting on a subscriber —
// so the slowest viewer cannot slow a queue down. A subscriber whose buffer
// is full is dropped on the spot (DECISIONS, live events).
//
// The actor calls emit only after the batch that produced an event has been
// fsynced. Streaming before the commit would let a viewer see an event that a
// crash then erases, and its Seq would later be reused for a different event,
// which would make Seq useless as a cursor.
type hub struct {
	mu     sync.Mutex
	subs   map[*Subscription]struct{}
	closed bool
}

func newHub() *hub {
	return &hub{subs: make(map[*Subscription]struct{})}
}

// Subscription is one live view of the event stream.
type Subscription struct {
	hub   *hub
	queue string // "" means every queue
	ch    chan queue.Event

	// dropped is set when the subscriber fell behind and was disconnected,
	// so a stream can tell its client why it ended.
	dropped atomic.Bool
}

// Events delivers committed events in the order each queue produced them. It
// is closed when the subscription ends: the subscriber fell behind (Dropped
// reports true), Close was called, or the broker shut down.
func (s *Subscription) Events() <-chan queue.Event { return s.ch }

// Dropped reports whether the subscription ended because the subscriber fell
// more than its buffer behind.
func (s *Subscription) Dropped() bool { return s.dropped.Load() }

// Close ends the subscription. It is safe to call more than once and after
// the hub has already ended it.
func (s *Subscription) Close() {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	s.hub.remove(s)
}

func (h *hub) subscribe(queueName string, buffer int) (*Subscription, error) {
	if buffer <= 0 {
		buffer = DefaultSubscriberBuffer
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, ErrShutdown
	}
	s := &Subscription{hub: h, queue: queueName, ch: make(chan queue.Event, buffer)}
	h.subs[s] = struct{}{}
	return s, nil
}

// Emit implements queue.EventSink for the actor's post-commit fan-out.
func (h *hub) Emit(e queue.Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		if s.queue != "" && s.queue != e.Queue {
			continue
		}
		select {
		case s.ch <- e:
		default:
			s.dropped.Store(true)
			h.remove(s)
		}
	}
}

// close ends every subscription and refuses new ones. It runs on broker
// shutdown, which is what lets an open stream end instead of holding the
// HTTP server's shutdown open until its grace period runs out.
func (h *hub) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for s := range h.subs {
		h.remove(s)
	}
}

// remove deletes and closes a subscription. The caller holds h.mu; closing
// under the same lock that guards sends is what makes "send on a closed
// channel" impossible.
func (h *hub) remove(s *Subscription) {
	if _, ok := h.subs[s]; !ok {
		return
	}
	delete(h.subs, s)
	close(s.ch)
}
