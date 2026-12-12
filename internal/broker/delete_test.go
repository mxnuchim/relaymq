package broker

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/mxnuchim/relaymq/internal/queue"
)

func TestDeletingAQueueRemovesItWithEveryMessage(t *testing.T) {
	ctx := context.Background()
	b := newTestBroker(t, Options{})

	mustPublish := func(body string) {
		t.Helper()
		if _, err := b.Publish(ctx, "jobs", []byte(body)); err != nil {
			t.Fatalf("publish: %v", err)
		}
	}
	mustPublish(`"one"`)
	mustPublish(`"two"`)
	d, ok, err := b.Receive(ctx, "jobs", "worker-1")
	if err != nil || !ok {
		t.Fatalf("receive = %v, %v; want a delivery", ok, err)
	}

	if err := b.DeleteQueue("jobs"); err != nil {
		t.Fatalf("DeleteQueue = %v, want nil", err)
	}

	list, err := b.Queues(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Errorf("the queue list still has %d queue(s) after the only one was deleted", len(list))
	}
	if _, err := b.Stats(ctx, "jobs"); !errors.Is(err, ErrQueueNotFound) {
		t.Errorf("Stats after delete = %v, want ErrQueueNotFound", err)
	}
	// The consumer still holding a lease learns the queue is gone when it
	// tries to settle.
	if err := b.Ack(ctx, "jobs", d.ID, "worker-1"); !errors.Is(err, ErrQueueNotFound) {
		t.Errorf("ack of a message in a deleted queue = %v, want ErrQueueNotFound", err)
	}
	if err := b.DeleteQueue("jobs"); !errors.Is(err, ErrQueueNotFound) {
		t.Errorf("deleting it again = %v, want ErrQueueNotFound", err)
	}
}

func TestDeletingAQueueThatNeverExistedSaysNotFound(t *testing.T) {
	b := newTestBroker(t, Options{})
	if err := b.DeleteQueue("nope"); !errors.Is(err, ErrQueueNotFound) {
		t.Errorf("DeleteQueue(nope) = %v, want ErrQueueNotFound", err)
	}
	if err := b.DeleteQueue(""); !errors.Is(err, ErrInvalidName) {
		t.Errorf("DeleteQueue(\"\") = %v, want ErrInvalidName", err)
	}
}

