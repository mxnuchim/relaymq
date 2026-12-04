// Command fixtures records real event streams from a real broker, for the
// UI's reducer tests (web/fixtures). Nothing in a fixture is hand-written:
// each is the bytes the broker sent, the snapshots it answered, and where in
// the stream each snapshot arrived.
//
//	make fixtures      # builds the broker and loadgen, then runs this
//
// Scenarios:
//
//	curl-demo        examples/curl.sh against a fresh broker, watched from the start
//	late-join        a tab opening mid-load: snapshot read while events keep coming
//	restart-graceful SIGTERM with a held lease, then restart on the same data dir
//	restart-kill9    the same with SIGKILL
//	memory-restart   an in-memory broker restarted: its history and numbering are gone
//	dropped          a viewer that stops reading is disconnected by the broker
//	dead-letters     many messages die; the dead-letter pages, a requeue and a refused second requeue
//
// Standard library only.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

var (
	bin     = flag.String("bin", "", "path to a built relaymq binary")
	loadgen = flag.String("loadgen", "", "path to a built loadgen binary")
	outDir  = flag.String("out", "web/fixtures", "where to write fixtures")
	only    = flag.String("only", "", "record just this scenario")
)

// Fixture is one recorded scenario. Steps are in the order they happened.
type Fixture struct {
	Scenario    string    `json:"scenario"`
	Description string    `json:"description"`
	RecordedAt  time.Time `json:"recorded_at"`
	Steps       []Step    `json:"steps"`
}

// Step is one thing the client saw.
//
//   - "stream": a whole stream, verbatim. Marks say where in Raw (a byte
//     offset) a snapshot or health answer arrived, so a test can replay
//     events and snapshots in the order the client saw them.
//   - "snapshot": GET /v1/queues, taken while no stream was open.
type Step struct {
	Kind    string          `json:"kind"`
	Raw     string          `json:"raw,omitempty"`
	EndedBy string          `json:"ended_by,omitempty"` // "comment", "connection-closed", "client-closed"
	Marks   []Mark          `json:"marks,omitempty"`
	Queues  json.RawMessage `json:"queues,omitempty"`
	Note    string          `json:"note,omitempty"`
}

// Mark is a response that arrived while a stream was open.
type Mark struct {
	Offset int             `json:"offset"`
	Kind   string          `json:"kind"` // "snapshot", "health", "dead-page" or "requeue"
	Body   json.RawMessage `json:"body"`
	Note   string          `json:"note,omitempty"`
}

func main() {
	flag.Parse()
	if *bin == "" || *loadgen == "" {
		fmt.Fprintln(os.Stderr, "usage: fixtures -bin path/to/relaymq -loadgen path/to/loadgen [-out dir] [-only scenario]")
		os.Exit(2)
	}
	scenarios := []struct {
		name string
		fn   func(context.Context) (*Fixture, error)
	}{
		{"curl-demo", curlDemo},
		{"late-join", lateJoin},
		{"restart-graceful", func(ctx context.Context) (*Fixture, error) { return restart(ctx, "restart-graceful", syscall.SIGTERM) }},
		{"restart-kill9", func(ctx context.Context) (*Fixture, error) { return restart(ctx, "restart-kill9", syscall.SIGKILL) }},
		{"memory-restart", memoryRestart},
		{"dropped", dropped},
		{"dead-letters", deadLetters},
	}
	ctx := context.Background()
	for _, s := range scenarios {
		if *only != "" && *only != s.name {
			continue
		}
		start := time.Now()
		f, err := s.fn(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "fixtures: %s: %v\n", s.name, err)
			os.Exit(1)
		}
		f.Scenario = s.name
		f.RecordedAt = time.Now().UTC().Truncate(time.Second)
		data, _ := json.MarshalIndent(f, "", "  ")
		path := filepath.Join(*outDir, s.name+".json")
		if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "fixtures: %v\n", err)
			os.Exit(1)
		}
		events := 0
		for _, st := range f.Steps {
			events += strings.Count(st.Raw, "\ndata: ") + boolInt(strings.HasPrefix(st.Raw, "data: "))
		}
		fmt.Printf("%-17s %5d events  %7d bytes  %.1fs\n", s.name, events, len(data), time.Since(start).Seconds())
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// --- the broker under test --------------------------------------------------

