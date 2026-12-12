// Command relaymq is the RelayMQ broker and command-line entry point.
//
// Run with no arguments to start the broker. Pillar 1: one binary, zero
// config, working in minutes.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/mxnuchim/relaymq/internal/broker"
	"github.com/mxnuchim/relaymq/internal/httpapi"
	"github.com/mxnuchim/relaymq/internal/ui"
	"github.com/mxnuchim/relaymq/internal/wal"
)

// version is a var, not a const, so a release build can stamp it:
// go build -ldflags "-X main.version=0.1.0". The npm packages are built that
// way (npm/scripts/build.mjs), so `relaymq version` matches the package.
var version = "0.0.1-dev"

// DefaultAddr is where the broker listens unless told otherwise.
const DefaultAddr = ":7070"

// DefaultDataDir is where queues are persisted unless told otherwise:
// relative, so it lands beside wherever the broker was started, the same way
// a project's own files do. Durable by default because a broker that loses
// jobs on restart is not a broker (decided with Manuchim, 2026-12-04).
const DefaultDataDir = "relaymq-data"

// InMemory is the --data-dir value that turns persistence off.
const InMemory = "memory"

// shutdownGrace is how long in-flight requests get to finish before the
// server is closed. Long-polls are capped below the grace period by
// httpapi.MaxReceiveWait, so a parked consumer is released rather than cut off.
const shutdownGrace = 10 * time.Second

// Exit codes. Separating "you asked for something impossible" from "it broke"
// is what lets a supervisor tell a config mistake from a crash.
const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

const usage = `relaymq — a local-first message broker for background jobs.

Usage:
  relaymq [flags]       start the broker
  relaymq version       print the version and exit
  relaymq healthcheck   exit 0 if the broker at --addr answers /healthz ok, else 1

Flags:
  --addr string       address to listen on (default %q, env RELAYMQ_ADDR)
  --data-dir string   where queues are persisted (default %q, env RELAYMQ_DATA_DIR);
                      %q keeps everything in memory and loses it on exit
`

func main() {
	// signal.NotifyContext cancels ctx on the first SIGINT or SIGTERM and
	// restores the default behaviour afterwards, so a second Ctrl-C kills the
	// process even if a graceful shutdown is stuck.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	os.Exit(run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

// run is main's body, with everything it touches passed in: the shutdown
// signal, the arguments, the environment and the two output streams. That is
// what makes it testable — a test can drive the whole lifecycle in-process and
// read what it printed, instead of building a binary and spawning it.
//
// It returns the process exit code rather than an error, because the mapping
// from "what went wrong" to "what the shell sees" belongs in one place.
func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	// A subcommand is not a flag, so dispatch on the argument before handing
	// the rest to the flag package.
	if len(args) > 0 && args[0] == "version" {
		fmt.Fprintf(stdout, "relaymq %s\n", version)
		return exitOK
	}
	if len(args) > 0 && args[0] == "healthcheck" {
		return runHealthcheck(ctx, args[1:], getenv, stdout, stderr)
	}

	cfg, err := resolveConfig(args, getenv, stderr)
	if err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(stderr, "relaymq: %v\n", err)
		}
		return exitUsage
	}
	addr := cfg.addr

	log := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	// A person at a terminal gets a banner and plain sentences for start and
	// stop; anything else (a file, a pipe, a test) gets the log lines. Errors
	// and recovery reports are logged either way. See banner.go.
	tty := isTerminal(stderr)

	// Recover before listening: a data dir that cannot be read must stop the
	// broker before it accepts a single request, not fail the first one.
	b, err := broker.Open(ctx, broker.Options{DataDir: cfg.dataDir, Logger: log})
	if err != nil {
		fmt.Fprintf(stderr, "relaymq: %v\n", err)
		switch {
		case errors.Is(err, wal.ErrCorrupt):
			fmt.Fprintln(stderr, "relaymq: the damaged files were left exactly as found. To start without that queue,\n"+
				"relaymq: move its directory out of the data dir (keep it: it is the only copy of those messages).")
		case errors.Is(err, broker.ErrDataDirInUse):
			fmt.Fprintln(stderr, "relaymq: stop the other broker, or give this one its own --data-dir.")
		}
		return exitError
	}
	if cfg.dataDir == "" && !tty { // the banner says it at a terminal
		log.Warn("relaymq running in memory: every message is lost when it stops")
	}
	for _, r := range b.Recovered() {
		log.Info("recovered queue", "queue", r.Name,
			"ready", r.Stats.Ready, "leased", r.Stats.Leased, "delayed", r.Stats.Delayed, "dead", r.Stats.Dead)
		if r.TruncatedBytes > 0 {
			log.Warn("dropped a torn record at the end of the log; it was never confirmed, so nothing was lost",
				"queue", r.Name, "bytes", r.TruncatedBytes)
		}
	}

	api := httpapi.New(b, log)

	srv := &http.Server{
		Addr:    addr,
		Handler: routes(api.Handler(), ui.Handler()),

		// ReadHeaderTimeout guards against a client that opens a connection
		// and never finishes its request. There is deliberately no
		// WriteTimeout: it would cut off a long-polling receive mid-wait.
		ReadHeaderTimeout: 10 * time.Second,
	}
	// An event stream never finishes on its own, and Shutdown waits for
	// every active request. RegisterOnShutdown runs as Shutdown begins, so
	// streams end at once instead of holding the exit for the grace period.
	srv.RegisterOnShutdown(api.CloseStreams)

	// Open the port before announcing anything. ListenAndServe would bind
	// inside the goroutine, after "listening" had already been printed, so a
	// port in use read as "listening" followed by an error.
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		fmt.Fprintf(stderr, "relaymq: listen on %s: %v\n", addr, err)
		return exitError
	}
	if tty {
		printBanner(stderr, newStyle(getenv), appURL(addr, ln.Addr()), cfg.dataDir)
	} else {
		// url is the address actually bound, so with --addr :0 it carries the
		// port the system chose. startBroker() in the npm package reads it.
		log.Info("relaymq listening", "addr", addr, "url", appURL(addr, ln.Addr()), "version", version, "data_dir", dataDirLabel(cfg.dataDir))
	}

	serveErr := make(chan error, 1)
	go func() {
		// Serve closes ln when it returns, including when Shutdown ran first.
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
			return
		}
		serveErr <- nil
	}()

	select {
	case err := <-serveErr:
		if err != nil {
			fmt.Fprintf(stderr, "relaymq: serve on %s: %v\n", addr, err)
			return exitError
		}
		return exitOK

	case <-ctx.Done():
		if tty {
			// The terminal has just echoed ^C; start on a fresh line.
			fmt.Fprintln(stderr, "\n  Stopping…")
		} else {
			log.Info("relaymq shutting down")
		}
	}

	// Stop accepting connections and let in-flight requests drain, then stop
	// the queues. In that order: a queue that stopped first would fail
	// requests that were already being served.
	//
	// context.WithoutCancel keeps the grace period alive after ctx is already
	// cancelled — that cancellation is what got us here.
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownGrace)
	defer cancel()

	var shutdownErr error
	if err := srv.Shutdown(shutdownCtx); err != nil {
		shutdownErr = fmt.Errorf("http shutdown: %w", err)
	}
	if err := b.Shutdown(shutdownCtx); err != nil && shutdownErr == nil {
		shutdownErr = fmt.Errorf("broker shutdown: %w", err)
	}

	if shutdownErr != nil {
		fmt.Fprintf(stderr, "relaymq: %v\n", shutdownErr)
		return exitError
	}
	if tty {
		fmt.Fprintln(stderr, "  Stopped.")
	} else {
		log.Info("relaymq stopped")
	}
	return exitOK
}

