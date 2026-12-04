package broker

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mxnuchim/relaymq/internal/queue"
	"github.com/mxnuchim/relaymq/internal/wal"
)

// manualClock is a Clock shared by every broker a test opens on the same
// data dir, so time carries across a restart the way wall-clock time would.
type manualClock struct {
	mu  sync.Mutex
	now time.Time
}

func newManualClock() *manualClock {
	return &manualClock{now: time.Date(2026, time.December, 4, 9, 0, 0, 0, time.UTC)}
}

func (c *manualClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *manualClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// openDurable opens a broker on dir and shuts it down when the test ends,
// unless the test already did.
func openDurable(t *testing.T, dir string, opts Options) *Broker {
	t.Helper()
	opts.DataDir = dir
	if opts.SweepInterval == 0 {
		// The ticker runs on real time; with a manual clock it finds nothing
		// due, so it only matters that it is not hammering the disk.
		opts.SweepInterval = time.Hour
	}
	b, err := Open(context.Background(), opts)
	if err != nil {
		t.Fatalf("Open(%s) = %v, want nil", dir, err)
	}
	t.Cleanup(func() { shutdown(t, b) })
	return b
}

func shutdown(t *testing.T, b *Broker) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := b.Shutdown(ctx); err != nil {
		t.Errorf("Shutdown = %v, want nil", err)
	}
}

// crashImage copies a running broker's data dir. Every confirmed write has
// been fsynced and nothing else has, so the copy is exactly what a power cut
// at this instant would leave behind: no shutdown, no final compaction.
func crashImage(t *testing.T, src string) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "crashed")
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatalf("copying the data dir: %v", err)
	}
	return dst
}

// must unwraps a (value, error) pair, failing the test on an error. It is
// curried — must(b.Stats(ctx, q))(t) — because Go only spreads a multi-value
// call into a function when it is the sole argument.
func must[T any](v T, err error) func(*testing.T) T {
	return func(t *testing.T) T {
		t.Helper()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		return v
	}
}

func mustCreate(t *testing.T, b *Broker, name string, cfg QueueConfig) {
	t.Helper()
	if _, _, err := b.CreateQueue(name, cfg); err != nil {
		t.Fatalf("CreateQueue(%q) = %v, want nil", name, err)
	}
}

