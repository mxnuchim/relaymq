package queue

import (
	"errors"
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"testing"
	"time"
)

// step is one entry of a recorded history: an event, or a config change. It
// mirrors what the write-ahead log stores, so these tests prove the property
// the log depends on without touching a disk.
type step struct {
	event  *Event
	config *Config
}

// history drives a queue through seeded random operations and records every
// step a log would record.
type history struct {
	q     *Queue
	clk   *fakeClock
	sink  *recordingSink
	rng   *rand.Rand
	steps []step
	cfg   Config // the settings in force, as the log would know them
}

func newHistory(seed int64) *history {
	rng := rand.New(rand.NewSource(seed))
	h := &history{clk: newFakeClock(), sink: &recordingSink{}, rng: rng, cfg: initialSettings()}
	live := h.cfg
	live.Clock = h.clk
	live.Events = h.sink
	// Real jitter, seeded: replay must not depend on it, because every
	// jittered delay it produced is already recorded in an event.
	live.Jitter = func(d time.Duration) time.Duration {
		if d <= 1 {
			return d
		}
		return d/2 + time.Duration(rng.Int63n(int64(d/2)))
	}
	h.q = New(live)
	return h
}

// initialSettings is the config every history starts with, and therefore the
// first config record its log would hold.
func initialSettings() Config {
	return Config{
		LeaseTimeout: 10 * time.Second,
		MaxAttempts:  3,
		BackoffBase:  time.Second,
		BackoffMax:   8 * time.Second,
		DedupeWindow: 20 * time.Second,
		Retention:    30 * time.Second,
	}
}

// record moves the events emitted so far into the step list.
func (h *history) record() {
	for _, e := range h.sink.drain() {
		h.steps = append(h.steps, step{event: &e})
	}
}

// leased returns a currently leased message and its holder, if any. IDs are
// sorted before picking, because map order is random and the seed must fully
// determine the run.
func (h *history) leased() (MessageID, string, bool) {
	var ids []MessageID
	for id, m := range h.q.messages {
		if m.state == StateLeased {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return 0, "", false
	}
	slices.Sort(ids)
	pick := ids[h.rng.Intn(len(ids))]
	return pick, h.q.messages[pick].consumerID, true
}

func (h *history) dead() (MessageID, bool) {
	page := h.q.DeadMessages(DeadQuery{Limit: MaxDeadPageLimit})
	if len(page.Messages) == 0 {
		return 0, false
	}
	return page.Messages[h.rng.Intn(len(page.Messages))].ID, true
}

// op performs one random operation.
func (h *history) op() {
	consumers := []string{"c1", "c2", "c3"}
	switch h.rng.Intn(12) {
	case 0, 1, 2:
		opts := PublishOptions{}
		if h.rng.Intn(3) == 0 {
			opts.Delay = time.Duration(h.rng.Intn(5000)) * time.Millisecond
		}
		if h.rng.Intn(3) == 0 {
			opts.DedupeKey = fmt.Sprintf("k%d", h.rng.Intn(4))
		}
		h.q.PublishWith([]byte(fmt.Sprintf("body-%d", h.rng.Int())), opts)
	case 3, 4:
		h.q.Receive(consumers[h.rng.Intn(len(consumers))])
	case 5:
		if id, holder, ok := h.leased(); ok {
			_ = h.q.Ack(id, holder)
		}
	case 6:
		if id, holder, ok := h.leased(); ok {
			_ = h.q.Nack(id, holder)
		}
	case 7:
		if id, holder, ok := h.leased(); ok {
			_, _ = h.q.Extend(id, holder)
		}
	case 8:
		if id, ok := h.dead(); ok {
			_ = h.q.RequeueDead(id)
		}
	case 9:
		h.q.Sweep()
	case 10:
		h.clk.Advance(time.Duration(h.rng.Intn(4000)) * time.Millisecond)
	case 11:
		// Reconfigure the settings replay depends on. Retention and the
		// dedupe window stay fixed: pruning is not logged, so changing
		// them is the documented case where replay re-derives retention
		// differently (see replay.go).
		next := h.cfg
		next.LeaseTimeout = time.Duration(1+h.rng.Intn(20)) * time.Second
		next.MaxAttempts = 1 + h.rng.Intn(4)
		if h.rng.Intn(3) == 0 {
			next.BackoffBase = -1
		} else {
			next.BackoffBase = time.Duration(1+h.rng.Intn(3)) * time.Second
		}
		h.record()
		h.q.Reconfigure(next)
		h.cfg = next
		c := next
		h.steps = append(h.steps, step{config: &c})
	}
	h.record()
}

// replayOnto applies steps to q, swapping config the way the broker does.
func replayOnto(t *testing.T, q *Queue, steps []step) {
	t.Helper()
	for i, s := range steps {
		if s.config != nil {
			q.Reconfigure(*s.config)
			continue
		}
		if err := q.Apply(*s.event); err != nil {
			t.Fatalf("step %d: Apply(%s) = %v, want nil", i, describeEvent(*s.event), err)
		}
	}
}

// settle runs the housekeeping that replay deliberately does not reproduce,
// so a live queue and a rebuilt one can be compared like for like.
func settle(q *Queue) Snapshot {
	q.pruneSettled()
	q.pruneDedupe()
	return q.Snapshot()
}

func TestReplayRebuildsTheExactQueue(t *testing.T) {
	const seeds, opsPerRun = 200, 300

	for seed := int64(1); seed <= seeds; seed++ {
		t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) {
			h := newHistory(seed)

			// Halfway through, take the snapshot compaction would write.
			var (
				mid      Snapshot
				midCfg   Config
				midSteps int
			)
			for i := 0; i < opsPerRun; i++ {
				if i == opsPerRun/2 {
					mid, midCfg, midSteps = h.q.Snapshot(), h.cfg, len(h.steps)
				}
				h.op()
			}

			// Same final clock for every queue being compared.
			clk := &fakeClock{now: h.clk.Now()}
			want := settle(h.q)

			t.Run("from the whole log", func(t *testing.T) {
				first := initialSettings()
				first.Clock = clk
				q := New(first)
				replayOnto(t, q, h.steps)
				if got := settle(q); !reflect.DeepEqual(got, want) {
					t.Errorf("a queue rebuilt from %d logged steps differs from the original:\n got  %+v\n want %+v", len(h.steps), got, want)
				}
			})

			t.Run("from a snapshot plus the rest of the log", func(t *testing.T) {
				midCfg.Clock = clk
				q, err := Restore(midCfg, mid)
				if err != nil {
					t.Fatalf("Restore(mid-run snapshot) = %v, want nil", err)
				}
				replayOnto(t, q, h.steps[midSteps:])
				if got := settle(q); !reflect.DeepEqual(got, want) {
					t.Errorf("a queue restored from the snapshot at step %d and replayed differs from the original:\n got  %+v\n want %+v", midSteps, got, want)
				}
			})
		})
	}
}

