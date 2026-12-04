// Go concept — test files: a file ending in _test.go is compiled only by
// `go test`, never into the binary, so test helpers cost nothing at runtime.
// Declaring `package queue` (not `package queue_test`) makes this an internal
// test: it can reach unexported fields like q.messages and q.ready, which lets
// the tests assert the real invariant rather than guessing at it through
// Stats(). The trade-off is that these tests are coupled to the
// implementation; that is the right trade for a state machine whose whole job
// is to keep internal state correct.
package queue

import (
	"bytes"
	"errors"
	"fmt"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// Test doubles and helpers
// ---------------------------------------------------------------------------

// testEpoch is an arbitrary fixed point in time. Using a fixed instant rather
// than time.Now() means a failing test prints the same timestamps every run.
var testEpoch = time.Date(2026, time.November, 5, 12, 0, 0, 0, time.UTC)

// fakeClock is a Clock the test drives by hand.
//
// Go concept — pointer receivers on test doubles: Advance must mutate the
// clock, so the receivers are *fakeClock, not fakeClock. A value receiver
// would mutate a copy and the change would vanish. This also means
// *fakeClock satisfies Clock while fakeClock does not, so always pass
// &fakeClock{...}. Forgetting this is one of the most common Go mistakes
// coming from TypeScript, where objects are always by reference.
type fakeClock struct{ now time.Time }

func newFakeClock() *fakeClock { return &fakeClock{now: testEpoch} }

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) Advance(d time.Duration) { c.now = c.now.Add(d) }

// recordingSink keeps every event so tests can assert the exact sequence.
type recordingSink struct{ events []Event }

func (s *recordingSink) Emit(e Event) { s.events = append(s.events, e) }

// drain returns the events recorded since the last drain and clears the
// buffer, so each phase of a test can assert only its own events.
func (s *recordingSink) drain() []Event {
	out := s.events
	s.events = nil
	return out
}

// newTestQueue builds a queue with a controllable clock and a recording sink.
// Passing 0 for leaseTimeout or maxAttempts means "use the default".
//
// Retry backoff is switched OFF here, so a nacked message goes straight back
// to Ready. These tests are about which state a message ends up in and which
// event that produces, not about retry timing; leaving the default 1s backoff
// on would make every one of them also a test of the delay queue. Backoff has
// its own tests (TestBackoff*, TestNackGoesToDelayed*) which assert the
// default behaviour explicitly.
func newTestQueue(t *testing.T, leaseTimeout time.Duration, maxAttempts int) (*Queue, *fakeClock, *recordingSink) {
	// t.Helper() tells the testing package this function is a helper, so a
	// failure reported here is blamed on the CALLER's line number, not on a
	// line inside the helper. Without it every failure points at the helper.
	t.Helper()

	clk := newFakeClock()
	sink := &recordingSink{}
	q := New(Config{
		LeaseTimeout: leaseTimeout,
		MaxAttempts:  maxAttempts,
		Clock:        clk,
		Events:       sink,
		BackoffBase:  -1, // negative disables backoff
	})
	return q, clk, sink
}

func mustReceive(t *testing.T, q *Queue, consumerID string) Delivery {
	t.Helper()
	d, ok := q.Receive(consumerID)
	if !ok {
		t.Fatalf("Receive(%q) returned ok=false, want a message", consumerID)
	}
	return d
}

func assertStats(t *testing.T, q *Queue, want Stats) {
	t.Helper()
	// Stats is a comparable struct, so == compares every field at once.
	if got := q.Stats(); got != want {
		t.Errorf("Stats() = %+v, want %+v", got, want)
	}
}

func assertState(t *testing.T, q *Queue, id MessageID, want State) {
	t.Helper()
	m, ok := q.messages[id]
	if !ok {
		t.Fatalf("message %s is not in the queue at all, want state %s", id, want)
	}
	if m.state != want {
		t.Errorf("message %s state = %s, want %s", id, m.state, want)
	}
}

// assertReadyOrder checks the FIFO invariant: q.ready holds exactly these IDs,
// in this order.
func assertReadyOrder(t *testing.T, q *Queue, want ...MessageID) {
	t.Helper()
	if len(q.ready) != len(want) {
		t.Fatalf("ready queue = %v, want %v", q.ready, want)
	}
	for i := range want {
		if q.ready[i] != want[i] {
			t.Fatalf("ready queue = %v, want %v", q.ready, want)
		}
	}
}

// assertEvents compares a recorded event sequence against the expected one.
// Event is a comparable struct and every time.Time here descends from
// testEpoch via Add (so none carries a monotonic reading), which makes == a
// safe and exact comparison.
func assertEvents(t *testing.T, got, want []Event) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("got %d events, want %d", len(got), len(want))
		logEvents(t, got, want)
		return
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("event %d = %+v, want %+v", i, got[i], want[i])
			logEvents(t, got, want)
			return
		}
	}
}

