package broker

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"sync"
	"testing"
	"time"

	"github.com/mxnuchim/relaymq/internal/queue"
)

func newTestBroker(t *testing.T, opts Options) *Broker {
	t.Helper()

	// A short sweep keeps the expiry tests quick; tests that need exact
	// control call ExpireLeases directly instead.
	if opts.SweepInterval == 0 {
		opts.SweepInterval = 20 * time.Millisecond
	}

	b := New(context.Background(), opts)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := b.Shutdown(ctx); err != nil {
			t.Errorf("shutdown: %v", err)
		}
	})
	return b
}

// collectingSink is safe for concurrent use because one sink is shared by
// every queue, and each queue emits from its own goroutine.
type collectingSink struct {
	mu     sync.Mutex
	events []queue.Event
}

func (s *collectingSink) Emit(e queue.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, e)
}

func (s *collectingSink) snapshot() []queue.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]queue.Event(nil), s.events...)
}

func (s *collectingSink) countByType() map[queue.EventType]int {
	counts := make(map[queue.EventType]int)
	for _, e := range s.snapshot() {
		counts[e.Type]++
	}
	return counts
}

// ---------------------------------------------------------------------------
// Basics
// ---------------------------------------------------------------------------

func TestPublishAutoCreatesQueue(t *testing.T) {
	b := newTestBroker(t, Options{})
	ctx := context.Background()

	id, err := b.Publish(ctx, "emails", []byte("job"))
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if id != 1 {
		t.Errorf("first id = %d, want 1", id)
	}

	stats, err := b.Stats(ctx, "emails")
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats.Ready != 1 {
		t.Errorf("Ready = %d, want 1", stats.Ready)
	}
}

func TestOperationsOnUnknownQueue(t *testing.T) {
	b := newTestBroker(t, Options{})
	ctx := context.Background()

	if _, _, err := b.Receive(ctx, "nope", "c1"); !errors.Is(err, ErrQueueNotFound) {
		t.Errorf("Receive error = %v, want ErrQueueNotFound", err)
	}
	if _, err := b.Stats(ctx, "nope"); !errors.Is(err, ErrQueueNotFound) {
		t.Errorf("Stats error = %v, want ErrQueueNotFound", err)
	}
	if err := b.Ack(ctx, "nope", 1, "c1"); !errors.Is(err, ErrQueueNotFound) {
		t.Errorf("Ack error = %v, want ErrQueueNotFound", err)
	}
	if _, _, err := b.CreateQueue("", QueueConfig{}); !errors.Is(err, ErrInvalidName) {
		t.Errorf("CreateQueue(\"\") error = %v, want ErrInvalidName", err)
	}
}

func TestCreateQueueReconfiguresExistingQueue(t *testing.T) {
	b := newTestBroker(t, Options{})

	cfg, created, err := b.CreateQueue("jobs", QueueConfig{LeaseTimeout: 5 * time.Second, MaxAttempts: 2})
	if err != nil {
		t.Fatalf("CreateQueue: %v", err)
	}
	if !created {
		t.Error("created = false on a new queue")
	}
	if cfg.LeaseTimeout != 5*time.Second || cfg.MaxAttempts != 2 {
		t.Errorf("config = %+v, want 5s / 2", cfg)
	}

	// A second call reconfigures rather than creating.
	cfg2, created2, err := b.CreateQueue("jobs", QueueConfig{LeaseTimeout: time.Minute, MaxAttempts: 9})
	if err != nil {
		t.Fatalf("CreateQueue again: %v", err)
	}
	if created2 {
		t.Error("created = true on an existing queue")
	}
	if cfg2.LeaseTimeout != time.Minute || cfg2.MaxAttempts != 9 {
		t.Errorf("config = %+v, want it reconfigured to 1m / 9", cfg2)
	}

	// The broker must report the new config, not a stale copy.
	reported, err := b.QueueConfigOf("jobs")
	if err != nil {
		t.Fatalf("QueueConfigOf: %v", err)
	}
	if reported != cfg2 {
		t.Errorf("QueueConfigOf = %+v, want %+v", reported, cfg2)
	}
}

