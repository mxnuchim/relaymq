package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mxnuchim/relaymq/internal/broker"
	"github.com/mxnuchim/relaymq/internal/httpapi"
	"github.com/mxnuchim/relaymq/internal/ui"
)

// client is used for every request in these tests. Keep-alives are off
// because the default Transport can dial a spare connection while it waits
// for an idle one and then park it unused; the server sees that connection
// as StateNew, and http.Server.Shutdown waits up to 5 seconds for a StateNew
// connection before treating it as idle. That made a restart test take
// 0.07s or 5.9s at random (LEARNINGS 2026-12-04).
var client = &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}

// noEnv is an environment with nothing in it.
func noEnv(string) string { return "" }

// tempDataDir is an environment whose only setting is a fresh data dir, so a
// test that starts the broker never writes ./relaymq-data into the package.
func tempDataDir(t *testing.T) func(string) string {
	return envWith(map[string]string{"RELAYMQ_DATA_DIR": t.TempDir()})
}

func envWith(pairs map[string]string) func(string) string {
	return func(key string) string { return pairs[key] }
}

func TestVersionSubcommand(t *testing.T) {
	var stdout, stderr strings.Builder

	code := run(context.Background(), []string{"version"}, noEnv, &stdout, &stderr)

	if code != exitOK {
		t.Errorf("exit code = %d, want %d", code, exitOK)
	}
	if got := stdout.String(); got != "relaymq "+version+"\n" {
		t.Errorf("stdout = %q, want the version line", got)
	}
	if got := stderr.String(); got != "" {
		t.Errorf("stderr = %q, want nothing", got)
	}
}

func TestUsageErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"unknown subcommand", []string{"bogus"}},
		{"unknown flag", []string{"--nope"}},
		{"help", []string{"--help"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr strings.Builder

			code := run(context.Background(), tc.args, noEnv, &stdout, &stderr)

			if code != exitUsage {
				t.Errorf("exit code = %d, want %d", code, exitUsage)
			}
			if stdout.String() != "" {
				t.Errorf("stdout = %q, want nothing: diagnostics belong on stderr", stdout.String())
			}
			if !strings.Contains(stderr.String(), "Usage:") {
				t.Errorf("stderr = %q, want it to include the usage text", stderr.String())
			}
		})
	}
}

// The precedence rule is small enough to state in one table, and easy enough
// to get backwards that it is worth pinning down.
func TestAddrPrecedence(t *testing.T) {
	tests := []struct {
		name   string
		args   []string
		env    map[string]string
		want   string
		wantOK bool
	}{
		{"nothing set", nil, nil, DefaultAddr, true},
		{"env only", nil, map[string]string{"RELAYMQ_ADDR": ":9000"}, ":9000", true},
		{"flag only", []string{"--addr", ":9100"}, nil, ":9100", true},
		{"flag beats env", []string{"--addr", ":9100"}, map[string]string{"RELAYMQ_ADDR": ":9000"}, ":9100", true},
		{"empty env falls through", nil, map[string]string{"RELAYMQ_ADDR": ""}, DefaultAddr, true},
		{"equals form", []string{"--addr=:9200"}, nil, ":9200", true},
		{"single dash", []string{"-addr", ":9300"}, nil, ":9300", true},
		{"stray argument", []string{"extra"}, nil, "", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveConfig(tc.args, envWith(tc.env), io.Discard)

			if (err == nil) != tc.wantOK {
				t.Fatalf("error = %v, wantOK = %v", err, tc.wantOK)
			}
			if tc.wantOK && got.addr != tc.want {
				t.Errorf("addr = %q, want %q", got.addr, tc.want)
			}
		})
	}
}

