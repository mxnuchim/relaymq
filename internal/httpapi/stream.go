package httpapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/mxnuchim/relaymq/internal/queue"
)

// Live events over SSE (server-sent events).
//
// SSE is one long-lived HTTP response with Content-Type text/event-stream.
// The server writes blocks of "field: value" lines, each block ended by a
// blank line, and flushes after each one. Browsers read it with the built-in
// EventSource, which reconnects by itself when the stream ends. It is
// one-directional, which is all "show me what the broker is doing" needs, and
// unlike a WebSocket it is plain HTTP with nothing to negotiate.
//
// What a client receives:
//
//	retry: 2000              reconnect 2s after the stream ends
//	: connected              a comment; EventSource ignores comments
//
//	data: {"queue":"jobs","seq":7,"type":"published",...}
//
//	: ping                   every DefaultHeartbeat while nothing happens
//
// Each event is one "data:" line with no "event:" field, so a browser's
// onmessage handler sees every event and switches on the JSON "type". (Named
// SSE events would need an addEventListener per type, and a listener nobody
// registered drops events silently.) There is no "id:" field yet, because
// resuming from a cursor is not built; sending one would make EventSource
// echo it back as Last-Event-ID and imply a promise the server does not keep.

// DefaultHeartbeat is how often an idle stream sends a comment. It keeps
// proxies that close quiet connections from closing this one, and it makes a
// write fail promptly once the client has gone.
const DefaultHeartbeat = 15 * time.Second

// streamWriteTimeout bounds each write to a stream. A client that stops
// reading without closing its connection would otherwise block the handler
// in Write forever, and that handler would then hold the server's graceful
// shutdown open.
const streamWriteTimeout = 10 * time.Second

// eventBody is one event on the wire.
//
// The message is "message_id", not "id": "id" is an SSE protocol field, and in
// an event about a message the bare word would be ambiguous with seq.
type eventBody struct {
	Queue         string          `json:"queue"`
	Seq           uint64          `json:"seq"`
	Type          string          `json:"type"`
	MessageID     queue.MessageID `json:"message_id"`
	Consumer      string          `json:"consumer,omitempty"`
	Attempt       int             `json:"attempt"`
	Cause         string          `json:"cause,omitempty"`
	AvailableAt   *time.Time      `json:"available_at,omitempty"`
	LeaseDeadline *time.Time      `json:"lease_deadline,omitempty"`
	DedupeKey     string          `json:"dedupe_key,omitempty"`

	// Body is present only on published events, and only when the stream
	// was opened with include_bodies=true.
	Body json.RawMessage `json:"body,omitempty"`

	At time.Time `json:"at"`
}

func toEventBody(e queue.Event, includeBodies bool) eventBody {
	out := eventBody{
		Queue:         e.Queue,
		Seq:           e.Seq,
		Type:          e.Type.String(),
		MessageID:     e.MessageID,
		Consumer:      e.ConsumerID,
		Attempt:       e.Attempt,
		AvailableAt:   utcOrNil(e.AvailableAt),
		LeaseDeadline: utcOrNil(e.LeaseDeadline),
		DedupeKey:     e.DedupeKey,
		At:            e.At.UTC(),
	}
	if e.Cause != 0 {
		out.Cause = e.Cause.String()
	}
	if includeBodies && e.Type == queue.EventPublished {
		out.Body = bodyJSON(e.Body)
	}
	return out
}

// bodyJSON returns a body as it was published. Bodies arrive through the API
// as JSON, so they are embedded as JSON; anything else (only possible through
// the Go API) is sent as a JSON string rather than producing an invalid
// document.
func bodyJSON(body string) json.RawMessage {
	if json.Valid([]byte(body)) {
		return json.RawMessage(body)
	}
	quoted, _ := json.Marshal(body)
	return quoted
}

func utcOrNil(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	u := t.UTC()
	return &u
}

// CloseStreams ends every open event stream. Register it with
// http.Server.RegisterOnShutdown: a stream never ends by itself, so without
// this a graceful shutdown would wait out its whole grace period.
func (s *Server) CloseStreams() {
	s.closeOnce.Do(func() { close(s.streamsDone) })
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	s.stream(w, r, "")
}

func (s *Server) handleQueueEvents(w http.ResponseWriter, r *http.Request) {
	s.stream(w, r, r.PathValue("name"))
}

func (s *Server) stream(w http.ResponseWriter, r *http.Request, queueName string) {
	includeBodies, err := parseIncludeBodies(r.URL.Query().Get("include_bodies"))
	if err != nil {
		s.writeInvalid(w, r, err.Error())
		return
	}

	sub, err := s.broker.Subscribe(queueName)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	defer sub.Close()

	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	// Tells nginx-style proxies not to buffer the stream, which would turn
	// "live" into "in batches, eventually".
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	// send writes a block and flushes it within the write timeout. It
	// reports false when the client is gone, which ends the stream.
	send := func(block string) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(streamWriteTimeout))
		if _, err := io.WriteString(w, block); err != nil {
			return false
		}
		return rc.Flush() == nil
	}

	if !send("retry: 2000\n: connected\n\n") {
		return
	}

	heartbeat := time.NewTicker(s.heartbeat)
	defer heartbeat.Stop()

	for {
		select {
		case e, ok := <-sub.Events():
			if !ok {
				if sub.Dropped() {
					send(fmt.Sprintf(": dropped: this stream fell more than %d events behind. Reconnect, then re-read queue state; its seq says which events it already counts.\n\n", cap(sub.Events())))
				} else {
					send(": the broker is shutting down\n\n")
				}
				return
			}
			// Write this event and everything else already waiting, then
			// flush once: a burst costs one flush, not one per event.
			block := dataLine(e, includeBodies)
		more:
			for {
				select {
				case next, ok := <-sub.Events():
					if !ok {
						break more // the outer case reports why on the next loop
					}
					block += dataLine(next, includeBodies)
				default:
					break more
				}
			}
			if !send(block) {
				return
			}

		case <-heartbeat.C:
			if !send(": ping\n\n") {
				return
			}

		case <-s.streamsDone:
			send(": the server is shutting down\n\n")
			return

		case <-r.Context().Done():
			return
		}
	}
}

// dataLine renders one event as an SSE block. json.Marshal emits no newlines
// (an embedded body is compacted too), so the event fits on one data line.
func dataLine(e queue.Event, includeBodies bool) string {
	b, _ := json.Marshal(toEventBody(e, includeBodies))
	return "data: " + string(b) + "\n\n"
}