type broker struct {
	addr    string
	dataDir string // "" means in-memory
	cmd     *exec.Cmd
	log     bytes.Buffer
}

func newBroker(memory bool) (*broker, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	addr := l.Addr().String()
	l.Close()
	b := &broker{addr: addr}
	if !memory {
		dir, err := os.MkdirTemp("", "relaymq-fixture-")
		if err != nil {
			return nil, err
		}
		b.dataDir = dir
	}
	return b, b.start()
}

func (b *broker) url() string { return "http://" + b.addr }

func (b *broker) start() error {
	dir := b.dataDir
	if dir == "" {
		dir = "memory"
	}
	b.cmd = exec.Command(*bin, "--addr", b.addr, "--data-dir", dir)
	b.cmd.Stderr = &b.log
	if err := b.cmd.Start(); err != nil {
		return err
	}
	// Wait for /healthz, never a fixed sleep (LEARNINGS 2026-12-04).
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if res, err := http.Get(b.url() + "/healthz"); err == nil {
			res.Body.Close()
			if res.StatusCode == 200 {
				return nil
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	return fmt.Errorf("broker did not start: %s", b.log.String())
}

func (b *broker) stop(sig syscall.Signal) {
	if b.cmd == nil || b.cmd.Process == nil {
		return
	}
	_ = b.cmd.Process.Signal(sig)
	_ = b.cmd.Wait()
	b.cmd = nil
}

func (b *broker) close() {
	b.stop(syscall.SIGKILL)
	if b.dataDir != "" {
		_ = os.RemoveAll(b.dataDir) // a temp dir this program created
	}
}

// call sends one API request and fails on any status it was not expecting.
func (b *broker) call(method, path, body string, want ...int) ([]byte, error) {
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, _ := http.NewRequest(method, b.url()+path, r)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	for _, w := range want {
		if res.StatusCode == w {
			return data, nil
		}
	}
	return nil, fmt.Errorf("%s %s: got %d, want %v: %s", method, path, res.StatusCode, want, data)
}

func (b *broker) queues() (json.RawMessage, error) {
	data, err := b.call("GET", "/v1/queues", "", 200)
	if err != nil {
		return nil, err
	}
	var v struct {
		Queues json.RawMessage `json:"queues"`
	}
	return v.Queues, json.Unmarshal(data, &v)
}

func (b *broker) health() (json.RawMessage, error) {
	return b.call("GET", "/healthz", "", 200)
}

func (b *broker) load(ctx context.Context, args ...string) error {
	cmd := exec.CommandContext(ctx, *loadgen, append([]string{"-addr", b.url(), "-quiet"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil && ctx.Err() == nil {
		return fmt.Errorf("loadgen: %v: %s", err, out)
	}
	return nil
}

// --- a recording stream -----------------------------------------------------

// stream reads one SSE response and keeps every byte, so a test can feed it
// to the real parser.
type stream struct {
	mu      sync.Mutex
	raw     bytes.Buffer
	marks   []Mark
	endedBy string
	done    chan struct{}
	body    io.ReadCloser
	lastAt  time.Time
}

func openStream(b *broker, query string) (*stream, error) {
	res, err := http.Get(b.url() + "/v1/events" + query)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("stream: %d", res.StatusCode)
	}
	s := &stream{done: make(chan struct{}), body: res.Body, lastAt: time.Now()}
	go s.read(res.Body)
	// The handler subscribes before it writes anything, so the stream is
	// live once its opening block has arrived.
	return s, s.waitFor("connected")
}

func (s *stream) read(r io.Reader) {
	defer close(s.done)
	buf := make([]byte, 32<<10)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			s.mu.Lock()
			s.raw.Write(buf[:n])
			s.lastAt = time.Now()
			s.mu.Unlock()
		}
		if err != nil {
			s.mu.Lock()
			if s.endedBy == "" {
				// The broker's last line explains the end, unless it died
				// without saying anything (kill -9).
				last := lastLine(s.raw.Bytes())
				if bytes.HasPrefix(last, []byte(":")) && !bytes.Equal(last, []byte(": ping")) && !bytes.Equal(last, []byte(": connected")) {
					s.endedBy = "comment"
				} else {
					s.endedBy = "connection-closed"
				}
			}
			s.mu.Unlock()
			return
		}
	}
}

func lastLine(b []byte) []byte {
	b = bytes.TrimRight(b, "\n")
	if i := bytes.LastIndexByte(b, '\n'); i >= 0 {
		return b[i+1:]
	}
	return b
}

func (s *stream) waitFor(sub string) error {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		ok := strings.Contains(s.raw.String(), sub)
		s.mu.Unlock()
		if ok {
			return nil
		}
		time.Sleep(5 * time.Millisecond)
	}
	return fmt.Errorf("stream never showed %q", sub)
}

// mark records that a response arrived now, at the current end of the stream.
func (s *stream) mark(kind string, body json.RawMessage, note string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.marks = append(s.marks, Mark{Offset: s.raw.Len(), Kind: kind, Body: body, Note: note})
}

// quiet waits until no bytes have arrived for d (heartbeats aside, which
// come every 15s and so do not interfere).
func (s *stream) quiet(d time.Duration) {
	for {
		s.mu.Lock()
		idle := time.Since(s.lastAt)
		s.mu.Unlock()
		if idle >= d {
			return
		}
		time.Sleep(d / 4)
	}
}

func (s *stream) close() {
	s.mu.Lock()
	if s.endedBy == "" {
		s.endedBy = "client-closed"
	}
	s.mu.Unlock()
	s.body.Close()
	<-s.done
}

func (s *stream) wait(timeout time.Duration) error {
	select {
	case <-s.done:
		return nil
	case <-time.After(timeout):
		return errors.New("stream did not end")
	}
}

func (s *stream) step(note string) Step {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Step{Kind: "stream", Raw: s.raw.String(), EndedBy: s.endedBy, Marks: s.marks, Note: note}
}

// snapshotInto reads every queue and marks where it arrived in the stream.
func snapshotInto(s *stream, b *broker, note string) error {
	h, err := b.health()
	if err != nil {
		return err
	}
	s.mark("health", h, "")
	q, err := b.queues()
	if err != nil {
		return err
	}
	s.mark("snapshot", q, note)
	return nil
}

// settle waits for the broker to go quiet, then takes the final snapshot and
// checks that nothing arrived after it, so "replaying every event gives
// this snapshot" is a fair claim for the tests to make.
func settle(s *stream, b *broker) error {
	for attempt := 0; attempt < 5; attempt++ {
		s.quiet(1500 * time.Millisecond)
		s.mu.Lock()
		before := s.raw.Len()
		s.mu.Unlock()
		if err := snapshotInto(s, b, "final: every event above is folded into these counts"); err != nil {
			return err
		}
		time.Sleep(300 * time.Millisecond)
		s.mu.Lock()
		after := s.raw.Len()
		if after == before {
			s.mu.Unlock()
			return nil
		}
		s.marks = s.marks[:len(s.marks)-2] // events slipped in: try again
		s.mu.Unlock()
	}
	return errors.New("the broker never went quiet")
}

// --- scenarios --------------------------------------------------------------

func curlDemo(ctx context.Context) (*Fixture, error) {
	b, err := newBroker(false)
	if err != nil {
		return nil, err
	}
	defer b.close()
	s, err := openStream(b, "?include_bodies=true")
	if err != nil {
		return nil, err
	}
	if err := snapshotInto(s, b, "the tab's first snapshot: nothing exists yet"); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "bash", "examples/curl.sh", b.url())
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("curl.sh: %v\n%s", err, out)
	}
	if err := settle(s, b); err != nil {
		return nil, err
	}
	s.close()
	return &Fixture{
		Description: "examples/curl.sh run against a fresh durable broker, watched with include_bodies=true from before the first event: publish, receive, ack, nack with backoff, a lease that expires, a refused late ack, dead-lettering and a requeue.",
		Steps:       []Step{s.step("opened before the demo; snapshot marks show where GET /v1/queues answered")},
	}, nil
}

