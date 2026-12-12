package httpapi

import (
	"bytes"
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
	"github.com/mxnuchim/relaymq/internal/queue"
)

// queueID converts a decoded JSON id for comparison against the wire type.
func queueID(id int64) queue.MessageID { return queue.MessageID(id) }

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()

	b := broker.New(context.Background(), broker.Options{SweepInterval: 20 * time.Millisecond})
	srv := httptest.NewServer(New(b, discardLogger()).Handler())

	t.Cleanup(func() {
		srv.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := b.Shutdown(ctx); err != nil {
			t.Errorf("broker shutdown: %v", err)
		}
	})
	return srv
}

func discardLogger() *slogLogger { return newDiscardLogger() }

// do performs a request and returns the status and raw body.
func do(t *testing.T, srv *httptest.Server, method, path, body string) (int, []byte) {
	t.Helper()

	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, srv.URL+path, reader)
	if err != nil {
		t.Fatalf("building %s %s: %v", method, path, err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading %s %s: %v", method, path, err)
	}
	return resp.StatusCode, raw
}

func decodeInto(t *testing.T, raw []byte, dst any) {
	t.Helper()
	if err := json.Unmarshal(raw, dst); err != nil {
		t.Fatalf("decoding %s: %v", raw, err)
	}
}

// assertErrorCode checks the error envelope, which every failure shares.
func assertErrorCode(t *testing.T, raw []byte, wantCode string) {
	t.Helper()

	var body errorBody
	decodeInto(t, raw, &body)
	if body.Error.Code != wantCode {
		t.Errorf("error code = %q, want %q (body %s)", body.Error.Code, wantCode, raw)
	}
	if body.Error.Message == "" {
		t.Errorf("error message is empty (body %s)", raw)
	}
}

// publish is a helper for the many tests that need a message in place.
func publish(t *testing.T, srv *httptest.Server, qname, body string) int64 {
	t.Helper()

	status, raw := do(t, srv, "POST", "/v1/queues/"+qname+"/messages", fmt.Sprintf(`{"body":%s}`, body))
	if status != http.StatusCreated {
		t.Fatalf("publish status = %d, want 201 (body %s)", status, raw)
	}
	var out struct {
		ID int64 `json:"id"`
	}
	decodeInto(t, raw, &out)
	return out.ID
}

// receive is a helper that returns the delivery, or nil on 204.
func receive(t *testing.T, srv *httptest.Server, qname, consumer, wait string) *deliveryBody {
	t.Helper()

	path := fmt.Sprintf("/v1/queues/%s/receive?consumer=%s", qname, consumer)
	if wait != "" {
		path += "&wait=" + wait
	}
	status, raw := do(t, srv, "POST", path, "")
	switch status {
	case http.StatusNoContent:
		return nil
	case http.StatusOK:
		var d deliveryBody
		decodeInto(t, raw, &d)
		return &d
	default:
		t.Fatalf("receive status = %d, want 200 or 204 (body %s)", status, raw)
		return nil
	}
}

// ---------------------------------------------------------------------------
// Health
// ---------------------------------------------------------------------------

func TestHealthz(t *testing.T) {
	srv := newTestServer(t)

	status, raw := do(t, srv, "GET", "/healthz", "")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	var body map[string]string
	decodeInto(t, raw, &body)
	if body["status"] != "ok" {
		t.Errorf("body = %s, want status ok", raw)
	}

	// started_at says when the broker process started, in UTC, and stays the
	// same for the life of the process: that is what lets a client detect a
	// restart.
	started, err := time.Parse(time.RFC3339Nano, body["started_at"])
	if err != nil {
		t.Fatalf("started_at = %q, want an RFC 3339 time: %v", body["started_at"], err)
	}
	if started.Location() != time.UTC {
		t.Errorf("started_at = %q, want it in UTC", body["started_at"])
	}
	if age := time.Since(started); age < 0 || age > time.Minute {
		t.Errorf("started_at is %v ago, want within the last minute", age)
	}
	_, again := do(t, srv, "GET", "/healthz", "")
	var second map[string]string
	decodeInto(t, again, &second)
	if second["started_at"] != body["started_at"] {
		t.Errorf("started_at changed between two calls to one server: %q then %q, want it fixed", body["started_at"], second["started_at"])
	}
}

func TestMethodRoutingRejectsWrongMethod(t *testing.T) {
	srv := newTestServer(t)

	// net/http's method patterns answer 405 for a known path with the wrong
	// method, which is what makes the route table worth trusting.
	status, _ := do(t, srv, "POST", "/healthz", "")
	if status != http.StatusMethodNotAllowed {
		t.Errorf("POST /healthz status = %d, want 405", status)
	}
}

// ---------------------------------------------------------------------------
// Queues
// ---------------------------------------------------------------------------

func TestPutQueueCreatesThenReconfigures(t *testing.T) {
	srv := newTestServer(t)

	status, raw := do(t, srv, "PUT", "/v1/queues/emails", `{"lease_ms":5000,"max_attempts":3}`)
	if status != http.StatusCreated {
		t.Fatalf("first PUT status = %d, want 201 (body %s)", status, raw)
	}
	var q queueBody
	decodeInto(t, raw, &q)
	if q.Name != "emails" || q.Config.LeaseMS != 5000 || q.Config.MaxAttempts != 3 {
		t.Errorf("queue = %+v, want emails / 5000ms / 3", q)
	}

	// A second PUT reconfigures: 200 because nothing was created, and the
	// response carries the new config.
	status, raw = do(t, srv, "PUT", "/v1/queues/emails", `{"lease_ms":9000,"max_attempts":9}`)
	if status != http.StatusOK {
		t.Fatalf("second PUT status = %d, want 200 (body %s)", status, raw)
	}
	decodeInto(t, raw, &q)
	if q.Config.LeaseMS != 9000 || q.Config.MaxAttempts != 9 {
		t.Errorf("config = %+v, want it reconfigured to 9000ms / 9", q.Config)
	}

	// And a later GET must agree, rather than reporting a stale copy.
	status, raw = do(t, srv, "GET", "/v1/queues/emails", "")
	if status != http.StatusOK {
		t.Fatalf("GET status = %d, want 200 (body %s)", status, raw)
	}
	decodeInto(t, raw, &q)
	if q.Config.LeaseMS != 9000 || q.Config.MaxAttempts != 9 {
		t.Errorf("GET config = %+v, want 9000ms / 9", q.Config)
	}

	// An omitted field takes its default, exactly as it does at creation.
	status, raw = do(t, srv, "PUT", "/v1/queues/emails", `{"max_attempts":2}`)
	if status != http.StatusOK {
		t.Fatalf("third PUT status = %d, want 200 (body %s)", status, raw)
	}
	decodeInto(t, raw, &q)
	if q.Config.LeaseMS != 30000 || q.Config.MaxAttempts != 2 {
		t.Errorf("config = %+v, want lease_ms back at its 30000 default and max_attempts 2", q.Config)
	}
}