// Reconfiguration is forward-only: a consumer has already been told when its
// lease ends, and moving that deadline underneath it would make the promise a
// lie. Only deliveries made after the change see the new timeout.
func TestReconfigureDoesNotMoveAnExistingLease(t *testing.T) {
	b := newTestBroker(t, Options{})
	ctx := context.Background()

	if _, _, err := b.CreateQueue("jobs", QueueConfig{LeaseTimeout: time.Hour}); err != nil {
		t.Fatalf("CreateQueue: %v", err)
	}
	if _, err := b.Publish(ctx, "jobs", []byte("first")); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	before, ok, err := b.Receive(ctx, "jobs", "c1")
	if err != nil || !ok {
		t.Fatalf("Receive: ok=%v err=%v", ok, err)
	}

	if _, _, err := b.CreateQueue("jobs", QueueConfig{LeaseTimeout: time.Millisecond}); err != nil {
		t.Fatalf("reconfigure: %v", err)
	}

	// The in-flight lease keeps the deadline it was given...
	if _, err := b.Extend(ctx, "jobs", before.ID, "c1"); err != nil {
		t.Fatalf("the existing lease was disturbed by the reconfigure: %v", err)
	}
	if err := b.Ack(ctx, "jobs", before.ID, "c1"); err != nil {
		t.Fatalf("Ack on the pre-existing lease: %v", err)
	}

	// ...while the next delivery gets the new timeout.
	if _, err := b.Publish(ctx, "jobs", []byte("second")); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	after, ok, err := b.Receive(ctx, "jobs", "c2")
	if err != nil || !ok {
		t.Fatalf("Receive: ok=%v err=%v", ok, err)
	}
	// The hour-long lease was replaced by a millisecond one, so the second
	// delivery's deadline must land far earlier than the first's.
	if delta := after.LeaseDeadline.Sub(before.LeaseDeadline); delta > -time.Minute {
		t.Errorf("new delivery deadline - old deadline = %s, want it far earlier; the new lease timeout was not applied", delta)
	}
}

func TestDefaultsApplyToAutoCreatedQueues(t *testing.T) {
	b := newTestBroker(t, Options{
		Defaults: QueueConfig{LeaseTimeout: 3 * time.Second, MaxAttempts: 7},
	})

	if _, err := b.Publish(context.Background(), "auto", []byte("x")); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	cfg, err := b.QueueConfigOf("auto")
	if err != nil {
		t.Fatalf("QueueConfigOf: %v", err)
	}
	if cfg.LeaseTimeout != 3*time.Second || cfg.MaxAttempts != 7 {
		t.Errorf("config = %+v, want 3s / 7", cfg)
	}
}

func TestQueuesListingIsSortedAndComplete(t *testing.T) {
	b := newTestBroker(t, Options{})
	ctx := context.Background()

	for _, name := range []string{"zeta", "alpha", "mid"} {
		if _, err := b.Publish(ctx, name, []byte("x")); err != nil {
			t.Fatalf("Publish %s: %v", name, err)
		}
	}

	snaps, err := b.Queues(ctx)
	if err != nil {
		t.Fatalf("Queues: %v", err)
	}
	if len(snaps) != 3 {
		t.Fatalf("got %d queues, want 3", len(snaps))
	}
	want := []string{"alpha", "mid", "zeta"}
	for i, w := range want {
		if snaps[i].Name != w {
			t.Errorf("queue %d = %q, want %q (listing must be sorted)", i, snaps[i].Name, w)
		}
		if snaps[i].Stats.Ready != 1 {
			t.Errorf("queue %q Ready = %d, want 1", snaps[i].Name, snaps[i].Stats.Ready)
		}
	}
}