func logEvents(t *testing.T, got, want []Event) {
	t.Helper()
	t.Logf("full sequence:")
	for i, e := range got {
		t.Logf("  got [%d] %s", i, describeEvent(e))
	}
	for i, e := range want {
		t.Logf("  want[%d] %s", i, describeEvent(e))
	}
}

// describeEvent prints every field of an event that can differ, so a got/want
// pair that fails == never prints as two identical lines.
func describeEvent(e Event) string {
	return fmt.Sprintf("%s id=%s consumer=%q attempt=%d cause=%s available=%s lease_deadline=%s body=%q dedupe=%q at=%s",
		e.Type, e.MessageID, e.ConsumerID, e.Attempt, e.Cause,
		fmtTime(e.AvailableAt), fmtTime(e.LeaseDeadline), e.Body, e.DedupeKey, fmtTime(e.At))
}

func fmtTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// ---------------------------------------------------------------------------
// Config
// ---------------------------------------------------------------------------

func TestNewAppliesDefaults(t *testing.T) {
	// The zero Config must produce a fully working queue — Pillar 1.
	q := New(Config{})

	if q.cfg.LeaseTimeout != DefaultLeaseTimeout {
		t.Errorf("LeaseTimeout = %v, want %v", q.cfg.LeaseTimeout, DefaultLeaseTimeout)
	}
	if q.cfg.MaxAttempts != DefaultMaxAttempts {
		t.Errorf("MaxAttempts = %d, want %d", q.cfg.MaxAttempts, DefaultMaxAttempts)
	}
	if q.cfg.Clock == nil {
		t.Error("Clock is nil, want the system clock")
	}
	if q.cfg.Events == nil {
		t.Error("Events is nil, want a no-op sink")
	}
	if q.cfg.BackoffBase != DefaultBackoffBase {
		t.Errorf("BackoffBase = %v, want %v", q.cfg.BackoffBase, DefaultBackoffBase)
	}
	if q.cfg.BackoffMax != DefaultBackoffMax {
		t.Errorf("BackoffMax = %v, want %v", q.cfg.BackoffMax, DefaultBackoffMax)
	}
	if q.cfg.DedupeWindow != DefaultDedupeWindow {
		t.Errorf("DedupeWindow = %v, want %v", q.cfg.DedupeWindow, DefaultDedupeWindow)
	}
	if q.cfg.Jitter == nil {
		t.Error("Jitter is nil, want full jitter")
	}
	if q.dedupe == nil {
		t.Error("dedupe map is nil; writing to a nil map panics")
	}
	if q.messages == nil {
		t.Error("messages map is nil; writing to a nil map panics")
	}

	// A queue built with no options at all must not panic in use.
	id := q.Publish([]byte("hello"))
	if _, ok := q.Receive("c1"); !ok {
		t.Fatal("Receive on a default queue returned ok=false")
	}
	if err := q.Ack(id, "c1"); err != nil {
		t.Errorf("Ack on a default queue: %v", err)
	}
}

func TestConfigExplicitValuesWin(t *testing.T) {
	clk := newFakeClock()
	q := New(Config{LeaseTimeout: 5 * time.Second, MaxAttempts: 2, Clock: clk})

	if q.cfg.LeaseTimeout != 5*time.Second {
		t.Errorf("LeaseTimeout = %v, want 5s", q.cfg.LeaseTimeout)
	}
	if q.cfg.MaxAttempts != 2 {
		t.Errorf("MaxAttempts = %d, want 2", q.cfg.MaxAttempts)
	}
}

// ---------------------------------------------------------------------------
// Publish
// ---------------------------------------------------------------------------

func TestPublishMakesMessageReady(t *testing.T) {
	q, _, sink := newTestQueue(t, 0, 0)

	id := q.Publish([]byte("job-1"))

	if id == 0 {
		t.Fatal("Publish returned ID 0; IDs must start at 1 so that 0 means unset")
	}
	assertState(t, q, id, StateReady)
	assertStats(t, q, Stats{Ready: 1})
	assertReadyOrder(t, q, id)

	assertEvents(t, sink.drain(), []Event{
		{Type: EventPublished, MessageID: id, ConsumerID: "", Attempt: 0, Body: "job-1", At: testEpoch},
	})
}

func TestPublishAssignsIncreasingSortableIDs(t *testing.T) {
	q, _, _ := newTestQueue(t, 0, 0)

	first := q.Publish([]byte("a"))
	second := q.Publish([]byte("b"))
	third := q.Publish([]byte("c"))

	if first != 1 || second != 2 || third != 3 {
		t.Errorf("IDs = %s, %s, %s; want 1, 2, 3", first, second, third)
	}
	// Sortability is the property the queue actually relies on.
	if !(first < second && second < third) {
		t.Error("IDs must increase so that a smaller ID means an older message")
	}
	assertStats(t, q, Stats{Ready: 3})
}