func lateJoin(ctx context.Context) (*Fixture, error) {
	b, err := newBroker(false)
	if err != nil {
		return nil, err
	}
	defer b.close()
	lctx, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() {
		done <- b.load(lctx, "-queues", "2", "-rate", "300", "-consumers", "6", "-for", "4s", "-nack", "0.1", "-abandon", "0", "-lease-ms", "1000")
	}()
	time.Sleep(1500 * time.Millisecond) // the tab opens while load is already running
	s, err := openStream(b, "")
	if err != nil {
		return nil, err
	}
	// Protocol step 2: the snapshot is read after the stream opened, while
	// events keep arriving, so the stream holds events at or below its seq.
	if err := snapshotInto(s, b, "read while load continues: events before and just after this mark may already be counted"); err != nil {
		return nil, err
	}
	if err := <-done; err != nil {
		return nil, err
	}
	if err := settle(s, b); err != nil {
		return nil, err
	}
	s.close()
	return &Fixture{
		Description: "A tab opening on two busy queues: stream first, then the snapshot, read while ~1,000 events a second keep coming. Events at or below the snapshot's seq must be skipped.",
		Steps:       []Step{s.step("")},
	}, nil
}

func restart(ctx context.Context, name string, sig syscall.Signal) (*Fixture, error) {
	b, err := newBroker(false)
	if err != nil {
		return nil, err
	}
	defer b.close()
	s1, err := openStream(b, "")
	if err != nil {
		return nil, err
	}
	if err := snapshotInto(s1, b, "before anything happens"); err != nil {
		return nil, err
	}
	if _, err := b.call("PUT", "/v1/queues/jobs", `{"lease_ms":60000,"max_attempts":3}`, 201); err != nil {
		return nil, err
	}
	for i := 1; i <= 4; i++ {
		if _, err := b.call("POST", "/v1/queues/jobs/messages", fmt.Sprintf(`{"body":{"job":%d}}`, i), 201); err != nil {
			return nil, err
		}
	}
	// worker-1 takes two leases and finishes one; the other is held across
	// the restart, which the durable broker must keep.
	if _, err := b.call("POST", "/v1/queues/jobs/receive?consumer=worker-1", "", 200); err != nil {
		return nil, err
	}
	if _, err := b.call("POST", "/v1/queues/jobs/receive?consumer=worker-1", "", 200); err != nil {
		return nil, err
	}
	if _, err := b.call("POST", "/v1/queues/jobs/messages/1/ack", `{"consumer":"worker-1"}`, 204); err != nil {
		return nil, err
	}
	s1.quiet(300 * time.Millisecond)

	b.stop(sig)
	if err := s1.wait(5 * time.Second); err != nil {
		return nil, err
	}

	// Something happens while the tab is disconnected? No: the broker is
	// down. The restart replays the log; then the tab reconnects.
	if err := b.start(); err != nil {
		return nil, err
	}
	s2, err := openStream(b, "")
	if err != nil {
		return nil, err
	}
	if err := snapshotInto(s2, b, "after the restart: the held lease and its message survived"); err != nil {
		return nil, err
	}
	if _, err := b.call("POST", "/v1/queues/jobs/messages/2/ack", `{"consumer":"worker-1"}`, 204); err != nil {
		return nil, fmt.Errorf("the lease held across the restart could not be acked: %w", err)
	}
	if _, err := b.call("POST", "/v1/queues/jobs/messages", `{"body":{"job":5}}`, 201); err != nil {
		return nil, err
	}
	if err := settle(s2, b); err != nil {
		return nil, err
	}
	s2.close()

	how := "SIGTERM (a graceful shutdown: the stream's last line says so)"
	if sig == syscall.SIGKILL {
		how = "SIGKILL (a crash: the stream just stops, with no explanation)"
	}
	return &Fixture{
		Description: "A durable broker stopped with " + how + " while worker-1 holds a lease, then restarted on the same data dir. seq carries on; health's started_at changes; the lease survives and is acked after the restart.",
		Steps:       []Step{s1.step("before the restart"), s2.step("after the restart")},
	}, nil
}

