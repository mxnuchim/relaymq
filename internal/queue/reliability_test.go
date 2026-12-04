package queue

import (
	"errors"
	"slices"
	"testing"
	"time"
)

// newReliabilityQueue builds a queue with backoff ON and jitter switched off,
// so retry delays are exact and assertable.
func newReliabilityQueue(t *testing.T, cfg Config) (*Queue, *fakeClock, *recordingSink) {
	t.Helper()

	clk := newFakeClock()
	sink := &recordingSink{}
	cfg.Clock = clk
	cfg.Events = sink
	if cfg.Jitter == nil {
		cfg.Jitter = func(d time.Duration) time.Duration { return d }
	}
	return New(cfg), clk, sink
}

// ---------------------------------------------------------------------------
// Publish delay
// ---------------------------------------------------------------------------

func TestPublishWithDelayStartsDelayed(t *testing.T) {
	q, clk, sink := newReliabilityQueue(t, Config{})

	id, deduped := q.PublishWith([]byte("later"), PublishOptions{Delay: 5 * time.Second})
	if deduped {
		t.Error("deduped = true on a first publish")
	}

	assertState(t, q, id, StateDelayed)
	assertStats(t, q, Stats{Delayed: 1})
	assertReadyOrder(t, q)

	// Not deliverable yet.
	if _, ok := q.Receive("c1"); ok {
		t.Error("a delayed message was delivered before its time")
	}

	assertEvents(t, sink.drain(), []Event{
		{Type: EventPublished, MessageID: id, Attempt: 0, AvailableAt: testEpoch.Add(5 * time.Second), Body: "later", At: testEpoch},
	})

	// Exactly at the deadline is not yet due, matching lease expiry.
	clk.Advance(5 * time.Second)
	if n := q.PromoteDelayed(); n != 0 {
		t.Errorf("promoted %d at exactly the deadline, want 0", n)
	}

	clk.Advance(time.Nanosecond)
	promotedAt := clk.Now()
	if n := q.PromoteDelayed(); n != 1 {
		t.Fatalf("promoted %d, want 1", n)
	}

	assertState(t, q, id, StateReady)
	assertStats(t, q, Stats{Ready: 1})
	assertReadyOrder(t, q, id)
	assertEvents(t, sink.drain(), []Event{
		{Type: EventPromoted, MessageID: id, Attempt: 0, At: promotedAt},
	})

	if d, ok := q.Receive("c1"); !ok || d.ID != id {
		t.Errorf("after promotion: ok=%v id=%s, want the message", ok, d.ID)
	}
}

func TestPublishWithoutDelayIsImmediate(t *testing.T) {
	q, _, _ := newReliabilityQueue(t, Config{})

	id, _ := q.PublishWith([]byte("now"), PublishOptions{})
	assertState(t, q, id, StateReady)
	if _, ok := q.Receive("c1"); !ok {
		t.Error("an undelayed message was not deliverable")
	}
}

func TestPromotionOrderIsByTimerThenID(t *testing.T) {
	q, clk, _ := newReliabilityQueue(t, Config{})

	// Published out of timer order on purpose.
	late, _ := q.PublishWith([]byte("late"), PublishOptions{Delay: 3 * time.Second})
	early, _ := q.PublishWith([]byte("early"), PublishOptions{Delay: 1 * time.Second})
	mid, _ := q.PublishWith([]byte("mid"), PublishOptions{Delay: 2 * time.Second})

	clk.Advance(10 * time.Second)
	if n := q.PromoteDelayed(); n != 3 {
		t.Fatalf("promoted %d, want 3", n)
	}

	// Earliest timer first, regardless of publish order.
	assertReadyOrder(t, q, early, mid, late)
}

// ---------------------------------------------------------------------------
// Retry backoff
// ---------------------------------------------------------------------------

func TestNackGoesToDelayedWithBackoff(t *testing.T) {
	q, clk, sink := newReliabilityQueue(t, Config{
		BackoffBase: time.Second,
		MaxAttempts: 5,
	})

	id := q.Publish([]byte("flaky"))
	mustReceive(t, q, "c1")
	sink.drain()

	nackedAt := clk.Now()
	if err := q.Nack(id, "c1"); err != nil {
		t.Fatalf("Nack: %v", err)
	}

	// Not Ready: waiting out the first backoff.
	assertState(t, q, id, StateDelayed)
	assertStats(t, q, Stats{Delayed: 1})
	assertEvents(t, sink.drain(), []Event{
		{
			Type: EventNacked, MessageID: id, ConsumerID: "c1", Attempt: 1,
			Cause: CauseNack, AvailableAt: nackedAt.Add(time.Second), At: nackedAt,
		},
	})

	if _, ok := q.Receive("c2"); ok {
		t.Error("a message in backoff was delivered early")
	}

	clk.Advance(time.Second + time.Nanosecond)
	if n := q.PromoteDelayed(); n != 1 {
		t.Fatalf("promoted %d, want 1", n)
	}
	if d, ok := q.Receive("c2"); !ok || d.Attempt != 2 {
		t.Errorf("redelivery: ok=%v attempt=%d, want attempt 2", ok, d.Attempt)
	}
}

