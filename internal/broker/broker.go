package broker

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mxnuchim/relaymq/internal/queue"
	"github.com/mxnuchim/relaymq/internal/wal"
)

// ErrQueueNotFound is returned for an operation on a queue that does not
// exist. Publish never returns it, because publishing creates the queue.
var ErrQueueNotFound = errors.New("relaymq: queue not found")

// QueueConfig is the part of a queue's configuration that a user sets and the
// API reports. queue.Config also carries a Clock and an EventSink, which are
// wiring rather than configuration, so they are not exposed here.
//
// The JSON tags are the on-disk format of a queue's config in the write-ahead
// log; durations are stored as nanoseconds.
type QueueConfig struct {
	LeaseTimeout time.Duration `json:"lease_timeout_ns"`
	MaxAttempts  int           `json:"max_attempts"`

	// BackoffBase is the delay before a second delivery attempt, doubling per
	// attempt up to BackoffMax. Negative disables backoff.
	BackoffBase time.Duration `json:"backoff_base_ns"`

	// BackoffMax caps the retry delay.
	BackoffMax time.Duration `json:"backoff_max_ns"`

	// DedupeWindow is how long a publish dedupe key is remembered. Negative
	// disables deduplication.
	DedupeWindow time.Duration `json:"dedupe_window_ns"`

	// Retention is how long an acked message stays queryable. Negative keeps
	// acked messages for the life of the process.
	Retention time.Duration `json:"retention_ns"`
}

// QueueSnapshot is one queue's reportable state.
type QueueSnapshot struct {
	Name   string
	Config QueueConfig
	Stats  queue.Stats

	// Seq is the sequence number of the last event reflected in Stats. A
	// client that subscribes to the event stream and then reads this can
	// skip every streamed event with Seq <= this one, because it is already
	// counted.
	Seq uint64
}

// Options configures a Broker.
type Options struct {
	// Defaults are applied to queues created without an explicit config,
	// including queues auto-created by Publish. Zero fields fall back to the
	// internal/queue defaults.
	Defaults QueueConfig

	// SweepInterval is how often each queue reclaims expired leases.
	// Defaults to DefaultSweepInterval.
	SweepInterval time.Duration

	// Clock is shared by every queue. Defaults to the real clock. Tests inject
	// a fake; note that the sweep ticker still runs on real time, so a test
	// driving a fake clock should call ExpireLeases directly rather than
	// waiting for the ticker.
	Clock queue.Clock

	// Events receives every event from every queue. Defaults to discarding
	// them. It is called from the owning goroutine of whichever queue produced
	// the event, so an implementation shared across queues must be safe for
	// concurrent use.
	//
	// It sees only live events, each stamped with its queue and seq, and only
	// once the batch that produced it is durable: an event whose fsync failed
	// is never delivered. Replaying the log at startup rebuilds state without
	// emitting anything, because those transitions already happened.
	Events queue.EventSink

	// DataDir is where queues are persisted. Empty means in-memory: nothing
	// survives a restart. Only Open reads it.
	DataDir string

	// CompactThreshold is the wal size in bytes past which a queue compacts
	// its log into a snapshot. Defaults to DefaultCompactThreshold.
	CompactThreshold int64

	// SubscriberBuffer is how many events a live subscriber (an SSE stream)
	// may fall behind by before it is disconnected. Defaults to
	// DefaultSubscriberBuffer.
	SubscriberBuffer int

	// Logger receives storage problems: a failed fsync, a failed compaction.
	// Defaults to discarding them.
	Logger *slog.Logger

	// openFile is the wal's file seam, so tests can inject a failing fsync.
	openFile func(name string, flag int, perm os.FileMode) (wal.File, error)
}

// DefaultCompactThreshold is the wal size that triggers compaction. Big
// enough that compaction is rare, small enough that a restart replays in
// well under a second.
const DefaultCompactThreshold = 64 << 20

// MaxQueueNameLength is the longest queue name, in bytes. A durable queue's
// directory is its name in hex, and most filesystems cap a path component
// at 255 bytes; 100 leaves room. It applies in memory too, so a name that
// works today keeps working when the broker is made durable.
const MaxQueueNameLength = 100

// QueueRecovery describes one queue rebuilt from disk by Open.
type QueueRecovery struct {
	Name  string
	Stats queue.Stats

	// TruncatedBytes is the size of a torn final record that was cut off.
	// That record was never confirmed to anyone, so nothing was lost; it is
	// reported because a non-zero value means the last run did not stop
	// cleanly.
	TruncatedBytes int64
}

