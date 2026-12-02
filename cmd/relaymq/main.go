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
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mxnuchim/relaymq/internal/broker"
	"github.com/mxnuchim/relaymq/internal/httpapi"
)

const version = "0.0.1-dev"

// DefaultAddr is where the broker listens unless told otherwise.
const DefaultAddr = ":7070"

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
  relaymq [flags]   start the broker
  relaymq version   print the version and exit

Flags:
  --addr string   address to listen on (default %q, env RELAYMQ_ADDR)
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

	addr, err := resolveAddr(args, getenv, stderr)
	if err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(stderr, "relaymq: %v\n", err)
		}
		return exitUsage
	}

	log := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	b := broker.New(ctx, broker.Options{})
	api := httpapi.New(b, log)

	srv := &http.Server{
		Addr:    addr,
		Handler: api.Handler(),

		// ReadHeaderTimeout guards against a client that opens a connection
		// and never finishes its request. There is deliberately no
		// WriteTimeout: it would cut off a long-polling receive mid-wait.
		ReadHeaderTimeout: 10 * time.Second,
	}

	serveErr := make(chan error, 1)
	go func() {
		log.Info("relaymq listening", "addr", addr, "version", version)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
			return
		}
		serveErr <- nil
	}()

	select {
	case err := <-serveErr:
		if err != nil {
			fmt.Fprintf(stderr, "relaymq: listen on %s: %v\n", addr, err)
			return exitError
		}
		return exitOK

	case <-ctx.Done():
		log.Info("relaymq shutting down")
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
	log.Info("relaymq stopped")
	return exitOK
}

// resolveAddr works out where to listen.
//
// Precedence: flag beats environment beats default. The flag's own default is
// the env value, so an unset flag falls through to it automatically.
func resolveAddr(args []string, getenv func(string) string, stderr io.Writer) (string, error) {
	fs := flag.NewFlagSet("relaymq", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), usage, DefaultAddr)
	}

	addr := fs.String("addr", envOr(getenv, "RELAYMQ_ADDR", DefaultAddr), "address to listen on")
	if err := fs.Parse(args); err != nil {
		return "", err
	}
	if fs.NArg() > 0 {
		fs.Usage()
		return "", fmt.Errorf("unknown command %q", fs.Arg(0))
	}
	return *addr, nil
}

func envOr(getenv func(string) string, key, fallback string) string {
	if v := getenv(key); v != "" {
		return v
	}
	return fallback
}
