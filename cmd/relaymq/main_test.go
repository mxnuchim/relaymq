package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// noEnv is an environment with nothing in it.
func noEnv(string) string { return "" }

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
			got, err := resolveAddr(tc.args, envWith(tc.env), io.Discard)

			if (err == nil) != tc.wantOK {
				t.Fatalf("error = %v, wantOK = %v", err, tc.wantOK)
			}
			if tc.wantOK && got != tc.want {
				t.Errorf("addr = %q, want %q", got, tc.want)
			}
		})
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
	code := run(context.Background(), []string{"--addr", blocker.Addr().String()}, noEnv, &stdout, &stderr)

	if code != exitError {
		t.Errorf("exit code = %d, want %d", code, exitError)
	}
	if !strings.Contains(stderr.String(), "listen on") {
		t.Errorf("stderr = %q, want it to say which address failed", stderr.String())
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
		code = run(ctx, []string{"--addr", addr}, noEnv, &stdout, &lockedWriter{mu: &mu, w: &stderr})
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
	if _, err := http.Get("http://" + addr + "/healthz"); err == nil {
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
		resp, err := http.Get("http://" + addr + "/healthz")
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

	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("POST %s status = %d, want 201 (%s)", url, resp.StatusCode, raw)
	}
}