func mustDo(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// before is what the scenario left behind, to compare against after restart.
type before struct {
	jobs, dlq queue.Stats

	held      queue.MessageID // leased to c1 and never settled
	delayedAt time.Time       // when the nacked message's backoff ends
	deduped   queue.MessageID // the message dedupe key "k1" produced
	lastID    queue.MessageID // the highest ID "jobs" handed out
}

// runScenario puts two queues into every state a message can be in.
func runScenario(t *testing.T, b *Broker, clk *manualClock, sink *collectingSink) before {
	t.Helper()
	ctx := context.Background()

	mustCreate(t, b, "jobs", QueueConfig{LeaseTimeout: 30 * time.Second, MaxAttempts: 3, BackoffBase: 10 * time.Second, BackoffMax: time.Minute})
	mustCreate(t, b, "dlq", QueueConfig{MaxAttempts: 1, BackoffBase: -1})

	var out before

	// jobs: one acked, one leased, one nacked into backoff, one deduped,
	// one delayed publish.
	acked := must(b.Publish(ctx, "jobs", []byte("acked")))(t)
	out.held = must(b.Publish(ctx, "jobs", []byte("held")))(t)
	nacked := must(b.Publish(ctx, "jobs", []byte("nacked")))(t)
	out.deduped, _, _ = b.PublishWith(ctx, "jobs", []byte("deduped"), queue.PublishOptions{DedupeKey: "k1"})
	_, _, err := b.PublishWith(ctx, "jobs", []byte("later"), queue.PublishOptions{Delay: time.Hour})
	mustDo(t, err)
	out.lastID = out.deduped + 1

	for _, want := range []struct {
		id       queue.MessageID
		consumer string
	}{{acked, "c0"}, {out.held, "c1"}, {nacked, "c2"}} {
		d, ok, err := b.Receive(ctx, "jobs", want.consumer)
		if err != nil || !ok || d.ID != want.id {
			t.Fatalf("setup receive by %s = %v %v %v, want message %s", want.consumer, d.ID, ok, err, want.id)
		}
	}
	mustDo(t, b.Ack(ctx, "jobs", acked, "c0"))
	mustDo(t, b.Nack(ctx, "jobs", nacked, "c2"))
	for _, e := range sink.snapshot() {
		if e.Type == queue.EventNacked && e.MessageID == nacked {
			out.delayedAt = e.AvailableAt
		}
	}
	if out.delayedAt.IsZero() {
		t.Fatal("setup: the nack did not put the message into backoff")
	}

	// dlq: two dead letters, one of them requeued.
	for i := 1; i <= 2; i++ {
		must(b.Publish(ctx, "dlq", []byte(fmt.Sprintf("doomed-%d", i))))(t)
		d, ok, err := b.Receive(ctx, "dlq", "w")
		if err != nil || !ok {
			t.Fatalf("setup receive on dlq: %v %v", ok, err)
		}
		mustDo(t, b.Nack(ctx, "dlq", d.ID, "w"))
	}
	mustDo(t, b.RequeueDead(ctx, "dlq", 2))

	// A forward-only reconfigure after all that: the new lease timeout must
	// survive the restart, and the existing lease must keep its deadline.
	mustCreate(t, b, "jobs", QueueConfig{LeaseTimeout: 45 * time.Second, MaxAttempts: 3, BackoffBase: 10 * time.Second, BackoffMax: time.Minute})

	out.jobs = must(b.Stats(ctx, "jobs"))(t)
	out.dlq = must(b.Stats(ctx, "dlq"))(t)
	want := queue.Stats{Ready: 1, Leased: 1, Acked: 1, Delayed: 2}
	if out.jobs != want {
		t.Fatalf("setup: jobs stats = %+v, want %+v", out.jobs, want)
	}
	if want := (queue.Stats{Ready: 1, Dead: 1}); out.dlq != want {
		t.Fatalf("setup: dlq stats = %+v, want %+v", out.dlq, want)
	}
	return out
}

func TestARestartRebuildsEveryQueueExactly(t *testing.T) {
	cases := []struct {
		name string
		// restartDir takes the running broker and returns the data dir the
		// second broker should open.
		restartDir   func(t *testing.T, b *Broker, dir string) string
		wantSnapshot bool
	}{
		{
			name: "after a clean shutdown",
			restartDir: func(t *testing.T, b *Broker, dir string) string {
				shutdown(t, b)
				return dir
			},
			wantSnapshot: true,
		},
		{
			name: "after a crash, from the log alone",
			restartDir: func(t *testing.T, b *Broker, dir string) string {
				return crashImage(t, dir)
			},
			wantSnapshot: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			clk := newManualClock()
			sink := &collectingSink{}

			first := openDurable(t, dir, Options{Clock: clk, Events: sink})
			was := runScenario(t, first, clk, sink)

			dir = tc.restartDir(t, first, dir)
			jobsDir := filepath.Join(dir, "queues", fmt.Sprintf("%x", "jobs"))
			if _, err := os.Stat(filepath.Join(jobsDir, "0000000000000001.snap")); (err == nil) != tc.wantSnapshot {
				t.Errorf("a snapshot exists = %v, want %v", err == nil, tc.wantSnapshot)
			}

			b := openDurable(t, dir, Options{Clock: clk})

			var names []string
			for _, r := range b.Recovered() {
				names = append(names, r.Name)
			}
			if strings.Join(names, ",") != "dlq,jobs" {
				t.Errorf("recovered queues %v, want [dlq jobs]", names)
			}

			if got := must(b.Stats(ctx, "jobs"))(t); got != was.jobs {
				t.Errorf("jobs stats after restart = %+v, want %+v as before", got, was.jobs)
			}
			if got := must(b.Stats(ctx, "dlq"))(t); got != was.dlq {
				t.Errorf("dlq stats after restart = %+v, want %+v as before", got, was.dlq)
			}

			cfg := must(b.QueueConfigOf("jobs"))(t)
			if cfg.LeaseTimeout != 45*time.Second {
				t.Errorf("jobs lease timeout after restart = %v, want the reconfigured 45s", cfg.LeaseTimeout)
			}

			// The dead letter still explains itself, body included.
			page := must(b.DeadMessages(ctx, "dlq", queue.DeadQuery{IncludeBodies: true}))(t)
			if len(page.Messages) != 1 || page.Messages[0].ID != 1 || string(page.Messages[0].Body) != "doomed-1" || page.Messages[0].Cause != queue.CauseNack {
				t.Errorf("dead letters after restart = %+v, want message 1 \"doomed-1\" dead by nack", page.Messages)
			}

			// The lease survived: only its holder may settle it.
			if err := b.Ack(ctx, "jobs", was.held, "someone-else"); !errors.Is(err, queue.ErrWrongConsumer) {
				t.Errorf("ack of the held message by another consumer after restart = %v, want ErrWrongConsumer", err)
			}
			if err := b.Ack(ctx, "jobs", was.held, "c1"); err != nil {
				t.Errorf("ack by the original holder after restart = %v, want nil", err)
			}

			// The dedupe key is still remembered.
			id, deduped, err := b.PublishWith(ctx, "jobs", []byte("again"), queue.PublishOptions{DedupeKey: "k1"})
			if err != nil || !deduped || id != was.deduped {
				t.Errorf("publish with key k1 after restart = id %s deduped %v err %v, want the original %s, deduped", id, deduped, err, was.deduped)
			}

			// IDs carry on from where they stopped, never reused.
			next := must(b.Publish(ctx, "jobs", []byte("new")))(t)
			if next != was.lastID+1 {
				t.Errorf("first ID after restart = %s, want %s", next, was.lastID+1)
			}

			// The backoff ends exactly when it was scheduled to, not later
			// and not sooner.
			clk.Advance(was.delayedAt.Sub(clk.Now()))
			if r := must(b.Sweep(ctx, "jobs"))(t); r.Promoted != 0 {
				t.Errorf("at the exact backoff deadline, %d messages were promoted, want 0", r.Promoted)
			}
			clk.Advance(time.Millisecond)
			if r := must(b.Sweep(ctx, "jobs"))(t); r.Promoted != 1 {
				t.Errorf("just after the backoff deadline, %d messages were promoted, want 1", r.Promoted)
			}
		})
	}
}

