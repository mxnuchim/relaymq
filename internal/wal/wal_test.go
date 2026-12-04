package wal

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/mxnuchim/relaymq/internal/queue"
)

var epoch = time.Date(2026, time.December, 4, 9, 0, 0, 0, time.UTC)

// sampleEvents covers every field an event can carry, including a binary body
// that is not valid UTF-8 — the case a string-typed JSON field would mangle.
func sampleEvents() []queue.Event {
	return []queue.Event{
		{Seq: 1, Type: queue.EventPublished, MessageID: 1, Body: "hello", DedupeKey: "k1", At: epoch},
		{Seq: 2, Type: queue.EventPublished, MessageID: 2, Body: "\xff\x00\xfe binary", AvailableAt: epoch.Add(5 * time.Second), At: epoch},
		{Seq: 3, Type: queue.EventReceived, MessageID: 1, ConsumerID: "c1", Attempt: 1, LeaseDeadline: epoch.Add(30 * time.Second), At: epoch.Add(time.Second)},
		{Seq: 4, Type: queue.EventNacked, MessageID: 1, ConsumerID: "c1", Attempt: 1, Cause: queue.CauseNack, AvailableAt: epoch.Add(3 * time.Second), At: epoch.Add(2 * time.Second)},
		{Seq: 5, Type: queue.EventDeadLettered, MessageID: 2, ConsumerID: "c2", Attempt: 5, Cause: queue.CauseLeaseExpired, At: epoch.Add(time.Minute)},
	}
}

func openT(t *testing.T, dir string) (*Recovered, *Log) {
	t.Helper()
	rec, l, err := Open(dir, Options{Name: "jobs"})
	if err != nil {
		t.Fatalf("Open(%s) = %v, want nil", dir, err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return rec, l
}

// writeSample writes a config record and the sample events, syncs, closes,
// and returns the wal's path.
func writeSample(t *testing.T, dir string) string {
	t.Helper()
	_, l, err := Open(dir, Options{})
	if err != nil {
		t.Fatalf("Open = %v", err)
	}
	l.AppendConfig(json.RawMessage(`{"max_attempts":5}`))
	for _, e := range sampleEvents() {
		l.Emit(e)
	}
	if err := l.Close(); err != nil {
		t.Fatalf("Close = %v", err)
	}
	return filepath.Join(dir, walName(0))
}

func eventsOf(rs []Record) []queue.Event {
	var out []queue.Event
	for _, r := range rs {
		if r.Event != nil {
			out = append(out, *r.Event)
		}
	}
	return out
}

func TestRecordsRoundTripExactly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "q")
	writeSample(t, dir)

	rec, _ := openT(t, dir)
	if rec.TruncatedBytes != 0 {
		t.Errorf("a cleanly closed log reported %d truncated bytes, want 0", rec.TruncatedBytes)
	}
	if len(rec.Records) != 1+len(sampleEvents()) {
		t.Fatalf("read back %d records, want %d", len(rec.Records), 1+len(sampleEvents()))
	}
	if got := string(rec.Records[0].Config); got != `{"max_attempts":5}` {
		t.Errorf("first record's config = %s, want the one written", got)
	}
	// == on Event compares time.Time including location and monotonic
	// reading, so this proves times come back as the same value, not merely
	// the same instant.
	got, want := eventsOf(rec.Records), sampleEvents()
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("event %d read back as %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestAppendsAfterReopenFollowTheOldRecords(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "q")
	writeSample(t, dir)

	_, l := openT(t, dir)
	extra := queue.Event{Type: queue.EventAcked, MessageID: 9, ConsumerID: "c", Attempt: 1, At: epoch}
	l.Emit(extra)
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}

	rec, _ := openT(t, dir)
	events := eventsOf(rec.Records)
	if n := len(events); n != len(sampleEvents())+1 || events[n-1] != extra {
		t.Errorf("after reopen and append, the log holds %d events ending %+v; want %d ending %+v", n, events[n-1], len(sampleEvents())+1, extra)
	}
}