func TestPublishCopiesBody(t *testing.T) {
	q, _, _ := newTestQueue(t, 0, 0)

	// Go concept — slices are references: a []byte is a small header pointing
	// at a shared backing array, so passing one to Publish does NOT copy the
	// bytes. If Publish stored the caller's slice directly, the mutation below
	// would silently rewrite a queued message's payload. Publish must copy.
	body := []byte("original")
	id := q.Publish(body)
	copy(body, "MUTATED!")

	d := mustReceive(t, q, "c1")
	if d.ID != id {
		t.Fatalf("received message %s, want %s", d.ID, id)
	}
	if !bytes.Equal(d.Body, []byte("original")) {
		t.Errorf("Body = %q, want %q: Publish must copy the caller's slice", d.Body, "original")
	}
}

func TestReceivedBodyIsACopy(t *testing.T) {
	q, _, _ := newTestQueue(t, 0, 0)
	q.Publish([]byte("original"))

	// Same hazard in the other direction: a consumer that scribbles on the
	// body it was handed must not corrupt the message it will be redelivered.
	d := mustReceive(t, q, "c1")
	copy(d.Body, "MUTATED!")

	if err := q.Nack(d.ID, "c1"); err != nil {
		t.Fatalf("Nack: %v", err)
	}
	again := mustReceive(t, q, "c2")
	if !bytes.Equal(again.Body, []byte("original")) {
		t.Errorf("redelivered Body = %q, want %q: Receive must hand out a copy", again.Body, "original")
	}
}

// ---------------------------------------------------------------------------
// Receive
// ---------------------------------------------------------------------------

func TestReceiveOnEmptyQueue(t *testing.T) {
	q, _, sink := newTestQueue(t, 0, 0)

	d, ok := q.Receive("c1")

	if ok {
		t.Errorf("Receive on an empty queue returned ok=true with %+v", d)
	}
	// Go concept — comparability: Delivery holds a []byte, and slices are not
	// comparable in Go (there is no defined == for them), which makes any
	// struct containing one non-comparable too. `d != Delivery{}` does not
	// compile. go vet catches it; check the fields instead. This is exactly
	// why Stats and Event were defined with only comparable fields.
	if d.ID != 0 || d.Body != nil || d.Attempt != 0 || !d.LeaseDeadline.IsZero() {
		t.Errorf("Receive returned %+v, want the zero Delivery when ok is false", d)
	}
	// An empty queue is not a state change, so it must emit nothing.
	assertEvents(t, sink.drain(), nil)
}

func TestReceiveIsFIFO(t *testing.T) {
	q, _, _ := newTestQueue(t, 0, 0)
	first := q.Publish([]byte("a"))
	second := q.Publish([]byte("b"))
	third := q.Publish([]byte("c"))

	got := []MessageID{
		mustReceive(t, q, "c1").ID,
		mustReceive(t, q, "c1").ID,
		mustReceive(t, q, "c1").ID,
	}
	want := []MessageID{first, second, third}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("delivery order = %v, want %v (oldest Ready message first)", got, want)
		}
	}

	if _, ok := q.Receive("c1"); ok {
		t.Error("Receive returned a 4th message from a queue of 3")
	}
	assertStats(t, q, Stats{Leased: 3})
	assertReadyOrder(t, q)
}

func TestReceiveLeasesWithDeadlineAndAttempt(t *testing.T) {
	lease := 10 * time.Second
	q, clk, sink := newTestQueue(t, lease, 0)
	id := q.Publish([]byte("job"))
	sink.drain()

	// Move time forward first, so a hardcoded testEpoch deadline fails.
	clk.Advance(2 * time.Second)
	receivedAt := clk.Now()

	d := mustReceive(t, q, "worker-1")

	if d.ID != id {
		t.Errorf("Delivery.ID = %s, want %s", d.ID, id)
	}
	if d.Attempt != 1 {
		t.Errorf("Delivery.Attempt = %d, want 1 on the first delivery", d.Attempt)
	}
	if want := receivedAt.Add(lease); !d.LeaseDeadline.Equal(want) {
		t.Errorf("Delivery.LeaseDeadline = %v, want %v (now + LeaseTimeout, read from the injected Clock)", d.LeaseDeadline, want)
	}
	if !bytes.Equal(d.Body, []byte("job")) {
		t.Errorf("Delivery.Body = %q, want %q", d.Body, "job")
	}

	assertState(t, q, id, StateLeased)
	assertStats(t, q, Stats{Leased: 1})
	assertReadyOrder(t, q)

	if m := q.messages[id]; m.consumerID != "worker-1" {
		t.Errorf("message consumerID = %q, want %q", m.consumerID, "worker-1")
	}

	assertEvents(t, sink.drain(), []Event{
		{Type: EventReceived, MessageID: id, ConsumerID: "worker-1", Attempt: 1, LeaseDeadline: receivedAt.Add(lease), At: receivedAt},
	})
}