func TestBackoffDoublesAndCaps(t *testing.T) {
	q, _, _ := newReliabilityQueue(t, Config{
		BackoffBase: time.Second,
		BackoffMax:  10 * time.Second,
	})

	tests := []struct {
		attempts int
		want     time.Duration
	}{
		{1, 1 * time.Second},
		{2, 2 * time.Second},
		{3, 4 * time.Second},
		{4, 8 * time.Second},
		{5, 10 * time.Second}, // 16s capped to 10s
		{6, 10 * time.Second},
		{50, 10 * time.Second}, // no overflow, still capped
	}
	for _, tc := range tests {
		if got := q.backoffFor(tc.attempts); got != tc.want {
			t.Errorf("backoffFor(%d) = %v, want %v", tc.attempts, got, tc.want)
		}
	}
}

func TestBackoffDisabledSendsStraightToReady(t *testing.T) {
	q, _, _ := newReliabilityQueue(t, Config{BackoffBase: -1, MaxAttempts: 5})

	id := q.Publish([]byte("job"))
	mustReceive(t, q, "c1")
	if err := q.Nack(id, "c1"); err != nil {
		t.Fatalf("Nack: %v", err)
	}

	assertState(t, q, id, StateReady)
	if _, ok := q.Receive("c2"); !ok {
		t.Error("with backoff disabled a nacked message must be immediately available")
	}
}

func TestFullJitterStaysInRange(t *testing.T) {
	// fullJitter is the production default; it must never exceed the delay it
	// is given, nor collapse to zero, or the backoff stops working.
	for _, d := range []time.Duration{time.Second, 30 * time.Second, 5 * time.Minute} {
		for i := 0; i < 200; i++ {
			got := fullJitter(d)
			if got < d/2 || got > d {
				t.Fatalf("fullJitter(%v) = %v, want within [%v, %v]", d, got, d/2, d)
			}
		}
	}
	if got := fullJitter(0); got != 0 {
		t.Errorf("fullJitter(0) = %v, want 0", got)
	}
}

func TestBackoffClampsAHostileJitterFunction(t *testing.T) {
	// A Jitter that ignores its argument must not be able to push a retry past
	// the configured cap.
	q, _, _ := newReliabilityQueue(t, Config{
		BackoffBase: time.Second,
		BackoffMax:  5 * time.Second,
		Jitter:      func(time.Duration) time.Duration { return time.Hour },
	})
	if got := q.backoffFor(1); got > 5*time.Second {
		t.Errorf("backoffFor(1) = %v, want it clamped to 5s", got)
	}

	q2, _, _ := newReliabilityQueue(t, Config{
		BackoffBase: time.Second,
		Jitter:      func(time.Duration) time.Duration { return -time.Hour },
	})
	if got := q2.backoffFor(1); got < 0 {
		t.Errorf("backoffFor(1) = %v, want no negative delay", got)
	}
}

func TestLeaseExpiryAlsoUsesBackoff(t *testing.T) {
	const lease = 10 * time.Second
	q, clk, sink := newReliabilityQueue(t, Config{
		LeaseTimeout: lease,
		MaxAttempts:  5,
		BackoffBase:  2 * time.Second,
	})

	id := q.Publish([]byte("abandoned"))
	mustReceive(t, q, "c1")
	sink.drain()

	clk.Advance(lease + time.Second)
	expiredAt := clk.Now()
	if n := q.ExpireLeases(); n != 1 {
		t.Fatalf("ExpireLeases() = %d, want 1", n)
	}

	assertState(t, q, id, StateDelayed)
	assertEvents(t, sink.drain(), []Event{
		{
			Type: EventLeaseExpired, MessageID: id, ConsumerID: "c1", Attempt: 1,
			Cause: CauseLeaseExpired, AvailableAt: expiredAt.Add(2 * time.Second), At: expiredAt,
		},
	})
}