func TestAQueueSurvivesManyCompactions(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	// A threshold of one byte compacts after every commit.
	first := openDurable(t, dir, Options{CompactThreshold: 1})

	const n = 60
	for i := 0; i < n; i++ {
		must(first.Publish(ctx, "q", []byte(fmt.Sprintf("m%d", i))))(t)
	}
	for i := 0; i < n/2; i++ {
		d, ok, err := first.Receive(ctx, "q", "c")
		if err != nil || !ok {
			t.Fatalf("receive %d: %v %v", i, ok, err)
		}
		mustDo(t, first.Ack(ctx, "q", d.ID, "c"))
	}
	want := must(first.Stats(ctx, "q"))(t)

	image := crashImage(t, dir)
	entries, _ := os.ReadDir(filepath.Join(image, "queues", fmt.Sprintf("%x", "q")))
	if len(entries) != 2 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("after %d compactions the queue directory holds %v, want exactly one snapshot and one wal", 2*n, names)
	}

	b := openDurable(t, image, Options{})
	if got := must(b.Stats(ctx, "q"))(t); got != want {
		t.Errorf("stats after restart = %+v, want %+v", got, want)
	}
	d, ok, err := b.Receive(ctx, "q", "c")
	if err != nil || !ok || string(d.Body) != fmt.Sprintf("m%d", n/2) {
		t.Errorf("first delivery after restart = %q (%v, %v), want %q: FIFO order must survive compaction", d.Body, ok, err, fmt.Sprintf("m%d", n/2))
	}
}

// syncCounter wraps every file the wal opens, counting fsyncs and failing
// them once failAfter is reached (negative never fails).
type syncCounter struct {
	syncs     atomic.Int64
	failAfter atomic.Int64
}

var errInjected = errors.New("injected fsync failure")

type countedFile struct {
	*os.File
	c *syncCounter
}

func (f countedFile) Sync() error {
	n := f.c.syncs.Add(1)
	if limit := f.c.failAfter.Load(); limit >= 0 && n > limit {
		return errInjected
	}
	return f.File.Sync()
}

func (c *syncCounter) open(name string, flag int, perm os.FileMode) (wal.File, error) {
	f, err := os.OpenFile(name, flag, perm)
	if err != nil {
		return nil, err
	}
	return countedFile{File: f, c: c}, nil
}

