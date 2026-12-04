package broker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/mxnuchim/relaymq/internal/queue"
	"github.com/mxnuchim/relaymq/internal/wal"
)

func subscribe(t *testing.T, b *Broker, queueName string) *Subscription {
	t.Helper()
	s, err := b.Subscribe(queueName)
	if err != nil {
		t.Fatalf("Subscribe(%q) = %v, want nil", queueName, err)
	}
	t.Cleanup(s.Close)
	return s
}

// buffered returns every event already waiting on a subscription, without
// waiting for more. Events are published before the operation that produced
// them returns, so after a call completes its events are already here.
func buffered(s *Subscription) []queue.Event {
	var out []queue.Event
	for {
		select {
		case e, ok := <-s.Events():
			if !ok {
				return out
			}
			out = append(out, e)
		default:
			return out
		}
	}
}

func TestEventsNameTheirQueueAndCountWithoutGaps(t *testing.T) {
	ctx := context.Background()
	b := newTestBroker(t, Options{SweepInterval: time.Hour})
	all := subscribe(t, b, "")

	for i := 0; i < 3; i++ {
		must(b.Publish(ctx, "alpha", []byte("a")))(t)
		must(b.Publish(ctx, "beta", []byte("b")))(t)
	}
	d, ok, err := b.Receive(ctx, "alpha", "c1")
	if err != nil || !ok {
		t.Fatalf("receive: %v %v", ok, err)
	}
	mustDo(t, b.Ack(ctx, "alpha", d.ID, "c1"))

	got := buffered(all)
	if len(got) != 8 {
		t.Fatalf("the stream delivered %d events, want 8 (6 publishes, a receive, an ack)", len(got))
	}
	next := map[string]uint64{"alpha": 1, "beta": 1}
	for _, e := range got {
		want, known := next[e.Queue]
		if !known {
			t.Fatalf("event %+v names queue %q, want alpha or beta", e, e.Queue)
		}
		if e.Seq != want {
			t.Errorf("%s event %s has seq %d, want %d: each queue counts 1, 2, 3... with no gaps", e.Queue, e.Type, e.Seq, want)
		}
		next[e.Queue] = e.Seq + 1
	}
}

func TestASubscriptionCanWatchOneQueue(t *testing.T) {
	ctx := context.Background()
	b := newTestBroker(t, Options{SweepInterval: time.Hour})
	// Subscribing before the queue exists is allowed: a viewer can watch a
	// queue that its first publish will create.
	jobs := subscribe(t, b, "jobs")

	must(b.Publish(ctx, "other", []byte("x")))(t)
	must(b.Publish(ctx, "jobs", []byte("y")))(t)

	got := buffered(jobs)
	if len(got) != 1 || got[0].Queue != "jobs" || got[0].Type != queue.EventPublished {
		t.Errorf("a subscription to jobs delivered %+v, want exactly the one publish to jobs", got)
	}
}

func TestSubscribeRefusesAnInvalidQueueName(t *testing.T) {
	b := newTestBroker(t, Options{})
	long := string(make([]byte, MaxQueueNameLength+1))
	if _, err := b.Subscribe(long); !errors.Is(err, ErrInvalidName) {
		t.Errorf("Subscribe to a %d-byte name = %v, want ErrInvalidName", len(long), err)
	}
}

func TestASlowSubscriberIsDroppedWithoutHoldingUpAnyoneElse(t *testing.T) {
	ctx := context.Background()
	b := newTestBroker(t, Options{SweepInterval: time.Hour})

	slow, err := b.hub.subscribe("", 2) // never read until the end
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(slow.Close)
	fast := subscribe(t, b, "")

	const n = 5
	for i := 0; i < n; i++ {
		// Each publish returning at all proves the full subscriber did not
		// block the queue.
		must(b.Publish(ctx, "q", []byte("x")))(t)
	}

	if got := len(buffered(fast)); got != n {
		t.Errorf("the subscriber that kept up received %d events, want all %d", got, n)
	}
	kept := buffered(slow)
	if len(kept) != 2 {
		t.Errorf("the slow subscriber kept %d events, want the 2 its buffer held", len(kept))
	}
	if _, open := <-slow.Events(); open {
		t.Error("the slow subscriber's channel is still open; it must be closed so its stream ends")
	}
	if !slow.Dropped() {
		t.Error("Dropped() = false for a subscriber that fell behind; the stream needs it to say why it ended")
	}
	if fast.Dropped() {
		t.Error("Dropped() = true for a subscriber that kept up")
	}
}

func TestOnlyDurableEventsAreStreamed(t *testing.T) {
	ctx := context.Background()
	counter := &syncCounter{}
	counter.failAfter.Store(-1)
	b := openDurable(t, t.TempDir(), Options{openFile: counter.open})
	mustCreate(t, b, "q", QueueConfig{})
	s := subscribe(t, b, "q")

	must(b.Publish(ctx, "q", []byte("durable")))(t)
	if got := buffered(s); len(got) != 1 || got[0].Body != "durable" {
		t.Fatalf("after a confirmed publish the stream holds %+v, want its one event already delivered", got)
	}

	counter.failAfter.Store(counter.syncs.Load()) // the next fsync fails
	if _, err := b.Publish(ctx, "q", []byte("lost")); !errors.Is(err, ErrStorage) {
		t.Fatalf("publish whose fsync failed = %v, want ErrStorage", err)
	}
	if got := buffered(s); len(got) != 0 {
		t.Errorf("the stream delivered %+v for a publish that was never made durable, want nothing", got)
	}
}