func TestDeadLetteringStillHappensOnTheLastAttempt(t *testing.T) {
	// Backoff must not rescue a message that is out of attempts.
	q, clk, sink := newReliabilityQueue(t, Config{
		MaxAttempts: 2,
		BackoffBase: time.Second,
	})

	id := q.Publish([]byte("poison"))
	mustReceive(t, q, "c1")
	if err := q.Nack(id, "c1"); err != nil {
		t.Fatalf("first Nack: %v", err)
	}
	clk.Advance(2 * time.Second)
	q.PromoteDelayed()

	mustReceive(t, q, "c1")
	sink.drain()
	diedAt := clk.Now()
	if err := q.Nack(id, "c1"); err != nil {
		t.Fatalf("final Nack: %v", err)
	}

	assertState(t, q, id, StateDead)
	assertStats(t, q, Stats{Dead: 1})
	assertEvents(t, sink.drain(), []Event{
		{Type: EventDeadLettered, MessageID: id, ConsumerID: "c1", Attempt: 2, Cause: CauseNack, At: diedAt},
	})
}

// ---------------------------------------------------------------------------
// Lease extend
// ---------------------------------------------------------------------------

func TestExtendPushesTheDeadlineOut(t *testing.T) {
	const lease = 10 * time.Second
	q, clk, sink := newReliabilityQueue(t, Config{LeaseTimeout: lease, MaxAttempts: 5})

	id := q.Publish([]byte("long job"))
	d := mustReceive(t, q, "c1")
	sink.drain()

	// Most of the lease goes by, then the handler heartbeats.
	clk.Advance(9 * time.Second)
	extendedAt := clk.Now()

	newDeadline, err := q.Extend(id, "c1")
	if err != nil {
		t.Fatalf("Extend: %v", err)
	}
	if want := extendedAt.Add(lease); !newDeadline.Equal(want) {
		t.Errorf("new deadline = %v, want %v", newDeadline, want)
	}
	if !newDeadline.After(d.LeaseDeadline) {
		t.Error("Extend did not move the deadline forward")
	}
	assertEvents(t, sink.drain(), []Event{
		{Type: EventLeaseExtended, MessageID: id, ConsumerID: "c1", Attempt: 1, LeaseDeadline: newDeadline, At: extendedAt},
	})

	// Past the ORIGINAL deadline, the message must still be held.
	clk.Advance(2 * time.Second)
	if n := q.ExpireLeases(); n != 0 {
		t.Errorf("ExpireLeases() = %d, want 0: the lease was extended", n)
	}
	assertState(t, q, id, StateLeased)

	// Past the NEW deadline it expires as usual.
	clk.Advance(lease)
	if n := q.ExpireLeases(); n != 1 {
		t.Errorf("ExpireLeases() = %d, want 1 once the extended lease lapses", n)
	}
}

func TestExtendRejectsInvalidTransitions(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(t *testing.T, q *Queue) (MessageID, string)
		wantErr error
	}{
		{
			name:    "unknown message",
			setup:   func(t *testing.T, q *Queue) (MessageID, string) { return MessageID(999), "c1" },
			wantErr: ErrNotFound,
		},
		{
			name: "not leased",
			setup: func(t *testing.T, q *Queue) (MessageID, string) {
				return q.Publish([]byte("job")), "c1"
			},
			wantErr: ErrNotLeased,
		},
		{
			name: "wrong consumer",
			setup: func(t *testing.T, q *Queue) (MessageID, string) {
				id := q.Publish([]byte("job"))
				mustReceive(t, q, "c1")
				return id, "c2"
			},
			wantErr: ErrWrongConsumer,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			q, _, sink := newReliabilityQueue(t, Config{MaxAttempts: 5})
			id, consumer := tc.setup(t, q)
			before := q.Stats()
			sink.drain()

			if _, err := q.Extend(id, consumer); !errors.Is(err, tc.wantErr) {
				t.Errorf("Extend error = %v, want one matching %v", err, tc.wantErr)
			}
			if after := q.Stats(); after != before {
				t.Errorf("a failed Extend changed the queue: %+v -> %+v", before, after)
			}
			assertEvents(t, sink.drain(), nil)
		})
	}
}

// ---------------------------------------------------------------------------
// Dedupe
// ---------------------------------------------------------------------------

func TestDedupeReturnsOriginalIDWithinWindow(t *testing.T) {
	q, clk, sink := newReliabilityQueue(t, Config{DedupeWindow: time.Minute})

	first, deduped := q.PublishWith([]byte("charge-order-7"), PublishOptions{DedupeKey: "order-7"})
	if deduped {
		t.Error("first publish reported as deduped")
	}
	sink.drain()

	clk.Advance(30 * time.Second)
	second, deduped := q.PublishWith([]byte("charge-order-7 again"), PublishOptions{DedupeKey: "order-7"})
	if !deduped {
		t.Error("second publish inside the window was not deduped")
	}
	if second != first {
		t.Errorf("deduped id = %s, want the original %s", second, first)
	}

	// Nothing was enqueued, so nothing happened: no event, no extra message.
	assertStats(t, q, Stats{Ready: 1})
	assertReadyOrder(t, q, first)
	assertEvents(t, sink.drain(), nil)
}