func TestPutQueueWithNoBodyUsesDefaults(t *testing.T) {
	srv := newTestServer(t)

	status, raw := do(t, srv, "PUT", "/v1/queues/plain", "")
	if status != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body %s)", status, raw)
	}
	var q queueBody
	decodeInto(t, raw, &q)
	if q.Config.LeaseMS != 30000 {
		t.Errorf("lease_ms = %d, want the 30000 default", q.Config.LeaseMS)
	}
	if q.Config.MaxAttempts != 5 {
		t.Errorf("max_attempts = %d, want the 5 default", q.Config.MaxAttempts)
	}
}

func TestPutQueueRejectsBadConfig(t *testing.T) {
	srv := newTestServer(t)

	tests := []struct{ name, body string }{
		{"negative lease", `{"lease_ms":-1}`},
		{"negative attempts", `{"max_attempts":-3}`},
		{"malformed json", `{"lease_ms":`},
		{"unknown field", `{"leasems":1000}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			status, raw := do(t, srv, "PUT", "/v1/queues/bad", tc.body)
			if status != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body %s)", status, raw)
			}
			assertErrorCode(t, raw, "invalid_request")
		})
	}
}

func TestGetQueueUnknown(t *testing.T) {
	srv := newTestServer(t)

	status, raw := do(t, srv, "GET", "/v1/queues/ghost", "")
	if status != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", status, raw)
	}
	assertErrorCode(t, raw, "queue_not_found")
}

func TestGetQueueReportsStatsAndConfig(t *testing.T) {
	srv := newTestServer(t)

	publish(t, srv, "jobs", `{"task":"resize"}`)
	publish(t, srv, "jobs", `{"task":"email"}`)
	receive(t, srv, "jobs", "c1", "")

	status, raw := do(t, srv, "GET", "/v1/queues/jobs", "")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", status, raw)
	}
	var q queueBody
	decodeInto(t, raw, &q)
	if q.Stats.Ready != 1 || q.Stats.Leased != 1 {
		t.Errorf("stats = %+v, want 1 ready and 1 leased", q.Stats)
	}
}

func TestListQueues(t *testing.T) {
	srv := newTestServer(t)

	// Empty broker: an empty list, not null, so clients can iterate safely.
	status, raw := do(t, srv, "GET", "/v1/queues", "")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	if !bytes.Contains(raw, []byte(`"queues":[]`)) {
		t.Errorf("empty listing = %s, want an empty array", raw)
	}

	publish(t, srv, "zeta", `1`)
	publish(t, srv, "alpha", `1`)

	status, raw = do(t, srv, "GET", "/v1/queues", "")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	var listing struct {
		Queues []queueBody `json:"queues"`
	}
	decodeInto(t, raw, &listing)
	if len(listing.Queues) != 2 {
		t.Fatalf("got %d queues, want 2 (body %s)", len(listing.Queues), raw)
	}
	if listing.Queues[0].Name != "alpha" || listing.Queues[1].Name != "zeta" {
		t.Errorf("order = %q, %q; want alpha, zeta", listing.Queues[0].Name, listing.Queues[1].Name)
	}
}

// ---------------------------------------------------------------------------
// Publish
// ---------------------------------------------------------------------------

func TestPublishAutoCreatesQueueAndReturnsID(t *testing.T) {
	srv := newTestServer(t)

	first := publish(t, srv, "auto", `{"hello":"world"}`)
	second := publish(t, srv, "auto", `{"hello":"again"}`)
	if first != 1 || second != 2 {
		t.Errorf("ids = %d, %d; want 1, 2", first, second)
	}
}

func TestPublishPreservesArbitraryJSONBodies(t *testing.T) {
	srv := newTestServer(t)

	tests := []struct{ name, body string }{
		{"object", `{"a":1,"b":[true,null,"x"]}`},
		{"array", `[1,2,3]`},
		{"string", `"just a string"`},
		{"number", `42`},
		{"bool", `false`},
		{"null", `null`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			qname := "bodies-" + tc.name
			publish(t, srv, qname, tc.body)

			d := receive(t, srv, qname, "c1", "")
			if d == nil {
				t.Fatal("receive returned 204, want the published message")
			}
			// Compare semantically: whitespace and key order are not the API's
			// promise, the value is.
			var got, want any
			decodeInto(t, d.Body, &got)
			decodeInto(t, []byte(tc.body), &want)
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("body round-tripped as %s, want %s", d.Body, tc.body)
			}
		})
	}
}

func TestPublishRejectsBadRequests(t *testing.T) {
	srv := newTestServer(t)

	tests := []struct {
		name, body string
		wantStatus int
		wantCode   string
	}{
		{"missing body field", `{}`, http.StatusBadRequest, "invalid_request"},
		{"malformed json", `{"body":`, http.StatusBadRequest, "invalid_request"},
		{"unknown field", `{"body":1,"nope":2}`, http.StatusBadRequest, "invalid_request"},
		{"negative delay", `{"body":1,"delay_ms":-5}`, http.StatusBadRequest, "invalid_request"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			status, raw := do(t, srv, "POST", "/v1/queues/q/messages", tc.body)
			if status != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body %s)", status, tc.wantStatus, raw)
			}
			assertErrorCode(t, raw, tc.wantCode)
		})
	}
}

// ---------------------------------------------------------------------------
// Receive
// ---------------------------------------------------------------------------

func TestReceiveReturns204WhenEmpty(t *testing.T) {
	srv := newTestServer(t)
	if status, raw := do(t, srv, "PUT", "/v1/queues/quiet", ""); status != http.StatusCreated {
		t.Fatalf("PUT status = %d (body %s)", status, raw)
	}

	status, raw := do(t, srv, "POST", "/v1/queues/quiet/receive?consumer=c1", "")
	if status != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (body %s)", status, raw)
	}
	if len(raw) != 0 {
		t.Errorf("204 carried a body: %s", raw)
	}
}

func TestReceiveReportsAttemptAndDeadline(t *testing.T) {
	srv := newTestServer(t)

	// Backoff off: this test is about the attempt count and the deadline, so
	// a redelivery should be immediate. Backoff has its own tests below.
	if status, _ := do(t, srv, "PUT", "/v1/queues/jobs", `{"lease_ms":5000,"max_attempts":5,"backoff_base_ms":-1}`); status != http.StatusCreated {
		t.Fatal("PUT failed")
	}
	id := publish(t, srv, "jobs", `"work"`)

	before := time.Now()
	d := receive(t, srv, "jobs", "c1", "")
	if d == nil {
		t.Fatal("receive returned 204")
	}
	if d.ID != 1 || int64(d.ID) != id {
		t.Errorf("id = %d, want %d", d.ID, id)
	}
	if d.Attempt != 1 {
		t.Errorf("attempt = %d, want 1", d.Attempt)
	}
	if d.LeaseDeadline.Before(before.Add(4 * time.Second)) {
		t.Errorf("lease_deadline = %v, want roughly 5s after %v", d.LeaseDeadline, before)
	}

	// Redelivery after a nack reports attempt 2.
	if status, raw := do(t, srv, "POST", "/v1/queues/jobs/messages/1/nack", `{"consumer":"c1"}`); status != http.StatusNoContent {
		t.Fatalf("nack status = %d (body %s)", status, raw)
	}
	again := receive(t, srv, "jobs", "c1", "")
	if again == nil || again.Attempt != 2 {
		t.Errorf("redelivery = %+v, want attempt 2", again)
	}
}

func TestReceiveRequiresConsumer(t *testing.T) {
	srv := newTestServer(t)
	publish(t, srv, "jobs", `1`)

	status, raw := do(t, srv, "POST", "/v1/queues/jobs/receive", "")
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body %s)", status, raw)
	}
	assertErrorCode(t, raw, "invalid_request")
}

func TestReceiveOnUnknownQueue(t *testing.T) {
	srv := newTestServer(t)

	status, raw := do(t, srv, "POST", "/v1/queues/ghost/receive?consumer=c1", "")
	if status != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", status, raw)
	}
	assertErrorCode(t, raw, "queue_not_found")
}

func TestReceiveRejectsBadWait(t *testing.T) {
	srv := newTestServer(t)
	publish(t, srv, "jobs", `1`)

	for _, wait := range []string{"soon", "-5s", "20"} {
		t.Run(wait, func(t *testing.T) {
			status, raw := do(t, srv, "POST", "/v1/queues/jobs/receive?consumer=c1&wait="+wait, "")
			if status != http.StatusBadRequest {
				t.Fatalf("wait=%q status = %d, want 400 (body %s)", wait, status, raw)
			}
			assertErrorCode(t, raw, "invalid_request")
		})
	}
}

// TestLongPollWakesOnPublish is the endpoint that makes a consumer efficient:
// it must return as soon as a message arrives, not when the wait elapses.
func TestLongPollWakesOnPublish(t *testing.T) {
	srv := newTestServer(t)
	if status, _ := do(t, srv, "PUT", "/v1/queues/jobs", ""); status != http.StatusCreated {
		t.Fatal("PUT failed")
	}

	type result struct {
		status  int
		body    []byte
		elapsed time.Duration
	}
	got := make(chan result, 1)

	go func() {
		start := time.Now()
		status, raw := do(t, srv, "POST", "/v1/queues/jobs/receive?consumer=c1&wait=10s", "")
		got <- result{status, raw, time.Since(start)}
	}()

	time.Sleep(100 * time.Millisecond)
	publish(t, srv, "jobs", `{"task":"late"}`)

	select {
	case r := <-got:
		if r.status != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", r.status, r.body)
		}
		var d deliveryBody
		decodeInto(t, r.body, &d)
		if !bytes.Contains(d.Body, []byte("late")) {
			t.Errorf("body = %s, want the late-published message", d.Body)
		}
		if r.elapsed > 5*time.Second {
			t.Errorf("long poll took %v; it should wake on publish, not wait out the timeout", r.elapsed)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("long poll never returned after a publish")
	}
}

func TestLongPollTimesOutWith204(t *testing.T) {
	srv := newTestServer(t)
	if status, _ := do(t, srv, "PUT", "/v1/queues/quiet", ""); status != http.StatusCreated {
		t.Fatal("PUT failed")
	}

	start := time.Now()
	status, raw := do(t, srv, "POST", "/v1/queues/quiet/receive?consumer=c1&wait=200ms", "")
	elapsed := time.Since(start)

	if status != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (body %s)", status, raw)
	}
	if elapsed < 200*time.Millisecond {
		t.Errorf("returned after %v, want it to wait the full 200ms", elapsed)
	}
	if elapsed > 3*time.Second {
		t.Errorf("returned after %v, far past the requested wait", elapsed)
	}
}

func TestLongPollWaitIsCapped(t *testing.T) {
	srv := newTestServer(t)
	publish(t, srv, "jobs", `1`)

	// An absurd wait is clamped to MaxReceiveWait rather than rejected, and
	// since a message is ready it returns at once.
	status, raw := do(t, srv, "POST", "/v1/queues/jobs/receive?consumer=c1&wait=99h", "")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", status, raw)
	}
}

// ---------------------------------------------------------------------------
// Ack, nack, extend
// ---------------------------------------------------------------------------

func TestAckCompletesMessage(t *testing.T) {
	srv := newTestServer(t)
	publish(t, srv, "jobs", `1`)
	receive(t, srv, "jobs", "c1", "")

	status, raw := do(t, srv, "POST", "/v1/queues/jobs/messages/1/ack", `{"consumer":"c1"}`)
	if status != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (body %s)", status, raw)
	}

	_, raw = do(t, srv, "GET", "/v1/queues/jobs", "")
	var q queueBody
	decodeInto(t, raw, &q)
	if q.Stats.Acked != 1 || q.Stats.Leased != 0 {
		t.Errorf("stats = %+v, want 1 acked", q.Stats)
	}
}

// TestNackPutsMessageIntoBackoff is the default behaviour: a nacked message
// waits out a retry delay rather than being handed straight back, so a failing
// dependency gets time to recover.
func TestNackPutsMessageIntoBackoff(t *testing.T) {
	srv := newTestServer(t)
	publish(t, srv, "jobs", `1`)
	receive(t, srv, "jobs", "c1", "")

	status, raw := do(t, srv, "POST", "/v1/queues/jobs/messages/1/nack", `{"consumer":"c1"}`)
	if status != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (body %s)", status, raw)
	}

	_, raw = do(t, srv, "GET", "/v1/queues/jobs", "")
	var q queueBody
	decodeInto(t, raw, &q)
	if q.Stats.Delayed != 1 || q.Stats.Ready != 0 {
		t.Errorf("stats = %+v, want the message delayed in backoff", q.Stats)
	}

	// And it is not deliverable while it waits.
	if d := receive(t, srv, "jobs", "c2", ""); d != nil {
		t.Errorf("a message in backoff was delivered: %+v", d)
	}
}

func TestNackWithBackoffDisabledRequeuesImmediately(t *testing.T) {
	srv := newTestServer(t)
	if status, _ := do(t, srv, "PUT", "/v1/queues/jobs", `{"backoff_base_ms":-1}`); status != http.StatusCreated {
		t.Fatal("PUT failed")
	}
	publish(t, srv, "jobs", `1`)
	receive(t, srv, "jobs", "c1", "")

	if status, raw := do(t, srv, "POST", "/v1/queues/jobs/messages/1/nack", `{"consumer":"c1"}`); status != http.StatusNoContent {
		t.Fatalf("nack status = %d (body %s)", status, raw)
	}

	_, raw := do(t, srv, "GET", "/v1/queues/jobs", "")
	var q queueBody
	decodeInto(t, raw, &q)
	if q.Stats.Ready != 1 {
		t.Errorf("stats = %+v, want the message straight back in ready", q.Stats)
	}
	if d := receive(t, srv, "jobs", "c2", ""); d == nil {
		t.Error("the requeued message was not deliverable")
	}
}

func TestBackoffElapsesAndMessageComesBack(t *testing.T) {
	srv := newTestServer(t)
	// A tiny backoff so the test does not sit out the 1s default.
	if status, _ := do(t, srv, "PUT", "/v1/queues/jobs", `{"backoff_base_ms":20,"backoff_max_ms":20}`); status != http.StatusCreated {
		t.Fatal("PUT failed")
	}
	publish(t, srv, "jobs", `1`)
	receive(t, srv, "jobs", "c1", "")
	if status, _ := do(t, srv, "POST", "/v1/queues/jobs/messages/1/nack", `{"consumer":"c1"}`); status != http.StatusNoContent {
		t.Fatal("nack failed")
	}

	// The broker's own sweep must promote it without anyone asking.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if d := receive(t, srv, "jobs", "c2", ""); d != nil {
			if d.Attempt != 2 {
				t.Errorf("attempt = %d, want 2", d.Attempt)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the message never came back after its backoff elapsed")
}

// TestAckErrorsMapToStatusCodes is the mapping the API contract promises.
func TestAckErrorsMapToStatusCodes(t *testing.T) {
	tests := []struct {
		name       string
		setup      func(t *testing.T, srv *httptest.Server)
		path       string
		body       string
		wantStatus int
		wantCode   string
	}{
		{
			name:       "unknown queue",
			setup:      func(t *testing.T, srv *httptest.Server) {},
			path:       "/v1/queues/ghost/messages/1/ack",
			body:       `{"consumer":"c1"}`,
			wantStatus: http.StatusNotFound,
			wantCode:   "queue_not_found",
		},
		{
			name: "unknown message",
			setup: func(t *testing.T, srv *httptest.Server) {
				publish(t, srv, "jobs", `1`)
			},
			path:       "/v1/queues/jobs/messages/9999/ack",
			body:       `{"consumer":"c1"}`,
			wantStatus: http.StatusNotFound,
			wantCode:   "message_not_found",
		},
		{
			name: "message not leased",
			setup: func(t *testing.T, srv *httptest.Server) {
				publish(t, srv, "jobs", `1`)
			},
			path:       "/v1/queues/jobs/messages/1/ack",
			body:       `{"consumer":"c1"}`,
			wantStatus: http.StatusConflict,
			wantCode:   "not_leased",
		},
		{
			name: "wrong consumer",
			setup: func(t *testing.T, srv *httptest.Server) {
				publish(t, srv, "jobs", `1`)
				receive(t, srv, "jobs", "c1", "")
			},
			path:       "/v1/queues/jobs/messages/1/ack",
			body:       `{"consumer":"someone-else"}`,
			wantStatus: http.StatusConflict,
			wantCode:   "wrong_consumer",
		},
		{
			name: "missing consumer",
			setup: func(t *testing.T, srv *httptest.Server) {
				publish(t, srv, "jobs", `1`)
				receive(t, srv, "jobs", "c1", "")
			},
			path:       "/v1/queues/jobs/messages/1/ack",
			body:       `{}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
		{
			name: "non-numeric id",
			setup: func(t *testing.T, srv *httptest.Server) {
				publish(t, srv, "jobs", `1`)
			},
			path:       "/v1/queues/jobs/messages/abc/ack",
			body:       `{"consumer":"c1"}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
		{
			name: "zero id",
			setup: func(t *testing.T, srv *httptest.Server) {
				publish(t, srv, "jobs", `1`)
			},
			path:       "/v1/queues/jobs/messages/0/ack",
			body:       `{"consumer":"c1"}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := newTestServer(t)
			tc.setup(t, srv)

			status, raw := do(t, srv, "POST", tc.path, tc.body)
			if status != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body %s)", status, tc.wantStatus, raw)
			}
			assertErrorCode(t, raw, tc.wantCode)
		})
	}
}

