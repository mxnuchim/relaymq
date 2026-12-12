package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mxnuchim/relaymq/internal/broker"
)

// streamServer is a test server whose *Server and broker the test can reach,
// to shorten the heartbeat, close streams, or shut the broker down.
type streamServer struct {
	*httptest.Server
	api    *Server
	broker *broker.Broker
}

func newStreamServer(t *testing.T, opts broker.Options, heartbeat time.Duration) *streamServer {
	t.Helper()
	if opts.SweepInterval == 0 {
		opts.SweepInterval = time.Hour
	}
	b := broker.New(context.Background(), opts)
	api := New(b, discardLogger())
	if heartbeat > 0 {
		api.heartbeat = heartbeat
	}
	srv := httptest.NewServer(api.Handler())
	t.Cleanup(func() {
		// Streams first: httptest.Server.Close waits for every handler, and
		// a stream's handler only returns once something ends it.
		api.CloseStreams()
		srv.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = b.Shutdown(ctx) // some tests already shut it down
	})
	return &streamServer{Server: srv, api: api, broker: b}
}

// sseStream reads an event stream block by block in the background, so a
// test can wait for the next block with a timeout instead of hanging.
type sseStream struct {
	resp   *http.Response
	blocks chan string // closed when the stream ends

	// resume, when not yet closed, holds the reader after the opening
	// block: the client stops reading, as a stalled viewer would.
	resume chan struct{}
}

func openStream(t *testing.T, srv *httptest.Server, path string) *sseStream {
	t.Helper()
	s := openPausedStream(t, srv, path)
	close(s.resume)
	if got := s.next(t); got != "retry: 2000\n: connected" {
		t.Fatalf("a new stream opened with %q, want the retry hint and a connected comment", got)
	}
	return s
}

// openPausedStream opens a stream whose client reads nothing past the
// opening block until the test closes resume.
func openPausedStream(t *testing.T, srv *httptest.Server, path string) *sseStream {
	t.Helper()
	resp, err := srv.Client().Get(srv.URL + path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("GET %s = %d, want 200 (body %s)", path, resp.StatusCode, raw)
	}

	s := &sseStream{resp: resp, blocks: make(chan string, 4096), resume: make(chan struct{})}
	go func() {
		defer close(s.blocks)
		r := bufio.NewReader(resp.Body)
		var lines []string
		for first := true; ; {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimSuffix(line, "\n")
			if line == "" {
				s.blocks <- strings.Join(lines, "\n")
				lines = nil
				if first {
					first = false
					<-s.resume
				}
				continue
			}
			lines = append(lines, line)
		}
	}()
	return s
}

// next returns the next block, failing if none arrives within 5 seconds or
// the stream has ended.
func (s *sseStream) next(t *testing.T) string {
	t.Helper()
	select {
	case b, ok := <-s.blocks:
		if !ok {
			t.Fatal("the stream ended, want another block")
		}
		return b
	case <-time.After(5 * time.Second):
		t.Fatal("no block arrived on the stream within 5s")
		return ""
	}
}

// nextEvent skips heartbeats and returns the next event's JSON.
func (s *sseStream) nextEvent(t *testing.T) string {
	t.Helper()
	for {
		b := s.next(t)
		if b == ": ping" {
			continue
		}
		data, ok := strings.CutPrefix(b, "data: ")
		if !ok || strings.Contains(data, "\n") {
			t.Fatalf("got block %q, want exactly one data line", b)
		}
		return data
	}
}

// ended waits for the stream to end and returns the blocks it sent last.
func (s *sseStream) ended(t *testing.T) []string {
	t.Helper()
	var last []string
	timeout := time.After(5 * time.Second)
	for {
		select {
		case b, ok := <-s.blocks:
			if !ok {
				return last
			}
			last = append(last, b)
		case <-timeout:
			t.Fatal("the stream was still open 5s later, want it ended")
		}
	}
}

// wireEvent mirrors eventBody with pointers, so a test can tell "absent"
// from "zero".
type wireEvent struct {
	Queue         string           `json:"queue"`
	Seq           uint64           `json:"seq"`
	Type          string           `json:"type"`
	MessageID     int64            `json:"message_id"`
	Consumer      string           `json:"consumer"`
	Attempt       int              `json:"attempt"`
	Cause         string           `json:"cause"`
	AvailableAt   *string          `json:"available_at"`
	LeaseDeadline *string          `json:"lease_deadline"`
	DedupeKey     string           `json:"dedupe_key"`
	Body          *json.RawMessage `json:"body"`
	At            string           `json:"at"`
}

func decodeEvent(t *testing.T, data string) wireEvent {
	t.Helper()
	var e wireEvent
	decodeInto(t, []byte(data), &e)
	return e
}