func TestDedupeExpiresAfterWindow(t *testing.T) {
	q, clk, _ := newReliabilityQueue(t, Config{DedupeWindow: time.Minute})

	first, _ := q.PublishWith([]byte("a"), PublishOptions{DedupeKey: "k"})

	// Exactly at the window boundary the key has expired: the window is
	// half-open, so a key lasts for strictly less than DedupeWindow.
	clk.Advance(time.Minute)
	second, deduped := q.PublishWith([]byte("b"), PublishOptions{DedupeKey: "k"})
	if deduped {
		t.Error("key was still deduping at exactly the window boundary")
	}
	if second == first {
		t.Error("a new message should have been created after the window")
	}
	assertStats(t, q, Stats{Ready: 2})
}

func TestDedupeDistinctKeysAreIndependent(t *testing.T) {
	q, _, _ := newReliabilityQueue(t, Config{DedupeWindow: time.Minute})

	a, _ := q.PublishWith([]byte("a"), PublishOptions{DedupeKey: "key-a"})
	b, _ := q.PublishWith([]byte("b"), PublishOptions{DedupeKey: "key-b"})
	if a == b {
		t.Error("different keys produced the same message")
	}
	assertStats(t, q, Stats{Ready: 2})
}

func TestPublishWithoutKeyIsNeverDeduped(t *testing.T) {
	q, _, _ := newReliabilityQueue(t, Config{DedupeWindow: time.Minute})

	for i := 0; i < 3; i++ {
		if _, deduped := q.PublishWith([]byte("same body"), PublishOptions{}); deduped {
			t.Fatalf("publish %d was deduped without a key", i)
		}
	}
	assertStats(t, q, Stats{Ready: 3})
}

func TestDedupeDisabled(t *testing.T) {
	q, _, _ := newReliabilityQueue(t, Config{DedupeWindow: -1})

	a, _ := q.PublishWith([]byte("a"), PublishOptions{DedupeKey: "k"})
	b, deduped := q.PublishWith([]byte("b"), PublishOptions{DedupeKey: "k"})
	if deduped || a == b {
		t.Error("deduplication happened although it is disabled")
	}
}

func TestSweepPrunesStaleDedupeKeys(t *testing.T) {
	q, clk, _ := newReliabilityQueue(t, Config{DedupeWindow: time.Minute})

	q.PublishWith([]byte("a"), PublishOptions{DedupeKey: "old"})
	clk.Advance(2 * time.Minute)
	q.PublishWith([]byte("b"), PublishOptions{DedupeKey: "fresh"})

	if got := len(q.dedupe); got != 2 {
		t.Fatalf("dedupe map holds %d keys, want 2 before the sweep", got)
	}

	res := q.Sweep()
	if res.DedupePruned != 1 {
		t.Errorf("DedupePruned = %d, want 1", res.DedupePruned)
	}
	if _, stillThere := q.dedupe["old"]; stillThere {
		t.Error("the stale key survived the sweep")
	}
	if _, ok := q.dedupe["fresh"]; !ok {
		t.Error("the fresh key was pruned")
	}
}

// ---------------------------------------------------------------------------
// Dead-letter listing and requeue
// ---------------------------------------------------------------------------

// killMessage drives a message all the way to Dead and returns its ID.
func killMessage(t *testing.T, q *Queue, clk *fakeClock, body string, maxAttempts int) MessageID {
	t.Helper()

	id := q.Publish([]byte(body))
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		clk.Advance(time.Hour) // clear any backoff from the previous round
		q.PromoteDelayed()
		if _, ok := q.Receive("killer"); !ok {
			t.Fatalf("%s: nothing to receive on attempt %d", body, attempt)
		}
		if err := q.Nack(id, "killer"); err != nil {
			t.Fatalf("%s: nack on attempt %d: %v", body, attempt, err)
		}
	}
	assertState(t, q, id, StateDead)
	return id
}