// TestLateAckAfterLeaseStolenConflicts is the headline semantic: a consumer
// that stalled past its lease must not be able to mark work done that someone
// else has taken over.
func TestLateAckAfterLeaseStolenConflicts(t *testing.T) {
	srv := newTestServer(t)

	if status, _ := do(t, srv, "PUT", "/v1/queues/jobs", `{"lease_ms":50,"max_attempts":5}`); status != http.StatusCreated {
		t.Fatal("PUT failed")
	}
	publish(t, srv, "jobs", `"slow"`)

	if d := receive(t, srv, "jobs", "c1", ""); d == nil {
		t.Fatal("c1 got nothing")
	}

	// Wait for the lease to lapse and the sweeper to reclaim it, then let c2
	// take over.
	var second *deliveryBody
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if second = receive(t, srv, "jobs", "c2", ""); second != nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if second == nil {
		t.Fatal("the expired lease was never redelivered to c2")
	}
	if second.Attempt != 2 {
		t.Errorf("redelivery attempt = %d, want 2", second.Attempt)
	}

	// c1's late ack must be refused.
	status, raw := do(t, srv, "POST", "/v1/queues/jobs/messages/1/ack", `{"consumer":"c1"}`)
	if status != http.StatusConflict {
		t.Fatalf("late ack status = %d, want 409 (body %s)", status, raw)
	}
	assertErrorCode(t, raw, "wrong_consumer")

	// c2 can still finish it.
	if status, raw := do(t, srv, "POST", "/v1/queues/jobs/messages/1/ack", `{"consumer":"c2"}`); status != http.StatusNoContent {
		t.Fatalf("c2 ack status = %d, want 204 (body %s)", status, raw)
	}
}

