// Package wal is RelayMQ's write-ahead log: one queue's event stream on disk.
//
// The idea in one sentence: before the broker tells anyone a change happened,
// the change is written to a file and fsynced, and on restart the file is read
// back and the changes redone. Every state transition already emits exactly
// one queue.Event, and those events already are the complete history, so the
// log is that stream written down — there is no second description of the
// queue to keep in sync with the first.
//
// One Log per queue, owned by that queue's actor goroutine. Nothing here is
// safe for concurrent use, and nothing needs to be: the goroutine that
// changes the queue is the only one that writes its log, so compaction can
// swap files without a lock and without racing an append.
//
// # Files
//
// A queue's directory holds generation-numbered files:
//
//	0000000000000003.snap   the whole queue as of compaction 3
//	0000000000000003.wal    every record since that snapshot
//
// Generation 0 has no snapshot. Compaction writes snapshot K+1 and starts wal
// K+1, then deletes generation K. A crash at any point leaves at least one
// complete generation, and the highest snapshot always wins — see Compact.
//
// # Record framing
//
// A wal file is an 8-byte magic header followed by frames:
//
//	[u32 length][u32 crc32c(length || payload)][payload: JSON]
//
// Little-endian. The CRC covers the length too, so a corrupted length field is
// caught whenever the payload it claims is still inside the file.
//
// JSON payloads are a deliberate choice over a packed binary format: they are
// readable with standard tools, they take new optional fields without a
// format bump, and they cost nothing that matters — throughput is set by
// fsync, not by encoding (LEARNINGS 2026-12-04).
package wal

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mxnuchim/relaymq/internal/queue"
)

// magic opens every wal file. The trailing digit is the format version.
const magic = "RMQWAL1\n"

// snapshotVersion is written into every snapshot. A snapshot with another
// version is refused rather than half-understood.
const snapshotVersion = 1

const frameHeader = 8

// maxRecord bounds a single frame. Anything larger is not a record this
// broker wrote, so it is treated as corruption rather than trusted as a
// length to read.
const maxRecord = 256 << 20

var castagnoli = crc32.MakeTable(crc32.Castagnoli)

// ErrCorrupt means the log is damaged somewhere other than its final record.
// That damage is to data the broker already confirmed to a client, so the
// log is refused rather than repaired: carrying on would silently lose
// acknowledged work. A torn final record is not corruption — see Open.
var ErrCorrupt = errors.New("relaymq: write-ahead log is corrupt")

// File is the part of *os.File the log writes through. It exists so tests can
// inject an fsync failure, which no real disk produces on demand.
type File interface {
	io.Writer
	Sync() error
	Close() error
}

// Options configures a Log.
type Options struct {
	// Name is the queue's name. It is written into each snapshot so a human
	// reading the directory can tell which queue it is; nothing reads it back.
	Name string

	// OpenFile opens a file for writing. Defaults to os.OpenFile. Tests
	// replace it to make Write or Sync fail.
	OpenFile func(name string, flag int, perm os.FileMode) (File, error)
}

// Record is one entry of a wal: an event, or a queue's configuration at that
// point. Exactly one field is set.
//
// Config is opaque here. The broker decides what a queue's settings are and
// how they are encoded; the log only has to put them back in order.
type Record struct {
	Event  *queue.Event
	Config json.RawMessage
}

// Recovered is what Open read back from disk.
type Recovered struct {
	// Snapshot is the newest snapshot, or nil if the queue was never
	// compacted.
	Snapshot *Snapshot

	// Records are the wal records written after that snapshot, in order.
	Records []Record

	// TruncatedBytes is how much of a torn final record was cut off. Zero
	// means the log ended cleanly.
	TruncatedBytes int64
}

// Snapshot is a compacted queue: its configuration and its whole state.
type Snapshot struct {
	Version int             `json:"version"`
	Name    string          `json:"name"`
	Config  json.RawMessage `json:"config"`
	State   queue.Snapshot  `json:"state"`

	// Seq is the queue's last event sequence number when the snapshot was
	// taken, so numbering carries on after compaction instead of restarting
	// at 1 and reusing numbers a viewer has already seen.
	Seq uint64 `json:"seq"`
}

// Log appends one queue's records.
type Log struct {
	dir  string
	opts Options

	gen  uint64
	f    File
	w    *bufio.Writer
	size int64

	// dirty means bytes were appended since the last Sync, so the next Sync
	// has something to make durable. A read-only command then costs no fsync.
	dirty bool

	// err poisons the log after the first failed write or fsync. Every later
	// call returns it. After a failed fsync the kernel may already have
	// dropped the dirty pages and cleared the error, so a retry that
	// "succeeds" proves nothing (LEARNINGS 2026-12-04, fsyncgate). The only
	// safe recovery is a restart that replays what is actually on disk.
	err error
}