func TestSnapshotReportsTheSeqOfTheLastEventItCounts(t *testing.T) {
	ctx := context.Background()
	b := newTestBroker(t, Options{SweepInterval: time.Hour})
	must(b.Publish(ctx, "q", []byte("a")))(t)
	must(b.Publish(ctx, "q", []byte("b")))(t)
	if _, _, err := b.Receive(ctx, "q", "c"); err != nil {
		t.Fatal(err)
	}

	snap := must(b.Snapshot(ctx, "q"))(t)
	if snap.Seq != 3 || snap.Stats != (queue.Stats{Ready: 1, Leased: 1}) {
		t.Errorf("snapshot = seq %d stats %+v, want seq 3 with one ready and one leased", snap.Seq, snap.Stats)
	}
	list := must(b.Queues(ctx))(t)
	if len(list) != 1 || list[0].Seq != 3 {
		t.Errorf("the queue listing reports %+v, want seq 3 there too", list)
	}
}

func TestSeqCarriesOnAcrossRestarts(t *testing.T) {
	cases := []struct {
		name    string
		opts    Options
		restart func(t *testing.T, b *Broker, dir string) string
	}{
		{"after a clean shutdown and its compaction", Options{}, func(t *testing.T, b *Broker, dir string) string {
			shutdown(t, b)
			return dir
		}},
		{"after a crash, replaying the log", Options{}, func(t *testing.T, b *Broker, dir string) string {
			return crashImage(t, dir)
		}},
		{"after a crash, with compactions along the way", Options{CompactThreshold: 1}, func(t *testing.T, b *Broker, dir string) string {
			return crashImage(t, dir)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			first := openDurable(t, dir, tc.opts)
			for i := 0; i < 4; i++ {
				must(first.Publish(ctx, "q", []byte("x")))(t)
			}

			b := openDurable(t, tc.restart(t, first, dir), Options{})
			s := subscribe(t, b, "q")
			if snap := must(b.Snapshot(ctx, "q"))(t); snap.Seq != 4 {
				t.Errorf("after restart the queue reports seq %d, want 4", snap.Seq)
			}
			must(b.Publish(ctx, "q", []byte("y")))(t)
			if got := buffered(s); len(got) != 1 || got[0].Seq != 5 {
				t.Errorf("the first event after restart = %+v, want seq 5: numbers are never reused", got)
			}
		})
	}
}

// writeLog writes a queue's log directly, as an older build (or damage)
// would have left it.
func writeLog(t *testing.T, dataDir, name string, events []queue.Event) {
	t.Helper()
	_, l, err := wal.Open(filepath.Join(dataDir, "queues", fmt.Sprintf("%x", name)), wal.Options{})
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := json.Marshal(QueueConfig{LeaseTimeout: time.Minute, MaxAttempts: 3, BackoffBase: time.Second, BackoffMax: time.Minute, DedupeWindow: time.Minute, Retention: time.Minute})
	l.AppendConfig(cfg)
	for _, e := range events {
		l.Emit(e)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestEventsLoggedBeforeSeqExistedAreNumberedOnReplay(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	at := time.Date(2026, time.December, 4, 9, 0, 0, 0, time.UTC)
	writeLog(t, dir, "old", []queue.Event{
		{Type: queue.EventPublished, MessageID: 1, Body: "a", At: at},
		{Type: queue.EventPublished, MessageID: 2, Body: "b", At: at},
	})

	b := openDurable(t, dir, Options{})
	if snap := must(b.Snapshot(ctx, "old"))(t); snap.Seq != 2 || snap.Stats.Ready != 2 {
		t.Errorf("a log without sequence numbers recovered as seq %d with %+v, want seq 2 and both messages", snap.Seq, snap.Stats)
	}
}

func TestAGapInTheLoggedSeqRefusesToStart(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, time.December, 4, 9, 0, 0, 0, time.UTC)
	writeLog(t, dir, "gappy", []queue.Event{
		{Seq: 1, Type: queue.EventPublished, MessageID: 1, Body: "a", At: at},
		{Seq: 3, Type: queue.EventPublished, MessageID: 2, Body: "b", At: at},
	})
	if _, err := Open(context.Background(), Options{DataDir: dir}); !errors.Is(err, wal.ErrCorrupt) {
		t.Errorf("Open on a log whose seq jumps from 1 to 3 = %v, want wal.ErrCorrupt", err)
	}
}

func TestShutdownEndsEverySubscription(t *testing.T) {
	b := New(context.Background(), Options{})
	s, err := b.Subscribe("")
	if err != nil {
		t.Fatal(err)
	}
	shutdown(t, b)

	select {
	case _, open := <-s.Events():
		if open {
			t.Error("received an event after shutdown, want the channel closed")
		}
	case <-time.After(time.Second):
		t.Fatal("a subscription was still open a second after shutdown")
	}
	if s.Dropped() {
		t.Error("Dropped() = true after a shutdown; it must mean only that the subscriber fell behind")
	}
	if _, err := b.Subscribe(""); !errors.Is(err, ErrShutdown) {
		t.Errorf("Subscribe after shutdown = %v, want ErrShutdown", err)
	}
	s.Close() // closing an already-ended subscription is safe
}
