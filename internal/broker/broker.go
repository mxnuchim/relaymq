package broker

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/mxnuchim/relaymq/internal/queue"
)

// ErrQueueNotFound is returned for an operation on a queue that does not
// exist. Publish never returns it, because publishing creates the queue.
var ErrQueueNotFound = errors.New("relaymq: queue not found")

// QueueConfig is the part of a queue's configuration that a user sets and the
// API reports. queue.Config also carries a Clock and an EventSink, which are
// wiring rather than configuration, so they are not exposed here.
type QueueConfig struct {
	LeaseTimeout time.Duration
	MaxAttempts  int

	// BackoffBase is the delay before a second delivery attempt, doubling per
	// attempt up to BackoffMax. Negative disables backoff.
	BackoffBase time.Duration

	// BackoffMax caps the retry delay.
	BackoffMax time.Duration

	// DedupeWindow is how long a publish dedupe key is remembered. Negative
	// disables deduplication.
	DedupeWindow time.Duration

	// Retention is how long an acked message stays queryable. Negative keeps
	// acked messages for the life of the process.
	Retention time.Duration
}

// QueueSnapshot is one queue's reportable state.
type QueueSnapshot struct {
	Name   string
	Config QueueConfig
	Stats  queue.Stats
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
	Events queue.EventSink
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
}

// New starts a broker. Cancelling ctx stops every queue; Shutdown does the
// same and waits for the goroutines to finish.
func New(ctx context.Context, opts Options) *Broker {
	ctx, cancel := context.WithCancel(ctx)

	if opts.SweepInterval <= 0 {
		opts.SweepInterval = DefaultSweepInterval
	}
	if opts.Events == nil {
		opts.Events = discardSink{}
	}

	return &Broker{
		ctx:    ctx,
		cancel: cancel,
		opts:   opts,
		queues: make(map[string]*actor),
	}
}

// Shutdown stops every queue and waits for its goroutine to exit, so a caller
// can be sure nothing is still running when this returns. It is safe to call
// more than once.
func (b *Broker) Shutdown(ctx context.Context) error {
	b.cancel()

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
			return fmt.Errorf("shutdown: waiting for queue %q: %w", a.name, ctx.Err())
		}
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
	if name == "" {
		return QueueConfig{}, false, fmt.Errorf("create queue: %w", ErrInvalidName)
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
		qc := queueConfig(resolved)
		if err := existing.do(b.ctx, func(q *queue.Queue) {
			q.Reconfigure(qc)
		}); err != nil {
			return QueueConfig{}, false, err
		}

		existing.config = resolved
		return resolved, false, nil
	}

	a := b.startQueue(name, cfg)
	return a.config, true, nil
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
func (b *Broker) startQueue(name string, cfg QueueConfig) *actor {
	resolved := b.resolve(cfg)

	qc := queueConfig(resolved)
	qc.Clock = b.opts.Clock
	qc.Events = nil // newActor wraps b.opts.Events for readiness signals

	a := newActor(b.ctx, name, qc, b.opts.SweepInterval, b.opts.Events)

	a.config = resolved
	b.queues[name] = a
	return a
}

// ErrInvalidName is returned for an empty queue name.
var ErrInvalidName = errors.New("relaymq: invalid queue name")

// queueFor looks up a queue, optionally creating it.
func (b *Broker) queueFor(name string, create bool) (*actor, error) {
	if name == "" {
		return nil, ErrInvalidName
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
	return b.startQueue(name, QueueConfig{}), nil
}

// Publish adds a message to a queue, creating the queue if it does not exist.
// Auto-creation is Pillar 1: a producer should not have to declare a queue
// before using it.
func (b *Broker) Publish(ctx context.Context, name string, body []byte) (queue.MessageID, error) {
	a, err := b.queueFor(name, true)
	if err != nil {
		return 0, err
	}

	var id queue.MessageID
	if err := a.do(ctx, func(q *queue.Queue) {
		id = q.Publish(body)
	}); err != nil {
		return 0, err
	}
	return id, nil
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
			return queue.Delivery{}, false, ErrShutdown
		case <-ctx.Done():
			return queue.Delivery{}, false, ctx.Err()
		}
	}
}

// PublishWith is Publish with a delay and/or a dedupe key. It reports whether
// the publish was deduplicated, in which case the returned ID is the message
// the key already refers to and nothing was enqueued.
func (b *Broker) PublishWith(ctx context.Context, name string, body []byte, opts queue.PublishOptions) (queue.MessageID, bool, error) {
	a, err := b.queueFor(name, true)
	if err != nil {
		return 0, false, err
	}

	var (
		id      queue.MessageID
		deduped bool
	)
	if err := a.do(ctx, func(q *queue.Queue) {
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
	return a.config, nil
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
		stats, err := b.Stats(ctx, name)
		if err != nil {
			// A queue removed between listing and reading is not an error for
			// a listing; just leave it out.
			if errors.Is(err, ErrQueueNotFound) {
				continue
			}
			return nil, err
		}
		cfg, err := b.QueueConfigOf(name)
		if err != nil {
			if errors.Is(err, ErrQueueNotFound) {
				continue
			}
			return nil, err
		}
		out = append(out, QueueSnapshot{Name: name, Config: cfg, Stats: stats})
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
