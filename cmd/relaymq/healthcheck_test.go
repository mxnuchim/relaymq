package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHealthURL(t *testing.T) {
	tests := []struct{ addr, want string }{
		{":7070", "http://127.0.0.1:7070/healthz"},
		{"0.0.0.0:7070", "http://127.0.0.1:7070/healthz"},
		{"[::]:7070", "http://127.0.0.1:7070/healthz"},
		{"localhost:9000", "http://localhost:9000/healthz"},
		{"10.0.0.5:80", "http://10.0.0.5:80/healthz"},
		{"[::1]:7070", "http://[::1]:7070/healthz"},
	}
	for _, tt := range tests {
		if got := healthURL(tt.addr); got != tt.want {
			t.Errorf("healthURL(%q) = %q, want %q", tt.addr, got, tt.want)
		}
	}
}

// serve answers /healthz with the given status code and body, and returns the
// address to pass as --addr.
func serve(t *testing.T, code int, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			t.Errorf("asked for %s, want /healthz", r.URL.Path)
		}
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://")
}

func TestHealthcheck(t *testing.T) {
	closed := func(t *testing.T) string {
		// A port that was free a moment ago: nothing listens on it.
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := ln.Addr().String()
		_ = ln.Close()
		return addr
	}
	tests := []struct {
		name     string
		addr     func(t *testing.T) string
		wantCode int
		wantOut  string
		wantErr  string
	}{
		{"a broker that says ok is healthy", func(t *testing.T) string { return serve(t, 200, `{"status":"ok"}`) }, exitOK, "relaymq: healthy", ""},
		{"an error status is unhealthy", func(t *testing.T) string { return serve(t, 503, `{"status":"ok"}`) }, exitError, "", "HTTP 503"},
		{"a body that does not say ok is unhealthy", func(t *testing.T) string { return serve(t, 200, `{"status":"starting"}`) }, exitError, "", `status "starting"`},
		{"nothing listening is unhealthy", closed, exitError, "", "unhealthy"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr strings.Builder
			code := run(context.Background(), []string{"healthcheck", "--addr", tt.addr(t)}, noEnv, &stdout, &stderr)
			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d (stderr %q)", code, tt.wantCode, stderr.String())
			}
			if !strings.Contains(stdout.String(), tt.wantOut) {
				t.Errorf("stdout = %q, want it to contain %q", stdout.String(), tt.wantOut)
			}
			if !strings.Contains(stderr.String(), tt.wantErr) {
				t.Errorf("stderr = %q, want it to contain %q", stderr.String(), tt.wantErr)
			}
		})
	}
}

func TestHealthcheckReadsRelaymqAddr(t *testing.T) {
	addr := serve(t, 200, `{"status":"ok"}`)
	var stdout, stderr strings.Builder
	code := run(context.Background(), []string{"healthcheck"}, envWith(map[string]string{"RELAYMQ_ADDR": addr}), &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("exit code = %d, want %d (stderr %q)", code, exitOK, stderr.String())
	}
}

func TestHealthcheckUsageErrors(t *testing.T) {
	for _, args := range [][]string{{"healthcheck", "extra"}, {"healthcheck", "--nope"}} {
		var stdout, stderr strings.Builder
		if code := run(context.Background(), args, noEnv, &stdout, &stderr); code != exitUsage {
			t.Errorf("run(%q) exit code = %d, want %d", args, code, exitUsage)
		}
	}
}