func TestApplyRefusesImpossibleTransitions(t *testing.T) {
	at := testEpoch

	// A queue holding message 1 Ready and message 2 Leased to c1.
	base := func() *Queue {
		q := New(Config{Clock: newFakeClock()})
		for _, e := range []Event{
			{Type: EventPublished, MessageID: 1, Body: "a", At: at},
			{Type: EventPublished, MessageID: 2, Body: "b", At: at},
			{Type: EventPublished, MessageID: 3, Body: "c", At: at},
		} {
			if err := q.Apply(e); err != nil {
				t.Fatalf("setup Apply: %v", err)
			}
		}
		// Receive 1 so that 2 is at the front, then lease 2.
		for _, e := range []Event{
			{Type: EventReceived, MessageID: 1, ConsumerID: "c0", Attempt: 1, At: at},
			{Type: EventReceived, MessageID: 2, ConsumerID: "c1", Attempt: 1, At: at},
		} {
			if err := q.Apply(e); err != nil {
				t.Fatalf("setup Apply: %v", err)
			}
		}
		return q
	}

	cases := []struct {
		name  string
		event Event
	}{
		{"publishing an ID that already exists", Event{Type: EventPublished, MessageID: 1, At: at}},
		{"publishing ID 0", Event{Type: EventPublished, MessageID: 0, At: at}},
		{"anything on a message that was never published", Event{Type: EventAcked, MessageID: 99, ConsumerID: "c1", At: at}},
		{"receiving a leased message", Event{Type: EventReceived, MessageID: 2, ConsumerID: "c1", Attempt: 2, At: at}},
		{"acking as a consumer that does not hold the lease", Event{Type: EventAcked, MessageID: 2, ConsumerID: "c9", At: at}},
		{"nacking a ready message", Event{Type: EventNacked, MessageID: 3, ConsumerID: "c1", At: at}},
		{"extending a ready message", Event{Type: EventLeaseExtended, MessageID: 3, ConsumerID: "c1", At: at}},
		{"promoting a message that is not delayed", Event{Type: EventPromoted, MessageID: 3, At: at}},
		{"requeueing a message that is not dead", Event{Type: EventRequeued, MessageID: 2, At: at}},
		{"an event type that does not exist", Event{Type: EventType(200), MessageID: 2, At: at}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q := base()
			before := q.Snapshot()
			err := q.Apply(tc.event)
			if !errors.Is(err, ErrReplay) {
				t.Fatalf("Apply(%s) = %v, want an error wrapping ErrReplay", describeEvent(tc.event), err)
			}
			if after := q.Snapshot(); !reflect.DeepEqual(after, before) {
				t.Errorf("a refused Apply changed the queue:\n before %+v\n after  %+v", before, after)
			}
		})
	}
}