func TestATornTailIsTruncatedAndEverythingBeforeItKept(t *testing.T) {
	full := len(sampleEvents())

	cases := []struct {
		name string
		// damage receives the wal's bytes and the offset where the last
		// frame starts, and returns the damaged file contents.
		damage     func(data []byte, lastFrame int) []byte
		wantEvents int
	}{
		{"half of the final frame header", func(d []byte, last int) []byte { return d[:last+3] }, full - 1},
		{"the final frame's payload cut short", func(d []byte, last int) []byte { return d[:len(d)-4] }, full - 1},
		{"a flipped bit in the final frame", func(d []byte, last int) []byte {
			d[len(d)-2] ^= 0x40
			return d
		}, full - 1},
		{"zeros after the last whole frame", func(d []byte, last int) []byte { return append(d, make([]byte, 512)...) }, full},
		{"a frame header with no payload", func(d []byte, last int) []byte { return append(d, 9, 0, 0, 0, 1, 2, 3, 4) }, full},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "q")
			path := writeSample(t, dir)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			damaged := tc.damage(data, lastFrameOffset(t, data))
			if err := os.WriteFile(path, damaged, 0o644); err != nil {
				t.Fatal(err)
			}

			rec, l := openT(t, dir)
			if got := len(eventsOf(rec.Records)); got != tc.wantEvents {
				t.Errorf("recovered %d events, want %d", got, tc.wantEvents)
			}
			if rec.TruncatedBytes <= 0 {
				t.Errorf("TruncatedBytes = %d, want the size of the torn tail", rec.TruncatedBytes)
			}
			if info, _ := os.Stat(path); info.Size() != l.Size() {
				t.Errorf("file is %d bytes after recovery, but the log thinks it is %d", info.Size(), l.Size())
			}

			// The log must be appendable right after the cut, and a second
			// open must find nothing left to truncate.
			l.Emit(queue.Event{Type: queue.EventAcked, MessageID: 1, ConsumerID: "c1", Attempt: 1, At: epoch})
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
			again, _ := openT(t, dir)
			if again.TruncatedBytes != 0 || len(eventsOf(again.Records)) != tc.wantEvents+1 {
				t.Errorf("reopened after the repair: %d events and %d truncated bytes, want %d and 0", len(eventsOf(again.Records)), again.TruncatedBytes, tc.wantEvents+1)
			}
		})
	}
}

func TestDamageBeforeTheTailRefusesToOpen(t *testing.T) {
	cases := []struct {
		name   string
		damage func(data []byte) []byte
	}{
		{"a flipped bit in the first record, with records after it", func(d []byte) []byte {
			d[len(magic)+frameHeader+2] ^= 0x01
			return d
		}},
		{"a wrong header", func(d []byte) []byte {
			copy(d, "NOTAWAL!")
			return d
		}},
		{"an impossible frame length", func(d []byte) []byte {
			d[len(magic)+3] = 0xff
			return d
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "q")
			path := writeSample(t, dir)
			data, _ := os.ReadFile(path)
			if err := os.WriteFile(path, tc.damage(data), 0o644); err != nil {
				t.Fatal(err)
			}
			before, _ := os.ReadFile(path)

			_, _, err := Open(dir, Options{})
			if !errors.Is(err, ErrCorrupt) {
				t.Fatalf("Open on a log damaged mid-file = %v, want an error wrapping ErrCorrupt", err)
			}
			if after, _ := os.ReadFile(path); !reflect.DeepEqual(after, before) {
				t.Error("a refused Open modified the file; it must leave the evidence alone")
			}
		})
	}
}

