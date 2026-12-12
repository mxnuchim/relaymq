// Package httpapi serves RelayMQ's JSON API.
//
// Routing uses net/http's method patterns from Go 1.22 ("POST /v1/queues/{name}"),
// so there is no framework and no dependency. Handlers do three things only:
// decode and validate the request, call the broker, and encode the result.
// Every rule about message state lives in internal/queue; every rule about
// concurrency lives in internal/broker.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/mxnuchim/relaymq/internal/broker"
	"github.com/mxnuchim/relaymq/internal/queue"
)

// MaxReceiveWait caps how long a long-poll may hold a connection open. A
// client asking for longer gets this instead of an error, since a capped wait
// still behaves correctly — it just returns 204 sooner.
const MaxReceiveWait = 60 * time.Second

// maxBodyBytes bounds a request body. Without a limit, one client can make the
// server allocate without end.
const maxBodyBytes = 1 << 20 // 1 MiB

// Server holds the API's dependencies.
type Server struct {
	broker *broker.Broker
	log    *slog.Logger

	// streamsDone is closed by CloseStreams to end every open event stream.
	streamsDone chan struct{}
	closeOnce   sync.Once

	// heartbeat is how often an idle stream sends a comment line. Tests
	// shorten it.
	heartbeat time.Duration

	// startedAt is when this server was created, which is when the broker
	// process started. /healthz reports it so a client that reconnects can
	// tell "the broker restarted" from "the network blinked": seq carries on
	// across restarts, so it cannot say.
	startedAt time.Time
}

// New returns an http.Handler serving the API.
func New(b *broker.Broker, log *slog.Logger) *Server {
	if log == nil {
		log = slog.Default()
	}
	return &Server{broker: b, log: log, streamsDone: make(chan struct{}), heartbeat: DefaultHeartbeat, startedAt: time.Now().UTC()}
}

// Handler builds the route table.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /v1/queues", s.handleListQueues)
	mux.HandleFunc("PUT /v1/queues/{name}", s.handlePutQueue)
	mux.HandleFunc("GET /v1/queues/{name}", s.handleGetQueue)
	mux.HandleFunc("DELETE /v1/queues/{name}", s.handleDeleteQueue)
	mux.HandleFunc("POST /v1/queues/{name}/messages", s.handlePublish)
	mux.HandleFunc("POST /v1/queues/{name}/receive", s.handleReceive)
	mux.HandleFunc("POST /v1/queues/{name}/messages/{id}/ack", s.handleAck)
	mux.HandleFunc("POST /v1/queues/{name}/messages/{id}/nack", s.handleNack)
	mux.HandleFunc("POST /v1/queues/{name}/messages/{id}/extend", s.handleExtend)
	mux.HandleFunc("GET /v1/queues/{name}/dead", s.handleListDead)
	mux.HandleFunc("POST /v1/queues/{name}/dead/{id}/requeue", s.handleRequeueDead)
	mux.HandleFunc("GET /v1/events", s.handleEvents)
	mux.HandleFunc("GET /v1/queues/{name}/events", s.handleQueueEvents)

	return mux
}

// ---------------------------------------------------------------------------
// Wire types. These are the API contract, kept separate from the internal
// types on purpose: renaming a Go field must not change the JSON.
// ---------------------------------------------------------------------------

type errorBody struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type queueConfigBody struct {
	LeaseMS     int64 `json:"lease_ms"`
	MaxAttempts int   `json:"max_attempts"`

	// A negative value disables the feature; zero means "use the default".
	BackoffBaseMS  int64 `json:"backoff_base_ms"`
	BackoffMaxMS   int64 `json:"backoff_max_ms"`
	DedupeWindowMS int64 `json:"dedupe_window_ms"`
	RetentionMS    int64 `json:"retention_ms"`
}

type statsBody struct {
	Ready   int `json:"ready"`
	Leased  int `json:"leased"`
	Acked   int `json:"acked"`
	Dead    int `json:"dead"`
	Delayed int `json:"delayed"`
}