func TestConcurrentPublishesShareFsyncs(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	counter := &syncCounter{}
	counter.failAfter.Store(-1)

	opts := Options{openFile: counter.open}
	b := openDurable(t, dir, opts)
	mustCreate(t, b, "q", QueueConfig{})
	base := counter.syncs.Load()

	const producers, each = 50, 20
	var (
		wg  sync.WaitGroup
		mu  sync.Mutex
		ids = make(map[queue.MessageID]bool)
	)
	for p := 0; p < producers; p++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < each; i++ {
				id, err := b.Publish(ctx, "q", []byte("job"))
				if err != nil {
					t.Errorf("publish: %v", err)
					return
				}
				mu.Lock()
				ids[id] = true
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	const total = producers * each
	syncs := counter.syncs.Load() - base
	t.Logf("%d confirmed publishes took %d fsyncs", total, syncs)
	if syncs >= total {
		t.Errorf("%d concurrent publishes took %d fsyncs, want fewer than one each: group commit is not batching", total, syncs)
	}
	if len(ids) != total {
		t.Fatalf("%d distinct IDs confirmed, want %d", len(ids), total)
	}

	// Every confirmed publish must be on disk.
	after := openDurable(t, crashImage(t, dir), Options{})
	if got := must(after.Stats(ctx, "q"))(t); got.Ready != total {
		t.Errorf("after a crash, %d messages were recovered, want all %d confirmed ones", got.Ready, total)
	}
}

func TestAFailedFsyncFailsThatOperationAndEveryOneAfter(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	counter := &syncCounter{}
	counter.failAfter.Store(-1)

	b := openDurable(t, dir, Options{openFile: counter.open})
	mustCreate(t, b, "q", QueueConfig{})
	must(b.Publish(ctx, "q", []byte("safe")))(t)

	counter.failAfter.Store(counter.syncs.Load()) // the next fsync fails

	if _, err := b.Publish(ctx, "q", []byte("unconfirmed")); !errors.Is(err, ErrStorage) {
		t.Fatalf("publish whose fsync failed = %v, want ErrStorage", err)
	}

	// The disk "recovers", but the queue must not: memory now holds a
	// message that may or may not be on disk, so nothing it says can be
	// trusted until a restart re-reads the log.
	counter.failAfter.Store(-1)
	checks := []struct {
		name string
		err  func() error
	}{
		{"publish", func() error { _, err := b.Publish(ctx, "q", []byte("x")); return err }},
		{"receive", func() error { _, _, err := b.Receive(ctx, "q", "c"); return err }},
		{"stats", func() error { _, err := b.Stats(ctx, "q"); return err }},
		{"reconfigure", func() error { _, _, err := b.CreateQueue("q", QueueConfig{}); return err }},
	}
	for _, c := range checks {
		if err := c.err(); !errors.Is(err, ErrStorage) {
			t.Errorf("%s after a failed fsync = %v, want ErrStorage", c.name, err)
		}
	}

	// Other queues are unaffected: each has its own log.
	if _, err := b.Publish(ctx, "other", []byte("fine")); err != nil {
		t.Errorf("publish to a different queue = %v, want nil", err)
	}

	// A restart recovers. The confirmed message is there; the unconfirmed
	// one may or may not be, which is what "not confirmed" means — the
	// producer was told it failed and will retry.
	shutdown(t, b)
	again := openDurable(t, dir, Options{})
	got := must(again.Stats(ctx, "q"))(t)
	if got.Ready < 1 || got.Ready > 2 {
		t.Errorf("after restart the queue holds %d ready messages, want the confirmed one and at most the unconfirmed one", got.Ready)
	}
}

func TestOpenRefusesADamagedLogAndNamesTheQueue(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	b := openDurable(t, dir, Options{})
	for _, q := range []string{"healthy", "broken"} {
		for i := 0; i < 3; i++ {
			must(b.Publish(ctx, q, []byte("x")))(t)
		}
	}
	image := crashImage(t, dir)

	walPath := filepath.Join(image, "queues", fmt.Sprintf("%x", "broken"), "0000000000000000.wal")
	data, err := os.ReadFile(walPath)
	if err != nil {
		t.Fatal(err)
	}
	data[12] ^= 0xff // inside the first record, with three more after it
	if err := os.WriteFile(walPath, data, 0o644); err != nil {
		t.Fatal(err)
	}

	_, err = Open(ctx, Options{DataDir: image})
	if !errors.Is(err, wal.ErrCorrupt) {
		t.Fatalf("Open with a damaged log = %v, want an error wrapping wal.ErrCorrupt", err)
	}
	if !strings.Contains(err.Error(), `"broken"`) {
		t.Errorf("the error %q does not name the damaged queue", err)
	}
	if after, _ := os.ReadFile(walPath); string(after) != string(data) {
		t.Error("a refused Open modified the damaged log")
	}
}

func TestATornTailIsDroppedAndReported(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	b := openDurable(t, dir, Options{})
	must(b.Publish(ctx, "q", []byte("kept")))(t)
	image := crashImage(t, dir)

	walPath := filepath.Join(image, "queues", fmt.Sprintf("%x", "q"), "0000000000000000.wal")
	f, err := os.OpenFile(walPath, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Half a frame: what a crash in the middle of an append leaves.
	if _, err := f.Write([]byte{40, 0, 0, 0, 1, 2, 3, 4, '{', '"'}); err != nil {
		t.Fatal(err)
	}
	f.Close()

	again := openDurable(t, image, Options{})
	rec := again.Recovered()
	if len(rec) != 1 || rec[0].TruncatedBytes != 10 {
		t.Errorf("recovery report = %+v, want one queue with 10 truncated bytes", rec)
	}
	if got := must(again.Stats(ctx, "q"))(t); got.Ready != 1 {
		t.Errorf("after dropping the torn tail, %d messages are ready, want the 1 confirmed one", got.Ready)
	}
}

func TestQueueNamesBecomeSafeDistinctDirectories(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	b := openDurable(t, dir, Options{})

	// On a case-insensitive filesystem the first two would share a
	// directory if names were used as-is; the rest would escape it.
	names := []string{"Jobs", "jobs", "../escape", "a/b", "."}
	for _, n := range names {
		must(b.Publish(ctx, n, []byte(n)))(t)
	}
	shutdown(t, b)

	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "escape")); err == nil {
		t.Error("a queue named ../escape wrote outside the data dir")
	}

	again := openDurable(t, dir, Options{})
	for _, n := range names {
		d, ok, err := again.Receive(ctx, n, "c")
		if err != nil || !ok || string(d.Body) != n {
			t.Errorf("queue %q after restart delivered %q (%v, %v), want its own message %q", n, d.Body, ok, err, n)
		}
	}
}