func TestAttemptCountIncreasesAcrossRedeliveries(t *testing.T) {
	// maxAttempts 4 so three nacks do not dead-letter it.
	q, _, _ := newTestQueue(t, 0, 4)
	id := q.Publish([]byte("flaky"))

	for want := 1; want <= 3; want++ {
		d := mustReceive(t, q, "c1")
		if d.ID != id {
			t.Fatalf("delivery %d gave message %s, want %s", want, d.ID, id)
		}
		if d.Attempt != want {
			t.Errorf("delivery %d reported Attempt = %d, want %d", want, d.Attempt, want)
		}
		if got := q.messages[id].attempts; got != want {
			t.Errorf("after delivery %d the stored attempt count is %d, want %d", want, got, want)
		}
		if want < 3 {
			if err := q.Nack(id, "c1"); err != nil {
				t.Fatalf("Nack after delivery %d: %v", want, err)
			}
		}
	}
}

// ---------------------------------------------------------------------------
// Ack
// ---------------------------------------------------------------------------

func TestAckCompletesMessage(t *testing.T) {
	q, clk, sink := newTestQueue(t, 0, 0)
	id := q.Publish([]byte("job"))
	d := mustReceive(t, q, "c1")
	sink.drain()

	clk.Advance(time.Second)
	ackedAt := clk.Now()

	if err := q.Ack(d.ID, "c1"); err != nil {
		t.Fatalf("Ack: %v", err)
	}

	assertState(t, q, id, StateAcked)
	assertStats(t, q, Stats{Acked: 1})
	assertReadyOrder(t, q)

	assertEvents(t, sink.drain(), []Event{
		{Type: EventAcked, MessageID: id, ConsumerID: "c1", Attempt: 1, At: ackedAt},
	})
}

// TestAckRejectsInvalidTransitions is table-driven.
//
// Go concept — table-driven tests: instead of one function per case, you build
// a slice of case structs and loop. t.Run gives each row its own named subtest
// (visible as TestX/case_name, and runnable alone with -run), so one failing
// row does not hide the others. This is the dominant Go testing style; the
// standard library is full of it.
func TestAckRejectsInvalidTransitions(t *testing.T) {
	tests := []struct {
		name string
		// setup returns the id and consumer ID to ack.
		setup   func(t *testing.T, q *Queue) (MessageID, string)
		wantErr error
	}{
		{
			name: "unknown message",
			setup: func(t *testing.T, q *Queue) (MessageID, string) {
				return MessageID(999), "c1"
			},
			wantErr: ErrNotFound,
		},
		{
			name: "message is still ready",
			setup: func(t *testing.T, q *Queue) (MessageID, string) {
				return q.Publish([]byte("job")), "c1"
			},
			wantErr: ErrNotLeased,
		},
		{
			name: "message already acked",
			setup: func(t *testing.T, q *Queue) (MessageID, string) {
				id := q.Publish([]byte("job"))
				mustReceive(t, q, "c1")
				if err := q.Ack(id, "c1"); err != nil {
					t.Fatalf("setup Ack: %v", err)
				}
				return id, "c1"
			},
			wantErr: ErrNotLeased,
		},
		{
			name: "message is dead",
			setup: func(t *testing.T, q *Queue) (MessageID, string) {
				id := q.Publish([]byte("job"))
				mustReceive(t, q, "c1")
				// maxAttempts is 1 in this table, so one nack kills it.
				if err := q.Nack(id, "c1"); err != nil {
					t.Fatalf("setup Nack: %v", err)
				}
				return id, "c1"
			},
			wantErr: ErrNotLeased,
		},
		{
			name: "leased to a different consumer",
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
			q, _, sink := newTestQueue(t, 0, 1)
			id, consumerID := tc.setup(t, q)
			before := q.Stats()
			sink.drain()

			err := q.Ack(id, consumerID)

			// errors.Is, not ==, so a %w-wrapped error still matches.
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("Ack(%s, %q) error = %v, want one matching %v", id, consumerID, err, tc.wantErr)
			}
			if after := q.Stats(); after != before {
				t.Errorf("a failed Ack changed the queue: %+v -> %+v", before, after)
			}
			assertEvents(t, sink.drain(), nil)
		})
	}
}

func TestAckAfterLeaseExpiredFails(t *testing.T) {
	lease := 30 * time.Second
	q, clk, _ := newTestQueue(t, lease, 5)
	id := q.Publish([]byte("slow job"))
	mustReceive(t, q, "c1")

	// c1 takes too long. The sweeper reclaims the message.
	clk.Advance(lease + time.Second)
	if moved := q.ExpireLeases(); moved != 1 {
		t.Fatalf("ExpireLeases moved %d messages, want 1", moved)
	}
	assertState(t, q, id, StateReady)

	// c1 finally finishes and acks. Nobody holds a lease, so this must fail.
	err := q.Ack(id, "c1")
	if !errors.Is(err, ErrNotLeased) {
		t.Errorf("late Ack error = %v, want one matching ErrNotLeased", err)
	}
	assertState(t, q, id, StateReady)
}