// Open recovers a queue directory and returns a Log ready to append to it,
// creating the directory if it does not exist.
//
// A torn final record is truncated: it is the expected result of a crash in
// the middle of a write, and since a write is confirmed only after its fsync,
// no client was ever told it happened. Damage anywhere else returns an error
// wrapping ErrCorrupt.
func Open(dir string, opts Options) (*Recovered, *Log, error) {
	if opts.OpenFile == nil {
		opts.OpenFile = osOpenFile
	}

	created, err := ensureDir(dir)
	if err != nil {
		return nil, nil, err
	}

	gens, err := scan(dir)
	if err != nil {
		return nil, nil, err
	}

	rec := &Recovered{}
	var gen uint64
	if n := len(gens.snaps); n > 0 {
		gen = gens.snaps[n-1]
		snap, err := readSnapshot(filepath.Join(dir, snapName(gen)))
		if err != nil {
			return nil, nil, err
		}
		rec.Snapshot = snap
	}
	for _, g := range gens.wals {
		if g > gen {
			// A wal newer than every snapshot cannot be produced by Compact,
			// so the directory is not one this broker left behind.
			return nil, nil, fmt.Errorf("%s: wal generation %d has no snapshot: %w", dir, g, ErrCorrupt)
		}
	}

	walPath := filepath.Join(dir, walName(gen))
	records, validEnd, fileSize, err := readWAL(walPath)
	if err != nil {
		return nil, nil, err
	}
	rec.Records = records

	if fileSize >= 0 && validEnd < fileSize {
		rec.TruncatedBytes = fileSize - validEnd
		if err := truncateAndSync(walPath, validEnd); err != nil {
			return nil, nil, err
		}
	}

	l := &Log{dir: dir, opts: opts, gen: gen}
	if fileSize < 0 || validEnd < int64(len(magic)) {
		// No wal for this generation (a crash between writing a snapshot
		// and starting its wal), or not even a whole header survived.
		if err := l.startWAL(gen); err != nil {
			return nil, nil, err
		}
	} else {
		f, err := opts.OpenFile(walPath, os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return nil, nil, fmt.Errorf("open %s: %w", walPath, err)
		}
		l.f, l.w, l.size = f, bufio.NewWriterSize(f, 64<<10), validEnd
	}

	// Leftovers from an interrupted compaction: older generations and a
	// snapshot that never got renamed into place. Removing them is tidying,
	// not correctness — the highest snapshot already wins.
	l.removeOlderThan(gen)
	for _, tmp := range gens.tmps {
		_ = os.Remove(filepath.Join(dir, tmp))
	}

	if created {
		if err := syncDir(filepath.Dir(dir)); err != nil {
			return nil, nil, err
		}
	}
	return rec, l, nil
}

// Emit appends an event. It implements queue.EventSink, which has no error
// result, so a failure is remembered and reported by the next Sync — which is
// always called before the operation that emitted it is confirmed.
func (l *Log) Emit(e queue.Event) {
	l.append(payload{Event: encodeEvent(e)})
}

// AppendConfig records a queue's configuration. Replay applies it at this
// point in the stream, so events after it are interpreted under the settings
// that really were in force.
func (l *Log) AppendConfig(cfg json.RawMessage) {
	l.append(payload{Config: cfg})
}

// Sync makes everything appended so far durable. It is the line between "the
// queue changed" and "the client may be told": the broker confirms an
// operation only after a Sync covering it returns nil.
func (l *Log) Sync() error {
	if l.err != nil {
		return l.err
	}
	if !l.dirty {
		return nil
	}
	if err := l.w.Flush(); err != nil {
		return l.fail(fmt.Errorf("write %s: %w", l.walPath(), err))
	}
	if err := l.f.Sync(); err != nil {
		return l.fail(fmt.Errorf("fsync %s: %w", l.walPath(), err))
	}
	l.dirty = false
	return nil
}

// Size is the current wal's length in bytes, including anything not yet
// synced. The broker compacts when it grows past a threshold.
func (l *Log) Size() int64 { return l.size }

// Err reports whether the log has been poisoned by a failed write or fsync.
func (l *Log) Err() error { return l.err }