func TestDeletingAQueueAnswersAParkedConsumerAtOnce(t *testing.T) {
	ctx := context.Background()
	b := newTestBroker(t, Options{})
	if _, _, err := b.CreateQueue("jobs", QueueConfig{}); err != nil {
		t.Fatal(err)
	}

	got := make(chan error, 1)
	go func() {
		_, _, err := b.ReceiveWait(ctx, "jobs", "worker-1", 30*time.Second)
		got <- err
	}()
	// Give the consumer time to park. If it has not yet, it finds the queue
	// gone on its first look instead, which the assertion accepts too.
	time.Sleep(50 * time.Millisecond)

	if err := b.DeleteQueue("jobs"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-got:
		if !errors.Is(err, ErrQueueNotFound) {
			t.Errorf("the parked consumer got %v, want ErrQueueNotFound (a 404), not a shutdown", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the parked consumer was still waiting 5s after its queue was deleted")
	}
}

func TestDeletingAQueueEmitsQueueDeletedAfterItsLastEvent(t *testing.T) {
	ctx := context.Background()
	sink := &collectingSink{}
	b := newTestBroker(t, Options{Events: sink})
	sub, err := b.Subscribe("jobs")
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()

	for range 2 {
		if _, err := b.Publish(ctx, "jobs", []byte(`1`)); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.DeleteQueue("jobs"); err != nil {
		t.Fatal(err)
	}

	var streamed []queue.Event
	for len(streamed) < 3 {
		select {
		case e := <-sub.Events():
			streamed = append(streamed, e)
		case <-time.After(2 * time.Second):
			t.Fatalf("streamed %d events, want 3: %+v", len(streamed), streamed)
		}
	}
	last := streamed[2]
	if last.Type != queue.EventQueueDeleted || last.Seq != 3 || last.Queue != "jobs" {
		t.Errorf("last streamed event = %s seq %d on %q, want queue_deleted seq 3 on jobs", last.Type, last.Seq, last.Queue)
	}
	if last.At.IsZero() {
		t.Error("queue_deleted has no time")
	}
	if got := sink.countByType()[queue.EventQueueDeleted]; got != 1 {
		t.Errorf("Options.Events saw %d queue_deleted, want 1", got)
	}
}

func TestAQueueCreatedAfterADeleteStartsEmptyAndFromSeqOne(t *testing.T) {
	ctx := context.Background()
	b := newTestBroker(t, Options{})
	for range 3 {
		if _, err := b.Publish(ctx, "jobs", []byte(`1`)); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.DeleteQueue("jobs"); err != nil {
		t.Fatal(err)
	}

	if _, err := b.Publish(ctx, "jobs", []byte(`"fresh"`)); err != nil {
		t.Fatalf("publish after delete = %v, want it to create the queue again", err)
	}
	snap, err := b.Snapshot(ctx, "jobs")
	if err != nil {
		t.Fatal(err)
	}
	if snap.Stats.Ready != 1 || snap.Seq != 1 {
		t.Errorf("the new queue has %d ready at seq %d, want 1 ready at seq 1", snap.Stats.Ready, snap.Seq)
	}
}

func TestPublishesRacingADeleteNeverFail(t *testing.T) {
	ctx := context.Background()
	b := newTestBroker(t, Options{})

	var wg sync.WaitGroup
	errs := make(chan error, 400)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				if _, err := b.Publish(ctx, "jobs", []byte(`1`)); err != nil {
					errs <- err
				}
			}
		}()
	}
	for range 20 {
		err := b.DeleteQueue("jobs")
		if err != nil && !errors.Is(err, ErrQueueNotFound) {
			t.Errorf("DeleteQueue = %v", err)
		}
		time.Sleep(time.Millisecond)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("a publish racing a delete failed: %v (publish creates the queue, so it should never fail here)", err)
	}
}

func TestADeletedQueueStaysDeletedAfterARestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	b := openDurable(t, dir, Options{})
	for _, name := range []string{"keep", "drop"} {
		if _, err := b.Publish(ctx, name, []byte(`1`)); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.DeleteQueue("drop"); err != nil {
		t.Fatal(err)
	}
	// A power cut straight after the delete was confirmed.
	img := crashImage(t, dir)
	shutdown(t, b)

	for _, d := range []string{dir, img} {
		b2 := openDurable(t, d, Options{})
		list, err := b2.Queues(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != 1 || list[0].Name != "keep" {
			t.Errorf("%s: after a restart the queues are %v, want only keep", filepath.Base(d), names(list))
		}
		shutdown(t, b2)
	}

	entries, err := os.ReadDir(filepath.Join(dir, "queues"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != hex.EncodeToString([]byte("keep")) {
			t.Errorf("the data dir still holds %q after the delete and a restart", e.Name())
		}
	}
}

func TestARecreatedQueueSurvivesARestartWithOnlyItsNewMessages(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	b := openDurable(t, dir, Options{})
	for range 3 {
		if _, err := b.Publish(ctx, "jobs", []byte(`"old"`)); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.DeleteQueue("jobs"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Publish(ctx, "jobs", []byte(`"new"`)); err != nil {
		t.Fatal(err)
	}
	shutdown(t, b)

	b2 := openDurable(t, dir, Options{})
	snap, err := b2.Snapshot(ctx, "jobs")
	if err != nil {
		t.Fatal(err)
	}
	if snap.Stats.Ready != 1 || snap.Seq != 1 {
		t.Errorf("after a restart jobs has %d ready at seq %d, want only the 1 new message at seq 1", snap.Stats.Ready, snap.Seq)
	}
}

func TestATombstoneLeftByACrashIsRemovedOnOpen(t *testing.T) {
	dir := t.TempDir()
	// What a crash between the rename and the removal leaves: a queue
	// directory with the deleted suffix, holding a log.
	tomb := filepath.Join(dir, "queues", hex.EncodeToString([]byte("gone"))+deletedSuffix)
	if err := os.MkdirAll(tomb, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tomb, "wal"), []byte("half a log"), 0o644); err != nil {
		t.Fatal(err)
	}

	b := openDurable(t, dir, Options{})
	list, err := b.Queues(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Errorf("Open loaded %v from a tombstone, want nothing", names(list))
	}
	if _, err := os.Stat(tomb); !os.IsNotExist(err) {
		t.Errorf("the tombstone is still there after Open (stat err = %v)", err)
	}
}

func names(list []QueueSnapshot) []string {
	out := make([]string, len(list))
	for i, q := range list {
		out[i] = q.Name
	}
	return out
}