// TestAckAfterLeaseStolenFails is the case the lease model exists for, and the
// one CLAUDE.md calls out by name: c1 stalls, its lease expires, c2 picks the
// message up, then c1's late ack arrives. Accepting it would mark done the
// work c2 is still doing.
func TestAckAfterLeaseStolenFails(t *testing.T) {
	lease := 30 * time.Second
	q, clk, _ := newTestQueue(t, lease, 5)
	id := q.Publish([]byte("slow job"))

	first := mustReceive(t, q, "c1")
	if first.Attempt != 1 {
		t.Fatalf("first delivery Attempt = %d, want 1", first.Attempt)
	}

	clk.Advance(lease + time.Second)
	q.ExpireLeases()

	second := mustReceive(t, q, "c2")
	if second.ID != id {
		t.Fatalf("redelivered message %s, want %s", second.ID, id)
	}
	if second.Attempt != 2 {
		t.Errorf("second delivery Attempt = %d, want 2", second.Attempt)
	}

	if err := q.Ack(id, "c1"); !errors.Is(err, ErrWrongConsumer) {
		t.Errorf("stale Ack by c1 error = %v, want one matching ErrWrongConsumer", err)
	}
	// c2 still holds it, and must still be able to finish.
	assertState(t, q, id, StateLeased)
	if err := q.Ack(id, "c2"); err != nil {
		t.Errorf("Ack by the real lease holder c2: %v", err)
	}
	assertStats(t, q, Stats{Acked: 1})
}

// ---------------------------------------------------------------------------
// Nack
// ---------------------------------------------------------------------------

func TestNackRequeuesToBackOfQueue(t *testing.T) {
	q, _, _ := newTestQueue(t, 0, 5)
	first := q.Publish([]byte("a"))
	second := q.Publish([]byte("b"))
	third := q.Publish([]byte("c"))

	// Take the oldest and hand it back.
	d := mustReceive(t, q, "c1")
	if d.ID != first {
		t.Fatalf("received %s, want the oldest %s", d.ID, first)
	}

	if err := q.Nack(first, "c1"); err != nil {
		t.Fatalf("Nack: %v", err)
	}

	assertState(t, q, first, StateReady)
	assertStats(t, q, Stats{Ready: 3})

	// The decision this session locked in: a requeued message goes to the
	// BACK, so one message that always fails cannot block the ones behind it.
	assertReadyOrder(t, q, second, third, first)

	if got := mustReceive(t, q, "c2").ID; got != second {
		t.Errorf("next delivery = %s, want %s (the nacked message must not jump the queue)", got, second)
	}
}

func TestNackEmitsNackedEvent(t *testing.T) {
	q, clk, sink := newTestQueue(t, 0, 5)
	id := q.Publish([]byte("job"))
	mustReceive(t, q, "c1")
	sink.drain()

	clk.Advance(time.Second)
	nackedAt := clk.Now()

	if err := q.Nack(id, "c1"); err != nil {
		t.Fatalf("Nack: %v", err)
	}

	assertEvents(t, sink.drain(), []Event{
		{Type: EventNacked, MessageID: id, ConsumerID: "c1", Attempt: 1, Cause: CauseNack, At: nackedAt},
	})
}

func TestNackOnLastAttemptDeadLetters(t *testing.T) {
	const maxAttempts = 3
	q, _, sink := newTestQueue(t, 0, maxAttempts)
	id := q.Publish([]byte("poison"))

	// Attempts 1 and 2 go back to Ready.
	for attempt := 1; attempt < maxAttempts; attempt++ {
		d := mustReceive(t, q, "c1")
		if d.Attempt != attempt {
			t.Fatalf("delivery %d reported Attempt = %d", attempt, d.Attempt)
		}
		if err := q.Nack(id, "c1"); err != nil {
			t.Fatalf("Nack on attempt %d: %v", attempt, err)
		}
		assertState(t, q, id, StateReady)
	}

	// The final attempt: this nack must kill it, not requeue it.
	d := mustReceive(t, q, "c1")
	if d.Attempt != maxAttempts {
		t.Fatalf("final delivery Attempt = %d, want %d", d.Attempt, maxAttempts)
	}
	sink.drain()

	if err := q.Nack(id, "c1"); err != nil {
		t.Fatalf("final Nack: %v", err)
	}

	assertState(t, q, id, StateDead)
	assertStats(t, q, Stats{Dead: 1})
	assertReadyOrder(t, q)
	if _, ok := q.Receive("c1"); ok {
		t.Error("a dead message was delivered again")
	}

	// One transition, one event: EventDeadLettered alone, never EventNacked
	// followed by EventDeadLettered.
	assertEvents(t, sink.drain(), []Event{
		{Type: EventDeadLettered, MessageID: id, ConsumerID: "c1", Attempt: maxAttempts, Cause: CauseNack, At: testEpoch},
	})
}