func TestDataDirPrecedence(t *testing.T) {
	tests := []struct {
		name   string
		args   []string
		env    map[string]string
		want   string // "" means in-memory
		wantOK bool
	}{
		{"nothing set is durable at the default path", nil, nil, DefaultDataDir, true},
		{"env only", nil, map[string]string{"RELAYMQ_DATA_DIR": "/var/lib/rmq"}, "/var/lib/rmq", true},
		{"flag only", []string{"--data-dir", "/srv/rmq"}, nil, "/srv/rmq", true},
		{"flag beats env", []string{"--data-dir", "/srv/rmq"}, map[string]string{"RELAYMQ_DATA_DIR": "/var/lib/rmq"}, "/srv/rmq", true},
		{"empty env falls through to the default", nil, map[string]string{"RELAYMQ_DATA_DIR": ""}, DefaultDataDir, true},
		{"memory as a flag turns persistence off", []string{"--data-dir=memory"}, nil, "", true},
		{"memory in the env turns persistence off", nil, map[string]string{"RELAYMQ_DATA_DIR": "memory"}, "", true},
		{"an explicitly empty flag is refused", []string{"--data-dir="}, nil, "", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveConfig(tc.args, envWith(tc.env), io.Discard)

			if (err == nil) != tc.wantOK {
				t.Fatalf("error = %v, wantOK = %v", err, tc.wantOK)
			}
			if tc.wantOK && got.dataDir != tc.want {
				t.Errorf("data dir = %q, want %q", got.dataDir, tc.want)
			}
		})
	}
}

// TestMessagesSurviveARestartOnlyWithADataDir runs the binary twice over the
// same data dir: publish in the first run, stop it, receive in the second.
func TestMessagesSurviveARestartOnlyWithADataDir(t *testing.T) {
	tests := []struct {
		name         string
		dataDir      func(t *testing.T) string
		wantSurvives bool
	}{
		{"with a data dir", func(t *testing.T) string { return t.TempDir() }, true},
		{"in memory", func(*testing.T) string { return InMemory }, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := envWith(map[string]string{"RELAYMQ_DATA_DIR": tc.dataDir(t)})

			first := startBroker(t, env)
			post(t, "http://"+first.addr+"/v1/queues/jobs/messages", `{"body":{"job":"survive"}}`)
			first.stop(t)

			second := startBroker(t, env)
			defer second.stop(t)
			resp, err := client.Post("http://"+second.addr+"/v1/queues/jobs/receive?consumer=c1", "application/json", nil)
			if err != nil {
				t.Fatalf("receive: %v", err)
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()

			survived := resp.StatusCode == http.StatusOK && strings.Contains(string(body), `"survive"`)
			if survived != tc.wantSurvives {
				t.Errorf("after a restart, receive answered %d %s; message survived = %v, want %v", resp.StatusCode, body, survived, tc.wantSurvives)
			}
		})
	}
}

func TestADamagedDataDirStopsTheBrokerBeforeItListens(t *testing.T) {
	dir := t.TempDir()
	queueDir := filepath.Join(dir, "queues", fmt.Sprintf("%x", "jobs"))
	if err := os.MkdirAll(queueDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(queueDir, "0000000000000000.wal"), []byte("not a wal at all"), 0o644); err != nil {
		t.Fatal(err)
	}

	addr := freeAddr(t)
	var stdout, stderr strings.Builder
	code := run(context.Background(), []string{"--addr", addr}, envWith(map[string]string{"RELAYMQ_DATA_DIR": dir}), &stdout, &stderr)

	if code != exitError {
		t.Errorf("exit code = %d, want %d", code, exitError)
	}
	for _, want := range []string{`queue "jobs"`, "corrupt", "left exactly as found"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr does not mention %q:\n%s", want, stderr.String())
		}
	}
	if _, err := client.Get("http://" + addr + "/healthz"); err == nil {
		t.Error("the broker is listening despite refusing its data dir")
	}
}