func TestACorruptRecordWithAValidChecksumIsRefused(t *testing.T) {
	// The checksum matching means these are the bytes that were written, so
	// a record that will not decode is a bug or a newer format, never a
	// crash artefact, and truncating it would destroy confirmed data.
	dir := filepath.Join(t.TempDir(), "q")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	data := append([]byte(magic), encodeFrame([]byte(`{"neither":true}`))...)
	if err := os.WriteFile(filepath.Join(dir, walName(0)), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Open(dir, Options{}); !errors.Is(err, ErrCorrupt) {
		t.Errorf("Open on a well-framed record that is neither event nor config = %v, want ErrCorrupt", err)
	}
}

func TestCompactionReplacesTheLogWithASnapshot(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "q")
	writeSample(t, dir)

	_, l := openT(t, dir)
	state := queue.Snapshot{
		NextID:   2,
		Messages: []queue.MessageState{{ID: 1, Body: []byte("x"), State: queue.StateReady}, {ID: 2, Body: []byte{0xff}, State: queue.StateDead, Cause: queue.CauseNack, SettledAt: epoch}},
		Ready:    []queue.MessageID{1},
		Delayed:  []queue.MessageID{},
		Settled:  []queue.MessageID{},
		Dedupe:   []queue.DedupeState{{Key: "k", ID: 1, At: epoch}},
	}
	if err := l.Compact(json.RawMessage(`{"v":2}`), state, 41); err != nil {
		t.Fatalf("Compact = %v, want nil", err)
	}
	after := queue.Event{Type: queue.EventReceived, MessageID: 1, ConsumerID: "c", Attempt: 1, LeaseDeadline: epoch.Add(time.Minute), At: epoch}
	l.Emit(after)
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}

	assertFiles(t, dir, snapName(1), walName(1))

	rec, _ := openT(t, dir)
	if rec.Snapshot == nil {
		t.Fatal("no snapshot recovered after a compaction")
	}
	if !reflect.DeepEqual(rec.Snapshot.State, state) {
		t.Errorf("snapshot state read back as\n %+v\nwant\n %+v", rec.Snapshot.State, state)
	}
	if string(rec.Snapshot.Config) != `{"v":2}` || rec.Snapshot.Name != "jobs" || rec.Snapshot.Seq != 41 {
		t.Errorf("snapshot config/name/seq = %s/%q/%d, want {\"v\":2}/\"jobs\"/41", rec.Snapshot.Config, rec.Snapshot.Name, rec.Snapshot.Seq)
	}
	if events := eventsOf(rec.Records); len(events) != 1 || events[0] != after {
		t.Errorf("records after the snapshot = %+v, want only %+v", events, after)
	}
}

// TestACrashAtEachCompactionStepRecovers leaves the directory exactly as a
// crash between two steps of Compact would, and checks that Open picks the
// right generation and tidies up.
func TestACrashAtEachCompactionStepRecovers(t *testing.T) {
	snapJSON := func(t *testing.T) []byte {
		b, err := json.Marshal(Snapshot{Version: snapshotVersion, Config: json.RawMessage(`{}`), State: queue.Snapshot{NextID: 7}})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	cases := []struct {
		name       string
		arrange    func(t *testing.T, dir string)
		wantNextID queue.MessageID // 0 means "recovered from the wal, no snapshot"
		wantEvents int
		wantFiles  []string
	}{
		{
			name: "after the .tmp snapshot was written, before the rename",
			arrange: func(t *testing.T, dir string) {
				mustWrite(t, filepath.Join(dir, snapName(1)+".tmp"), snapJSON(t))
			},
			wantNextID: 0, wantEvents: len(sampleEvents()),
			wantFiles: []string{walName(0)},
		},
		{
			name: "after the rename, before the new wal existed",
			arrange: func(t *testing.T, dir string) {
				mustWrite(t, filepath.Join(dir, snapName(1)), snapJSON(t))
			},
			wantNextID: 7, wantEvents: 0,
			wantFiles: []string{snapName(1), walName(1)},
		},
		{
			name: "with the new wal created but its header torn",
			arrange: func(t *testing.T, dir string) {
				mustWrite(t, filepath.Join(dir, snapName(1)), snapJSON(t))
				mustWrite(t, filepath.Join(dir, walName(1)), []byte(magic[:3]))
			},
			wantNextID: 7, wantEvents: 0,
			wantFiles: []string{snapName(1), walName(1)},
		},
		{
			name: "after the new wal, before the old generation was deleted",
			arrange: func(t *testing.T, dir string) {
				mustWrite(t, filepath.Join(dir, snapName(1)), snapJSON(t))
				mustWrite(t, filepath.Join(dir, walName(1)), []byte(magic))
			},
			wantNextID: 7, wantEvents: 0,
			wantFiles: []string{snapName(1), walName(1)},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "q")
			writeSample(t, dir)
			tc.arrange(t, dir)

			rec, l := openT(t, dir)
			var gotNext queue.MessageID
			if rec.Snapshot != nil {
				gotNext = rec.Snapshot.State.NextID
			}
			if gotNext != tc.wantNextID {
				t.Errorf("recovered snapshot NextID %d, want %d", gotNext, tc.wantNextID)
			}
			if got := len(eventsOf(rec.Records)); got != tc.wantEvents {
				t.Errorf("recovered %d events, want %d", got, tc.wantEvents)
			}
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
			assertFiles(t, dir, tc.wantFiles...)
		})
	}
}