// Compact replaces the log with a snapshot of the queue.
//
// The order is what makes a crash at any point safe:
//
//  1. sync the current wal, so the snapshot is never ahead of it
//  2. write snapshot K+1 to a .tmp file and fsync it
//  3. rename it into place and fsync the directory — the commit point; from
//     here a restart uses K+1
//  4. create wal K+1 with its header, fsync it and the directory
//  5. delete generation K
//
// Before 3, generation K is intact and the .tmp file is ignored and removed.
// After 3, snapshot K+1 contains everything wal K did: compaction runs on the
// actor goroutine, so no event can be appended between the snapshot being
// taken and wal K being retired. There is no sequence-number bookkeeping to
// get wrong.
func (l *Log) Compact(config json.RawMessage, state queue.Snapshot, seq uint64) error {
	if err := l.Sync(); err != nil {
		return err
	}

	next := l.gen + 1
	data, err := json.Marshal(Snapshot{Version: snapshotVersion, Name: l.opts.Name, Config: config, State: state, Seq: seq})
	if err != nil {
		return l.fail(fmt.Errorf("encode snapshot: %w", err))
	}

	final := filepath.Join(l.dir, snapName(next))
	tmp := final + ".tmp"
	if err := l.writeSynced(tmp, data); err != nil {
		return l.fail(err)
	}
	if err := os.Rename(tmp, final); err != nil {
		return l.fail(fmt.Errorf("rename %s: %w", tmp, err))
	}
	if err := syncDir(l.dir); err != nil {
		return l.fail(err)
	}

	old := l.f
	if err := l.startWAL(next); err != nil {
		return l.fail(err)
	}
	_ = old.Close()
	l.removeOlderThan(next)
	return nil
}

// Close syncs and closes the log.
func (l *Log) Close() error {
	if l.f == nil {
		return nil
	}
	err := l.Sync()
	if cerr := l.f.Close(); err == nil && cerr != nil {
		err = cerr
	}
	l.f = nil
	return err
}

// ---------------------------------------------------------------------------
// Writing
// ---------------------------------------------------------------------------

type payload struct {
	Event  *eventRecord    `json:"event,omitempty"`
	Config json.RawMessage `json:"config,omitempty"`
}

func (l *Log) append(p payload) {
	if l.err != nil {
		return
	}
	body, err := json.Marshal(p)
	if err != nil {
		l.fail(fmt.Errorf("encode record: %w", err))
		return
	}
	frame := encodeFrame(body)
	if _, err := l.w.Write(frame); err != nil {
		l.fail(fmt.Errorf("write %s: %w", l.walPath(), err))
		return
	}
	l.size += int64(len(frame))
	l.dirty = true
}

func encodeFrame(body []byte) []byte {
	frame := make([]byte, frameHeader+len(body))
	binary.LittleEndian.PutUint32(frame[0:4], uint32(len(body)))
	copy(frame[frameHeader:], body)
	binary.LittleEndian.PutUint32(frame[4:8], frameCRC(frame[0:4], body))
	return frame
}

func frameCRC(length, body []byte) uint32 {
	c := crc32.Update(0, castagnoli, length)
	return crc32.Update(c, castagnoli, body)
}

func (l *Log) fail(err error) error {
	if l.err == nil {
		l.err = err
	}
	return l.err
}

// startWAL creates wal gen, writes its header and makes both it and its
// directory entry durable before switching appends to it.
func (l *Log) startWAL(gen uint64) error {
	path := filepath.Join(l.dir, walName(gen))
	f, err := l.opts.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("create %s: %w", path, err)
	}
	if _, err := f.Write([]byte(magic)); err != nil {
		_ = f.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("fsync %s: %w", path, err)
	}
	if err := syncDir(l.dir); err != nil {
		_ = f.Close()
		return err
	}
	l.gen, l.f, l.w, l.size, l.dirty = gen, f, bufio.NewWriterSize(f, 64<<10), int64(len(magic)), false
	return nil
}

func (l *Log) writeSynced(path string, data []byte) error {
	f, err := l.opts.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("create %s: %w", path, err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("fsync %s: %w", path, err)
	}
	return f.Close()
}

func (l *Log) removeOlderThan(gen uint64) {
	gens, err := scan(l.dir)
	if err != nil {
		return
	}
	for _, g := range gens.snaps {
		if g < gen {
			_ = os.Remove(filepath.Join(l.dir, snapName(g)))
		}
	}
	for _, g := range gens.wals {
		if g < gen {
			_ = os.Remove(filepath.Join(l.dir, walName(g)))
		}
	}
}

func (l *Log) walPath() string { return filepath.Join(l.dir, walName(l.gen)) }

// ---------------------------------------------------------------------------
// Reading
// ---------------------------------------------------------------------------