func TestAckNackErrorsPropagate(t *testing.T) {
	b := newTestBroker(t, Options{})
	ctx := context.Background()

	id, err := b.Publish(ctx, "jobs", []byte("job"))
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}

	// Not leased yet.
	if err := b.Ack(ctx, "jobs", id, "c1"); !errors.Is(err, queue.ErrNotLeased) {
		t.Errorf("Ack before receive = %v, want ErrNotLeased", err)
	}

	if _, ok, err := b.Receive(ctx, "jobs", "c1"); err != nil || !ok {
		t.Fatalf("Receive: ok=%v err=%v", ok, err)
	}
	if err := b.Ack(ctx, "jobs", id, "c2"); !errors.Is(err, queue.ErrWrongConsumer) {
		t.Errorf("Ack by wrong consumer = %v, want ErrWrongConsumer", err)
	}
	if err := b.Ack(ctx, "jobs", 999, "c1"); !errors.Is(err, queue.ErrNotFound) {
		t.Errorf("Ack unknown id = %v, want ErrNotFound", err)
	}
	if err := b.Ack(ctx, "jobs", id, "c1"); err != nil {
		t.Errorf("Ack by holder: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Long-poll
// ---------------------------------------------------------------------------

func TestReceiveWaitWakesOnPublish(t *testing.T) {
	b := newTestBroker(t, Options{})
	ctx := context.Background()

	if _, _, err := b.CreateQueue("jobs", QueueConfig{}); err != nil {
		t.Fatalf("CreateQueue: %v", err)
	}

	type result struct {
		d   queue.Delivery
		ok  bool
		err error
	}
	got := make(chan result, 1)

	start := time.Now()
	go func() {
		d, ok, err := b.ReceiveWait(ctx, "jobs", "c1", 5*time.Second)
		got <- result{d, ok, err}
	}()

	// Give the consumer time to park, then publish.
	time.Sleep(50 * time.Millisecond)
	if _, err := b.Publish(ctx, "jobs", []byte("late job")); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	select {
	case r := <-got:
		if r.err != nil {
			t.Fatalf("ReceiveWait: %v", r.err)
		}
		if !r.ok {
			t.Fatal("ReceiveWait returned ok=false, want the published message")
		}
		if string(r.d.Body) != "late job" {
			t.Errorf("body = %q, want %q", r.d.Body, "late job")
		}
		// It must wake on the signal, not sit out the full timeout.
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Errorf("took %v, want a prompt wakeup", elapsed)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("ReceiveWait did not wake on publish")
	}
}

func TestReceiveWaitTimesOut(t *testing.T) {
	b := newTestBroker(t, Options{})
	if _, _, err := b.CreateQueue("quiet", QueueConfig{}); err != nil {
		t.Fatalf("CreateQueue: %v", err)
	}

	start := time.Now()
	d, ok, err := b.ReceiveWait(context.Background(), "quiet", "c1", 150*time.Millisecond)
	elapsed := time.Since(start)

	if err != nil {
		t.Fatalf("ReceiveWait: %v", err)
	}
	if ok {
		t.Errorf("ok = true with %+v, want false on timeout", d)
	}
	if elapsed < 150*time.Millisecond {
		t.Errorf("returned after %v, want at least the 150ms wait", elapsed)
	}
	if elapsed > 2*time.Second {
		t.Errorf("returned after %v, far past the wait", elapsed)
	}
}

func TestReceiveWaitRespectsCallerCancellation(t *testing.T) {
	b := newTestBroker(t, Options{})
	if _, _, err := b.CreateQueue("quiet", QueueConfig{}); err != nil {
		t.Fatalf("CreateQueue: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()

	_, _, err := b.ReceiveWait(ctx, "quiet", "c1", 10*time.Second)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
}

// TestReceiveWaitOnlyOneConsumerGetsEachMessage parks several consumers on an
// empty queue and publishes one message. The readiness signal wakes all of
// them, so exactly one must win the race and the rest must time out.
func TestReceiveWaitOnlyOneConsumerGetsEachMessage(t *testing.T) {
	b := newTestBroker(t, Options{})
	ctx := context.Background()
	if _, _, err := b.CreateQueue("jobs", QueueConfig{}); err != nil {
		t.Fatalf("CreateQueue: %v", err)
	}

	const consumers = 8
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		gotIDs  []queue.MessageID
		timeout int
	)

	for i := 0; i < consumers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			d, ok, err := b.ReceiveWait(ctx, "jobs", fmt.Sprintf("c%d", n), 600*time.Millisecond)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err != nil:
				t.Errorf("consumer %d: %v", n, err)
			case ok:
				gotIDs = append(gotIDs, d.ID)
			default:
				timeout++
			}
		}(i)
	}

	time.Sleep(80 * time.Millisecond)
	if _, err := b.Publish(ctx, "jobs", []byte("only one")); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	wg.Wait()

	if len(gotIDs) != 1 {
		t.Errorf("%d consumers got the message, want exactly 1 (ids %v)", len(gotIDs), gotIDs)
	}
	if timeout != consumers-1 {
		t.Errorf("%d consumers timed out, want %d", timeout, consumers-1)
	}
}

// ---------------------------------------------------------------------------
// Lease expiry on the actor's own ticker
// ---------------------------------------------------------------------------

func TestTickerReclaimsExpiredLeases(t *testing.T) {
	b := newTestBroker(t, Options{SweepInterval: 10 * time.Millisecond})
	ctx := context.Background()

	if _, _, err := b.CreateQueue("jobs", QueueConfig{LeaseTimeout: 20 * time.Millisecond, MaxAttempts: 5}); err != nil {
		t.Fatalf("CreateQueue: %v", err)
	}
	if _, err := b.Publish(ctx, "jobs", []byte("abandoned")); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if _, ok, err := b.Receive(ctx, "jobs", "c1"); err != nil || !ok {
		t.Fatalf("Receive: ok=%v err=%v", ok, err)
	}

	// The consumer goes silent. The ticker must put the message back without
	// anyone asking.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		stats, err := b.Stats(ctx, "jobs")
		if err != nil {
			t.Fatalf("Stats: %v", err)
		}
		if stats.Ready == 1 && stats.Leased == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	stats, _ := b.Stats(ctx, "jobs")
	t.Fatalf("lease was never reclaimed by the ticker; stats = %+v", stats)
}