// routes puts the API and the UI on one origin, which is what makes the UI
// need no CORS and no configuration.
//
// The API owns /v1/ and /healthz outright, including their 404s and 405s, so
// a mistyped API path is answered by the API and never by the app's HTML.
// Everything else is the UI. This is a prefix check rather than one shared
// ServeMux because Go's patterns "GET /" and "/v1/" conflict, and routing
// "/v1/" any other way would change the API's existing 405 answers.
func routes(api, app http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1" || strings.HasPrefix(r.URL.Path, "/v1/") || r.URL.Path == "/healthz" {
			api.ServeHTTP(w, r)
			return
		}
		app.ServeHTTP(w, r)
	})
}

// config is the broker's resolved command-line configuration.
type config struct {
	addr string

	// dataDir is the directory to persist to, or "" for in-memory.
	dataDir string
}

// resolveConfig works out where to listen and where to persist.
//
// Precedence, for each setting: flag beats environment beats default. The
// flag's own default is the env value, so an unset flag falls through to it
// automatically.
func resolveConfig(args []string, getenv func(string) string, stderr io.Writer) (config, error) {
	fs := flag.NewFlagSet("relaymq", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), usage, DefaultAddr, DefaultDataDir, InMemory)
	}

	addr := fs.String("addr", envOr(getenv, "RELAYMQ_ADDR", DefaultAddr), "address to listen on")
	dataDir := fs.String("data-dir", envOr(getenv, "RELAYMQ_DATA_DIR", DefaultDataDir), "where queues are persisted")
	if err := fs.Parse(args); err != nil {
		return config{}, err
	}
	if fs.NArg() > 0 {
		fs.Usage()
		return config{}, fmt.Errorf("unknown command %q", fs.Arg(0))
	}

	cfg := config{addr: *addr, dataDir: *dataDir}
	switch cfg.dataDir {
	case InMemory:
		cfg.dataDir = ""
	case "":
		// An explicitly empty --data-dir is ambiguous — did they mean the
		// default, or off? Refuse rather than guess.
		fs.Usage()
		return config{}, fmt.Errorf("--data-dir must not be empty; use %q to run without persistence", InMemory)
	}
	return cfg, nil
}

func dataDirLabel(dir string) string {
	if dir == "" {
		return InMemory
	}
	return dir
}

func envOr(getenv func(string) string, key, fallback string) string {
	if v := getenv(key); v != "" {
		return v
	}
	return fallback
}