// readWAL parses a wal file. It returns the records, the offset just past the
// last good one, and the file's size (-1 if the file does not exist).
//
// It distinguishes a torn tail, which is returned as validEnd < size, from
// corruption, which is an error. The tail counts as torn when:
//
//   - the header, or a frame header, is cut short
//   - a frame's length runs past the end of the file
//   - the final frame fails its CRC and ends exactly at the end of the file
//   - everything from some point on is zero bytes (a filesystem that extended
//     the file before the data landed)
//
// Every one of those is what a crash mid-append looks like. A CRC failure
// with more data after it is not: something damaged a record that was
// already durable.
//
// A length that runs past the end is the one ambiguous case — it is also what
// a corrupted length field in the last few records would look like. It is
// treated as torn because that is overwhelmingly the likelier cause, and the
// CRC covering the length catches it whenever the claimed payload fits.
func readWAL(path string) (records []Record, validEnd, size int64, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, -1, nil
	}
	if err != nil {
		return nil, 0, 0, fmt.Errorf("read %s: %w", path, err)
	}
	size = int64(len(data))

	if len(data) < len(magic) {
		if bytes.HasPrefix([]byte(magic), data) || allZero(data) {
			return nil, 0, size, nil
		}
		return nil, 0, 0, corrupt(path, 0, "not a RelayMQ wal file")
	}
	if string(data[:len(magic)]) != magic {
		return nil, 0, 0, corrupt(path, 0, fmt.Sprintf("header is %q, want %q", data[:len(magic)], magic))
	}

	off := int64(len(magic))
	for off < size {
		rest := data[off:]
		if allZero(rest) {
			return records, off, size, nil
		}
		if len(rest) < frameHeader {
			return records, off, size, nil
		}
		n := int64(binary.LittleEndian.Uint32(rest[0:4]))
		want := binary.LittleEndian.Uint32(rest[4:8])
		if n == 0 || n > maxRecord {
			return nil, 0, 0, corrupt(path, off, fmt.Sprintf("frame length %d is impossible", n))
		}
		end := off + frameHeader + n
		if end > size {
			return records, off, size, nil
		}
		body := rest[frameHeader : frameHeader+n]
		if frameCRC(rest[0:4], body) != want {
			if end == size {
				return records, off, size, nil
			}
			return nil, 0, 0, corrupt(path, off, "checksum mismatch with more records after it")
		}

		r, err := decodeRecord(body)
		if err != nil {
			// The checksum matched, so these are the bytes that were written:
			// not damage but a record this build cannot read.
			return nil, 0, 0, corrupt(path, off, err.Error())
		}
		records = append(records, r)
		off = end
	}
	return records, off, size, nil
}

func decodeRecord(body []byte) (Record, error) {
	var p payload
	if err := json.Unmarshal(body, &p); err != nil {
		return Record{}, fmt.Errorf("decode record: %v", err)
	}
	switch {
	case p.Event != nil && p.Config == nil:
		e := p.Event.decode()
		return Record{Event: &e}, nil
	case p.Config != nil && p.Event == nil:
		return Record{Config: p.Config}, nil
	default:
		return Record{}, errors.New("record is neither an event nor a config")
	}
}

func readSnapshot(path string) (*Snapshot, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var s Snapshot
	if err := json.Unmarshal(data, &s); err != nil {
		// A snapshot is renamed into place only after it is fully written
		// and fsynced, so a bad one is damage, not a crash artefact.
		return nil, fmt.Errorf("%s: decode snapshot: %v: %w", path, err, ErrCorrupt)
	}
	if s.Version != snapshotVersion {
		return nil, fmt.Errorf("%s: snapshot version %d, this build reads %d: %w", path, s.Version, snapshotVersion, ErrCorrupt)
	}
	return &s, nil
}

func corrupt(path string, off int64, why string) error {
	return fmt.Errorf("%s at byte %d: %s: %w", path, off, why, ErrCorrupt)
}

func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------------------
// Event encoding
// ---------------------------------------------------------------------------