func memoryRestart(ctx context.Context) (*Fixture, error) {
	b, err := newBroker(true)
	if err != nil {
		return nil, err
	}
	defer b.close()
	s1, err := openStream(b, "")
	if err != nil {
		return nil, err
	}
	if err := snapshotInto(s1, b, ""); err != nil {
		return nil, err
	}
	for _, q := range []string{"emails", "thumbnails"} {
		for i := 0; i < 3; i++ {
			if _, err := b.call("POST", "/v1/queues/"+q+"/messages", `{"body":"x"}`, 201); err != nil {
				return nil, err
			}
		}
	}
	if _, err := b.call("POST", "/v1/queues/emails/receive?consumer=w1", "", 200); err != nil {
		return nil, err
	}
	s1.quiet(300 * time.Millisecond)
	b.stop(syscall.SIGTERM)
	if err := s1.wait(5 * time.Second); err != nil {
		return nil, err
	}
	if err := b.start(); err != nil {
		return nil, err
	}
	s2, err := openStream(b, "")
	if err != nil {
		return nil, err
	}
	if err := snapshotInto(s2, b, "an in-memory broker came back empty"); err != nil {
		return nil, err
	}
	if _, err := b.call("POST", "/v1/queues/emails/messages", `{"body":"after"}`, 201); err != nil {
		return nil, err
	}
	if err := settle(s2, b); err != nil {
		return nil, err
	}
	s2.close()
	return &Fixture{
		Description: "An in-memory broker (--data-dir memory) with two queues is restarted. It comes back empty, so thumbnails is gone and emails starts again at seq 1: the tab must forget what it saw rather than skip the new events as duplicates.",
		Steps:       []Step{s1.step("before the restart"), s2.step("after the restart")},
	}, nil
}