func TestStreamSendsEachEventAsOneDataLineWithItsFields(t *testing.T) {
	srv := newStreamServer(t, broker.Options{}, 0)
	s := openStream(t, srv.Server, "/v1/events")

	for header, want := range map[string]string{
		"Content-Type":      "text/event-stream",
		"Cache-Control":     "no-cache",
		"X-Accel-Buffering": "no",
	} {
		if got := s.resp.Header.Get(header); got != want {
			t.Errorf("header %s = %q, want %q", header, got, want)
		}
	}

	id := publish(t, srv.Server, "jobs", `{"n":1}`)
	if d := receive(t, srv.Server, "jobs", "w1", ""); d == nil {
		t.Fatal("receive returned nothing, want the message just published")
	}
	if status, raw := do(t, srv.Server, "POST", fmt.Sprintf("/v1/queues/jobs/messages/%d/ack", id), `{"consumer":"w1"}`); status != http.StatusNoContent {
		t.Fatalf("ack = %d, want 204 (body %s)", status, raw)
	}

	published := s.nextEvent(t)
	received := decodeEvent(t, s.nextEvent(t))
	acked := decodeEvent(t, s.nextEvent(t))

	if strings.Contains(published, `"body"`) || strings.Contains(published, `"id"`) {
		t.Errorf("published event %s carries a body or a bare id, want neither without include_bodies", published)
	}
	p := decodeEvent(t, published)
	if p.Queue != "jobs" || p.Seq != 1 || p.Type != "published" || p.MessageID != id || p.Attempt != 0 {
		t.Errorf("published event = %+v, want queue jobs, seq 1, type published, message_id %d, attempt 0", p, id)
	}
	if received.Seq != 2 || received.Type != "received" || received.Consumer != "w1" || received.Attempt != 1 {
		t.Errorf("received event = %+v, want seq 2 by consumer w1 on attempt 1", received)
	}
	if received.LeaseDeadline == nil || !strings.HasSuffix(*received.LeaseDeadline, "Z") {
		t.Errorf("received event lease_deadline = %v, want a UTC time so a viewer can count it down", received.LeaseDeadline)
	}
	if acked.Seq != 3 || acked.Type != "acked" || acked.LeaseDeadline != nil {
		t.Errorf("acked event = %+v, want seq 3, type acked, and no lease_deadline", acked)
	}
	for _, e := range []wireEvent{p, received, acked} {
		if !strings.HasSuffix(e.At, "Z") {
			t.Errorf("%s event at = %q, want a UTC time", e.Type, e.At)
		}
	}
}

func TestAQueueStreamCarriesOnlyThatQueue(t *testing.T) {
	srv := newStreamServer(t, broker.Options{}, 0)
	jobs := openStream(t, srv.Server, "/v1/queues/jobs/events")
	all := openStream(t, srv.Server, "/v1/events")

	publish(t, srv.Server, "other", `1`)
	publish(t, srv.Server, "jobs", `2`)

	if e := decodeEvent(t, jobs.nextEvent(t)); e.Queue != "jobs" {
		t.Errorf("the jobs stream's first event is from queue %q, want jobs: other queues stay off it", e.Queue)
	}
	first, second := decodeEvent(t, all.nextEvent(t)), decodeEvent(t, all.nextEvent(t))
	if first.Queue != "other" || second.Queue != "jobs" {
		t.Errorf("the all-queues stream delivered %q then %q, want other then jobs", first.Queue, second.Queue)
	}
}

func TestIncludeBodiesAddsThePublishedBodyOnOneLine(t *testing.T) {
	srv := newStreamServer(t, broker.Options{}, 0)
	s := openStream(t, srv.Server, "/v1/events?include_bodies=true")

	// Pretty-printed on purpose: a newline inside a data line would split
	// the event in two.
	publish(t, srv.Server, "jobs", "{\n  \"task\": \"resize\",\n  \"size\": [1, 2]\n}")
	receive(t, srv.Server, "jobs", "w1", "")

	p := decodeEvent(t, s.nextEvent(t))
	if p.Body == nil || string(*p.Body) != `{"task":"resize","size":[1,2]}` {
		t.Errorf("published event body = %s, want the published JSON, compacted", deref(p.Body))
	}
	if r := decodeEvent(t, s.nextEvent(t)); r.Body != nil {
		t.Errorf("received event body = %s, want none: only published events carry the body", *r.Body)
	}
}

func deref(r *json.RawMessage) string {
	if r == nil {
		return "<absent>"
	}
	return string(*r)
}

func TestAStreamRequestIsValidatedBeforeItOpens(t *testing.T) {
	srv := newStreamServer(t, broker.Options{}, 0)
	long := strings.Repeat("q", broker.MaxQueueNameLength+1)
	cases := []struct{ name, path string }{
		{"include_bodies that is not a boolean", "/v1/events?include_bodies=maybe"},
		{"a queue name over the length limit", "/v1/queues/" + long + "/events"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, raw := do(t, srv.Server, "GET", tc.path, "")
			if status != http.StatusBadRequest {
				t.Fatalf("GET with %s = %d, want 400 (body %s)", tc.name, status, raw)
			}
			assertErrorCode(t, raw, "invalid_request")
		})
	}
}