func TestListenFailureExitsWithAnError(t *testing.T) {
	// Hold the port so the broker cannot have it.
	blocker, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer blocker.Close()

	var stdout, stderr strings.Builder
	code := run(context.Background(), []string{"--addr", blocker.Addr().String()}, tempDataDir(t), &stdout, &stderr)

	if code != exitError {
		t.Errorf("exit code = %d, want %d", code, exitError)
	}
	if !strings.Contains(stderr.String(), "listen on") {
		t.Errorf("stderr = %q, want it to say which address failed", stderr.String())
	}
	if strings.Contains(stderr.String(), "listening") {
		t.Errorf("stderr = %q: it claimed to be listening on a port it never got", stderr.String())
	}
}

// The whole lifecycle in one test: it serves, it answers, and cancelling the
// shutdown signal brings it down cleanly in the right order.
func TestServesThenShutsDownCleanly(t *testing.T) {
	addr := freeAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var (
		mu     sync.Mutex
		stderr strings.Builder
		stdout strings.Builder
		code   int
	)
	done := make(chan struct{})
	go func() {
		defer close(done)
		code = run(ctx, []string{"--addr", addr}, tempDataDir(t), &stdout, &lockedWriter{mu: &mu, w: &stderr})
	}()

	// Publish a message so the shutdown has a live queue goroutine to stop.
	waitForHealth(t, addr)
	post(t, "http://"+addr+"/v1/queues/jobs/messages", `{"body":{"x":1}}`)

	cancel()

	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("run did not return after the shutdown signal")
	}

	if code != exitOK {
		t.Errorf("exit code = %d, want %d", code, exitOK)
	}

	mu.Lock()
	logs := stderr.String()
	mu.Unlock()

	for _, want := range []string{"relaymq listening", "relaymq shutting down", "relaymq stopped"} {
		if !strings.Contains(logs, want) {
			t.Errorf("logs are missing %q\n%s", want, logs)
		}
	}
	if strings.Index(logs, "shutting down") > strings.Index(logs, "stopped") {
		t.Error("logged 'stopped' before 'shutting down'")
	}

	// The listener must really be gone, not just reported closed.
	if _, err := client.Get("http://" + addr + "/healthz"); err == nil {
		t.Error("the server still answers after shutdown")
	}
}

// lockedWriter serialises writes, because the slog handler writes from the
// serving goroutine while the test reads. Without it, -race would flag the
// test itself rather than the code under test.
type lockedWriter struct {
	mu *sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// freeAddr asks the OS for a port and immediately gives it back. Something
// else could claim it in between; nothing in the standard library lets a
// server be handed an already-open listener, so this is the usual trade.
func freeAddr(t *testing.T) string {
	t.Helper()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return addr
}

func waitForHealth(t *testing.T, addr string) {
	t.Helper()

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := client.Get("http://" + addr + "/healthz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the broker never became healthy on %s", addr)
}

func post(t *testing.T, url, body string) {
	t.Helper()

	resp, err := client.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("POST %s status = %d, want 201 (%s)", url, resp.StatusCode, raw)
	}
}

// runningBroker is a broker started by run() on its own goroutine.
type runningBroker struct {
	addr   string
	cancel context.CancelFunc
	done   chan int
}

func startBroker(t *testing.T, env func(string) string) *runningBroker {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	rb := &runningBroker{addr: freeAddr(t), cancel: cancel, done: make(chan int, 1)}
	go func() {
		rb.done <- run(ctx, []string{"--addr", rb.addr}, env, io.Discard, io.Discard)
	}()
	waitForHealth(t, rb.addr)
	return rb
}