type queueBody struct {
	Name   string          `json:"name"`
	Config queueConfigBody `json:"config"`
	Stats  statsBody       `json:"stats"`

	// Seq is the sequence number of the last event these stats include. A
	// client that opens the event stream first and then reads this can skip
	// streamed events with seq <= this.
	Seq uint64 `json:"seq"`
}

type publishRequest struct {
	Body json.RawMessage `json:"body"`

	// DelayMS holds the message back before it can be delivered.
	DelayMS int64 `json:"delay_ms"`

	// DedupeKey makes the publish idempotent for the queue's dedupe window.
	DedupeKey string `json:"dedupe_key"`
}

type publishResponse struct {
	ID queue.MessageID `json:"id"`

	// Deduplicated is present only when it is true, so an ordinary publish
	// response stays exactly {"id": n}.
	Deduplicated bool `json:"deduplicated,omitempty"`
}

// Every time on the wire is UTC. A time read back from the write-ahead log
// is UTC while one read from the live clock is in the server's zone; without
// this, the same field would change format across a restart. The handlers
// call .UTC() where they build these bodies.
type extendResponse struct {
	LeaseDeadline time.Time `json:"lease_deadline"`
}

type deadMessageBody struct {
	ID queue.MessageID `json:"id"`

	// Body is present only when the caller asked for include_bodies.
	Body      json.RawMessage `json:"body,omitempty"`
	Attempts  int             `json:"attempts"`
	Cause     string          `json:"cause"`
	DeadSince time.Time       `json:"dead_since"`
	DedupeKey string          `json:"dedupe_key,omitempty"`
}

type deadPageBody struct {
	Messages []deadMessageBody `json:"messages"`
	Total    int               `json:"total"`

	// NextAfter is the `after` value for the next page. Absent on the last
	// page, which is how a client knows it has seen everything.
	NextAfter queue.MessageID `json:"next_after,omitempty"`
}

type deliveryBody struct {
	ID            queue.MessageID `json:"id"`
	Body          json.RawMessage `json:"body"`
	Attempt       int             `json:"attempt"`
	LeaseDeadline time.Time       `json:"lease_deadline"`
}

type consumerRequest struct {
	Consumer string `json:"consumer"`
}

// ---------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status":     "ok",
		"started_at": s.startedAt.Format(time.RFC3339Nano),
	})
}

func (s *Server) handleListQueues(w http.ResponseWriter, r *http.Request) {
	snaps, err := s.broker.Queues(r.Context())
	if err != nil {
		s.writeError(w, r, err)
		return
	}

	out := make([]queueBody, 0, len(snaps))
	for _, snap := range snaps {
		out = append(out, toQueueBody(snap))
	}
	writeJSON(w, http.StatusOK, map[string]any{"queues": out})
}

func (s *Server) handlePutQueue(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")

	// An empty body is valid here: "create with defaults".
	//
	// On a queue that already exists this reconfigures it, forward-only: the
	// new settings govern decisions made from now on, and nothing already
	// leased or already in backoff is recomputed. 201 means it was created,
	// 200 means it existed and now carries the config in the response.
	var req queueConfigBody
	if err := decodeOptionalJSON(r, &req); err != nil {
		s.writeInvalid(w, r, err.Error())
		return
	}
	if req.LeaseMS < 0 {
		s.writeInvalid(w, r, "lease_ms must not be negative")
		return
	}
	if req.MaxAttempts < 0 {
		s.writeInvalid(w, r, "max_attempts must not be negative")
		return
	}
	if req.BackoffMaxMS < 0 {
		s.writeInvalid(w, r, "backoff_max_ms must not be negative")
		return
	}

	cfg, created, err := s.broker.CreateQueue(name, broker.QueueConfig{
		LeaseTimeout: time.Duration(req.LeaseMS) * time.Millisecond,
		MaxAttempts:  req.MaxAttempts,

		// backoff_base_ms and dedupe_window_ms pass through signed: a negative
		// value is the documented way to switch the feature off.
		BackoffBase:  time.Duration(req.BackoffBaseMS) * time.Millisecond,
		BackoffMax:   time.Duration(req.BackoffMaxMS) * time.Millisecond,
		DedupeWindow: time.Duration(req.DedupeWindowMS) * time.Millisecond,
		Retention:    time.Duration(req.RetentionMS) * time.Millisecond,
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}

	snap, err := s.broker.Snapshot(r.Context(), name)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	snap.Config = cfg // exactly what this request resolved to

	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, toQueueBody(snap))
}