func TestAnIdleStreamSendsHeartbeats(t *testing.T) {
	srv := newStreamServer(t, broker.Options{}, 10*time.Millisecond)
	s := openStream(t, srv.Server, "/v1/events")
	for i := 0; i < 2; i++ {
		if got := s.next(t); got != ": ping" {
			t.Fatalf("an idle stream sent %q, want a \": ping\" comment", got)
		}
	}
}

func TestAStreamEndsWithTheReason(t *testing.T) {
	cases := []struct {
		name string
		opts broker.Options
		end  func(t *testing.T, srv *streamServer)
		want string
	}{
		{
			name: "the HTTP server is shutting down",
			end:  func(t *testing.T, srv *streamServer) { srv.api.CloseStreams() },
			want: ": the server is shutting down",
		},
		{
			name: "the broker is shutting down",
			end: func(t *testing.T, srv *streamServer) {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if err := srv.broker.Shutdown(ctx); err != nil {
					t.Fatal(err)
				}
			},
			want: ": the broker is shutting down",
		},
		{
			// The client stops reading. Large bodies fill the socket
			// buffers, so the handler blocks writing, so its 2-event buffer
			// overflows while publishes carry on. 24 x 900 KiB (about 21 MiB)
			// is well past the loopback socket buffers on macOS and Linux;
			// 16 was enough locally, but with little margin.
			name: "the viewer fell behind",
			opts: broker.Options{SubscriberBuffer: 2},
			end: func(t *testing.T, srv *streamServer) {
				big := `"` + strings.Repeat("x", 900<<10) + `"`
				for i := 0; i < 24; i++ {
					publish(t, srv.Server, "jobs", big)
				}
			},
			want: ": dropped: this stream fell more than 2 events behind. Reconnect, then re-read queue state; its seq says which events it already counts.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newStreamServer(t, tc.opts, 0)
			s := openPausedStream(t, srv.Server, "/v1/events?include_bodies=true")
			if got := s.next(t); got != "retry: 2000\n: connected" {
				t.Fatalf("a new stream opened with %q, want the retry hint and a connected comment", got)
			}
			tc.end(t, srv)
			close(s.resume)
			last := s.ended(t)
			if len(last) == 0 || last[len(last)-1] != tc.want {
				t.Errorf("when %s the stream's last block was %q, want %q", tc.name, lastOf(last), tc.want)
			}
		})
	}
}

func lastOf(blocks []string) string {
	if len(blocks) == 0 {
		return "<nothing>"
	}
	b := blocks[len(blocks)-1]
	if len(b) > 120 {
		b = b[:120] + "..."
	}
	return b
}

func TestQueueResponsesReportTheirSeq(t *testing.T) {
	srv := newStreamServer(t, broker.Options{}, 0)
	publish(t, srv.Server, "jobs", `1`)
	publish(t, srv.Server, "jobs", `2`)

	var got queueBody
	_, raw := do(t, srv.Server, "GET", "/v1/queues/jobs", "")
	decodeInto(t, raw, &got)
	if got.Seq != 2 {
		t.Errorf("GET queue seq = %d, want 2 after two publishes", got.Seq)
	}

	_, raw = do(t, srv.Server, "PUT", "/v1/queues/jobs", `{"max_attempts":4}`)
	decodeInto(t, raw, &got)
	if got.Seq != 2 {
		t.Errorf("PUT queue seq = %d, want 2: reconfiguring is not a message event", got.Seq)
	}

	var list struct {
		Queues []queueBody `json:"queues"`
	}
	_, raw = do(t, srv.Server, "GET", "/v1/queues", "")
	decodeInto(t, raw, &list)
	if len(list.Queues) != 1 || list.Queues[0].Seq != 2 {
		t.Errorf("queue listing = %+v, want jobs at seq 2", list.Queues)
	}
}

func TestTheStreamSaysWhenAQueueIsDeleted(t *testing.T) {
	srv := newStreamServer(t, broker.Options{}, 0)
	s := openStream(t, srv.Server, "/v1/events")

	if _, err := srv.broker.Publish(context.Background(), "jobs", []byte(`1`)); err != nil {
		t.Fatal(err)
	}
	s.nextEvent(t) // published, seq 1

	if err := srv.broker.DeleteQueue("jobs"); err != nil {
		t.Fatal(err)
	}
	var e wireEvent
	if err := json.Unmarshal([]byte(s.nextEvent(t)), &e); err != nil {
		t.Fatal(err)
	}
	if e.Type != "queue_deleted" || e.Queue != "jobs" || e.Seq != 2 {
		t.Errorf("got %s on %q at seq %d, want queue_deleted on jobs at seq 2", e.Type, e.Queue, e.Seq)
	}
	if e.Cause != "" || e.AvailableAt != nil || e.LeaseDeadline != nil {
		t.Errorf("queue_deleted carries message fields: %+v", e)
	}
}