func dropped(ctx context.Context) (*Fixture, error) {
	b, err := newBroker(false)
	if err != nil {
		return nil, err
	}
	defer b.close()

	// A viewer that stops reading. A tiny receive buffer means the kernel
	// stops accepting bytes after a few KB, so the broker's per-viewer
	// buffer (1024 events) fills quickly instead of after megabytes of
	// socket buffer (LEARNINGS 2026-12-04, "count bytes").
	dialer := net.Dialer{Control: func(network, address string, c syscall.RawConn) error {
		var serr error
		err := c.Control(func(fd uintptr) {
			serr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF, 2048)
		})
		if err != nil {
			return err
		}
		return serr
	}}
	conn, err := dialer.DialContext(ctx, "tcp", b.addr)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	fmt.Fprintf(conn, "GET /v1/events HTTP/1.1\r\nHost: %s\r\nAccept: text/event-stream\r\n\r\n", b.addr)
	br := bufio.NewReaderSize(conn, 512)
	res, err := http.ReadResponse(br, nil)
	if err != nil {
		return nil, err
	}
	// Read the opening block (through the chunked decoder) so we know the
	// subscription exists before the load starts.
	var raw bytes.Buffer
	one := make([]byte, 1)
	for !bytes.HasSuffix(raw.Bytes(), []byte("connected\n\n")) {
		if _, err := res.Body.Read(one); err != nil {
			return nil, fmt.Errorf("reading the opening block: %w", err)
		}
		raw.WriteByte(one[0])
	}

	q, err := b.queues()
	if err != nil {
		return nil, err
	}
	h, err := b.health()
	if err != nil {
		return nil, err
	}
	marks := []Mark{{Offset: raw.Len(), Kind: "health", Body: h}, {Offset: raw.Len(), Kind: "snapshot", Body: q, Note: "taken before the load starts"}}

	// Load while not reading. 4s at ~2,400 events/s is far more than the
	// 1024-event buffer plus a few KB of socket.
	if err := b.load(ctx, "-queues", "2", "-rate", "500", "-consumers", "8", "-for", "4s", "-nack", "0", "-abandon", "0"); err != nil {
		return nil, err
	}

	// Now read everything the broker managed to send before it gave up on us.
	_ = conn.SetReadDeadline(time.Now().Add(20 * time.Second))
	body, _ := io.ReadAll(res.Body)
	raw.Write(body)
	if !bytes.Contains(raw.Bytes(), []byte(": dropped:")) {
		return nil, fmt.Errorf("the broker did not drop the slow viewer (%d bytes read)", raw.Len())
	}
	conn.Close()
	first := Step{Kind: "stream", Raw: raw.String(), EndedBy: "comment", Marks: marks, Note: "the viewer stopped reading during a burst; the broker kept going and cut it off"}

	// The tab reconnects at once and re-reads every queue.
	s2, err := openStream(b, "")
	if err != nil {
		return nil, err
	}
	if err := snapshotInto(s2, b, "after reconnecting: the counts include everything the dropped stream missed"); err != nil {
		return nil, err
	}
	if _, err := b.call("POST", "/v1/queues/load-0/messages", `{"body":"after"}`, 201); err != nil {
		return nil, err
	}
	if err := settle(s2, b); err != nil {
		return nil, err
	}
	s2.close()
	return &Fixture{
		Description: "A viewer that stopped reading during a burst is disconnected by the broker with a ': dropped:' comment, then reconnects and resyncs from a snapshot. Events between the drop and the reconnect are never seen; the snapshot accounts for them.",
		Steps:       []Step{first, s2.step("after reconnecting")},
	}, nil
}