func TestNackRejectsInvalidTransitions(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(t *testing.T, q *Queue) (MessageID, string)
		wantErr error
	}{
		{
			name: "unknown message",
			setup: func(t *testing.T, q *Queue) (MessageID, string) {
				return MessageID(999), "c1"
			},
			wantErr: ErrNotFound,
		},
		{
			name: "message is still ready",
			setup: func(t *testing.T, q *Queue) (MessageID, string) {
				return q.Publish([]byte("job")), "c1"
			},
			wantErr: ErrNotLeased,
		},
		{
			name: "message already acked",
			setup: func(t *testing.T, q *Queue) (MessageID, string) {
				id := q.Publish([]byte("job"))
				mustReceive(t, q, "c1")
				if err := q.Ack(id, "c1"); err != nil {
					t.Fatalf("setup Ack: %v", err)
				}
				return id, "c1"
			},
			wantErr: ErrNotLeased,
		},
		{
			name: "leased to a different consumer",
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
			q, _, sink := newTestQueue(t, 0, 5)
			id, consumerID := tc.setup(t, q)
			before := q.Stats()
			sink.drain()

			err := q.Nack(id, consumerID)

			if !errors.Is(err, tc.wantErr) {
				t.Errorf("Nack(%s, %q) error = %v, want one matching %v", id, consumerID, err, tc.wantErr)
			}
			if after := q.Stats(); after != before {
				t.Errorf("a failed Nack changed the queue: %+v -> %+v", before, after)
			}
			assertEvents(t, sink.drain(), nil)
		})
	}
}

// ---------------------------------------------------------------------------
// ExpireLeases
// ---------------------------------------------------------------------------

func TestExpireLeases(t *testing.T) {
	const lease = 30 * time.Second

	tests := []struct {
		name      string
		advance   time.Duration
		wantMoved int
		wantState State
		wantStats Stats
	}{
		{
			name:      "well before the deadline",
			advance:   lease / 2,
			wantMoved: 0,
			wantState: StateLeased,
			wantStats: Stats{Leased: 1},
		},
		{
			name: "exactly at the deadline is not yet expired",
			// The deadline is an instant the lease is still valid at; expiry
			// requires now to be strictly after it.
			advance:   lease,
			wantMoved: 0,
			wantState: StateLeased,
			wantStats: Stats{Leased: 1},
		},
		{
			name:      "one nanosecond past the deadline",
			advance:   lease + time.Nanosecond,
			wantMoved: 1,
			wantState: StateReady,
			wantStats: Stats{Ready: 1},
		},
		{
			name:      "long past the deadline",
			advance:   10 * lease,
			wantMoved: 1,
			wantState: StateReady,
			wantStats: Stats{Ready: 1},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			q, clk, _ := newTestQueue(t, lease, 5)
			id := q.Publish([]byte("job"))
			mustReceive(t, q, "c1")

			clk.Advance(tc.advance)
			got := q.ExpireLeases()

			if got != tc.wantMoved {
				t.Errorf("ExpireLeases() = %d, want %d", got, tc.wantMoved)
			}
			assertState(t, q, id, tc.wantState)
			assertStats(t, q, tc.wantStats)
		})
	}
}

func TestExpireLeasesReturnsMessageToReadyWithEvent(t *testing.T) {
	const lease = 30 * time.Second
	q, clk, sink := newTestQueue(t, lease, 5)
	id := q.Publish([]byte("job"))
	mustReceive(t, q, "c1")
	sink.drain()

	clk.Advance(lease + time.Second)
	expiredAt := clk.Now()

	if moved := q.ExpireLeases(); moved != 1 {
		t.Fatalf("ExpireLeases() = %d, want 1", moved)
	}

	assertReadyOrder(t, q, id)
	// The consumer that HELD the lease is named, which is what the
	// plain-English "why" text in INTERFACE D-007 needs.
	assertEvents(t, sink.drain(), []Event{
		{Type: EventLeaseExpired, MessageID: id, ConsumerID: "c1", Attempt: 1, Cause: CauseLeaseExpired, At: expiredAt},
	})

	// A requeued message must not keep a stale consumer ID.
	if got := q.messages[id].consumerID; got != "" {
		t.Errorf("requeued message still holds consumerID %q, want it cleared", got)
	}
}