func TestDeadLetteringThroughTheAPI(t *testing.T) {
	srv := newTestServer(t)

	if status, _ := do(t, srv, "PUT", "/v1/queues/poison", `{"lease_ms":5000,"max_attempts":2,"backoff_base_ms":-1}`); status != http.StatusCreated {
		t.Fatal("PUT failed")
	}
	publish(t, srv, "poison", `"bad job"`)

	for attempt := 1; attempt <= 2; attempt++ {
		d := receive(t, srv, "poison", "c1", "")
		if d == nil {
			t.Fatalf("attempt %d: nothing to receive", attempt)
		}
		if d.Attempt != attempt {
			t.Errorf("attempt = %d, want %d", d.Attempt, attempt)
		}
		if status, raw := do(t, srv, "POST", "/v1/queues/poison/messages/1/nack", `{"consumer":"c1"}`); status != http.StatusNoContent {
			t.Fatalf("nack %d status = %d (body %s)", attempt, status, raw)
		}
	}

	_, raw := do(t, srv, "GET", "/v1/queues/poison", "")
	var q queueBody
	decodeInto(t, raw, &q)
	if q.Stats.Dead != 1 || q.Stats.Ready != 0 {
		t.Errorf("stats = %+v, want the message dead after 2 attempts", q.Stats)
	}

	// A dead message is terminal: it must not be delivered again.
	if d := receive(t, srv, "poison", "c1", ""); d != nil {
		t.Errorf("a dead message was delivered again: %+v", d)
	}
}

