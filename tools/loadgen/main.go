// Command loadgen drives a running RelayMQ broker with simulated producers
// and consumers, through the public HTTP API only. It exists so the UI's
// performance budgets (60fps at 2,000 events/s, a flat memory graph) can be
// re-measured by anyone, and it is how the m6 fixtures that need load were
// recorded.
//
//	go run ./tools/loadgen -for 60s
//
// The defaults (4 queues, 800 messages/s, 24 consumers per queue) measured
// about 2,400 events/s against a durable broker on an M-series Mac
// (2026-12-04), above the UI's 2,000 events/s budget. Each published message
// produces at least three events (published, received, acked). Failures add more:
// a nack or an expired lease adds one, plus a promoted event when backoff
// ends.
//
// Standard library only, like the broker.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type config struct {
	addr      string
	queues    int
	prefix    string
	rate      float64
	consumers int
	nack      float64
	abandon   float64
	work      time.Duration
	duration  time.Duration
	bodyBytes int
	leaseMS   int
	attempts  int
	quiet     bool
}

type counters struct {
	published, received, acked, nacked, abandoned, errors atomic.Int64
}

func main() {
	var c config
	flag.StringVar(&c.addr, "addr", "http://localhost:7070", "broker base URL")
	flag.IntVar(&c.queues, "queues", 4, "number of queues to spread load across")
	flag.StringVar(&c.prefix, "prefix", "load", "queue name prefix: queues are <prefix>-0, <prefix>-1, ...")
	flag.Float64Var(&c.rate, "rate", 800, "messages published per second, across all queues")
	flag.IntVar(&c.consumers, "consumers", 24, "consumers per queue")
	flag.Float64Var(&c.nack, "nack", 0.05, "fraction of deliveries a consumer nacks")
	flag.Float64Var(&c.abandon, "abandon", 0.01, "fraction of deliveries a consumer abandons, so the lease expires")
	flag.DurationVar(&c.work, "work", 2*time.Millisecond, "simulated processing time per message")
	flag.DurationVar(&c.duration, "for", 30*time.Second, "how long to run (0 = until interrupted)")
	flag.IntVar(&c.bodyBytes, "body-bytes", 48, "approximate size of each message body")
	flag.IntVar(&c.leaseMS, "lease-ms", 2000, "lease length for the queues it creates")
	flag.IntVar(&c.attempts, "max-attempts", 3, "max attempts for the queues it creates")
	flag.BoolVar(&c.quiet, "quiet", false, "print only the final summary")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if c.duration > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.duration)
		defer cancel()
	}

	if err := run(ctx, c, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "loadgen:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, c config, out io.Writer) error {
	client := &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        512,
			MaxIdleConnsPerHost: 512,
			IdleConnTimeout:     30 * time.Second,
		},
	}
	api := &api{base: strings.TrimRight(c.addr, "/"), client: client}

	names := make([]string, c.queues)
	for i := range names {
		names[i] = fmt.Sprintf("%s-%d", c.prefix, i)
		// Short backoff so retries show up within the run.
		cfg := map[string]any{"lease_ms": c.leaseMS, "max_attempts": c.attempts, "backoff_base_ms": 200, "backoff_max_ms": 2000}
		if _, err := api.do(ctx, "PUT", "/v1/queues/"+names[i], cfg); err != nil {
			return fmt.Errorf("create queue %s: %w (is the broker running at %s?)", names[i], err, c.addr)
		}
	}

	var n counters
	var wg sync.WaitGroup

	// Producers: a ticker releases a share of the rate every 10ms to a pool
	// of publishers, so the rate holds even when one request is slow.
	jobs := make(chan string, 4096)
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(seed int64) {
			defer wg.Done()
			rng := rand.New(rand.NewSource(seed))
			for q := range jobs {
				body := map[string]any{"n": n.published.Load(), "pad": strings.Repeat("x", max(0, c.bodyBytes-20)), "r": rng.Intn(1000)}
				if _, err := api.do(ctx, "POST", "/v1/queues/"+q+"/messages", map[string]any{"body": body}); err != nil {
					if ctx.Err() == nil {
						n.errors.Add(1)
					}
					continue
				}
				n.published.Add(1)
			}
		}(int64(i + 1))
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(jobs)
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		var owed float64
		i := 0
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				owed += c.rate / 100
				for ; owed >= 1; owed-- {
					select {
					case jobs <- names[i%len(names)]:
					default: // the publishers are saturated; drop rather than queue without bound
					}
					i++
				}
			}
		}
	}()

	// Consumers: long-poll, "work", then ack, nack or walk away.
	for qi, q := range names {
		for ci := 0; ci < c.consumers; ci++ {
			wg.Add(1)
			go func(q, id string, seed int64) {
				defer wg.Done()
				consume(ctx, api, c, q, id, rand.New(rand.NewSource(seed)), &n)
			}(q, fmt.Sprintf("load-worker-%d-%d", qi, ci), int64(1000+qi*100+ci))
		}
	}

	// Report once a second.
	start := time.Now()
	report := time.NewTicker(time.Second)
	defer report.Stop()
	var last int64
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	for {
		select {
		case <-report.C:
			if !c.quiet {
				p := n.published.Load()
				fmt.Fprintf(out, "%5.0fs  published %7d (%4d/s)  received %7d  acked %7d  nacked %5d  abandoned %5d  errors %d\n",
					time.Since(start).Seconds(), p, p-last, n.received.Load(), n.acked.Load(), n.nacked.Load(), n.abandoned.Load(), n.errors.Load())
				last = p
			}
		case <-done:
			secs := time.Since(start).Seconds()
			fmt.Fprintf(out, "done in %.1fs: published %d (%.0f/s), received %d, acked %d, nacked %d, abandoned %d, errors %d\n",
				secs, n.published.Load(), float64(n.published.Load())/secs, n.received.Load(), n.acked.Load(), n.nacked.Load(), n.abandoned.Load(), n.errors.Load())
			return nil
		}
	}
}

