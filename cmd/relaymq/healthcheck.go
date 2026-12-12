package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"
)

// runHealthcheck is `relaymq healthcheck`: it asks a running broker for
// /healthz and exits 0 if the broker answered ok, 1 if not. It exists for
// container health checks: the Docker image holds only this binary, so there
// is no curl or wget to ask with.
//
// It reads --addr and RELAYMQ_ADDR exactly as the broker does, so inside a
// container configured with RELAYMQ_ADDR it needs no arguments.
func runHealthcheck(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("relaymq healthcheck", flag.ContinueOnError)
	fs.SetOutput(stderr)
	addr := fs.String("addr", envOr(getenv, "RELAYMQ_ADDR", DefaultAddr), "address the broker listens on")
	timeout := fs.Duration("timeout", 3*time.Second, "how long to wait for an answer")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return exitUsage
		}
		fmt.Fprintf(stderr, "relaymq: %v\n", err)
		return exitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "relaymq: healthcheck takes no arguments, got %q\n", fs.Arg(0))
		return exitUsage
	}

	url := healthURL(*addr)
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		fmt.Fprintf(stderr, "relaymq: unhealthy: %v\n", err)
		return exitError
	}
	// No proxy: the broker is local, and a proxy from the environment would be
	// asked instead of it.
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	resp, err := client.Do(req)
	if err != nil {
		fmt.Fprintf(stderr, "relaymq: unhealthy: %v\n", err)
		return exitError
	}
	defer resp.Body.Close()
	var body struct {
		Status string `json:"status"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body)
	if resp.StatusCode != http.StatusOK || body.Status != "ok" {
		fmt.Fprintf(stderr, "relaymq: unhealthy: %s answered HTTP %d, status %q\n", url, resp.StatusCode, body.Status)
		return exitError
	}
	fmt.Fprintf(stdout, "relaymq: healthy (%s)\n", url)
	return exitOK
}

// healthURL is where a broker listening on addr answers /healthz, from the
// same machine. A listen address without a host, or with 0.0.0.0 or ::,
// means every interface, so the loopback address is asked; 127.0.0.1 rather
// than localhost, which can resolve to ::1 where only IPv4 is up.
func healthURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		host, port = "", addr
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/healthz"
}