func (rb *runningBroker) stop(t *testing.T) {
	t.Helper()
	rb.cancel()
	select {
	case code := <-rb.done:
		if code != exitOK {
			t.Errorf("broker exit code = %d, want %d", code, exitOK)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("broker did not stop")
	}
}

// An open event stream never ends by itself. Without CloseStreams registered
// on the HTTP server, shutdown would wait out its whole 10s grace period and
// then exit with an error.
func TestShutdownIsPromptWithAnEventStreamOpen(t *testing.T) {
	rb := startBroker(t, tempDataDir(t))

	resp, err := client.Get("http://" + rb.addr + "/v1/events")
	if err != nil {
		t.Fatalf("opening the event stream: %v", err)
	}
	defer resp.Body.Close()
	// Read the opening comment, so the handler is surely running.
	if _, err := resp.Body.Read(make([]byte, 64)); err != nil {
		t.Fatalf("reading the stream's opening: %v", err)
	}

	start := time.Now()
	rb.stop(t)
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("shutdown with a stream open took %v, want well under the %v grace period", took, shutdownGrace)
	}

	rest, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(rest), ": the server is shutting down") {
		t.Errorf("the stream ended with %q, want it to say the server is shutting down", rest)
	}
}

// The UI and the API share one origin. Each path must reach the right one: the
// app at "/", the API everywhere under /v1 and at /healthz, and never the
// app's HTML in answer to a mistyped API path.
func TestRoutesSendEachPathToTheAPIOrTheUI(t *testing.T) {
	ctx := context.Background()
	b := broker.New(ctx, broker.Options{})
	t.Cleanup(func() { _ = b.Shutdown(context.Background()) })
	api := httpapi.New(b, slog.New(slog.NewTextHandler(io.Discard, nil)))
	h := routes(api.Handler(), ui.Handler())

	tests := []struct {
		name, method, path string
		wantStatus         int
		wantTypePrefix     string
	}{
		{"the app is at the root", "GET", "/", 200, "text/html"},
		{"the queue list is still JSON", "GET", "/v1/queues", 200, "application/json"},
		{"health is still JSON", "GET", "/healthz", 200, "application/json"},
		{"an unknown queue is the API's JSON 404", "GET", "/v1/queues/nope", 404, "application/json"},
		{"a mistyped API path is the API's 404", "GET", "/v1/nope", 404, "text/plain"},
		{"a wrong method on an API route is still 405", "DELETE", "/v1/queues", 405, "text/plain"},
		{"the bare /v1 is the API's, not the app's", "GET", "/v1", 404, "text/plain"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, nil))
			if rec.Code != tt.wantStatus {
				t.Fatalf("%s %s answered %d, want %d", tt.method, tt.path, rec.Code, tt.wantStatus)
			}
			if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, tt.wantTypePrefix) {
				t.Errorf("%s %s has Content-Type %q, want %s", tt.method, tt.path, got, tt.wantTypePrefix)
			}
			if strings.HasPrefix(tt.path, "/v1") && strings.Contains(rec.Body.String(), "<div id=\"root\">") {
				t.Errorf("%s %s answered with the app's HTML; API paths must never fall through to the UI", tt.method, tt.path)
			}
		})
	}
}

// With --addr :0 the system picks the port, and the listening line says which
// one in url=. startBroker() in the npm package depends on this.
func TestTheListeningLineCarriesTheRealURL(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var (
		mu     sync.Mutex
		stderr strings.Builder
	)
	done := make(chan struct{})
	go func() {
		defer close(done)
		run(ctx, []string{"--addr", "127.0.0.1:0", "--data-dir", "memory"}, noEnv, io.Discard, &lockedWriter{mu: &mu, w: &stderr})
	}()
	defer func() { cancel(); <-done }()

	re := regexp.MustCompile(`msg="relaymq listening" .*url=(http://127\.0\.0\.1:(\d+))`)
	var url string
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && url == ""; time.Sleep(10 * time.Millisecond) {
		mu.Lock()
		if m := re.FindStringSubmatch(stderr.String()); m != nil && m[2] != "0" {
			url = m[1]
		}
		mu.Unlock()
	}
	if url == "" {
		mu.Lock()
		defer mu.Unlock()
		t.Fatalf("no listening line with a real url= within 5s:\n%s", stderr.String())
	}
	resp, err := client.Get(url + "/healthz")
	if err != nil {
		t.Fatalf("GET %s/healthz: %v", url, err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET %s/healthz = %d, want 200", url, resp.StatusCode)
	}
}