func TestDeadMessagesListing(t *testing.T) {
	const maxAttempts = 2
	q, clk, _ := newReliabilityQueue(t, Config{MaxAttempts: maxAttempts, BackoffBase: time.Second})

	if got := q.DeadMessages(DeadQuery{}); len(got.Messages) != 0 {
		t.Errorf("empty queue listed %d dead messages", len(got.Messages))
	}

	first := killMessage(t, q, clk, "first", maxAttempts)
	second := killMessage(t, q, clk, "second", maxAttempts)

	// A live message must not appear in the listing.
	q.Publish([]byte("alive"))

	page := q.DeadMessages(DeadQuery{IncludeBodies: true})
	dead := page.Messages
	if len(dead) != 2 {
		t.Fatalf("listed %d dead messages, want 2", len(dead))
	}
	if page.Total != 2 {
		t.Errorf("page.Total = %d, want 2", page.Total)
	}
	if page.NextAfter != 0 {
		t.Errorf("page.NextAfter = %s on a complete listing, want 0", page.NextAfter)
	}
	if dead[0].ID != first || dead[1].ID != second {
		t.Errorf("listing order = %s, %s; want %s, %s (oldest first)", dead[0].ID, dead[1].ID, first, second)
	}
	for _, m := range dead {
		if m.Attempts != maxAttempts {
			t.Errorf("message %s attempts = %d, want %d", m.ID, m.Attempts, maxAttempts)
		}
		if m.Cause != CauseNack {
			t.Errorf("message %s cause = %s, want nack", m.ID, m.Cause)
		}
		if m.DeadSince.IsZero() {
			t.Errorf("message %s has no DeadSince timestamp", m.ID)
		}
	}
	if string(dead[0].Body) != "first" {
		t.Errorf("body = %q, want %q", dead[0].Body, "first")
	}
}

func TestDeadMessagesBodyIsACopy(t *testing.T) {
	q, clk, _ := newReliabilityQueue(t, Config{MaxAttempts: 1})
	id := killMessage(t, q, clk, "payload", 1)

	listed := q.DeadMessages(DeadQuery{IncludeBodies: true}).Messages
	copy(listed[0].Body, "MUTATED")

	again := q.DeadMessages(DeadQuery{IncludeBodies: true}).Messages
	if string(again[0].Body) != "payload" {
		t.Errorf("body = %q after a caller mutated the listing, want %q", again[0].Body, "payload")
	}
	_ = id
}

func TestDeadCauseDistinguishesExpiryFromNack(t *testing.T) {
	const lease = time.Second
	q, clk, _ := newReliabilityQueue(t, Config{LeaseTimeout: lease, MaxAttempts: 1})

	id := q.Publish([]byte("abandoned"))
	mustReceive(t, q, "c1")
	clk.Advance(lease + time.Second)
	if n := q.ExpireLeases(); n != 1 {
		t.Fatalf("ExpireLeases() = %d, want 1", n)
	}

	dead := q.DeadMessages(DeadQuery{IncludeBodies: true}).Messages
	if len(dead) != 1 {
		t.Fatalf("listed %d dead messages, want 1", len(dead))
	}
	if dead[0].ID != id {
		t.Errorf("id = %s, want %s", dead[0].ID, id)
	}
	if dead[0].Cause != CauseLeaseExpired {
		t.Errorf("cause = %s, want lease_expired: a dead-letter must say how it died", dead[0].Cause)
	}
}

func TestRequeueDeadRevivesWithFreshAttempts(t *testing.T) {
	const maxAttempts = 2
	q, clk, sink := newReliabilityQueue(t, Config{MaxAttempts: maxAttempts, BackoffBase: time.Second})

	id := killMessage(t, q, clk, "retry me", maxAttempts)
	sink.drain()
	requeuedAt := clk.Now()

	if err := q.RequeueDead(id); err != nil {
		t.Fatalf("RequeueDead: %v", err)
	}

	assertState(t, q, id, StateReady)
	assertStats(t, q, Stats{Ready: 1})
	assertReadyOrder(t, q, id)
	assertEvents(t, sink.drain(), []Event{
		{Type: EventRequeued, MessageID: id, Attempt: 0, Cause: CauseManual, At: requeuedAt},
	})

	// Attempts were reset, so the revived message gets a full set of tries
	// again rather than dying on its first failure.
	d, ok := q.Receive("c1")
	if !ok {
		t.Fatal("the requeued message was not deliverable")
	}
	if d.ID != id {
		t.Errorf("received %s, want %s", d.ID, id)
	}
	if d.Attempt != 1 {
		t.Errorf("attempt = %d, want 1 after a requeue reset the count", d.Attempt)
	}
	if err := q.Nack(id, "c1"); err != nil {
		t.Fatalf("Nack: %v", err)
	}
	if q.messages[id].state == StateDead {
		t.Error("the requeued message died on its first failure; attempts were not reset")
	}

	// It is out of the dead listing.
	if got := q.DeadMessages(DeadQuery{}); len(got.Messages) != 0 {
		t.Errorf("listing still shows %d dead messages", len(got.Messages))
	}
}