func TestExtendPushesTheDeadlineOut(t *testing.T) {
	srv := newTestServer(t)
	if status, _ := do(t, srv, "PUT", "/v1/queues/jobs", `{"lease_ms":30000,"max_attempts":5}`); status != http.StatusCreated {
		t.Fatal("PUT failed")
	}
	publish(t, srv, "jobs", `1`)
	d := receive(t, srv, "jobs", "c1", "")
	if d == nil {
		t.Fatal("receive returned 204")
	}

	status, raw := do(t, srv, "POST", "/v1/queues/jobs/messages/1/extend", `{"consumer":"c1"}`)
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", status, raw)
	}
	var out extendResponse
	decodeInto(t, raw, &out)
	if !out.LeaseDeadline.After(d.LeaseDeadline) {
		t.Errorf("new deadline %v is not after the original %v", out.LeaseDeadline, d.LeaseDeadline)
	}
}

func TestExtendErrorsMapToStatusCodes(t *testing.T) {
	tests := []struct {
		name       string
		setup      func(t *testing.T, srv *httptest.Server)
		path, body string
		wantStatus int
		wantCode   string
	}{
		{
			name:       "unknown queue",
			setup:      func(t *testing.T, srv *httptest.Server) {},
			path:       "/v1/queues/ghost/messages/1/extend",
			body:       `{"consumer":"c1"}`,
			wantStatus: http.StatusNotFound,
			wantCode:   "queue_not_found",
		},
		{
			name:       "not leased",
			setup:      func(t *testing.T, srv *httptest.Server) { publish(t, srv, "jobs", `1`) },
			path:       "/v1/queues/jobs/messages/1/extend",
			body:       `{"consumer":"c1"}`,
			wantStatus: http.StatusConflict,
			wantCode:   "not_leased",
		},
		{
			name: "wrong consumer",
			setup: func(t *testing.T, srv *httptest.Server) {
				publish(t, srv, "jobs", `1`)
				receive(t, srv, "jobs", "c1", "")
			},
			path:       "/v1/queues/jobs/messages/1/extend",
			body:       `{"consumer":"intruder"}`,
			wantStatus: http.StatusConflict,
			wantCode:   "wrong_consumer",
		},
		{
			name: "missing consumer",
			setup: func(t *testing.T, srv *httptest.Server) {
				publish(t, srv, "jobs", `1`)
				receive(t, srv, "jobs", "c1", "")
			},
			path:       "/v1/queues/jobs/messages/1/extend",
			body:       `{}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := newTestServer(t)
			tc.setup(t, srv)
			status, raw := do(t, srv, "POST", tc.path, tc.body)
			if status != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body %s)", status, tc.wantStatus, raw)
			}
			assertErrorCode(t, raw, tc.wantCode)
		})
	}
}

// ---------------------------------------------------------------------------
// Delay and dedupe
// ---------------------------------------------------------------------------

func TestPublishWithDelayIsNotImmediatelyDeliverable(t *testing.T) {
	srv := newTestServer(t)

	status, raw := do(t, srv, "POST", "/v1/queues/later/messages", `{"body":"soon","delay_ms":40}`)
	if status != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body %s)", status, raw)
	}

	_, raw = do(t, srv, "GET", "/v1/queues/later", "")
	var q queueBody
	decodeInto(t, raw, &q)
	if q.Stats.Delayed != 1 || q.Stats.Ready != 0 {
		t.Errorf("stats = %+v, want 1 delayed", q.Stats)
	}
	if d := receive(t, srv, "later", "c1", ""); d != nil {
		t.Errorf("a delayed message was delivered early: %+v", d)
	}

	// It becomes available once the delay elapses.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if d := receive(t, srv, "later", "c1", ""); d != nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the delayed message was never promoted")
}

func TestDedupeReturnsTheOriginalID(t *testing.T) {
	srv := newTestServer(t)

	status, raw := do(t, srv, "POST", "/v1/queues/orders/messages", `{"body":{"charge":1},"dedupe_key":"order-7"}`)
	if status != http.StatusCreated {
		t.Fatalf("first publish status = %d, want 201 (body %s)", status, raw)
	}
	var first publishResponse
	decodeInto(t, raw, &first)
	if first.Deduplicated {
		t.Error("first publish reported deduplicated")
	}

	// The same key again: 200 (nothing created) with the original id.
	status, raw = do(t, srv, "POST", "/v1/queues/orders/messages", `{"body":{"charge":1},"dedupe_key":"order-7"}`)
	if status != http.StatusOK {
		t.Fatalf("second publish status = %d, want 200 (body %s)", status, raw)
	}
	var second publishResponse
	decodeInto(t, raw, &second)
	if !second.Deduplicated {
		t.Error("second publish was not reported as deduplicated")
	}
	if second.ID != first.ID {
		t.Errorf("id = %d, want the original %d", second.ID, first.ID)
	}

	_, raw = do(t, srv, "GET", "/v1/queues/orders", "")
	var q queueBody
	decodeInto(t, raw, &q)
	if q.Stats.Ready != 1 {
		t.Errorf("stats = %+v, want exactly one message enqueued", q.Stats)
	}
}

func TestOrdinaryPublishResponseHasNoDeduplicatedField(t *testing.T) {
	srv := newTestServer(t)

	_, raw := do(t, srv, "POST", "/v1/queues/jobs/messages", `{"body":1}`)
	if bytes.Contains(raw, []byte("deduplicated")) {
		t.Errorf("response = %s, want just an id", raw)
	}
}

// ---------------------------------------------------------------------------
// Dead-letter endpoints
// ---------------------------------------------------------------------------

// killViaAPI drives a message to dead through the API and returns its id.
func killViaAPI(t *testing.T, srv *httptest.Server, qname, body string, maxAttempts int) int64 {
	t.Helper()

	id := publish(t, srv, qname, body)
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		d := receive(t, srv, qname, "killer", "")
		if d == nil {
			t.Fatalf("%s attempt %d: nothing to receive", body, attempt)
		}
		path := fmt.Sprintf("/v1/queues/%s/messages/%d/nack", qname, d.ID)
		if status, raw := do(t, srv, "POST", path, `{"consumer":"killer"}`); status != http.StatusNoContent {
			t.Fatalf("%s nack %d: status %d (body %s)", body, attempt, status, raw)
		}
	}
	return id
}

func TestListDeadMessages(t *testing.T) {
	srv := newTestServer(t)
	if status, _ := do(t, srv, "PUT", "/v1/queues/poison", `{"max_attempts":1,"backoff_base_ms":-1}`); status != http.StatusCreated {
		t.Fatal("PUT failed")
	}

	// Empty to begin with, and an array rather than null.
	status, raw := do(t, srv, "GET", "/v1/queues/poison/dead", "")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", status, raw)
	}
	if !bytes.Contains(raw, []byte(`"messages":[]`)) {
		t.Errorf("empty listing = %s, want an empty array", raw)
	}

	first := killViaAPI(t, srv, "poison", `{"job":"a"}`, 1)
	second := killViaAPI(t, srv, "poison", `{"job":"b"}`, 1)
	publish(t, srv, "poison", `{"job":"alive"}`)

	status, raw = do(t, srv, "GET", "/v1/queues/poison/dead", "")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", status, raw)
	}
	var listing struct {
		Messages []deadMessageBody `json:"messages"`
	}
	decodeInto(t, raw, &listing)
	if len(listing.Messages) != 2 {
		t.Fatalf("listed %d dead messages, want 2 (body %s)", len(listing.Messages), raw)
	}
	if listing.Messages[0].ID != queueID(first) || listing.Messages[1].ID != queueID(second) {
		t.Errorf("ids = %d, %d; want %d, %d", listing.Messages[0].ID, listing.Messages[1].ID, first, second)
	}
	for _, m := range listing.Messages {
		if m.Cause != "nack" {
			t.Errorf("message %d cause = %q, want %q", m.ID, m.Cause, "nack")
		}
		if m.Attempts != 1 {
			t.Errorf("message %d attempts = %d, want 1", m.ID, m.Attempts)
		}
		if m.DeadSince.IsZero() {
			t.Errorf("message %d has no dead_since", m.ID)
		}
	}
	// Bodies are opt-in, so this default listing must not carry them.
	for _, m := range listing.Messages {
		if len(m.Body) != 0 {
			t.Errorf("message %d carried a body (%s) without include_bodies", m.ID, m.Body)
		}
	}

	status, raw = do(t, srv, "GET", "/v1/queues/poison/dead?include_bodies=true", "")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", status, raw)
	}
	decodeInto(t, raw, &listing)
	if len(listing.Messages) != 2 {
		t.Fatalf("listed %d dead messages, want 2 (body %s)", len(listing.Messages), raw)
	}
	if !bytes.Contains(listing.Messages[0].Body, []byte(`"a"`)) {
		t.Errorf("body = %s, want the original payload", listing.Messages[0].Body)
	}
}

func TestListDeadPaginates(t *testing.T) {
	srv := newTestServer(t)
	if status, _ := do(t, srv, "PUT", "/v1/queues/poison", `{"max_attempts":1,"backoff_base_ms":-1}`); status != http.StatusCreated {
		t.Fatal("PUT failed")
	}

	ids := make([]int64, 0, 5)
	for i := 0; i < 5; i++ {
		ids = append(ids, killViaAPI(t, srv, "poison", `{"job":"x"}`, 1))
	}

	var seen []queue.MessageID
	after := ""
	for page := 0; ; page++ {
		if page > 10 {
			t.Fatal("paging did not terminate")
		}
		status, raw := do(t, srv, "GET", "/v1/queues/poison/dead?limit=2"+after, "")
		if status != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", status, raw)
		}
		var got deadPageBody
		decodeInto(t, raw, &got)
		if got.Total != 5 {
			t.Errorf("total = %d, want 5 on every page", got.Total)
		}
		if len(got.Messages) > 2 {
			t.Fatalf("page held %d messages, want at most the limit of 2", len(got.Messages))
		}
		for _, m := range got.Messages {
			seen = append(seen, m.ID)
		}
		if got.NextAfter == 0 {
			break
		}
		after = fmt.Sprintf("&after=%d", got.NextAfter)
	}

	if len(seen) != 5 {
		t.Fatalf("paging returned %d messages in all, want 5", len(seen))
	}
	for i, id := range seen {
		if id != queueID(ids[i]) {
			t.Errorf("message %d of the paged listing = %d, want %d", i, id, ids[i])
		}
	}
}

func TestListDeadRejectsBadPagingParameters(t *testing.T) {
	srv := newTestServer(t)
	if status, _ := do(t, srv, "PUT", "/v1/queues/poison", ""); status != http.StatusCreated {
		t.Fatal("PUT failed")
	}

	for _, q := range []string{"?limit=0", "?limit=-1", "?limit=abc", "?after=nope", "?include_bodies=maybe"} {
		status, raw := do(t, srv, "GET", "/v1/queues/poison/dead"+q, "")
		if status != http.StatusBadRequest {
			t.Errorf("GET %s status = %d, want 400 (body %s)", q, status, raw)
			continue
		}
		assertErrorCode(t, raw, "invalid_request")
	}
}

func TestListDeadOnUnknownQueue(t *testing.T) {
	srv := newTestServer(t)

	status, raw := do(t, srv, "GET", "/v1/queues/ghost/dead", "")
	if status != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", status, raw)
	}
	assertErrorCode(t, raw, "queue_not_found")
}

func TestRequeueDeadMessage(t *testing.T) {
	srv := newTestServer(t)
	if status, _ := do(t, srv, "PUT", "/v1/queues/poison", `{"max_attempts":1,"backoff_base_ms":-1}`); status != http.StatusCreated {
		t.Fatal("PUT failed")
	}
	id := killViaAPI(t, srv, "poison", `{"job":"retry me"}`, 1)

	path := fmt.Sprintf("/v1/queues/poison/dead/%d/requeue", id)
	status, raw := do(t, srv, "POST", path, "")
	if status != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (body %s)", status, raw)
	}

	_, raw = do(t, srv, "GET", "/v1/queues/poison", "")
	var q queueBody
	decodeInto(t, raw, &q)
	if q.Stats.Ready != 1 || q.Stats.Dead != 0 {
		t.Errorf("stats = %+v, want the message back in ready", q.Stats)
	}

	// It is deliverable again, with a fresh attempt count.
	d := receive(t, srv, "poison", "c1", "")
	if d == nil {
		t.Fatal("the requeued message was not deliverable")
	}
	if d.Attempt != 1 {
		t.Errorf("attempt = %d, want 1 after the requeue reset the count", d.Attempt)
	}

	// The dead listing is empty again.
	_, raw = do(t, srv, "GET", "/v1/queues/poison/dead", "")
	if !bytes.Contains(raw, []byte(`"messages":[]`)) {
		t.Errorf("dead listing = %s, want it empty", raw)
	}
}

func TestRequeueErrorsMapToStatusCodes(t *testing.T) {
	tests := []struct {
		name       string
		setup      func(t *testing.T, srv *httptest.Server)
		path       string
		wantStatus int
		wantCode   string
	}{
		{
			name:       "unknown queue",
			setup:      func(t *testing.T, srv *httptest.Server) {},
			path:       "/v1/queues/ghost/dead/1/requeue",
			wantStatus: http.StatusNotFound,
			wantCode:   "queue_not_found",
		},
		{
			name:       "unknown message",
			setup:      func(t *testing.T, srv *httptest.Server) { publish(t, srv, "jobs", `1`) },
			path:       "/v1/queues/jobs/dead/999/requeue",
			wantStatus: http.StatusNotFound,
			wantCode:   "message_not_found",
		},
		{
			name:       "message is not dead",
			setup:      func(t *testing.T, srv *httptest.Server) { publish(t, srv, "jobs", `1`) },
			path:       "/v1/queues/jobs/dead/1/requeue",
			wantStatus: http.StatusConflict,
			wantCode:   "not_dead",
		},
		{
			name:       "non-numeric id",
			setup:      func(t *testing.T, srv *httptest.Server) { publish(t, srv, "jobs", `1`) },
			path:       "/v1/queues/jobs/dead/abc/requeue",
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := newTestServer(t)
			tc.setup(t, srv)
			status, raw := do(t, srv, "POST", tc.path, "")
			if status != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body %s)", status, tc.wantStatus, raw)
			}
			assertErrorCode(t, raw, tc.wantCode)
		})
	}
}

func TestQueueConfigReportsBackoffAndDedupe(t *testing.T) {
	srv := newTestServer(t)

	status, raw := do(t, srv, "PUT", "/v1/queues/tuned",
		`{"lease_ms":1000,"max_attempts":4,"backoff_base_ms":250,"backoff_max_ms":9000,"dedupe_window_ms":60000}`)
	if status != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body %s)", status, raw)
	}

	var q queueBody
	decodeInto(t, raw, &q)
	want := queueConfigBody{
		LeaseMS: 1000, MaxAttempts: 4,
		BackoffBaseMS: 250, BackoffMaxMS: 9000, DedupeWindowMS: 60000,
		RetentionMS: 600000, // the default, since the request did not set it
	}
	if q.Config != want {
		t.Errorf("config = %+v, want %+v", q.Config, want)
	}
}

// ---------------------------------------------------------------------------
// Full flow
// ---------------------------------------------------------------------------

func TestEndToEndPublishReceiveAck(t *testing.T) {
	srv := newTestServer(t)

	if status, _ := do(t, srv, "PUT", "/v1/queues/emails", `{"lease_ms":30000,"max_attempts":5}`); status != http.StatusCreated {
		t.Fatal("PUT failed")
	}

	const total = 5
	for i := 0; i < total; i++ {
		publish(t, srv, "emails", fmt.Sprintf(`{"to":"user%d@example.com"}`, i))
	}

	for i := 0; i < total; i++ {
		d := receive(t, srv, "emails", "worker-1", "1s")
		if d == nil {
			t.Fatalf("message %d: nothing received", i)
		}
		path := fmt.Sprintf("/v1/queues/emails/messages/%d/ack", d.ID)
		if status, raw := do(t, srv, "POST", path, `{"consumer":"worker-1"}`); status != http.StatusNoContent {
			t.Fatalf("ack %d status = %d (body %s)", d.ID, status, raw)
		}
	}

	_, raw := do(t, srv, "GET", "/v1/queues/emails", "")
	var q queueBody
	decodeInto(t, raw, &q)
	if q.Stats.Acked != total {
		t.Errorf("stats = %+v, want %d acked and nothing else", q.Stats, total)
	}
	if q.Stats.Ready != 0 || q.Stats.Leased != 0 || q.Stats.Dead != 0 {
		t.Errorf("stats = %+v, want everything settled", q.Stats)
	}
}

func TestEveryBrokerErrorMapsToItsStatusAndCode(t *testing.T) {
	s := New(nil, discardLogger())

	cases := []struct {
		err        error
		wantStatus int
		wantCode   string
	}{
		{fmt.Errorf("x: %w", broker.ErrQueueNotFound), http.StatusNotFound, "queue_not_found"},
		{fmt.Errorf("x: %w", queue.ErrNotFound), http.StatusNotFound, "message_not_found"},
		{fmt.Errorf("x: %w", queue.ErrWrongConsumer), http.StatusConflict, "wrong_consumer"},
		{fmt.Errorf("x: %w", queue.ErrNotLeased), http.StatusConflict, "not_leased"},
		{fmt.Errorf("x: %w", queue.ErrNotDead), http.StatusConflict, "not_dead"},
		{fmt.Errorf("x: %w", broker.ErrInvalidName), http.StatusBadRequest, "invalid_request"},
		{fmt.Errorf("x: %w", broker.ErrShutdown), http.StatusServiceUnavailable, "shutting_down"},
		{fmt.Errorf("x: %w", broker.ErrStorage), http.StatusServiceUnavailable, "storage_unavailable"},
		{fmt.Errorf("something nobody planned for"), http.StatusInternalServerError, "internal"},
	}
	for _, tc := range cases {
		t.Run(tc.wantCode, func(t *testing.T) {
			rec := httptest.NewRecorder()
			s.writeError(rec, httptest.NewRequest(http.MethodGet, "/", nil), tc.err)

			var body struct {
				Error struct{ Code string } `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("response body %q is not JSON: %v", rec.Body.String(), err)
			}
			if rec.Code != tc.wantStatus || body.Error.Code != tc.wantCode {
				t.Errorf("%v answered %d %q, want %d %q", tc.err, rec.Code, body.Error.Code, tc.wantStatus, tc.wantCode)
			}
		})
	}
}

