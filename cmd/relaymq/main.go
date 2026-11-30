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

const usage = `relaymq — a local-first message broker for background jobs.

Usage:
  relaymq [flags]   start the broker
  relaymq version   print the version and exit

Flags:
  --addr string   address to listen on (default %q, env RELAYMQ_ADDR)
`

func main() {
	// A subcommand is not a flag, so dispatch on the argument before handing
	// the rest to the flag package.
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Printf("relaymq %s\n", version)
		return
	}

	if err := run(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(2)
		}
		fmt.Fprintf(os.Stderr, "relaymq: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("relaymq", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), usage, DefaultAddr)
	}

	// Precedence: flag beats environment beats default. The flag's own default
	// is the env value, so an unset flag falls through to it automatically.
	addr := fs.String("addr", envOr("RELAYMQ_ADDR", DefaultAddr), "address to listen on")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		fs.Usage()
		return fmt.Errorf("unknown command %q", fs.Arg(0))
	}

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	// signal.NotifyContext cancels ctx on the first SIGINT or SIGTERM and
	// restores the default behaviour afterwards, so a second Ctrl-C kills the
	// process even if a graceful shutdown is stuck.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	b := broker.New(ctx, broker.Options{})
	api := httpapi.New(b, log)

	srv := &http.Server{
		Addr:    *addr,
		Handler: api.Handler(),

		// ReadHeaderTimeout guards against a client that opens a connection
		// and never finishes its request. There is deliberately no
		// WriteTimeout: it would cut off a long-polling receive mid-wait.
		ReadHeaderTimeout: 10 * time.Second,
	}

	serveErr := make(chan error, 1)
	go func() {
		log.Info("relaymq listening", "addr", *addr, "version", version)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
			return
		}
		serveErr <- nil
	}()

	select {
	case err := <-serveErr:
		if err != nil {
			return fmt.Errorf("listen on %s: %w", *addr, err)
		}
		return nil

	case <-ctx.Done():
		log.Info("relaymq shutting down")
	}

	// Stop accepting connections and let in-flight requests drain, then stop
	// the queues. In that order: a queue that stopped first would fail
	// requests that were already being served.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()

	var shutdownErr error
	if err := srv.Shutdown(shutdownCtx); err != nil {
		shutdownErr = fmt.Errorf("http shutdown: %w", err)
	}
	if err := b.Shutdown(shutdownCtx); err != nil && shutdownErr == nil {
		shutdownErr = fmt.Errorf("broker shutdown: %w", err)
	}

	if shutdownErr != nil {
		return shutdownErr
	}
	log.Info("relaymq stopped")
	return nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