func TestExpireLeasesDeadLettersWhenOutOfAttempts(t *testing.T) {
	const lease = 30 * time.Second
	q, clk, sink := newTestQueue(t, lease, 2)
	id := q.Publish([]byte("abandoned"))

	// Attempt 1: consumer goes silent, lease expires, back to Ready.
	mustReceive(t, q, "c1")
	clk.Advance(lease + time.Second)
	if moved := q.ExpireLeases(); moved != 1 {
		t.Fatalf("first ExpireLeases() = %d, want 1", moved)
	}
	assertState(t, q, id, StateReady)

	// Attempt 2 is the last one. This expiry must kill it.
	d := mustReceive(t, q, "c2")
	if d.Attempt != 2 {
		t.Fatalf("second delivery Attempt = %d, want 2", d.Attempt)
	}
	sink.drain()
	clk.Advance(lease + time.Second)
	diedAt := clk.Now()

	if moved := q.ExpireLeases(); moved != 1 {
		t.Fatalf("second ExpireLeases() = %d, want 1", moved)
	}

	assertState(t, q, id, StateDead)
	assertStats(t, q, Stats{Dead: 1})
	assertReadyOrder(t, q)
	assertEvents(t, sink.drain(), []Event{
		{Type: EventDeadLettered, MessageID: id, ConsumerID: "c2", Attempt: 2, Cause: CauseLeaseExpired, At: diedAt},
	})
}

func TestExpireLeasesHandlesSeveralMessagesAtOnce(t *testing.T) {
	const lease = 30 * time.Second
	q, clk, _ := newTestQueue(t, lease, 5)
	first := q.Publish([]byte("a"))
	second := q.Publish([]byte("b"))
	third := q.Publish([]byte("c"))

	// c1 takes two, then time passes, then c2 takes the third. Only the first
	// two leases are old enough to expire.
	mustReceive(t, q, "c1")
	mustReceive(t, q, "c1")
	clk.Advance(lease - time.Second)
	mustReceive(t, q, "c2")
	clk.Advance(2 * time.Second)

	if moved := q.ExpireLeases(); moved != 2 {
		t.Fatalf("ExpireLeases() = %d, want 2", moved)
	}

	assertState(t, q, first, StateReady)
	assertState(t, q, second, StateReady)
	assertState(t, q, third, StateLeased)
	assertStats(t, q, Stats{Ready: 2, Leased: 1})
	assertReadyOrder(t, q, first, second)
}

func TestExpireLeasesOnQuietQueueDoesNothing(t *testing.T) {
	q, clk, sink := newTestQueue(t, 0, 5)
	q.Publish([]byte("never received"))
	sink.drain()

	clk.Advance(time.Hour)

	if moved := q.ExpireLeases(); moved != 0 {
		t.Errorf("ExpireLeases() = %d, want 0: a Ready message has no lease to expire", moved)
	}
	assertStats(t, q, Stats{Ready: 1})
	assertEvents(t, sink.drain(), nil)
}

// ---------------------------------------------------------------------------
// Events, end to end
// ---------------------------------------------------------------------------

// TestEventSequence walks one message through a realistic life and asserts the
// whole event stream at once: fields, order and timestamps. Per LEARNINGS
// 2026-10-26 this stream is what the live UI, the per-message timeline and the
// metrics are all built from, so its exact shape is part of the contract.
func TestEventSequence(t *testing.T) {
	const lease = 30 * time.Second
	q, clk, sink := newTestQueue(t, lease, 2)

	publishedAt := clk.Now()
	id := q.Publish([]byte("job"))

	clk.Advance(time.Second)
	firstReceiveAt := clk.Now()
	mustReceive(t, q, "c1")

	// c1 gives up straight away.
	clk.Advance(time.Second)
	nackedAt := clk.Now()
	if err := q.Nack(id, "c1"); err != nil {
		t.Fatalf("Nack: %v", err)
	}

	// c2 takes it, then goes silent until the lease expires. That is the last
	// attempt, so the expiry dead-letters it.
	clk.Advance(time.Second)
	secondReceiveAt := clk.Now()
	mustReceive(t, q, "c2")

	clk.Advance(lease + time.Second)
	diedAt := clk.Now()
	if moved := q.ExpireLeases(); moved != 1 {
		t.Fatalf("ExpireLeases() = %d, want 1", moved)
	}

	assertEvents(t, sink.drain(), []Event{
		{Type: EventPublished, MessageID: id, ConsumerID: "", Attempt: 0, Body: "job", At: publishedAt},
		{Type: EventReceived, MessageID: id, ConsumerID: "c1", Attempt: 1, LeaseDeadline: firstReceiveAt.Add(lease), At: firstReceiveAt},
		{Type: EventNacked, MessageID: id, ConsumerID: "c1", Attempt: 1, Cause: CauseNack, At: nackedAt},
		{Type: EventReceived, MessageID: id, ConsumerID: "c2", Attempt: 2, LeaseDeadline: secondReceiveAt.Add(lease), At: secondReceiveAt},
		{Type: EventDeadLettered, MessageID: id, ConsumerID: "c2", Attempt: 2, Cause: CauseLeaseExpired, At: diedAt},
	})
	assertStats(t, q, Stats{Dead: 1})
}

// ---------------------------------------------------------------------------
// Stats
// ---------------------------------------------------------------------------