func TestEveryTimeOnTheWireIsUTC(t *testing.T) {
	// Run the server in a zone that is not UTC, or this test could pass on
	// a UTC machine without the conversion. The tests here are sequential,
	// and Local is swapped before this test's server starts and restored
	// only after it has shut down (cleanups run last-registered first), so
	// nothing reads it concurrently.
	saved := time.Local
	time.Local = time.FixedZone("WAT", 60*60)
	t.Cleanup(func() { time.Local = saved })

	srv := newTestServer(t)
	if status, _ := do(t, srv, "PUT", "/v1/queues/jobs", `{"lease_ms":30000,"max_attempts":1,"backoff_base_ms":-1}`); status != http.StatusCreated {
		t.Fatal("PUT failed")
	}
	publish(t, srv, "jobs", `1`)
	publish(t, srv, "jobs", `2`)

	_, received := do(t, srv, "POST", "/v1/queues/jobs/receive?consumer=c1", "")
	_, extended := do(t, srv, "POST", "/v1/queues/jobs/messages/1/extend", `{"consumer":"c1"}`)
	do(t, srv, "POST", "/v1/queues/jobs/receive?consumer=c2", "")
	do(t, srv, "POST", "/v1/queues/jobs/messages/2/nack", `{"consumer":"c2"}`)
	_, dead := do(t, srv, "GET", "/v1/queues/jobs/dead", "")

	for _, tc := range []struct {
		endpoint, field string
		raw             []byte
	}{
		{"receive", "lease_deadline", received},
		{"extend", "lease_deadline", extended},
		{"dead listing", "dead_since", dead},
	} {
		var generic map[string]any
		decodeInto(t, tc.raw, &generic)
		value := findString(generic, tc.field)
		if !strings.HasSuffix(value, "Z") {
			t.Errorf("%s answered %s = %q, want a UTC time ending in Z (body %s)", tc.endpoint, tc.field, value, tc.raw)
		}
	}
}