// eventRecord is queue.Event as stored. Times are unix nanoseconds rather than
// time.Time: a time.Time round-tripped through JSON comes back with a
// different location and no monotonic reading, so it is the same instant but
// not == to the original (LEARNINGS 2026-12-04). Zero encodes the zero time;
// the one instant that therefore cannot be stored is exactly 1970-01-01
// 00:00:00 UTC, which no broker clock will produce.
//
// Body is []byte, not string, so it is base64 in the JSON. encoding/json
// replaces invalid UTF-8 in a string with U+FFFD, which would silently change
// a binary payload on its way to disk.
//
// The queue name is not stored: each queue has its own log. Seq is, because
// it must survive a restart. Records written before Seq existed decode with
// Seq 0, and the broker numbers them as it replays.
type eventRecord struct {
	Seq           uint64          `json:"seq,omitempty"`
	Type          queue.EventType `json:"t"`
	MessageID     queue.MessageID `json:"id"`
	ConsumerID    string          `json:"c,omitempty"`
	Attempt       int             `json:"a,omitempty"`
	Cause         queue.Cause     `json:"cause,omitempty"`
	AvailableAt   int64           `json:"avail,omitempty"`
	LeaseDeadline int64           `json:"lease,omitempty"`
	Body          []byte          `json:"b,omitempty"`
	DedupeKey     string          `json:"k,omitempty"`
	At            int64           `json:"at"`
}

func encodeEvent(e queue.Event) *eventRecord {
	r := &eventRecord{
		Seq:           e.Seq,
		Type:          e.Type,
		MessageID:     e.MessageID,
		ConsumerID:    e.ConsumerID,
		Attempt:       e.Attempt,
		Cause:         e.Cause,
		AvailableAt:   unixNano(e.AvailableAt),
		LeaseDeadline: unixNano(e.LeaseDeadline),
		DedupeKey:     e.DedupeKey,
		At:            unixNano(e.At),
	}
	if e.Body != "" {
		r.Body = []byte(e.Body)
	}
	return r
}

func (r *eventRecord) decode() queue.Event {
	return queue.Event{
		Seq:           r.Seq,
		Type:          r.Type,
		MessageID:     r.MessageID,
		ConsumerID:    r.ConsumerID,
		Attempt:       r.Attempt,
		Cause:         r.Cause,
		AvailableAt:   fromUnixNano(r.AvailableAt),
		LeaseDeadline: fromUnixNano(r.LeaseDeadline),
		Body:          string(r.Body),
		DedupeKey:     r.DedupeKey,
		At:            fromUnixNano(r.At),
	}
}

func unixNano(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixNano()
}

func fromUnixNano(n int64) time.Time {
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(0, n).UTC()
}

// ---------------------------------------------------------------------------
// Directory handling
// ---------------------------------------------------------------------------

func snapName(gen uint64) string { return fmt.Sprintf("%016x.snap", gen) }
func walName(gen uint64) string  { return fmt.Sprintf("%016x.wal", gen) }

type generations struct {
	snaps, wals []uint64
	tmps        []string
}

func scan(dir string) (generations, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return generations{}, fmt.Errorf("read %s: %w", dir, err)
	}
	var g generations
	for _, e := range entries {
		name := e.Name()
		if strings.HasSuffix(name, ".tmp") {
			g.tmps = append(g.tmps, name)
			continue
		}
		base, ext, ok := strings.Cut(name, ".")
		if !ok {
			continue
		}
		n, err := strconv.ParseUint(base, 16, 64)
		if err != nil {
			continue
		}
		switch ext {
		case "snap":
			g.snaps = append(g.snaps, n)
		case "wal":
			g.wals = append(g.wals, n)
		}
	}
	sort.Slice(g.snaps, func(i, j int) bool { return g.snaps[i] < g.snaps[j] })
	sort.Slice(g.wals, func(i, j int) bool { return g.wals[i] < g.wals[j] })
	return g, nil
}

// ensureDir creates dir if needed and reports whether it did.
func ensureDir(dir string) (bool, error) {
	if _, err := os.Stat(dir); err == nil {
		return false, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, fmt.Errorf("create %s: %w", dir, err)
	}
	return true, nil
}

// SyncDir is syncDir for callers outside this package: the broker renames a
// queue's directory when it deletes the queue, and that rename must be
// durable before the delete is confirmed.
func SyncDir(dir string) error { return syncDir(dir) }

// syncDir fsyncs a directory. Creating, renaming or deleting a file changes
// the directory, not the file, and that change is not durable until the
// directory itself is synced. Skipping this is how a file that was fsynced
// can still be missing after a power cut.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("open %s: %w", dir, err)
	}
	defer d.Close()
	if err := d.Sync(); err != nil {
		return fmt.Errorf("fsync %s: %w", dir, err)
	}
	return nil
}

func truncateAndSync(path string, size int64) error {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	defer f.Close()
	if err := f.Truncate(size); err != nil {
		return fmt.Errorf("truncate %s: %w", path, err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("fsync %s: %w", path, err)
	}
	return nil
}

func osOpenFile(name string, flag int, perm os.FileMode) (File, error) {
	return os.OpenFile(name, flag, perm)
}