func TestRequeueDeadRejectsLiveMessages(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(t *testing.T, q *Queue) MessageID
		wantErr error
	}{
		{
			name:    "unknown message",
			setup:   func(t *testing.T, q *Queue) MessageID { return MessageID(999) },
			wantErr: ErrNotFound,
		},
		{
			name:    "ready message",
			setup:   func(t *testing.T, q *Queue) MessageID { return q.Publish([]byte("x")) },
			wantErr: ErrNotDead,
		},
		{
			name: "leased message",
			setup: func(t *testing.T, q *Queue) MessageID {
				id := q.Publish([]byte("x"))
				mustReceive(t, q, "c1")
				return id
			},
			wantErr: ErrNotDead,
		},
		{
			name: "acked message",
			setup: func(t *testing.T, q *Queue) MessageID {
				id := q.Publish([]byte("x"))
				mustReceive(t, q, "c1")
				if err := q.Ack(id, "c1"); err != nil {
					t.Fatalf("setup Ack: %v", err)
				}
				return id
			},
			wantErr: ErrNotDead,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			q, _, sink := newReliabilityQueue(t, Config{MaxAttempts: 5})
			id := tc.setup(t, q)
			before := q.Stats()
			sink.drain()

			if err := q.RequeueDead(id); !errors.Is(err, tc.wantErr) {
				t.Errorf("RequeueDead error = %v, want one matching %v", err, tc.wantErr)
			}
			if after := q.Stats(); after != before {
				t.Errorf("a failed requeue changed the queue: %+v -> %+v", before, after)
			}
			assertEvents(t, sink.drain(), nil)
		})
	}
}

// ---------------------------------------------------------------------------
// Sweep
// ---------------------------------------------------------------------------

func TestSweepDoesEverythingInOnePass(t *testing.T) {
	const lease = 5 * time.Second
	q, clk, _ := newReliabilityQueue(t, Config{
		LeaseTimeout: lease,
		MaxAttempts:  5,
		BackoffBase:  time.Second,
		DedupeWindow: time.Minute,
	})

	// One message waiting on a publish delay.
	delayed, _ := q.PublishWith([]byte("delayed"), PublishOptions{Delay: 2 * time.Second})
	// One message leased and about to be abandoned.
	abandoned := q.Publish([]byte("abandoned"))
	mustReceive(t, q, "c1")
	// One stale dedupe key.
	q.PublishWith([]byte("keyed"), PublishOptions{DedupeKey: "stale"})

	clk.Advance(2 * time.Minute)
	res := q.Sweep()

	if res.Promoted != 1 {
		t.Errorf("Promoted = %d, want 1", res.Promoted)
	}
	if res.LeasesExpired != 1 {
		t.Errorf("LeasesExpired = %d, want 1", res.LeasesExpired)
	}
	if res.DedupePruned != 1 {
		t.Errorf("DedupePruned = %d, want 1", res.DedupePruned)
	}

	assertState(t, q, delayed, StateReady)
	// The expired lease went into backoff, so it is Delayed, not Ready.
	assertState(t, q, abandoned, StateDelayed)
}

// TestSweepPromotesBeforeExpiring checks the ordering inside Sweep: a backoff
// that elapsed should be deliverable after this pass, not the next one.
func TestSweepPromotesBeforeExpiring(t *testing.T) {
	q, clk, _ := newReliabilityQueue(t, Config{MaxAttempts: 5, BackoffBase: time.Second})

	id := q.Publish([]byte("job"))
	mustReceive(t, q, "c1")
	if err := q.Nack(id, "c1"); err != nil {
		t.Fatalf("Nack: %v", err)
	}
	assertState(t, q, id, StateDelayed)

	clk.Advance(2 * time.Second)
	if res := q.Sweep(); res.Promoted != 1 {
		t.Fatalf("Promoted = %d, want 1", res.Promoted)
	}
	if _, ok := q.Receive("c2"); !ok {
		t.Error("the promoted message was not deliverable after one sweep")
	}
}

func TestDelayedSliceDoesNotLeak(t *testing.T) {
	q, clk, _ := newReliabilityQueue(t, Config{})

	for i := 0; i < 5; i++ {
		q.PublishWith([]byte("x"), PublishOptions{Delay: time.Duration(i+1) * time.Second})
	}
	if len(q.delayed) != 5 {
		t.Fatalf("delayed holds %d, want 5", len(q.delayed))
	}

	clk.Advance(3*time.Second + time.Nanosecond)
	if n := q.PromoteDelayed(); n != 3 {
		t.Fatalf("promoted %d, want 3", n)
	}
	if len(q.delayed) != 2 {
		t.Errorf("delayed holds %d after promotion, want the 2 still waiting", len(q.delayed))
	}

	clk.Advance(time.Hour)
	if n := q.PromoteDelayed(); n != 2 {
		t.Fatalf("promoted %d, want the last 2", n)
	}
	if len(q.delayed) != 0 {
		t.Errorf("delayed holds %d once everything is promoted, want 0", len(q.delayed))
	}
}

