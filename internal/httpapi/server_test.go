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
)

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

func TestPutQueueCreatesThenReturnsExisting(t *testing.T) {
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

	// Second PUT is create-or-get: 200, and the config must not change.
	status, raw = do(t, srv, "PUT", "/v1/queues/emails", `{"lease_ms":99000,"max_attempts":99}`)
	if status != http.StatusOK {
		t.Fatalf("second PUT status = %d, want 200 (body %s)", status, raw)
	}
	decodeInto(t, raw, &q)
	if q.Config.LeaseMS != 5000 || q.Config.MaxAttempts != 3 {
		t.Errorf("config changed to %+v, want it unchanged at 5000ms / 3", q.Config)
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
		{"delay not implemented", `{"body":1,"delay_ms":1000}`, http.StatusNotImplemented, "not_implemented"},
		{"dedupe not implemented", `{"body":1,"dedupe_key":"k"}`, http.StatusNotImplemented, "not_implemented"},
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

	if status, _ := do(t, srv, "PUT", "/v1/queues/jobs", `{"lease_ms":5000,"max_attempts":5}`); status != http.StatusCreated {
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

func TestNackRequeuesMessage(t *testing.T) {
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
	if q.Stats.Ready != 1 {
		t.Errorf("stats = %+v, want the message back in ready", q.Stats)
	}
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

	if status, _ := do(t, srv, "PUT", "/v1/queues/poison", `{"lease_ms":5000,"max_attempts":2}`); status != http.StatusCreated {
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

func TestExtendIsRoutedButNotImplemented(t *testing.T) {
	srv := newTestServer(t)
	publish(t, srv, "jobs", `1`)
	receive(t, srv, "jobs", "c1", "")

	status, raw := do(t, srv, "POST", "/v1/queues/jobs/messages/1/extend", `{"consumer":"c1"}`)
	if status != http.StatusNotImplemented {
		t.Fatalf("status = %d, want 501 (body %s)", status, raw)
	}
	assertErrorCode(t, raw, "not_implemented")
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