// Broker owns a set of named queues.
//
// Two levels of ownership: this struct's mutex guards only the map of queues
// (which queues exist), while each queue's own state is guarded by being owned
// by exactly one goroutine. The mutex is never held while waiting on an actor,
// so a slow queue cannot block queue creation or lookups elsewhere.
type Broker struct {
	ctx    context.Context
	cancel context.CancelFunc
	opts   Options

	mu     sync.RWMutex
	queues map[string]*actor

	recovered []QueueRecovery

	// hub fans committed events out to SSE subscribers.
	hub *hub

	// unlock releases the data dir lock. It runs once, after every queue has
	// stopped writing.
	unlock     func()
	unlockOnce sync.Once
}

// ErrDataDirInUse means another broker holds the data dir's lock.
var ErrDataDirInUse = errors.New("relaymq: data dir is in use by another relaymq process")

// New starts an in-memory broker. Cancelling ctx stops every queue; Shutdown
// does the same and waits for the goroutines to finish.
//
// New cannot read a data directory, because recovering one can fail and New
// has no error to return. It panics if Options.DataDir is set rather than
// quietly ignoring it: a broker that silently drops the durability it was
// asked for is worse than one that refuses to start (LEARNINGS 2026-12-01,
// refuse an unimplemented option).
func New(ctx context.Context, opts Options) *Broker {
	if opts.DataDir != "" {
		panic("broker.New is in-memory only; use broker.Open for a DataDir")
	}
	return newBroker(ctx, opts)
}

// Open starts a broker that persists to opts.DataDir, rebuilding every queue
// found there before it returns. With an empty DataDir it is the same as New.
//
// Each queue is replayed completely — snapshot, then every logged record —
// before its goroutine starts, so a damaged log fails Open here rather than
// failing requests later. On any error, the queues already started are shut
// down cleanly (which compacts them), and the queue that failed is left
// exactly as found on disk, so it can be inspected or moved aside.
func Open(ctx context.Context, opts Options) (*Broker, error) {
	b := newBroker(ctx, opts)
	if opts.DataDir == "" {
		return b, nil
	}

	root := b.queuesDir()
	if err := os.MkdirAll(root, 0o755); err != nil {
		b.cancel()
		return nil, fmt.Errorf("data dir: %w", err)
	}
	unlock, err := lockDataDir(opts.DataDir)
	if err != nil {
		b.cancel()
		return nil, err
	}
	b.unlock = unlock

	entries, err := os.ReadDir(root)
	if err != nil {
		b.cancel()
		return nil, fmt.Errorf("data dir: %w", err)
	}

	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if strings.HasSuffix(e.Name(), deletedSuffix) {
			// A queue whose delete was confirmed, or was under way when the
			// last run stopped, before its files were all removed. Finish
			// the job. A failure only leaves files behind; it cannot bring
			// the queue back, because Open never loads these.
			if err := os.RemoveAll(filepath.Join(root, e.Name())); err != nil {
				b.opts.Logger.Warn("could not remove a deleted queue's files", "dir", filepath.Join(root, e.Name()), "err", err)
			}
			continue
		}
		raw, err := hex.DecodeString(e.Name())
		if err != nil || len(raw) == 0 {
			// Not a directory this broker made. Leave it alone rather than
			// guess what it is.
			continue
		}
		name := string(raw)
		if err := b.recoverQueue(name, filepath.Join(root, e.Name())); err != nil {
			_ = b.Shutdown(context.WithoutCancel(ctx))
			return nil, fmt.Errorf("recover queue %q from %s: %w", name, filepath.Join(root, e.Name()), err)
		}
	}
	sort.Slice(b.recovered, func(i, j int) bool { return b.recovered[i].Name < b.recovered[j].Name })
	return b, nil
}

func newBroker(ctx context.Context, opts Options) *Broker {
	ctx, cancel := context.WithCancel(ctx)

	if opts.SweepInterval <= 0 {
		opts.SweepInterval = DefaultSweepInterval
	}
	if opts.Events == nil {
		opts.Events = discardSink{}
	}
	if opts.CompactThreshold <= 0 {
		opts.CompactThreshold = DefaultCompactThreshold
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}

	return &Broker{
		ctx:    ctx,
		cancel: cancel,
		opts:   opts,
		queues: make(map[string]*actor),
		hub:    newHub(),
	}
}