func (s *Server) handleGetQueue(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")

	snap, err := s.broker.Snapshot(r.Context(), name)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toQueueBody(snap))
}

// handleDeleteQueue removes a queue with every message in it. 204 on success,
// 404 if there was no such queue. It is not idempotent in its status code on
// purpose: a second DELETE says 404, so a caller can tell "I deleted it" from
// "it was already gone", while the state afterwards is the same either way.
func (s *Server) handleDeleteQueue(w http.ResponseWriter, r *http.Request) {
	if err := s.broker.DeleteQueue(r.PathValue("name")); err != nil {
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePublish(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")

	var req publishRequest
	if err := decodeJSON(r, &req); err != nil {
		s.writeInvalid(w, r, err.Error())
		return
	}
	if len(req.Body) == 0 {
		s.writeInvalid(w, r, `"body" is required`)
		return
	}
	if req.DelayMS < 0 {
		s.writeInvalid(w, r, "delay_ms must not be negative")
		return
	}

	id, deduped, err := s.broker.PublishWith(r.Context(), name, req.Body, queue.PublishOptions{
		Delay:     time.Duration(req.DelayMS) * time.Millisecond,
		DedupeKey: req.DedupeKey,
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}

	// A deduplicated publish created nothing, so it is 200 (here is the
	// existing message) rather than 201 (a message was created).
	status := http.StatusCreated
	if deduped {
		status = http.StatusOK
	}
	writeJSON(w, status, publishResponse{ID: id, Deduplicated: deduped})
}

func (s *Server) handleReceive(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")

	consumer := r.URL.Query().Get("consumer")
	if consumer == "" {
		s.writeInvalid(w, r, "consumer query parameter is required")
		return
	}

	wait, err := parseWait(r.URL.Query().Get("wait"))
	if err != nil {
		s.writeInvalid(w, r, err.Error())
		return
	}

	d, ok, err := s.broker.ReceiveWait(r.Context(), name, consumer, wait)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if !ok {
		// 204: the request was fine, there is simply nothing to deliver.
		w.WriteHeader(http.StatusNoContent)
		return
	}

	writeJSON(w, http.StatusOK, deliveryBody{
		ID:            d.ID,
		Body:          json.RawMessage(d.Body),
		Attempt:       d.Attempt,
		LeaseDeadline: d.LeaseDeadline.UTC(),
	})
}

func (s *Server) handleAck(w http.ResponseWriter, r *http.Request) {
	s.settle(w, r, s.broker.Ack)
}

func (s *Server) handleNack(w http.ResponseWriter, r *http.Request) {
	s.settle(w, r, s.broker.Nack)
}

// handleExtend is the heartbeat: a handler that is still working says so, and
// its lease is pushed out by another full lease timeout.
func (s *Server) handleExtend(w http.ResponseWriter, r *http.Request) {
	name, id, err := s.messageTarget(r)
	if err != nil {
		s.writeInvalid(w, r, err.Error())
		return
	}

	var req consumerRequest
	if err := decodeJSON(r, &req); err != nil {
		s.writeInvalid(w, r, err.Error())
		return
	}
	if req.Consumer == "" {
		s.writeInvalid(w, r, `"consumer" is required`)
		return
	}

	deadline, err := s.broker.Extend(r.Context(), name, id, req.Consumer)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	// 200 with the new deadline, not 204: the caller needs to know how long it
	// has before the next heartbeat is due.
	writeJSON(w, http.StatusOK, extendResponse{LeaseDeadline: deadline.UTC()})
}

func (s *Server) handleListDead(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")

	query, err := parseDeadQuery(r.URL.Query())
	if err != nil {
		s.writeInvalid(w, r, err.Error())
		return
	}

	page, err := s.broker.DeadMessages(r.Context(), name, query)
	if err != nil {
		s.writeError(w, r, err)
		return
	}

	out := make([]deadMessageBody, 0, len(page.Messages))
	for _, m := range page.Messages {
		out = append(out, deadMessageBody{
			ID:        m.ID,
			Body:      json.RawMessage(m.Body),
			Attempts:  m.Attempts,
			Cause:     m.Cause.String(),
			DeadSince: m.DeadSince.UTC(),
			DedupeKey: m.DedupeKey,
		})
	}
	writeJSON(w, http.StatusOK, deadPageBody{
		Messages:  out,
		Total:     page.Total,
		NextAfter: page.NextAfter,
	})
}

// parseDeadQuery reads the dead-letter paging parameters.
//
// Bodies are opt-in rather than opt-out because the listing is built on the
// goroutine that owns the queue: copying every payload there would block every
// producer and consumer on that queue until it finished.
func parseDeadQuery(values url.Values) (queue.DeadQuery, error) {
	var q queue.DeadQuery

	if raw := values.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return q, fmt.Errorf("limit must be a positive integer, got %q", raw)
		}
		q.Limit = n
	}

	if raw := values.Get("after"); raw != "" {
		n, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			return q, fmt.Errorf("after must be a message id, got %q", raw)
		}
		q.After = queue.MessageID(n)
	}

	include, err := parseIncludeBodies(values.Get("include_bodies"))
	if err != nil {
		return q, err
	}
	q.IncludeBodies = include
	return q, nil
}