// ---------------------------------------------------------------------------
// Retention
// ---------------------------------------------------------------------------

func TestRetentionForgetsAckedMessages(t *testing.T) {
	q, clk, _ := newReliabilityQueue(t, Config{Retention: time.Minute, BackoffBase: -1})

	id := q.Publish([]byte("done"))
	d, ok := q.Receive("c1")
	if !ok || d.ID != id {
		t.Fatalf("Receive = %v, %v", d.ID, ok)
	}
	if err := q.Ack(id, "c1"); err != nil {
		t.Fatalf("Ack: %v", err)
	}

	// Inside the window it is still held.
	clk.Advance(30 * time.Second)
	if got := q.Sweep(); got.Retired != 0 {
		t.Errorf("retired %d messages inside the retention window, want 0", got.Retired)
	}
	if _, held := q.messages[id]; !held {
		t.Error("the message was dropped inside its retention window")
	}

	// Past the window it is forgotten.
	clk.Advance(31 * time.Second)
	if got := q.Sweep(); got.Retired != 1 {
		t.Errorf("retired = %d, want 1 once the window elapsed", got.Retired)
	}
	if _, held := q.messages[id]; held {
		t.Error("the message is still held past its retention window")
	}

	// Stats is a tally of outcomes, not of records still in memory, so the
	// ack still counts. Otherwise published == acked + dead would stop holding
	// the moment retention kicked in.
	if got := q.Stats(); got.Acked != 1 {
		t.Errorf("Stats().Acked = %d after pruning, want 1", got.Acked)
	}
}

func TestRetentionKeepsDeadLetters(t *testing.T) {
	q, clk, _ := newReliabilityQueue(t, Config{MaxAttempts: 1, Retention: time.Second, BackoffBase: -1})

	id := killMessage(t, q, clk, "poison", 1)

	clk.Advance(time.Hour)
	if got := q.Sweep(); got.Retired != 0 {
		t.Errorf("retired = %d, want 0: dead letters must survive retention", got.Retired)
	}
	if _, held := q.messages[id]; !held {
		t.Fatal("the dead letter was pruned; an operator could never find or requeue it")
	}
	if page := q.DeadMessages(DeadQuery{}); len(page.Messages) != 1 {
		t.Errorf("dead listing holds %d messages, want 1", len(page.Messages))
	}
	if err := q.RequeueDead(id); err != nil {
		t.Errorf("RequeueDead after a long wait: %v", err)
	}
}

func TestNegativeRetentionKeepsEverything(t *testing.T) {
	q, clk, _ := newReliabilityQueue(t, Config{Retention: -1, BackoffBase: -1})

	id := q.Publish([]byte("done"))
	if _, ok := q.Receive("c1"); !ok {
		t.Fatal("Receive failed")
	}
	if err := q.Ack(id, "c1"); err != nil {
		t.Fatalf("Ack: %v", err)
	}

	clk.Advance(365 * 24 * time.Hour)
	if got := q.Sweep(); got.Retired != 0 {
		t.Errorf("retired = %d with retention disabled, want 0", got.Retired)
	}
	if _, held := q.messages[id]; !held {
		t.Error("a message was pruned with retention disabled")
	}
}

func TestRetentionPrunesInAckOrder(t *testing.T) {
	q, clk, _ := newReliabilityQueue(t, Config{Retention: time.Minute, BackoffBase: -1})

	ackAt := func(body string, advance time.Duration) MessageID {
		t.Helper()
		id := q.Publish([]byte(body))
		if _, ok := q.Receive("c1"); !ok {
			t.Fatalf("Receive for %s failed", body)
		}
		clk.Advance(advance)
		if err := q.Ack(id, "c1"); err != nil {
			t.Fatalf("Ack %s: %v", body, err)
		}
		return id
	}

	first := ackAt("first", 0)
	second := ackAt("second", 40*time.Second)

	// 50s after the first ack, 10s after the second: only the first is out.
	clk.Advance(50 * time.Second)
	if got := q.Sweep(); got.Retired != 1 {
		t.Fatalf("retired = %d, want 1", got.Retired)
	}
	if _, held := q.messages[first]; held {
		t.Error("the older message survived its window")
	}
	if _, held := q.messages[second]; !held {
		t.Error("the newer message was pruned before its window elapsed")
	}

	// The settled list must not keep a stale entry for the pruned message.
	if len(q.settled) != 1 || q.settled[0] != second {
		t.Errorf("settled = %v, want just %s", q.settled, second)
	}
}