func TestAWALNewerThanEverySnapshotIsRefused(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "q")
	writeSample(t, dir)
	mustWrite(t, filepath.Join(dir, walName(3)), []byte(magic))
	if _, _, err := Open(dir, Options{}); !errors.Is(err, ErrCorrupt) {
		t.Errorf("Open with wal generation 3 and no snapshot = %v, want ErrCorrupt", err)
	}
}

// faultyFile fails Sync after a set number of successes.
type faultyFile struct {
	*os.File
	syncsLeft *int
}

var errDiskGone = errors.New("injected: disk went away")

func (f faultyFile) Sync() error {
	if *f.syncsLeft <= 0 {
		return errDiskGone
	}
	*f.syncsLeft--
	return f.File.Sync()
}

func TestAFailedFsyncPoisonsTheLog(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "q")
	syncs := 1 // the new wal's header sync succeeds, the next one fails
	_, l, err := Open(dir, Options{OpenFile: func(name string, flag int, perm os.FileMode) (File, error) {
		f, err := os.OpenFile(name, flag, perm)
		if err != nil {
			return nil, err
		}
		return faultyFile{File: f, syncsLeft: &syncs}, nil
	}})
	if err != nil {
		t.Fatalf("Open = %v", err)
	}
	defer l.Close()

	l.Emit(sampleEvents()[0])
	if err := l.Sync(); !errors.Is(err, errDiskGone) {
		t.Fatalf("Sync with a failing disk = %v, want the injected error", err)
	}

	// Even if the disk came back, a retry must not report success: after a
	// failed fsync nobody knows what reached the platter.
	syncs = 100
	l.Emit(sampleEvents()[1])
	if err := l.Sync(); !errors.Is(err, errDiskGone) {
		t.Errorf("Sync after a failed fsync = %v, want the original failure again", err)
	}
	if err := l.Compact(nil, queue.Snapshot{}, 0); !errors.Is(err, errDiskGone) {
		t.Errorf("Compact on a poisoned log = %v, want the original failure", err)
	}
	if !errors.Is(l.Err(), errDiskGone) {
		t.Errorf("Err() = %v, want the original failure", l.Err())
	}
}

func TestSyncWithNothingAppendedDoesNotFsync(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "q")
	syncs := 1 // only the header sync is allowed
	_, l, err := Open(dir, Options{OpenFile: func(name string, flag int, perm os.FileMode) (File, error) {
		f, err := os.OpenFile(name, flag, perm)
		if err != nil {
			return nil, err
		}
		return faultyFile{File: f, syncsLeft: &syncs}, nil
	}})
	if err != nil {
		t.Fatalf("Open = %v", err)
	}
	defer l.Close()
	if err := l.Sync(); err != nil {
		t.Errorf("Sync with nothing appended = %v, want nil and no fsync (a read must not cost a disk flush)", err)
	}
}

// ---------------------------------------------------------------------------

func lastFrameOffset(t *testing.T, data []byte) int {
	t.Helper()
	off, last := len(magic), -1
	for off < len(data) {
		last = off
		n := int(uint32(data[off]) | uint32(data[off+1])<<8 | uint32(data[off+2])<<16 | uint32(data[off+3])<<24)
		off += frameHeader + n
	}
	if last < 0 {
		t.Fatal("no frames in the sample wal")
	}
	return last
}

func mustWrite(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func assertFiles(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("directory holds %v, want exactly %v", got, want)
	}
}