// Recovered lists the queues Open rebuilt from disk, sorted by name.
func (b *Broker) Recovered() []QueueRecovery {
	return append([]QueueRecovery(nil), b.recovered...)
}

func (b *Broker) durable() bool { return b.opts.DataDir != "" }

func (b *Broker) queuesDir() string { return filepath.Join(b.opts.DataDir, "queues") }

// queueDir is where a queue's log lives. The name is hex-encoded because a
// queue name is any string: "a/b" and ".." must not become paths, and on a
// case-insensitive filesystem (macOS by default) "Jobs" and "jobs" would
// otherwise be the same directory.
func (b *Broker) queueDir(name string) string {
	return filepath.Join(b.queuesDir(), hex.EncodeToString([]byte(name)))
}

func (b *Broker) setup(log *wal.Log) actorSetup {
	return actorSetup{
		sweep: b.opts.SweepInterval,
		// Committed events go to the caller's sink and to live streams.
		events:    teeSink{b.opts.Events, b.hub},
		log:       log,
		compactAt: b.opts.CompactThreshold,
		logger:    b.opts.Logger,
	}
}

func (b *Broker) openLog(name string) (*wal.Recovered, *wal.Log, error) {
	return wal.Open(b.queueDir(name), wal.Options{Name: name, OpenFile: b.opts.openFile})
}

// recoverQueue rebuilds one queue from its directory and starts it.
func (b *Broker) recoverQueue(name, dir string) error {
	rec, log, err := b.openLog(name)
	if err != nil {
		return err
	}

	if rec.Snapshot == nil && len(rec.Records) == 0 {
		// The queue's directory was made but its first config record never
		// became durable, so its creation was never confirmed to anyone.
		// It did not exist; remove the remains.
		_ = log.Close()
		return os.RemoveAll(dir)
	}

	var (
		resolved QueueConfig
		stats    queue.Stats
	)
	a, err := newActor(b.ctx, name, b.setup(log), func(sink queue.EventSink) (built, error) {
		var (
			q         *queue.Queue
			persisted json.RawMessage
			seq       uint64
		)
		if snap := rec.Snapshot; snap != nil {
			if err := json.Unmarshal(snap.Config, &resolved); err != nil {
				return built{}, fmt.Errorf("snapshot config: %w", err)
			}
			restored, err := queue.Restore(b.wiredConfig(resolved, sink), snap.State)
			if err != nil {
				return built{}, err
			}
			q, persisted, seq = restored, snap.Config, snap.Seq
		}

		for i, r := range rec.Records {
			if r.Config != nil {
				if err := json.Unmarshal(r.Config, &resolved); err != nil {
					return built{}, fmt.Errorf("record %d: config: %w", i, err)
				}
				persisted = r.Config
				if q == nil {
					q = queue.New(b.wiredConfig(resolved, sink))
				} else {
					// Reconfigure keeps the wiring and swaps the settings,
					// exactly as the live PUT did at this point.
					q.Reconfigure(queueConfig(resolved))
				}
				continue
			}
			if q == nil {
				return built{}, fmt.Errorf("record %d: an event before any config: %w", i, wal.ErrCorrupt)
			}
			// Seq must continue without a gap. A record with no Seq was
			// written before sequence numbers existed; number it now.
			switch e := r.Event; {
			case e.Seq == 0:
				seq++
			case e.Seq != seq+1:
				return built{}, fmt.Errorf("record %d: event seq %d follows %d: %w", i, e.Seq, seq, wal.ErrCorrupt)
			default:
				seq = e.Seq
			}
			if err := q.Apply(*r.Event); err != nil {
				return built{}, fmt.Errorf("record %d: %w", i, err)
			}
		}
		stats = q.Stats()
		return built{q: q, persisted: persisted, seq: seq}, nil
	})
	if err != nil {
		_ = log.Close()
		return err
	}

	a.config = resolved
	b.mu.Lock()
	b.queues[name] = a
	b.mu.Unlock()
	b.recovered = append(b.recovered, QueueRecovery{Name: name, Stats: stats, TruncatedBytes: rec.TruncatedBytes})
	return nil
}

// wiredConfig is a resolved config plus the broker's wiring: its clock and
// the sink the actor built.
func (b *Broker) wiredConfig(resolved QueueConfig, sink queue.EventSink) queue.Config {
	qc := queueConfig(resolved)
	qc.Clock = b.opts.Clock
	qc.Events = sink
	return qc
}