// parseIncludeBodies reads the include_bodies flag shared by the dead-letter
// listing and the event streams, so both accept and refuse the same values.
func parseIncludeBodies(raw string) (bool, error) {
	switch raw {
	case "", "false", "0":
		return false, nil
	case "true", "1":
		return true, nil
	default:
		return false, fmt.Errorf("include_bodies must be true or false, got %q", raw)
	}
}

func (s *Server) handleRequeueDead(w http.ResponseWriter, r *http.Request) {
	name, id, err := s.messageTarget(r)
	if err != nil {
		s.writeInvalid(w, r, err.Error())
		return
	}

	if err := s.broker.RequeueDead(r.Context(), name, id); err != nil {
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// settle handles ack and nack, which differ only in which broker call they
// make.
func (s *Server) settle(w http.ResponseWriter, r *http.Request, op func(ctx context.Context, name string, id queue.MessageID, consumer string) error) {
	name, id, err := s.messageTarget(r)
	if err != nil {
		s.writeInvalid(w, r, err.Error())
		return
	}

	var req consumerRequest
	if err := decodeJSON(r, &req); err != nil {
		s.writeInvalid(w, r, err.Error())
		return
	}
	if req.Consumer == "" {
		s.writeInvalid(w, r, `"consumer" is required`)
		return
	}

	if err := op(r.Context(), name, id, req.Consumer); err != nil {
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// messageTarget pulls the queue name and message ID out of the path.
func (s *Server) messageTarget(r *http.Request) (string, queue.MessageID, error) {
	name := r.PathValue("name")
	raw := r.PathValue("id")

	id, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return "", 0, fmt.Errorf("message id %q is not a number", raw)
	}
	if id == 0 {
		return "", 0, errors.New("message id must be greater than zero")
	}
	return name, queue.MessageID(id), nil
}

// ---------------------------------------------------------------------------
// Encoding and error mapping
// ---------------------------------------------------------------------------

func toQueueBody(snap broker.QueueSnapshot) queueBody {
	return queueBody{
		Name: snap.Name,
		Seq:  snap.Seq,
		Config: queueConfigBody{
			LeaseMS:        snap.Config.LeaseTimeout.Milliseconds(),
			MaxAttempts:    snap.Config.MaxAttempts,
			BackoffBaseMS:  snap.Config.BackoffBase.Milliseconds(),
			BackoffMaxMS:   snap.Config.BackoffMax.Milliseconds(),
			DedupeWindowMS: snap.Config.DedupeWindow.Milliseconds(),
			RetentionMS:    snap.Config.Retention.Milliseconds(),
		},
		Stats: statsBody{
			Ready:   snap.Stats.Ready,
			Leased:  snap.Stats.Leased,
			Acked:   snap.Stats.Acked,
			Dead:    snap.Stats.Dead,
			Delayed: snap.Stats.Delayed,
		},
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		// The header is already sent, so there is nothing to report to the
		// client. The connection is broken or the payload is unencodable.
		slog.Default().Debug("relaymq: writing response failed", "error", err)
	}
}

// writeError maps an internal error to a status code and a stable error code.
// This is the single place the mapping lives, so every endpoint answers the
// same way for the same cause.
func (s *Server) writeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, broker.ErrQueueNotFound):
		s.write(w, http.StatusNotFound, "queue_not_found", err)

	case errors.Is(err, queue.ErrNotFound):
		s.write(w, http.StatusNotFound, "message_not_found", err)

	case errors.Is(err, queue.ErrWrongConsumer):
		// 409: the message exists and is leased, just not to this caller. The
		// classic case is a late ack after the lease expired and another
		// consumer took over.
		s.write(w, http.StatusConflict, "wrong_consumer", err)

	case errors.Is(err, queue.ErrNotLeased):
		s.write(w, http.StatusConflict, "not_leased", err)

	case errors.Is(err, queue.ErrNotDead):
		// 409: the message exists, it just is not in a state that can be
		// requeued.
		s.write(w, http.StatusConflict, "not_dead", err)

	case errors.Is(err, broker.ErrInvalidName):
		s.write(w, http.StatusBadRequest, "invalid_request", err)

	case errors.Is(err, broker.ErrShutdown):
		s.write(w, http.StatusServiceUnavailable, "shutting_down", err)

	case errors.Is(err, broker.ErrStorage):
		// 503, not 500: the request was fine and the broker is not buggy,
		// but it cannot make anything durable until it is restarted. The
		// message says so. A producer that sees this must assume its
		// publish may not have happened and retry after the restart.
		s.write(w, http.StatusServiceUnavailable, "storage_unavailable", err)

	case errors.Is(err, r.Context().Err()) && r.Context().Err() != nil:
		// The client went away; no point writing a body it cannot read.
		return

	default:
		s.log.Error("relaymq: unhandled error", "method", r.Method, "path", r.URL.Path, "error", err)
		s.write(w, http.StatusInternalServerError, "internal", errors.New("internal error"))
	}
}