func TestStatsAfterMixedSequence(t *testing.T) {
	const lease = 30 * time.Second
	q, clk, _ := newTestQueue(t, lease, 1) // one attempt: any failure kills

	ackMe := q.Publish([]byte("will be acked"))
	killMe := q.Publish([]byte("will be nacked to death"))
	leaseMe := q.Publish([]byte("will be left in flight"))
	q.Publish([]byte("will be left ready"))
	abandonMe := q.Publish([]byte("will be abandoned"))

	assertStats(t, q, Stats{Ready: 5})

	// Ack the first.
	mustReceive(t, q, "c1")
	if err := q.Ack(ackMe, "c1"); err != nil {
		t.Fatalf("Ack: %v", err)
	}

	// Nack the second to death (maxAttempts is 1).
	mustReceive(t, q, "c1")
	if err := q.Nack(killMe, "c1"); err != nil {
		t.Fatalf("Nack: %v", err)
	}

	// Leave the third leased and alive.
	if got := mustReceive(t, q, "c2").ID; got != leaseMe {
		t.Fatalf("expected to lease %s, got %s", leaseMe, got)
	}

	// Abandon the fifth: receive it, then let the lease expire. One attempt
	// only, so it dies rather than returning to Ready. Note the fourth is
	// still Ready and gets delivered first, so receive twice.
	mustReceive(t, q, "c3") // the fourth message
	if got := mustReceive(t, q, "c3").ID; got != abandonMe {
		t.Fatalf("expected to lease %s, got %s", abandonMe, got)
	}
	// Three leases are outstanding at this point — leaseMe, the fourth
	// message and abandonMe — and all three were taken at the test epoch, so
	// all three are past the deadline.
	clk.Advance(lease + time.Second)
	if moved := q.ExpireLeases(); moved != 3 {
		t.Errorf("ExpireLeases() = %d, want 3", moved)
	}

	// After that sweep, with maxAttempts 1, every expired lease is dead.
	got := q.Stats()
	want := Stats{Ready: 0, Leased: 0, Acked: 1, Dead: 4}
	if got != want {
		t.Errorf("Stats() = %+v, want %+v", got, want)
	}

	// Totals must always account for every published message.
	if total := got.Ready + got.Leased + got.Acked + got.Dead; total != 5 {
		t.Errorf("state counts total %d, want 5 published messages", total)
	}
}

// ---------------------------------------------------------------------------
// String methods
// ---------------------------------------------------------------------------

func TestStateString(t *testing.T) {
	tests := []struct {
		state State
		want  string
	}{
		{StateReady, "ready"},
		{StateLeased, "leased"},
		{StateAcked, "acked"},
		{StateDead, "dead"},
		{State(0), "invalid"},   // the zero value is deliberately not a state
		{State(200), "invalid"}, // nothing stops a bad cast, so it must print safely
	}

	for _, tc := range tests {
		if got := tc.state.String(); got != tc.want {
			t.Errorf("State(%d).String() = %q, want %q", uint8(tc.state), got, tc.want)
		}
	}
}

func TestEventTypeString(t *testing.T) {
	tests := []struct {
		eventType EventType
		want      string
	}{
		{EventPublished, "published"},
		{EventReceived, "received"},
		{EventAcked, "acked"},
		{EventNacked, "nacked"},
		{EventLeaseExpired, "lease_expired"},
		{EventDeadLettered, "dead_lettered"},
		{EventType(0), "invalid"},
		{EventType(200), "invalid"},
	}

	for _, tc := range tests {
		if got := tc.eventType.String(); got != tc.want {
			t.Errorf("EventType(%d).String() = %q, want %q", uint8(tc.eventType), got, tc.want)
		}
	}
}

func TestMessageIDString(t *testing.T) {
	if got := MessageID(7).String(); got != "7" {
		t.Errorf("MessageID(7).String() = %q, want %q", got, "7")
	}
	if got := MessageID(0).String(); got != "0" {
		t.Errorf("MessageID(0).String() = %q, want %q", got, "0")
	}
}

func TestCauseString(t *testing.T) {
	tests := []struct {
		cause Cause
		want  string
	}{
		{CauseNack, "nack"},
		{CauseLeaseExpired, "lease_expired"},
		{CauseManual, "manual"},
		{Cause(0), "none"},
		{Cause(200), "none"},
	}

	for _, tc := range tests {
		if got := tc.cause.String(); got != tc.want {
			t.Errorf("Cause(%d).String() = %q, want %q", uint8(tc.cause), got, tc.want)
		}
	}
}

// TestCauseOnlySetOnFailureEvents guards the contract table: published,
// received and acked describe no failure, so they must carry no Cause.
func TestCauseOnlySetOnFailureEvents(t *testing.T) {
	q, _, sink := newTestQueue(t, 0, 5)
	id := q.Publish([]byte("job"))
	mustReceive(t, q, "c1")
	if err := q.Ack(id, "c1"); err != nil {
		t.Fatalf("Ack: %v", err)
	}

	for i, e := range sink.drain() {
		if e.Cause != Cause(0) {
			t.Errorf("event %d (%s) carries Cause %s, want none", i, e.Type, e.Cause)
		}
	}
}