// deadLetters records what the dead-letters tab works from: a queue where
// many messages die, the broker's paged listing of them (without bodies, then
// the first page again with bodies), a requeue, and a second requeue of the
// same message, which the broker refuses because it is no longer dead.
func deadLetters(ctx context.Context) (*Fixture, error) {
	b, err := newBroker(false)
	if err != nil {
		return nil, err
	}
	defer b.close()
	s, err := openStream(b, "?include_bodies=true")
	if err != nil {
		return nil, err
	}
	if err := snapshotInto(s, b, "the tab's first snapshot: nothing exists yet"); err != nil {
		return nil, err
	}
	// Most deliveries fail and each message gets two attempts, so well over
	// one page of messages dies within a few seconds.
	if err := b.load(ctx, "-prefix", "dl", "-queues", "1", "-rate", "150", "-consumers", "8", "-for", "3s",
		"-nack", "0.7", "-abandon", "0", "-max-attempts", "2"); err != nil {
		return nil, err
	}
	if err := settle(s, b); err != nil {
		return nil, err
	}

	type idsPage struct {
		Messages []struct {
			ID uint64 `json:"id"`
		} `json:"messages"`
		NextAfter uint64 `json:"next_after"`
	}
	page := func(query, note string) (idsPage, error) {
		var p idsPage
		data, err := b.call("GET", "/v1/queues/dl-0/dead"+query, "", 200)
		if err != nil {
			return p, err
		}
		s.mark("dead-page", data, query+": "+note)
		return p, json.Unmarshal(data, &p)
	}
	first, err := page("?limit=50", "the first page")
	if err != nil {
		return nil, err
	}
	if first.NextAfter == 0 || len(first.Messages) == 0 {
		return nil, fmt.Errorf("expected more than one page of dead letters, got %d with next_after %d", len(first.Messages), first.NextAfter)
	}
	if _, err := page(fmt.Sprintf("?limit=50&after=%d", first.NextAfter), "the second page"); err != nil {
		return nil, err
	}
	if _, err := page("?limit=50&include_bodies=true", "the first page again, with bodies"); err != nil {
		return nil, err
	}

	id := first.Messages[0].ID
	requeue := func(want int, note string) error {
		path := fmt.Sprintf("/v1/queues/dl-0/dead/%d/requeue", id)
		data, err := b.call("POST", path, "", want)
		if err != nil {
			return err
		}
		body, _ := json.Marshal(map[string]any{"id": id, "status": want, "response": json.RawMessage(orNull(data))})
		s.mark("requeue", body, note)
		return nil
	}
	if err := requeue(204, "requeued: the requeued event follows"); err != nil {
		return nil, err
	}
	if err := requeue(409, "requeued again: refused, it is no longer dead"); err != nil {
		return nil, err
	}
	if err := settle(s, b); err != nil {
		return nil, err
	}
	s.close()
	return &Fixture{
		Description: "A queue where 70% of deliveries are nacked with two attempts each, so over a hundred messages die. Then the broker's dead-letter pages (50 a page, without and with bodies), one requeue, and a second requeue of the same message, refused with 409 not_dead.",
		Steps:       []Step{s.step("dead-page and requeue marks are API answers, placed where they arrived in the stream")},
	}, nil
}

func orNull(b []byte) []byte {
	if len(bytes.TrimSpace(b)) == 0 {
		return []byte("null")
	}
	return b
}