// ---------------------------------------------------------------------------
// Shutdown
// ---------------------------------------------------------------------------

func TestShutdownStopsEverythingAndRejectsNewWork(t *testing.T) {
	b := New(context.Background(), Options{SweepInterval: 10 * time.Millisecond})
	ctx := context.Background()

	for _, name := range []string{"a", "b", "c"} {
		if _, err := b.Publish(ctx, name, []byte("x")); err != nil {
			t.Fatalf("Publish %s: %v", name, err)
		}
	}

	shutdownCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := b.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	// Shutdown waits, so every actor goroutine is gone by now.
	b.mu.RLock()
	actors := make([]*actor, 0, len(b.queues))
	for _, a := range b.queues {
		actors = append(actors, a)
	}
	b.mu.RUnlock()
	for _, a := range actors {
		select {
		case <-a.closed:
		default:
			t.Errorf("queue %q goroutine still running after Shutdown", a.name)
		}
	}

	// Further work must fail fast rather than hang.
	done := make(chan error, 1)
	go func() {
		_, err := b.Publish(ctx, "a", []byte("too late"))
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ErrShutdown) {
			t.Errorf("Publish after shutdown = %v, want ErrShutdown", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Publish after shutdown hung instead of returning ErrShutdown")
	}

	// Shutdown is idempotent.
	if err := b.Shutdown(shutdownCtx); err != nil {
		t.Errorf("second Shutdown: %v", err)
	}
}

func TestShutdownUnblocksParkedConsumers(t *testing.T) {
	b := New(context.Background(), Options{SweepInterval: 10 * time.Millisecond})
	if _, _, err := b.CreateQueue("quiet", QueueConfig{}); err != nil {
		t.Fatalf("CreateQueue: %v", err)
	}

	errs := make(chan error, 1)
	go func() {
		_, _, err := b.ReceiveWait(context.Background(), "quiet", "c1", 30*time.Second)
		errs <- err
	}()

	time.Sleep(50 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := b.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	select {
	case err := <-errs:
		if !errors.Is(err, ErrShutdown) && !errors.Is(err, context.Canceled) {
			t.Errorf("parked consumer got %v, want ErrShutdown or context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("a parked consumer was not released by Shutdown")
	}
}

// ---------------------------------------------------------------------------
// Stress
// ---------------------------------------------------------------------------

// TestStressEveryMessageSettlesExactlyOnce is the real test of the design: N
// producers and M consumers hammering one queue, with consumers that nack and
// consumers that vanish without acking. Whatever happens, every message must
// end up either Acked or Dead, exactly once, with nothing lost and nothing
// acked twice.
func TestStressEveryMessageSettlesExactlyOnce(t *testing.T) {
	const (
		producers         = 8
		messagesEach      = 60
		consumers         = 12
		totalMessages     = producers * messagesEach
		maxAttempts       = 4
		leaseTimeout      = 40 * time.Millisecond
		sweepInterval     = 10 * time.Millisecond
		overallTestBudget = 30 * time.Second
	)

	sink := &collectingSink{}
	b := newTestBroker(t, Options{
		SweepInterval: sweepInterval,
		Events:        sink,
	})
	if _, _, err := b.CreateQueue("stress", QueueConfig{
		LeaseTimeout: leaseTimeout,
		MaxAttempts:  maxAttempts,

		// Backoff stays ON so the Delayed state is exercised under
		// contention, but shrunk to milliseconds: the default 1s base would
		// make this test spend most of its time asleep without testing
		// anything more.
		BackoffBase: 2 * time.Millisecond,
		BackoffMax:  10 * time.Millisecond,
	}); err != nil {
		t.Fatalf("CreateQueue: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), overallTestBudget)
	defer cancel()

	// Produce.
	var producerWG sync.WaitGroup
	for p := 0; p < producers; p++ {
		producerWG.Add(1)
		go func(p int) {
			defer producerWG.Done()
			for i := 0; i < messagesEach; i++ {
				if _, err := b.Publish(ctx, "stress", []byte(fmt.Sprintf("p%d-m%d", p, i))); err != nil {
					t.Errorf("producer %d publish %d: %v", p, i, err)
					return
				}
			}
		}(p)
	}

	// Consume. Each consumer either acks, nacks, or abandons the message
	// (returns without acking, as a crashed worker would), so redelivery and
	// dead-lettering are both exercised under contention.
	stop := make(chan struct{})
	var (
		consumerWG sync.WaitGroup
		ackMu      sync.Mutex
		ackedBy    = make(map[queue.MessageID]string)
		doubleAck  []queue.MessageID
	)

	for c := 0; c < consumers; c++ {
		consumerWG.Add(1)
		go func(c int) {
			defer consumerWG.Done()

			consumerID := fmt.Sprintf("c%d", c)
			// Each consumer gets its own RNG: math/rand's global source is
			// safe for concurrent use but makes a test unreproducible, and
			// sharing one *rand.Rand is not safe at all.
			rng := rand.New(rand.NewSource(int64(c) + 1))

			for {
				select {
				case <-stop:
					return
				default:
				}

				d, ok, err := b.ReceiveWait(ctx, "stress", consumerID, 50*time.Millisecond)
				if err != nil {
					if errors.Is(err, ErrShutdown) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
						return
					}
					t.Errorf("consumer %s receive: %v", consumerID, err)
					return
				}
				if !ok {
					continue
				}

				switch n := rng.Intn(10); {
				case n < 6:
					// Ack. Record who acked it so a double ack is visible.
					if err := b.Ack(ctx, "stress", d.ID, consumerID); err != nil {
						if errors.Is(err, ErrShutdown) || errors.Is(err, context.Canceled) {
							return
						}
						// A wrong-consumer error here is legitimate: the lease
						// may have expired while this consumer was deciding.
						if !errors.Is(err, queue.ErrWrongConsumer) && !errors.Is(err, queue.ErrNotLeased) {
							t.Errorf("consumer %s ack %d: %v", consumerID, d.ID, err)
						}
						continue
					}
					ackMu.Lock()
					if prev, seen := ackedBy[d.ID]; seen {
						doubleAck = append(doubleAck, d.ID)
						t.Errorf("message %d acked twice: by %s then %s", d.ID, prev, consumerID)
					} else {
						ackedBy[d.ID] = consumerID
					}
					ackMu.Unlock()

				case n < 9:
					// Nack: hand it back for redelivery.
					if err := b.Nack(ctx, "stress", d.ID, consumerID); err != nil {
						if errors.Is(err, ErrShutdown) || errors.Is(err, context.Canceled) {
							return
						}
						if !errors.Is(err, queue.ErrWrongConsumer) && !errors.Is(err, queue.ErrNotLeased) {
							t.Errorf("consumer %s nack %d: %v", consumerID, d.ID, err)
						}
					}

				default:
					// Abandon it: no ack, no nack. The lease must expire and
					// the message must come back on its own.
				}
			}
		}(c)
	}

	producerWG.Wait()

	// Drain: wait until nothing is Ready or Leased any more, i.e. every
	// message has settled as Acked or Dead.
	deadline := time.Now().Add(overallTestBudget - 5*time.Second)
	var final queue.Stats
	for time.Now().Before(deadline) {
		stats, err := b.Stats(ctx, "stress")
		if err != nil {
			t.Fatalf("Stats: %v", err)
		}
		final = stats
		if stats.Ready == 0 && stats.Leased == 0 && stats.Delayed == 0 && stats.Acked+stats.Dead == totalMessages {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	close(stop)
	consumerWG.Wait()

	// Re-read after the consumers have stopped, so the numbers are stable.
	stats, err := b.Stats(ctx, "stress")
	if err != nil {
		t.Fatalf("final Stats: %v", err)
	}
	final = stats

	if final.Ready != 0 || final.Leased != 0 || final.Delayed != 0 {
		t.Errorf("messages still outstanding: %+v (nothing should remain Ready, Leased or Delayed)", final)
	}
	if total := final.Acked + final.Dead; total != totalMessages {
		t.Errorf("accounted for %d messages (%d acked + %d dead), want %d: messages were lost or duplicated",
			total, final.Acked, final.Dead, totalMessages)
	}
	if len(doubleAck) > 0 {
		t.Errorf("%d messages were acked more than once: %v", len(doubleAck), doubleAck)
	}

	// The event stream must agree with the stats: one terminal event per
	// message, and every message published exactly once.
	counts := sink.countByType()
	if counts[queue.EventPublished] != totalMessages {
		t.Errorf("EventPublished count = %d, want %d", counts[queue.EventPublished], totalMessages)
	}
	if terminal := counts[queue.EventAcked] + counts[queue.EventDeadLettered]; terminal != totalMessages {
		t.Errorf("terminal events = %d acked + %d dead = %d, want %d",
			counts[queue.EventAcked], counts[queue.EventDeadLettered], terminal, totalMessages)
	}
	if counts[queue.EventAcked] != final.Acked {
		t.Errorf("EventAcked count %d disagrees with Stats.Acked %d", counts[queue.EventAcked], final.Acked)
	}
	if counts[queue.EventDeadLettered] != final.Dead {
		t.Errorf("EventDeadLettered count %d disagrees with Stats.Dead %d", counts[queue.EventDeadLettered], final.Dead)
	}

	// No message may be delivered more times than the attempt limit allows.
	attemptsByID := make(map[queue.MessageID]int)
	for _, e := range sink.snapshot() {
		if e.Type == queue.EventReceived {
			attemptsByID[e.MessageID]++
		}
	}
	for id, n := range attemptsByID {
		if n > maxAttempts {
			t.Errorf("message %d was delivered %d times, want at most %d", id, n, maxAttempts)
		}
	}

	t.Logf("settled %d messages: %d acked, %d dead", totalMessages, final.Acked, final.Dead)
}

// TestStressManyQueuesInParallel checks that queues are genuinely independent:
// each has its own goroutine, so load on one must not corrupt another.
func TestStressManyQueuesInParallel(t *testing.T) {
	const (
		queues       = 10
		messagesEach = 40
	)

	b := newTestBroker(t, Options{SweepInterval: 10 * time.Millisecond})
	ctx := context.Background()

	var wg sync.WaitGroup
	for i := 0; i < queues; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			name := fmt.Sprintf("q%d", i)
			consumerID := fmt.Sprintf("worker-%d", i)

			for j := 0; j < messagesEach; j++ {
				if _, err := b.Publish(ctx, name, []byte("x")); err != nil {
					t.Errorf("%s publish: %v", name, err)
					return
				}
			}
			for j := 0; j < messagesEach; j++ {
				d, ok, err := b.Receive(ctx, name, consumerID)
				if err != nil || !ok {
					t.Errorf("%s receive %d: ok=%v err=%v", name, j, ok, err)
					return
				}
				if err := b.Ack(ctx, name, d.ID, consumerID); err != nil {
					t.Errorf("%s ack %d: %v", name, d.ID, err)
					return
				}
			}
		}(i)
	}
	wg.Wait()

	snaps, err := b.Queues(ctx)
	if err != nil {
		t.Fatalf("Queues: %v", err)
	}
	if len(snaps) != queues {
		t.Fatalf("got %d queues, want %d", len(snaps), queues)
	}
	for _, s := range snaps {
		if s.Stats.Acked != messagesEach {
			t.Errorf("queue %q: %+v, want %d acked and nothing else", s.Name, s.Stats, messagesEach)
		}
		if s.Stats.Ready != 0 || s.Stats.Leased != 0 || s.Stats.Dead != 0 {
			t.Errorf("queue %q has leftovers: %+v", s.Name, s.Stats)
		}
	}
}

// ---------------------------------------------------------------------------
// M3 features through the broker
// ---------------------------------------------------------------------------

func TestBrokerPublishWithDelay(t *testing.T) {
	b := newTestBroker(t, Options{SweepInterval: 10 * time.Millisecond})
	ctx := context.Background()

	id, deduped, err := b.PublishWith(ctx, "later", []byte("x"), queue.PublishOptions{Delay: 60 * time.Millisecond})
	if err != nil {
		t.Fatalf("PublishWith: %v", err)
	}
	if deduped {
		t.Error("deduped = true on a first publish")
	}

	stats, err := b.Stats(ctx, "later")
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats.Delayed != 1 || stats.Ready != 0 {
		t.Errorf("stats = %+v, want 1 delayed", stats)
	}
	if _, ok, err := b.Receive(ctx, "later", "c1"); err != nil || ok {
		t.Errorf("a delayed message was delivered early: ok=%v err=%v", ok, err)
	}

	// The actor's own ticker must promote it without anyone asking.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		d, ok, err := b.Receive(ctx, "later", "c1")
		if err != nil {
			t.Fatalf("Receive: %v", err)
		}
		if ok {
			if d.ID != id {
				t.Errorf("received %d, want %d", d.ID, id)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the delayed message was never promoted by the ticker")
}

func TestBrokerDedupe(t *testing.T) {
	b := newTestBroker(t, Options{})
	ctx := context.Background()

	first, deduped, err := b.PublishWith(ctx, "orders", []byte("charge"), queue.PublishOptions{DedupeKey: "order-1"})
	if err != nil || deduped {
		t.Fatalf("first publish: deduped=%v err=%v", deduped, err)
	}

	second, deduped, err := b.PublishWith(ctx, "orders", []byte("charge again"), queue.PublishOptions{DedupeKey: "order-1"})
	if err != nil {
		t.Fatalf("second publish: %v", err)
	}
	if !deduped {
		t.Error("second publish with the same key was not deduped")
	}
	if second != first {
		t.Errorf("deduped id = %d, want the original %d", second, first)
	}

	stats, err := b.Stats(ctx, "orders")
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats.Ready != 1 {
		t.Errorf("stats = %+v, want exactly 1 message enqueued", stats)
	}
}

func TestBrokerExtend(t *testing.T) {
	b := newTestBroker(t, Options{SweepInterval: 10 * time.Millisecond})
	ctx := context.Background()

	if _, _, err := b.CreateQueue("jobs", QueueConfig{LeaseTimeout: time.Second, MaxAttempts: 5}); err != nil {
		t.Fatalf("CreateQueue: %v", err)
	}
	id, err := b.Publish(ctx, "jobs", []byte("long"))
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	d, ok, err := b.Receive(ctx, "jobs", "c1")
	if err != nil || !ok {
		t.Fatalf("Receive: ok=%v err=%v", ok, err)
	}

	deadline, err := b.Extend(ctx, "jobs", id, "c1")
	if err != nil {
		t.Fatalf("Extend: %v", err)
	}
	if !deadline.After(d.LeaseDeadline) {
		t.Errorf("new deadline %v is not after the old one %v", deadline, d.LeaseDeadline)
	}

	if _, err := b.Extend(ctx, "jobs", id, "someone-else"); !errors.Is(err, queue.ErrWrongConsumer) {
		t.Errorf("Extend by the wrong consumer = %v, want ErrWrongConsumer", err)
	}
	if _, err := b.Extend(ctx, "nope", id, "c1"); !errors.Is(err, ErrQueueNotFound) {
		t.Errorf("Extend on an unknown queue = %v, want ErrQueueNotFound", err)
	}
}

func TestBrokerDeadLetterListAndRequeue(t *testing.T) {
	b := newTestBroker(t, Options{SweepInterval: 10 * time.Millisecond})
	ctx := context.Background()

	if _, _, err := b.CreateQueue("poison", QueueConfig{
		LeaseTimeout: time.Minute,
		MaxAttempts:  1,
		BackoffBase:  -1,
	}); err != nil {
		t.Fatalf("CreateQueue: %v", err)
	}

	id, err := b.Publish(ctx, "poison", []byte("bad"))
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if _, ok, err := b.Receive(ctx, "poison", "c1"); err != nil || !ok {
		t.Fatalf("Receive: ok=%v err=%v", ok, err)
	}
	if err := b.Nack(ctx, "poison", id, "c1"); err != nil {
		t.Fatalf("Nack: %v", err)
	}

	page, err := b.DeadMessages(ctx, "poison", queue.DeadQuery{})
	if err != nil {
		t.Fatalf("DeadMessages: %v", err)
	}
	dead := page.Messages
	if len(dead) != 1 || dead[0].ID != id {
		t.Fatalf("dead = %+v, want just message %d", dead, id)
	}
	if dead[0].Cause != queue.CauseNack {
		t.Errorf("cause = %s, want nack", dead[0].Cause)
	}

	if err := b.RequeueDead(ctx, "poison", id); err != nil {
		t.Fatalf("RequeueDead: %v", err)
	}
	stats, err := b.Stats(ctx, "poison")
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats.Ready != 1 || stats.Dead != 0 {
		t.Errorf("stats = %+v, want the message back in ready", stats)
	}

	// Requeueing a live message is refused.
	if err := b.RequeueDead(ctx, "poison", id); !errors.Is(err, queue.ErrNotDead) {
		t.Errorf("RequeueDead on a ready message = %v, want ErrNotDead", err)
	}
}

func TestBrokerBackoffConfigDisabledSurvivesResolution(t *testing.T) {
	// A negative value means "disabled" and must not be treated as unset and
	// replaced by the default.
	b := newTestBroker(t, Options{})

	cfg, _, err := b.CreateQueue("nobackoff", QueueConfig{BackoffBase: -1, DedupeWindow: -1})
	if err != nil {
		t.Fatalf("CreateQueue: %v", err)
	}
	if cfg.BackoffBase >= 0 {
		t.Errorf("BackoffBase = %v, want the negative value preserved", cfg.BackoffBase)
	}
	if cfg.DedupeWindow >= 0 {
		t.Errorf("DedupeWindow = %v, want the negative value preserved", cfg.DedupeWindow)
	}

	// And a nack really does come straight back.
	ctx := context.Background()
	id, err := b.Publish(ctx, "nobackoff", []byte("x"))
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if _, ok, err := b.Receive(ctx, "nobackoff", "c1"); err != nil || !ok {
		t.Fatalf("Receive: ok=%v err=%v", ok, err)
	}
	if err := b.Nack(ctx, "nobackoff", id, "c1"); err != nil {
		t.Fatalf("Nack: %v", err)
	}
	if _, ok, err := b.Receive(ctx, "nobackoff", "c2"); err != nil || !ok {
		t.Errorf("with backoff disabled the message should be immediately available: ok=%v err=%v", ok, err)
	}
}

func TestBrokerSweepReportsAllWork(t *testing.T) {
	b := newTestBroker(t, Options{SweepInterval: time.Hour}) // never fires on its own
	ctx := context.Background()

	if _, _, err := b.CreateQueue("mixed", QueueConfig{LeaseTimeout: 10 * time.Millisecond, MaxAttempts: 5}); err != nil {
		t.Fatalf("CreateQueue: %v", err)
	}
	if _, _, err := b.PublishWith(ctx, "mixed", []byte("delayed"), queue.PublishOptions{Delay: 10 * time.Millisecond}); err != nil {
		t.Fatalf("PublishWith: %v", err)
	}
	if _, err := b.Publish(ctx, "mixed", []byte("abandoned")); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if _, ok, err := b.Receive(ctx, "mixed", "c1"); err != nil || !ok {
		t.Fatalf("Receive: ok=%v err=%v", ok, err)
	}

	time.Sleep(60 * time.Millisecond)

	res, err := b.Sweep(ctx, "mixed")
	if err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if res.Promoted != 1 {
		t.Errorf("Promoted = %d, want 1", res.Promoted)
	}
	if res.LeasesExpired != 1 {
		t.Errorf("LeasesExpired = %d, want 1", res.LeasesExpired)
	}
}

// ---------------------------------------------------------------------------
// Readiness signalling
// ---------------------------------------------------------------------------

// The readiness sink turns events into long-poll wakeups. A wakeup for a
// message that is not actually receivable costs a parked consumer a wasted
// re-check, so the sink signals only when the transition left the message
// Ready. AvailableAt is how it tells: it is set when and only when the message
// went off to wait on a timer.
func TestReadinessSinkSignalsOnlyForReceivableMessages(t *testing.T) {
	later := time.Now().Add(time.Minute)

	tests := []struct {
		name  string
		event queue.Event
		want  bool
	}{
		{"publish", queue.Event{Type: queue.EventPublished}, true},
		{"publish with a delay", queue.Event{Type: queue.EventPublished, AvailableAt: later}, false},
		{"nack straight back to ready", queue.Event{Type: queue.EventNacked}, true},
		{"nack into backoff", queue.Event{Type: queue.EventNacked, AvailableAt: later}, false},
		{"lease expiry back to ready", queue.Event{Type: queue.EventLeaseExpired}, true},
		{"lease expiry into backoff", queue.Event{Type: queue.EventLeaseExpired, AvailableAt: later}, false},
		{"a delay elapsing", queue.Event{Type: queue.EventPromoted}, true},
		{"an operator requeueing", queue.Event{Type: queue.EventRequeued}, true},
		{"receive", queue.Event{Type: queue.EventReceived}, false},
		{"ack", queue.Event{Type: queue.EventAcked}, false},
		{"dead letter", queue.Event{Type: queue.EventDeadLettered}, false},
		{"lease extension", queue.Event{Type: queue.EventLeaseExtended}, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			inner := &countingSink{}
			signalled := 0
			s := readinessSink{inner: inner, signal: func() { signalled++ }}

			s.Emit(tc.event)

			if got := signalled > 0; got != tc.want {
				t.Errorf("signalled = %v, want %v", got, tc.want)
			}
			// Whatever it decides about wakeups, every event must still reach
			// the real sink: that stream is the only record of what happened.
			if inner.n != 1 {
				t.Errorf("inner sink received %d events, want 1", inner.n)
			}
		})
	}
}

type countingSink struct{ n int }

func (c *countingSink) Emit(queue.Event) { c.n++ }