// findString returns the first string value stored under key anywhere in a
// decoded JSON document.
func findString(v any, key string) string {
	switch v := v.(type) {
	case map[string]any:
		if s, ok := v[key].(string); ok {
			return s
		}
		for _, child := range v {
			if s := findString(child, key); s != "" {
				return s
			}
		}
	case []any:
		for _, child := range v {
			if s := findString(child, key); s != "" {
				return s
			}
		}
	}
	return ""
}

func TestDeleteQueueRemovesItAndSaysNotFoundTheSecondTime(t *testing.T) {
	srv := newTestServer(t)

	if status, raw := do(t, srv, "POST", "/v1/queues/emails/messages", `{"body":{"to":"ada"}}`); status != http.StatusCreated {
		t.Fatalf("publish status = %d (body %s)", status, raw)
	}

	status, raw := do(t, srv, "DELETE", "/v1/queues/emails", "")
	if status != http.StatusNoContent || len(raw) != 0 {
		t.Fatalf("DELETE = %d %q, want 204 with no body", status, raw)
	}
	if status, _ := do(t, srv, "GET", "/v1/queues/emails", ""); status != http.StatusNotFound {
		t.Errorf("GET after DELETE = %d, want 404", status)
	}
	status, raw = do(t, srv, "DELETE", "/v1/queues/emails", "")
	if status != http.StatusNotFound || !strings.Contains(string(raw), `"queue_not_found"`) {
		t.Errorf("second DELETE = %d %s, want 404 queue_not_found", status, raw)
	}
	status, raw = do(t, srv, "GET", "/v1/queues", "")
	if status != http.StatusOK || strings.Contains(string(raw), "emails") {
		t.Errorf("the queue list after DELETE = %d %s, want it without emails", status, raw)
	}
}