func consume(ctx context.Context, api *api, c config, q, id string, rng *rand.Rand, n *counters) {
	for ctx.Err() == nil {
		raw, err := api.do(ctx, "POST", "/v1/queues/"+q+"/receive?consumer="+id+"&wait=1s", nil)
		if err != nil {
			if ctx.Err() == nil {
				n.errors.Add(1)
				time.Sleep(100 * time.Millisecond)
			}
			continue
		}
		if raw == nil {
			continue // 204: nothing to do
		}
		var d struct {
			ID uint64 `json:"id"`
		}
		if err := json.Unmarshal(raw, &d); err != nil {
			n.errors.Add(1)
			continue
		}
		n.received.Add(1)
		if c.work > 0 {
			time.Sleep(c.work)
		}
		roll := rng.Float64()
		path := fmt.Sprintf("/v1/queues/%s/messages/%d/", q, d.ID)
		switch {
		case roll < c.abandon:
			n.abandoned.Add(1) // walk away: the lease will expire
		case roll < c.abandon+c.nack:
			if _, err := api.do(ctx, "POST", path+"nack", map[string]string{"consumer": id}); err == nil {
				n.nacked.Add(1)
			}
		default:
			if _, err := api.do(ctx, "POST", path+"ack", map[string]string{"consumer": id}); err == nil {
				n.acked.Add(1)
			} else if ctx.Err() == nil {
				n.errors.Add(1)
			}
		}
	}
}

type api struct {
	base   string
	client *http.Client
}

// do sends one request and returns the body, or nil for 204. A non-2xx
// answer is an error carrying the broker's message.
func (a *api) do(ctx context.Context, method, path string, body any) ([]byte, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, r)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := a.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}
	if res.StatusCode == http.StatusNoContent {
		return nil, nil
	}
	if res.StatusCode >= 300 {
		return nil, fmt.Errorf("%s %s: %d %s", method, path, res.StatusCode, strings.TrimSpace(string(data)))
	}
	return data, nil
}