func encodeConfig(resolved QueueConfig) json.RawMessage {
	// Marshalling a struct of numbers cannot fail.
	raw, _ := json.Marshal(resolved)
	return raw
}

// Shutdown stops every queue and waits for its goroutine to exit, so a caller
// can be sure nothing is still running when this returns. It is safe to call
// more than once.
func (b *Broker) Shutdown(ctx context.Context) error {
	b.cancel()

	// End every event stream first, so an HTTP server waiting for its
	// streaming handlers to return is not held open until its grace period
	// expires.
	b.hub.close()

	b.mu.RLock()
	actors := make([]*actor, 0, len(b.queues))
	for _, a := range b.queues {
		actors = append(actors, a)
	}
	b.mu.RUnlock()

	for _, a := range actors {
		select {
		case <-a.closed:
		case <-ctx.Done():
			// The lock stays held: a queue that has not stopped may still be
			// writing its log.
			return fmt.Errorf("shutdown: waiting for queue %q: %w", a.name, ctx.Err())
		}
	}
	if b.unlock != nil {
		b.unlockOnce.Do(b.unlock)
	}
	return nil
}

// CreateQueue creates a queue if it does not exist and reports whether it was
// created. On an existing queue it is a no-op that returns the current
// configuration.
//
// PROPOSED (journal 2026-12-01): create-or-get rather than upsert. Changing a
// live queue's lease timeout or attempt limit would mean mutating config that
// the owning goroutine is reading, and it is not obvious what should happen to
// messages already leased under the old timeout. Reconfiguring a running queue
// is deferred until there is a reason to want it.
func (b *Broker) CreateQueue(name string, cfg QueueConfig) (QueueConfig, bool, error) {
	if err := validName(name); err != nil {
		return QueueConfig{}, false, fmt.Errorf("create queue: %w", err)
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if err := b.ctx.Err(); err != nil {
		return QueueConfig{}, false, ErrShutdown
	}
	if existing, ok := b.queues[name]; ok {
		resolved := b.resolve(cfg)

		// Forward-only reconfiguration: the new settings govern decisions made
		// from here on, and nothing already in flight is recomputed. A leased
		// message keeps the deadline its consumer was promised, and a message
		// in backoff keeps the time it was scheduled for.
		//
		// This is safe without any locking of its own because the config lives
		// inside the owning goroutine: a reconfigure is just another command
		// in the same queue of commands, so it cannot interleave with an
		// operation that is reading those settings.
		//
		// The new config is logged inside the same command, so the commit
		// that confirms it makes it durable too.
		qc := queueConfig(resolved)
		raw := encodeConfig(resolved)
		if err := existing.do(b.ctx, func(q *queue.Queue) {
			q.Reconfigure(qc)
			existing.recordConfig(raw)
		}); err != nil {
			return QueueConfig{}, false, err
		}

		existing.config = resolved
		return resolved, false, nil
	}

	a, err := b.startQueue(name, cfg)
	if err != nil {
		return QueueConfig{}, false, err
	}
	return a.config, true, nil
}

// deletedSuffix marks a queue directory whose queue has been deleted. It is
// not valid hex, so Open would skip it anyway; Open also removes it.
const deletedSuffix = ".deleted"

// DeleteQueue removes a queue and every message in it: ready, leased,
// delayed and dead. Consumers holding a lease learn of it when they settle
// (404), and consumers long-polling the queue are answered at once (404).
// It returns ErrQueueNotFound if there is no such queue.
//
// Live viewers get a queue_deleted event, numbered one past the queue's last
// event. A later publish or PUT creates a new, empty queue with that name,
// whose events start again at seq 1.
//
// For a durable broker, the delete is durable before it returns: the queue's
// directory is renamed to a tombstone with a suffix that Open never loads,
// and the rename is fsynced. Only then are the files removed. A crash at any
// point therefore leaves the queue either whole or gone, never half there,
// which matters because a half-removed log would read as corrupt and stop the
// next start.
//
// PROPOSED (DECISIONS, 2026-12-12): added so a queue can be removed at all,
// which the UI's sandbox needs and every broker offers.
func (b *Broker) DeleteQueue(name string) error {
	if err := validName(name); err != nil {
		return fmt.Errorf("delete queue: %w", err)
	}

	// The whole delete happens under b.mu, which is what keeps a concurrent
	// publish from recreating the queue in the directory being removed. It
	// waits on the actor while holding the lock, which the broker otherwise
	// avoids; the wait is short and bounded (the batch in progress, then
	// closing the log, with no compaction), and deleting a queue is as rare
	// as creating one, which also does disk work under this lock.
	b.mu.Lock()
	defer b.mu.Unlock()

	if err := b.ctx.Err(); err != nil {
		return ErrShutdown
	}
	a, ok := b.queues[name]
	if !ok {
		return fmt.Errorf("queue %q: %w", name, ErrQueueNotFound)
	}

	a.deleted.Store(true)
	a.cancel()
	<-a.closed
	delete(b.queues, name)

	if b.durable() {
		dir := b.queueDir(name)
		tomb := dir + deletedSuffix
		// A tombstone left by an earlier delete of the same name, whose
		// files could not all be removed, must not block this rename.
		_ = os.RemoveAll(tomb)
		if err := os.Rename(dir, tomb); err != nil {
			// The queue's goroutine has stopped, so it is gone for this run,
			// but its log is intact and the next start will load it again.
			return fmt.Errorf("%w: delete queue %q: %v", ErrStorage, name, err)
		}
		if err := wal.SyncDir(b.queuesDir()); err != nil {
			return fmt.Errorf("%w: delete queue %q: %v", ErrStorage, name, err)
		}
		if err := os.RemoveAll(tomb); err != nil {
			// Confirmed anyway: the rename is durable, and Open finishes the
			// removal.
			b.opts.Logger.Warn("could not remove a deleted queue's files; the next start will", "queue", name, "dir", tomb, "err", err)
		}
	}

	// a.seq is safe to read: the goroutine that wrote it has exited, and its
	// exit happens before <-a.closed returned above.
	e := queue.Event{Queue: name, Seq: a.seq + 1, Type: queue.EventQueueDeleted, At: b.now()}
	b.opts.Events.Emit(e)
	b.hub.Emit(e)
	return nil
}

// now reads the broker's clock, which tests may replace.
func (b *Broker) now() time.Time {
	if b.opts.Clock != nil {
		return b.opts.Clock.Now()
	}
	return time.Now()
}

// resolve fills a caller's config in from the broker defaults and then the
// package defaults, so every layer gets a say and the last word is a sensible
// value rather than a zero.
func (b *Broker) resolve(cfg QueueConfig) QueueConfig {
	return QueueConfig{
		LeaseTimeout: firstDuration(cfg.LeaseTimeout, b.opts.Defaults.LeaseTimeout, queue.DefaultLeaseTimeout),
		MaxAttempts:  firstInt(cfg.MaxAttempts, b.opts.Defaults.MaxAttempts, queue.DefaultMaxAttempts),

		// A negative value means "disabled" and must survive resolution, so
		// these use firstSignedDuration, which only treats zero as unset.
		BackoffBase:  firstSignedDuration(cfg.BackoffBase, b.opts.Defaults.BackoffBase, queue.DefaultBackoffBase),
		BackoffMax:   firstDuration(cfg.BackoffMax, b.opts.Defaults.BackoffMax, queue.DefaultBackoffMax),
		DedupeWindow: firstSignedDuration(cfg.DedupeWindow, b.opts.Defaults.DedupeWindow, queue.DefaultDedupeWindow),
		Retention:    firstSignedDuration(cfg.Retention, b.opts.Defaults.Retention, queue.DefaultRetention),
	}
}

// queueConfig converts a resolved QueueConfig into the settings half of a
// queue.Config. The wiring half (Clock, Events) is filled in by the caller.
func queueConfig(resolved QueueConfig) queue.Config {
	return queue.Config{
		LeaseTimeout: resolved.LeaseTimeout,
		MaxAttempts:  resolved.MaxAttempts,
		BackoffBase:  resolved.BackoffBase,
		BackoffMax:   resolved.BackoffMax,
		DedupeWindow: resolved.DedupeWindow,
		Retention:    resolved.Retention,
	}
}

// startQueue creates and registers a queue. The caller must hold b.mu.
//
// For a durable broker the queue's directory and first config record are on
// disk, fsynced, before the queue is registered: a queue that exists in a
// confirmed response must exist after a restart. That disk work happens
// under b.mu, which briefly holds up other queue creation; creating a queue
// is rare, and lookups of existing queues take the read lock first and are
// not blocked by it.
func (b *Broker) startQueue(name string, cfg QueueConfig) (*actor, error) {
	resolved := b.resolve(cfg)
	raw := encodeConfig(resolved)

	var log *wal.Log
	if b.durable() {
		rec, l, err := b.openLog(name)
		if err != nil {
			return nil, fmt.Errorf("%w: create queue %q: %v", ErrStorage, name, err)
		}
		if rec.Snapshot != nil || len(rec.Records) > 0 {
			// Open loaded every queue directory, so finding history here
			// means something else wrote into the data dir while we ran.
			_ = l.Close()
			return nil, fmt.Errorf("%w: create queue %q: its directory already holds a log", ErrStorage, name)
		}
		l.AppendConfig(raw)
		if err := l.Sync(); err != nil {
			_ = l.Close()
			return nil, fmt.Errorf("%w: create queue %q: %v", ErrStorage, name, err)
		}
		log = l
	}

	a, err := newActor(b.ctx, name, b.setup(log), func(sink queue.EventSink) (built, error) {
		return built{q: queue.New(b.wiredConfig(resolved, sink)), persisted: raw}, nil
	})
	if err != nil {
		return nil, err
	}

	a.config = resolved
	b.queues[name] = a
	return a, nil
}

// ErrInvalidName is returned for an empty queue name, or one longer than
// MaxQueueNameLength bytes.
var ErrInvalidName = errors.New("relaymq: invalid queue name")

func validName(name string) error {
	if name == "" || len(name) > MaxQueueNameLength {
		return ErrInvalidName
	}
	return nil
}

// queueFor looks up a queue, optionally creating it.
func (b *Broker) queueFor(name string, create bool) (*actor, error) {
	if err := validName(name); err != nil {
		return nil, err
	}

	b.mu.RLock()
	a, ok := b.queues[name]
	b.mu.RUnlock()
	if ok {
		return a, nil
	}
	if !create {
		return nil, fmt.Errorf("queue %q: %w", name, ErrQueueNotFound)
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	// Re-check: another goroutine may have created it while we swapped locks.
	if a, ok := b.queues[name]; ok {
		return a, nil
	}
	if err := b.ctx.Err(); err != nil {
		return nil, ErrShutdown
	}
	return b.startQueue(name, QueueConfig{})
}

// Publish adds a message to a queue, creating the queue if it does not exist.
// Auto-creation is Pillar 1: a producer should not have to declare a queue
// before using it.
func (b *Broker) Publish(ctx context.Context, name string, body []byte) (queue.MessageID, error) {
	var id queue.MessageID
	if err := b.onPublishQueue(ctx, name, func(q *queue.Queue) {
		id = q.Publish(body)
	}); err != nil {
		return 0, err
	}
	return id, nil
}

// onPublishQueue runs fn on the named queue, creating the queue if needed.
//
// A publish can find a queue just as it is being deleted. Its command was
// then never run (an actor runs a command completely, or not at all), so it
// is safe to try again, and the second try creates a fresh queue. Without
// this, a publish racing a delete would answer "queue not found", which a
// publish otherwise never does.
func (b *Broker) onPublishQueue(ctx context.Context, name string, fn func(*queue.Queue)) error {
	const tries = 3 // a queue deleted three times during one publish is not worth chasing
	var err error
	for range tries {
		var a *actor
		if a, err = b.queueFor(name, true); err != nil {
			return err
		}
		if err = a.do(ctx, fn); err == nil || !a.deleted.Load() || !errors.Is(err, ErrQueueNotFound) {
			return err
		}
	}
	return err
}

// Receive leases the oldest ready message, if there is one. It does not wait;
// ReceiveWait does.
func (b *Broker) Receive(ctx context.Context, name, consumerID string) (queue.Delivery, bool, error) {
	a, err := b.queueFor(name, false)
	if err != nil {
		return queue.Delivery{}, false, err
	}

	var (
		d  queue.Delivery
		ok bool
	)
	if err := a.do(ctx, func(q *queue.Queue) {
		d, ok = q.Receive(consumerID)
	}); err != nil {
		return queue.Delivery{}, false, err
	}
	return d, ok, nil
}

// ReceiveWait is Receive with long-polling: if nothing is ready it waits up to
// wait for a message to arrive, and reports false if none does.
//
// The wait is woken by the readiness signal rather than by polling, so a
// message published while a consumer is parked here is delivered immediately.
// The subscription is taken BEFORE the queue is checked, which is what closes
// the race where a publish lands between the check and the wait.
func (b *Broker) ReceiveWait(ctx context.Context, name, consumerID string, wait time.Duration) (queue.Delivery, bool, error) {
	a, err := b.queueFor(name, false)
	if err != nil {
		return queue.Delivery{}, false, err
	}

	if wait <= 0 {
		return b.Receive(ctx, name, consumerID)
	}

	deadline := time.NewTimer(wait)
	defer deadline.Stop()

	for {
		ready := a.readyChan()

		var (
			d  queue.Delivery
			ok bool
		)
		if err := a.do(ctx, func(q *queue.Queue) {
			d, ok = q.Receive(consumerID)
		}); err != nil {
			return queue.Delivery{}, false, err
		}
		if ok {
			return d, true, nil
		}

		select {
		case <-ready:
			// Something became available. Loop and try to claim it — another
			// consumer may get there first, which is why this is a loop and
			// not a single retry.
		case <-deadline.C:
			return queue.Delivery{}, false, nil
		case <-a.closed:
			// The broker is shutting down, or this queue was deleted while
			// the consumer was parked on it.
			return queue.Delivery{}, false, a.closedErr()
		case <-ctx.Done():
			return queue.Delivery{}, false, ctx.Err()
		}
	}
}

// PublishWith is Publish with a delay and/or a dedupe key. It reports whether
// the publish was deduplicated, in which case the returned ID is the message
// the key already refers to and nothing was enqueued.
func (b *Broker) PublishWith(ctx context.Context, name string, body []byte, opts queue.PublishOptions) (queue.MessageID, bool, error) {
	var (
		id      queue.MessageID
		deduped bool
	)
	if err := b.onPublishQueue(ctx, name, func(q *queue.Queue) {
		id, deduped = q.PublishWith(body, opts)
	}); err != nil {
		return 0, false, err
	}
	return id, deduped, nil
}

// Extend pushes a leased message's deadline out by a full lease timeout and
// returns the new deadline.
func (b *Broker) Extend(ctx context.Context, name string, id queue.MessageID, consumerID string) (time.Time, error) {
	a, err := b.queueFor(name, false)
	if err != nil {
		return time.Time{}, err
	}

	var (
		deadline time.Time
		opErr    error
	)
	if err := a.do(ctx, func(q *queue.Queue) {
		deadline, opErr = q.Extend(id, consumerID)
	}); err != nil {
		return time.Time{}, err
	}
	return deadline, opErr
}

// DeadMessages lists a queue's dead-lettered messages, oldest first.
func (b *Broker) DeadMessages(ctx context.Context, name string, query queue.DeadQuery) (queue.DeadPage, error) {
	a, err := b.queueFor(name, false)
	if err != nil {
		return queue.DeadPage{}, err
	}

	var out queue.DeadPage
	if err := a.do(ctx, func(q *queue.Queue) {
		out = q.DeadMessages(query)
	}); err != nil {
		return queue.DeadPage{}, err
	}
	return out, nil
}

// RequeueDead sends a dead-lettered message back to Ready with a fresh attempt
// count.
func (b *Broker) RequeueDead(ctx context.Context, name string, id queue.MessageID) error {
	return b.onQueue(ctx, name, func(q *queue.Queue) error {
		return q.RequeueDead(id)
	})
}

// Sweep runs one maintenance pass on a queue: promote delayed messages,
// reclaim expired leases, prune stale dedupe keys. The actor does this on a
// ticker; this exists so tests can sweep deterministically.
func (b *Broker) Sweep(ctx context.Context, name string) (queue.SweepResult, error) {
	a, err := b.queueFor(name, false)
	if err != nil {
		return queue.SweepResult{}, err
	}

	var res queue.SweepResult
	if err := a.do(ctx, func(q *queue.Queue) {
		res = q.Sweep()
	}); err != nil {
		return queue.SweepResult{}, err
	}
	return res, nil
}

// Ack marks a leased message done.
func (b *Broker) Ack(ctx context.Context, name string, id queue.MessageID, consumerID string) error {
	return b.onQueue(ctx, name, func(q *queue.Queue) error {
		return q.Ack(id, consumerID)
	})
}

// Nack hands a leased message back.
func (b *Broker) Nack(ctx context.Context, name string, id queue.MessageID, consumerID string) error {
	return b.onQueue(ctx, name, func(q *queue.Queue) error {
		return q.Nack(id, consumerID)
	})
}

// onQueue runs a fallible operation on an existing queue. It keeps the
// difference between a transport failure (shutdown, cancelled caller) and the
// operation's own error clear: the outer error is the former, the returned
// opErr the latter.
func (b *Broker) onQueue(ctx context.Context, name string, fn func(*queue.Queue) error) error {
	a, err := b.queueFor(name, false)
	if err != nil {
		return err
	}

	var opErr error
	if err := a.do(ctx, func(q *queue.Queue) {
		opErr = fn(q)
	}); err != nil {
		return err
	}
	return opErr
}

// ExpireLeases runs one lease sweep on a queue and reports how many messages
// moved. The actor does this on a ticker; this exists so tests driving a fake
// clock can sweep deterministically instead of waiting on real time.
func (b *Broker) ExpireLeases(ctx context.Context, name string) (int, error) {
	a, err := b.queueFor(name, false)
	if err != nil {
		return 0, err
	}

	var moved int
	if err := a.do(ctx, func(q *queue.Queue) {
		moved = q.ExpireLeases()
	}); err != nil {
		return 0, err
	}
	return moved, nil
}

// Stats reports one queue's message counts.
func (b *Broker) Stats(ctx context.Context, name string) (queue.Stats, error) {
	a, err := b.queueFor(name, false)
	if err != nil {
		return queue.Stats{}, err
	}

	var s queue.Stats
	if err := a.do(ctx, func(q *queue.Queue) {
		s = q.Stats()
	}); err != nil {
		return queue.Stats{}, err
	}
	return s, nil
}

// QueueConfigOf returns a queue's resolved configuration.
func (b *Broker) QueueConfigOf(name string) (QueueConfig, error) {
	a, err := b.queueFor(name, false)
	if err != nil {
		return QueueConfig{}, err
	}
	// CreateQueue writes a.config under b.mu, so it is read under b.mu too.
	b.mu.RLock()
	defer b.mu.RUnlock()
	return a.config, nil
}

// Snapshot reports one queue's config, stats and the Seq of the last event
// those stats reflect. Stats and Seq are read in one command, so they agree.
func (b *Broker) Snapshot(ctx context.Context, name string) (QueueSnapshot, error) {
	a, err := b.queueFor(name, false)
	if err != nil {
		return QueueSnapshot{}, err
	}
	out := QueueSnapshot{Name: name}
	if err := a.do(ctx, func(q *queue.Queue) {
		out.Stats, out.Seq = q.Stats(), a.seq
	}); err != nil {
		return QueueSnapshot{}, err
	}
	if out.Config, err = b.QueueConfigOf(name); err != nil {
		return QueueSnapshot{}, err
	}
	return out, nil
}

// Subscribe opens a live view of committed events: every queue's when
// queueName is empty, otherwise that queue's only. The queue need not exist
// yet; a viewer can watch a queue before its first publish creates it.
//
// The caller must Close the subscription when done with it.
func (b *Broker) Subscribe(queueName string) (*Subscription, error) {
	if queueName != "" {
		if err := validName(queueName); err != nil {
			return nil, err
		}
	}
	return b.hub.subscribe(queueName, b.opts.SubscriberBuffer)
}

// Queues lists every queue with its config and stats, sorted by name so the
// output is stable.
func (b *Broker) Queues(ctx context.Context) ([]QueueSnapshot, error) {
	b.mu.RLock()
	names := make([]string, 0, len(b.queues))
	for name := range b.queues {
		names = append(names, name)
	}
	b.mu.RUnlock()
	sort.Strings(names)

	out := make([]QueueSnapshot, 0, len(names))
	for _, name := range names {
		snap, err := b.Snapshot(ctx, name)
		if err != nil {
			// A queue removed between listing and reading is not an error for
			// a listing; just leave it out.
			if errors.Is(err, ErrQueueNotFound) {
				continue
			}
			return nil, err
		}
		out = append(out, snap)
	}
	return out, nil
}

// discardSink drops every event.
type discardSink struct{}

func (discardSink) Emit(queue.Event) {}

func firstDuration(values ...time.Duration) time.Duration {
	for _, v := range values {
		if v > 0 {
			return v
		}
	}
	return 0
}

// firstSignedDuration returns the first value that is not zero, so that a
// deliberate negative ("disabled") is not mistaken for "unset".
func firstSignedDuration(values ...time.Duration) time.Duration {
	for _, v := range values {
		if v != 0 {
			return v
		}
	}
	return 0
}

func firstInt(values ...int) int {
	for _, v := range values {
		if v > 0 {
			return v
		}
	}
	return 0
}