func TestQueueNamesHaveALengthLimit(t *testing.T) {
	b := newTestBroker(t, Options{})
	ctx := context.Background()

	if _, err := b.Publish(ctx, strings.Repeat("a", MaxQueueNameLength), []byte("x")); err != nil {
		t.Errorf("publish to a %d-byte name = %v, want nil", MaxQueueNameLength, err)
	}
	if _, err := b.Publish(ctx, strings.Repeat("a", MaxQueueNameLength+1), []byte("x")); !errors.Is(err, ErrInvalidName) {
		t.Errorf("publish to a %d-byte name = %v, want ErrInvalidName", MaxQueueNameLength+1, err)
	}
	if _, _, err := b.CreateQueue(strings.Repeat("a", MaxQueueNameLength+1), QueueConfig{}); !errors.Is(err, ErrInvalidName) {
		t.Errorf("create of a %d-byte name = %v, want ErrInvalidName", MaxQueueNameLength+1, err)
	}
}

func TestAQueueWhoseCreationWasNeverConfirmedIsRemoved(t *testing.T) {
	dir := t.TempDir()
	// The directory and an empty wal exist, but the config record never
	// made it to disk — so no client was ever told the queue was created.
	orphan := filepath.Join(dir, "queues", fmt.Sprintf("%x", "ghost"))
	if err := os.MkdirAll(orphan, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(orphan, "0000000000000000.wal"), []byte("RMQWAL1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	b := openDurable(t, dir, Options{})
	if len(b.Recovered()) != 0 {
		t.Errorf("recovered %+v, want no queues", b.Recovered())
	}
	if _, err := os.Stat(orphan); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the orphan directory still exists (stat: %v); want it removed", err)
	}
}

func TestNewRefusesADataDir(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("New with a DataDir did not panic; it must refuse rather than silently run in memory")
		}
	}()
	New(context.Background(), Options{DataDir: t.TempDir()})
}

func TestASecondBrokerOnTheSameDataDirIsRefused(t *testing.T) {
	dir := t.TempDir()
	first := openDurable(t, dir, Options{})

	if _, err := Open(context.Background(), Options{DataDir: dir}); !errors.Is(err, ErrDataDirInUse) {
		t.Fatalf("a second Open on a data dir in use = %v, want ErrDataDirInUse", err)
	}

	// After a clean shutdown the lock is released and the dir opens again.
	shutdown(t, first)
	openDurable(t, dir, Options{})
}