func TestApplyRefusesAReceiveOutOfOrder(t *testing.T) {
	// Receive always takes the front of the ready list, so a log that says
	// message 2 was received while message 1 was ahead of it has diverged
	// from the queue it describes.
	q := New(Config{Clock: newFakeClock()})
	for _, e := range []Event{
		{Type: EventPublished, MessageID: 1, Body: "a", At: testEpoch},
		{Type: EventPublished, MessageID: 2, Body: "b", At: testEpoch},
	} {
		if err := q.Apply(e); err != nil {
			t.Fatalf("setup Apply: %v", err)
		}
	}
	err := q.Apply(Event{Type: EventReceived, MessageID: 2, ConsumerID: "c1", Attempt: 1, At: testEpoch})
	if !errors.Is(err, ErrReplay) {
		t.Errorf("receiving message 2 while message 1 is at the front = %v, want ErrReplay", err)
	}
}

func TestRestoreRefusesASnapshotThatBreaksAnInvariant(t *testing.T) {
	ready := MessageState{ID: 1, Body: []byte("a"), State: StateReady}
	leased := MessageState{ID: 2, Body: []byte("b"), State: StateLeased, Attempts: 1, ConsumerID: "c1", LeaseUntil: testEpoch}

	cases := []struct {
		name string
		snap Snapshot
	}{
		{"a ready message missing from the ready list", Snapshot{NextID: 1, Messages: []MessageState{ready}}},
		{"a leased message in the ready list", Snapshot{NextID: 2, Messages: []MessageState{ready, leased}, Ready: []MessageID{1, 2}}},
		{"a message listed twice", Snapshot{NextID: 1, Messages: []MessageState{ready}, Ready: []MessageID{1, 1}}},
		{"a message ID beyond NextID", Snapshot{NextID: 0, Messages: []MessageState{ready}, Ready: []MessageID{1}}},
		{"the same message twice", Snapshot{NextID: 1, Messages: []MessageState{ready, ready}, Ready: []MessageID{1}}},
		{"a ready list naming a message that does not exist", Snapshot{NextID: 5, Ready: []MessageID{5}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Restore(Config{}, tc.snap); !errors.Is(err, ErrReplay) {
				t.Errorf("Restore(%+v) = %v, want an error wrapping ErrReplay", tc.snap, err)
			}
		})
	}
}

func TestSnapshotOfARestoredQueueIsIdentical(t *testing.T) {
	q, clk, _ := newReliabilityQueue(t, Config{MaxAttempts: 1})
	a := q.Publish([]byte("acked"))
	q.Publish([]byte("leased"))
	q.PublishWith([]byte("delayed"), PublishOptions{Delay: time.Minute, DedupeKey: "k"})
	d := q.Publish([]byte("dead"))
	mustReceive(t, q, "c1")
	if err := q.Ack(a, "c1"); err != nil {
		t.Fatal(err)
	}
	mustReceive(t, q, "c2")
	mustReceive(t, q, "c3")
	clk.Advance(time.Hour)
	q.ExpireLeases() // MaxAttempts 1: both leases die

	want := q.Snapshot()
	if want.Messages[d-1].State != StateDead {
		t.Fatalf("setup: message %s is %s, want dead", d, want.Messages[d-1].State)
	}
	restored, err := Restore(Config{Clock: clk}, want)
	if err != nil {
		t.Fatalf("Restore = %v, want nil", err)
	}
	if got := restored.Snapshot(); !reflect.DeepEqual(got, want) {
		t.Errorf("snapshot of a restored queue differs:\n got  %+v\n want %+v", got, want)
	}
}