func (s *Server) writeInvalid(w http.ResponseWriter, r *http.Request, msg string) {
	s.write(w, http.StatusBadRequest, "invalid_request", errors.New(msg))
}

func (s *Server) writeNotImplemented(w http.ResponseWriter, r *http.Request, msg string) {
	s.write(w, http.StatusNotImplemented, "not_implemented", errors.New(msg))
}

func (s *Server) write(w http.ResponseWriter, status int, code string, err error) {
	writeJSON(w, status, errorBody{Error: errorDetail{Code: code, Message: err.Error()}})
}

// ---------------------------------------------------------------------------
// Request decoding
// ---------------------------------------------------------------------------

func decodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxBodyBytes))
	// Unknown fields are rejected so a typo like "consumer_id" fails loudly
	// instead of silently sending an empty consumer.
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid JSON body: %w", err)
	}
	return nil
}

// decodeOptionalJSON is decodeJSON for endpoints where no body means
// defaults. An absent body decodes to io.EOF, which is not an error here.
func decodeOptionalJSON(r *http.Request, dst any) error {
	if err := decodeJSON(r, dst); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	return nil
}

func parseWait(raw string) (time.Duration, error) {
	if raw == "" {
		return 0, nil
	}

	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("wait %q is not a duration (try 20s)", raw)
	}
	if d < 0 {
		return 0, errors.New("wait must not be negative")
	}
	if d > MaxReceiveWait {
		d = MaxReceiveWait
	}
	return d, nil
}