// ---------------------------------------------------------------------------
// Reconfigure
// ---------------------------------------------------------------------------

func TestReconfigureIsForwardOnly(t *testing.T) {
	q, clk, _ := newReliabilityQueue(t, Config{LeaseTimeout: time.Hour, BackoffBase: -1})

	id := q.Publish([]byte("in flight"))
	before, ok := q.Receive("c1")
	if !ok {
		t.Fatal("Receive failed")
	}

	q.Reconfigure(Config{LeaseTimeout: time.Second, MaxAttempts: 2, BackoffBase: -1})

	// The in-flight lease keeps the deadline its consumer was promised.
	if got := q.messages[id].leaseUntil; !got.Equal(before.LeaseDeadline) {
		t.Errorf("existing lease moved to %s, want it left at %s", got, before.LeaseDeadline)
	}
	clk.Advance(2 * time.Second)
	if n := q.ExpireLeases(); n != 0 {
		t.Errorf("expired %d leases, want 0: the old deadline is still an hour away", n)
	}

	// The next delivery gets the new timeout.
	next := q.Publish([]byte("after"))
	after, ok := q.Receive("c2")
	if !ok || after.ID != next {
		t.Fatalf("Receive = %v, %v", after.ID, ok)
	}
	if want := clk.Now().Add(time.Second); !after.LeaseDeadline.Equal(want) {
		t.Errorf("new lease deadline = %s, want %s", after.LeaseDeadline, want)
	}
}

func TestReconfigureKeepsWiringAndFillsDefaults(t *testing.T) {
	q, clk, sink := newReliabilityQueue(t, Config{LeaseTimeout: time.Hour})

	got := q.Reconfigure(Config{MaxAttempts: 3})

	if got.LeaseTimeout != DefaultLeaseTimeout {
		t.Errorf("lease timeout = %s, want the %s default for an omitted field", got.LeaseTimeout, DefaultLeaseTimeout)
	}
	if got.MaxAttempts != 3 {
		t.Errorf("max attempts = %d, want 3", got.MaxAttempts)
	}

	// The clock and sink are wiring, not settings: they must survive.
	id := q.Publish([]byte("x"))
	if drained := sink.drain(); len(drained) != 1 || drained[0].MessageID != id {
		t.Fatalf("events after reconfigure = %+v, want one publish for %s", drained, id)
	}
	if _, ok := q.Receive("c1"); !ok {
		t.Fatal("Receive failed")
	}
	if want := clk.Now().Add(DefaultLeaseTimeout); !q.messages[id].leaseUntil.Equal(want) {
		t.Errorf("the reconfigured queue is not using the injected clock (deadline %s, want %s)", q.messages[id].leaseUntil, want)
	}
}

// ---------------------------------------------------------------------------
// Dead-letter paging
// ---------------------------------------------------------------------------

func TestDeadMessagesPaging(t *testing.T) {
	const maxAttempts = 1
	q, clk, _ := newReliabilityQueue(t, Config{MaxAttempts: maxAttempts, BackoffBase: -1})

	want := make([]MessageID, 0, 5)
	for i := 0; i < 5; i++ {
		want = append(want, killMessage(t, q, clk, "poison", maxAttempts))
	}

	var seen []MessageID
	query := DeadQuery{Limit: 2}
	for pages := 0; ; pages++ {
		if pages > 10 {
			t.Fatal("paging did not terminate")
		}
		page := q.DeadMessages(query)
		if page.Total != 5 {
			t.Errorf("Total = %d on page %d, want 5 every time", page.Total, pages)
		}
		if len(page.Messages) > 2 {
			t.Fatalf("page held %d messages, want at most the limit of 2", len(page.Messages))
		}
		for _, m := range page.Messages {
			if m.Body != nil {
				t.Errorf("message %s carried a body without IncludeBodies", m.ID)
			}
			seen = append(seen, m.ID)
		}
		if page.NextAfter == 0 {
			break
		}
		query.After = page.NextAfter
	}

	if !slices.Equal(seen, want) {
		t.Errorf("paged listing = %v, want %v", seen, want)
	}
}

func TestDeadMessagesLimitIsClamped(t *testing.T) {
	q, _, _ := newReliabilityQueue(t, Config{})

	if got := q.DeadMessages(DeadQuery{Limit: MaxDeadPageLimit + 1}); got.Total != 0 {
		t.Errorf("Total = %d on an empty queue, want 0", got.Total)
	}
	// An over-large limit must be clamped rather than rejected, so a client
	// asking for everything gets a bounded page instead of an error.
	if got := q.DeadMessages(DeadQuery{Limit: 1 << 30}); got.Messages == nil {
		t.Error("an over-large limit returned a nil page")
	}
}
