# RelayMQ

A lightweight, local-first message broker for background jobs, written in Go.
One binary, zero config, at-least-once delivery, and every state change
observable, live, in a UI the binary serves itself.

![The RelayMQ UI: totals, the live flow from publishers through a queue to its consumers, and the simulation panel](docs/images/ui.png)

> Early development. Single node by design — no clustering, no replication.
> Durable by default: every confirmed write is fsynced to `./relaymq-data`
> before you get the response, and a restart (or a crash) picks up exactly
> where it left off.

## 60-second quickstart

Build and start the broker:

```bash
go build -o relaymq ./cmd/relaymq && ./relaymq
```

It tells you when it is ready:

```
  ● RelayMQ is running  v0.0.1-dev

    Open   http://localhost:7070
    API    http://localhost:7070/v1
    Data   relaymq-data (kept across restarts)

  Press Ctrl-C to stop.
```

It listens on `:7070` and keeps its queues in `./relaymq-data`, created on first
run. Open **http://localhost:7070** to watch it: every step below shows up
there as it happens. Now, in another terminal, publish a job:

```bash
curl -s -X POST localhost:7070/v1/queues/emails/messages -d '{"body":{"to":"ada@example.com"}}'
```

```json
{"id":1}
```

The queue was created by that publish — there is nothing to declare first.
Now take the job, with a 20-second long poll so the consumer waits instead of
spinning:

```bash
curl -s -X POST "localhost:7070/v1/queues/emails/receive?consumer=worker-1&wait=20s"
```

```json
{"id":1,"body":{"to":"ada@example.com"},"attempt":1,"lease_deadline":"2026-12-01T12:00:30Z"}
```

The message is now *leased* to `worker-1` until `lease_deadline`. Do the work,
then acknowledge it:

```bash
curl -s -X POST localhost:7070/v1/queues/emails/messages/1/ack -d '{"consumer":"worker-1"}'
```

Check what happened:

```bash
curl -s localhost:7070/v1/queues/emails
```

```json
{"name":"emails","config":{"lease_ms":30000,"max_attempts":5,"backoff_base_ms":1000,"backoff_max_ms":300000,"dedupe_window_ms":300000,"retention_ms":600000},"stats":{"ready":0,"leased":0,"acked":1,"dead":0,"delayed":0},"seq":3}
```

To watch everything as it happens, keep a stream open in a third terminal
before you start:

```bash
curl -N localhost:7070/v1/events
```

```
data: {"queue":"emails","seq":1,"type":"published","message_id":1,"attempt":0,"at":"2026-12-04T09:14:37.454532Z"}

data: {"queue":"emails","seq":2,"type":"received","message_id":1,"consumer":"worker-1","attempt":1,"lease_deadline":"2026-12-04T09:15:07.469395Z","at":"2026-12-04T09:14:37.469395Z"}

data: {"queue":"emails","seq":3,"type":"acked","message_id":1,"consumer":"worker-1","attempt":1,"at":"2026-12-04T09:14:37.482404Z"}
```

For the whole flow in one script, including failure handling:

```bash
./examples/curl.sh
```

Or skip the code: press **Simulate** in the UI. It runs producers and consumers
in the page on a `sandbox` queue of their own, through the same API. Crash a
consumer from the flow view and watch the broker hand its message to another
one when the lease runs out.

## From Node and TypeScript

The `relaymq` npm package carries the broker and a small TypeScript client, so
a Node project needs no Go toolchain:

```sh
npm install relaymq
npx relaymq            # the broker and its UI, as above
```

```ts
import { RelayMQ } from "relaymq";

const mq = new RelayMQ(); // http://localhost:7070, or RELAYMQ_URL

await mq.publish("emails", { to: "ada@example.com" });

mq.consume("emails", async (job) => {
  await sendEmail(job.body); // the lease is extended while this runs
});                          // returns → acked. throws → retried, then dead-lettered.
```

For tests and scripts, `startBroker()` from `relaymq/broker` starts a
throwaway in-memory broker on a free port and stops it when you are done.
The package's own [README](npm/relaymq/README.md) has the whole API, and
[examples/node](examples/node) has a worker, a producer and a demo.

On npm as [`relaymq`](https://www.npmjs.com/package/relaymq) since 0.1.0
(2026-12-12). Node 20.19 or newer, on macOS, Linux or Windows, on arm64 or x64.

The package installs the right broker binary for the machine through
per-platform packages (`@relaymq/darwin-arm64`, `@relaymq/linux-x64`, …),
the way esbuild does. There is no install script and no download.

## With Docker

The image holds the broker binary and nothing else: no shell and no package
manager, about 8 MB, for linux/amd64 and linux/arm64.

```sh
docker run -p 7070:7070 -v relaymq-data:/data ghcr.io/mxnuchim/relaymq
```

Then open http://localhost:7070. Queues persist in the `relaymq-data` volume.
`docker stop` shuts the broker down gracefully, and the next container on the
same volume picks up where it left off.

In Compose, next to your app:

```yaml
services:
  relaymq:
    image: ghcr.io/mxnuchim/relaymq:0.1
    ports: ["7070:7070"]
    volumes: [relaymq-data:/data]
  worker:
    build: .
    environment:
      RELAYMQ_URL: http://relaymq:7070   # read by new RelayMQ()
    depends_on:
      relaymq: { condition: service_healthy }
volumes:
  relaymq-data:
```

- **The health check** is built in. It runs `relaymq healthcheck`, which asks the
  broker's `/healthz`, so `service_healthy` works with no extra setup.
- **The broker runs as user 65532.** A named volume, as above, gets the right
  ownership automatically. For a host directory instead (`-v ./data:/data`),
  make it writable by that user, or run with `--user "$(id -u)"`.
- **Tags:** an exact version (`0.1.2`), the latest of a minor (`0.1`), and
  `latest`. The image is published from each release tag; the first one comes
  with the next release.

## How delivery works

Every message is always in exactly one state:

```
                   receive                 ack
   (publish) →  ready  ──────────→  leased  ──────→  acked
                  ↑                   │  │
          timer   │                   │  │  nack / lease expiry,
     ┌────────────┘      nack /       │  │  out of attempts
     │                lease expiry    │  │
  delayed  ←──────────────────────────┘  └──────→  dead
```

- **Delivery is at-least-once.** A worker can finish a job and crash before its
  ack arrives, so the broker redelivers and the job runs twice. Make your
  handlers idempotent; use `dedupe_key` on publish to stop a retrying
  *producer* from enqueueing twice.
- **A lease is how a crash is noticed.** `receive` lends a message out with a
  deadline instead of deleting it. Miss the deadline and the broker assumes the
  worker died and gives the message to someone else. Long jobs call `extend` to
  heartbeat.
- **A late ack is refused.** If your lease expired and another consumer took
  over, your `ack` returns `409 wrong_consumer` — it must not mark work done
  that someone else is still doing.
- **Failures back off.** A `nack` or an expired lease sends the message to
  `delayed` for an exponential, jittered delay (1s, 2s, 4s … capped at 5m)
  before the next attempt.
- **Giving up is explicit.** After `max_attempts` deliveries the message is
  dead-lettered, and records *why* — `nack`, `lease_expired` or `manual`.

## API reference

All endpoints are under `/v1`, take and return JSON, and `{name}` is created on
first publish.

### Health

| | |
|---|---|
| `GET /healthz` | `200 {"status":"ok","started_at":"2026-12-04T09:52:43.1Z"}`. `started_at` is when the broker process started; it changes exactly when the broker restarts. |

### Queues

| | |
|---|---|
| `GET /v1/queues` | All queues with config and stats. |
| `GET /v1/queues/{name}` | One queue's config and stats. `404` if unknown. |
| `PUT /v1/queues/{name}` | Create or reconfigure a queue. `201` if created, `200` if it already existed. |
| `DELETE /v1/queues/{name}` | Delete a queue and every message in it. `204`, or `404` if unknown. |

Each queue in a response carries `seq`: the number of the last event its stats
include (see [Live events](#live-events)).

`PUT` body — every field optional; `0` means "use the default", and a negative
value switches the feature off:

```json
{
  "lease_ms": 30000,
  "max_attempts": 5,
  "backoff_base_ms": 1000,
  "backoff_max_ms": 300000,
  "dedupe_window_ms": 300000,
  "retention_ms": 600000
}
```

`retention_ms` is how long an acked message stays queryable before it is
forgotten. Dead letters are never pruned automatically.

**`DELETE` removes everything in the queue**, including leased, delayed and
dead messages, and it cannot be undone. A consumer holding a lease gets `404`
when it settles, and one long-polling the queue gets `404` at once. Publishing
to the name again creates a new, empty queue, whose events start again at
`seq` 1.

**On an existing queue, `PUT` reconfigures it, forward-only.** The new settings
govern decisions made from then on: a message already leased keeps the deadline
its consumer was promised, and a message already in backoff keeps the time it
was scheduled for. Nothing is recomputed retroactively, so two messages in
flight at the same moment can be governed by different settings. An omitted
field takes its default, exactly as it does at creation — `PUT` replaces the
config, it does not merge into it.

### Publishing

`POST /v1/queues/{name}/messages`

```json
{ "body": <any JSON>, "delay_ms": 0, "dedupe_key": "" }
```

`body` is required and may be any JSON value. `delay_ms` holds the message in
`delayed` before it can be received. `dedupe_key`, within the queue's dedupe
window, makes the publish idempotent.

- `201 {"id":1}` — message created.
- `200 {"id":1,"deduplicated":true}` — the key was already used; nothing was
  enqueued and this is the original message's id.

### Receiving

`POST /v1/queues/{name}/receive?consumer=ID&wait=20s`

`consumer` is required and identifies who holds the lease. `wait` is an
optional long poll (a Go duration, capped at 60s); it returns as soon as a
message arrives rather than waiting the full period.

- `200` with the delivery:
  ```json
  {"id":1,"body":{...},"attempt":1,"lease_deadline":"2026-12-01T12:00:30Z"}
  ```
  `attempt` counts from 1; anything higher means this is a redelivery.
- `204` — nothing to deliver.

### Settling a message

Each takes `{"consumer":"ID"}` — the consumer holding the lease.

| | |
|---|---|
| `POST /v1/queues/{name}/messages/{id}/ack` | Done. `204`. |
| `POST /v1/queues/{name}/messages/{id}/nack` | Failed; retry after backoff, or dead-letter if out of attempts. `204`. |
| `POST /v1/queues/{name}/messages/{id}/extend` | Still working; push the lease out. `200 {"lease_deadline":...}`. |

### Dead letters

| | |
|---|---|
| `GET /v1/queues/{name}/dead` | List dead-lettered messages, oldest first, one page at a time. |
| `POST /v1/queues/{name}/dead/{id}/requeue` | Send one back to `ready` with a fresh attempt count. `204`. |

Query parameters: `limit` (default 100, max 1000), `after` (a message id — pass
back the previous page's `next_after`), and `include_bodies=true`.

```json
{
  "messages": [{"id":3,"attempts":5,"cause":"lease_expired","dead_since":"..."}],
  "total": 2,
  "next_after": 3
}
```

`next_after` is absent on the last page, which is how you know you have seen
everything. Bodies are omitted unless you ask for them: the listing is built on
the goroutine that owns the queue, so copying every payload would stall every
producer and consumer on it.

### Live events

| | |
|---|---|
| `GET /v1/events` | Every event from every queue, as it happens. |
| `GET /v1/queues/{name}/events` | One queue's events. The queue need not exist yet. |

Both are [server-sent event](https://developer.mozilla.org/docs/Web/API/Server-sent_events)
streams: `new EventSource("/v1/events")` in a browser, `curl -N` in a terminal.
Add `include_bodies=true` to get each published message's body.

Each event is one `data:` line of JSON, with no `event:` name, so `onmessage`
receives them all:

```json
{"queue":"emails","seq":2,"type":"received","message_id":1,"consumer":"worker-1",
 "attempt":1,"lease_deadline":"2026-12-04T09:15:07Z","at":"2026-12-04T09:14:37Z"}
```

| Field | |
|---|---|
| `queue` | The queue it happened in. |
| `seq` | 1, 2, 3… per queue, with no gaps. Survives restarts and is never reused while the queue exists. |
| `type` | `published`, `received`, `acked`, `nacked`, `lease_expired`, `lease_extended`, `dead_lettered`, `promoted`, `requeued`; or `queue_deleted`, which ends the queue (its `message_id` is `0`). |
| `message_id` | The message it happened to. |
| `consumer` | The consumer involved: who received, settled or extended it, or whose lease expired. |
| `attempt` | The delivery attempt it concerns; `0` before the first. |
| `cause` | Why it left its lease: `nack` or `lease_expired` on `nacked`, `lease_expired` and `dead_lettered`; `manual` on `requeued`. |
| `available_at` | When a delayed or backed-off message becomes ready. |
| `lease_deadline` | On `received` and `lease_extended`. |
| `dedupe_key` | On `published`, if one was given. |
| `body` | On `published`, only with `include_bodies=true`. |
| `at` | When it happened. |

Fields that do not apply are left out. An event is streamed only once it is on
disk, so nothing you see can be undone by a crash.

Lines starting with `:` are comments, which `EventSource` ignores: `: ping`
every 15 seconds while nothing happens, and a last line saying why a stream
ended. A viewer more than 1024 events behind is disconnected rather than
allowed to slow the broker; `EventSource` reconnects by itself. To catch up
after a reconnect, read the queue again and skip events whose `seq` is at or
below the one it reports. Resuming a stream from a `seq` is not supported yet.

### Errors

Every failure uses one envelope:

```json
{"error":{"code":"wrong_consumer","message":"ack 1: relaymq: message is leased by a different consumer"}}
```

| Status | Code | Meaning |
|---|---|---|
| 400 | `invalid_request` | Malformed JSON, unknown field, missing `consumer`, bad id or `wait`. |
| 404 | `queue_not_found` | No such queue. |
| 404 | `message_not_found` | No such message in that queue. |
| 409 | `not_leased` | The message is not leased, so there is no lease to settle. Includes a late ack after the lease lapsed. |
| 409 | `wrong_consumer` | Leased, but to someone else. |
| 409 | `not_dead` | Requeue was asked for on a message that is not dead-lettered. |
| 503 | `shutting_down` | The broker is stopping. |
| 503 | `storage_unavailable` | The queue could not make a change durable (a failed disk write or fsync). It refuses everything until the broker is restarted, which replays what is really on disk. A publish that got this may or may not have happened; retry it after the restart, ideally with a `dedupe_key`. |

Times in responses (`lease_deadline`, `dead_since`) are always UTC.

## Documentation

| | |
|---|---|
| **[docs/CONCEPTS.md](docs/CONCEPTS.md)** | The whole thing from first principles, with diagrams. Queues, leases, the state machine, concurrency, channels, the actor pattern, long polling, fsync and the write-ahead log, live events, and how to deploy the binary. No assumed knowledge. |
| **[docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)** | What the code is and where. The four layers, the write-ahead log, live events, the real code from each, one request traced end to end. |
| **[docs/DECISIONS.md](docs/DECISIONS.md)** | Every design decision, why, and what it cost. |
| **[docs/ROADMAP.md](docs/ROADMAP.md)** | Where this is and what is next. |

## Configuration

| Flag | Environment | Default | |
|---|---|---|---|
| `--addr` | `RELAYMQ_ADDR` | `:7070` | Listen address. |
| `--data-dir` | `RELAYMQ_DATA_DIR` | `relaymq-data` | Where queues are persisted. `memory` keeps everything in RAM and loses it on exit. |

`relaymq healthcheck` asks a running broker's `/healthz`, at `--addr` or
`RELAYMQ_ADDR` (loopback when no host is given), and exits `0` if it answered
ok and `1` if not. It exists for health checks in containers, where there is
no `curl`.

The flag beats the environment, which beats the default.

At a terminal the broker prints the banner above, in colour unless `NO_COLOR`
is set. When its output goes to a file or a pipe it logs one `key=value` line
per event instead (`msg="relaymq listening" addr=:7070 … url=http://localhost:7070`),
which is what log tools expect. The `url` field carries the real port, even
with `--addr :0`, which is how `startBroker()` finds a broker it started.

`SIGINT` or `SIGTERM` drains in-flight HTTP requests, then stops the queues,
compacting each queue's log into a snapshot so the next start is quick.

On startup every queue is rebuilt from the data dir before the broker listens.
If the end of a log was cut off mid-write by a crash, that partial record is
dropped and a warning is logged. It was never confirmed, so nothing is lost. If
a log is damaged anywhere else, the broker refuses to start, names the queue,
and leaves the files untouched. Only one broker can use a data dir at a time.

## Development

```bash
make gate      # the Go, UI and npm gates; must pass before every commit
make go-gate   # gofmt, go vet, go test -race
make npm-gate  # the npm package: typecheck, and its tests against the real binary
make docker-smoke  # build the image and run it as a user would (needs Docker)
```

### Developing the npm package

`npm/relaymq` is the package; `npm/scripts/build.mjs` cross-compiles the
broker for six platforms and packs everything into `npm/dist/tarballs`.

```bash
make npm-build HOST=1   # only this machine's platform; drop HOST=1 for all six
make npm-smoke          # install those tarballs in a copy of examples/node and use them
```

### Releasing

`relaymq` and the six `@relaymq/<platform>` packages always share one version.

```bash
node npm/scripts/version.mjs 0.1.1      # sets all seven, in package.json and the lockfile
git commit -am "release 0.1.1"
git tag v0.1.1 && git push origin main v0.1.1
```

The tag starts `.github/workflows/release.yml`. It runs the gates, builds all
six platforms, installs them the way a user would, and **stages** all seven
packages through npm's trusted publishing, with no token. Staged packages are
uploaded but not public. To make them public, with your 2FA:

```bash
node npm/scripts/approve.mjs 0.1.1 --dry-run   # what is staged
node npm/scripts/approve.mjs 0.1.1             # platforms first, then relaymq once they can be downloaded
```

The first release, 0.1.0, was published by hand, because trusted publishing can
only be set up on a package that exists:

```bash
npm login
make npm-build                            # all six platforms, from a clean, committed tree
node npm/scripts/publish.mjs --dry-run    # checks everything, uploads nothing
node npm/scripts/publish.mjs              # platforms first, then relaymq; asks for 2FA codes
```

`-race` is not optional here: the broker's whole design is about concurrency.

### Developing the UI

The UI lives in `web/` (Vite, React, TypeScript). It is built into
`internal/ui/dist`, which is **committed** and embedded in the binary, so
building or running RelayMQ never needs Node. You need Node 20+ only to change
the UI.

```bash
./relaymq --data-dir memory &      # a broker on :7070
cd web && npm ci && npm run dev    # the UI on http://localhost:5173, hot-reloading
```

The dev server proxies `/v1` and `/healthz` to the broker (`RELAYMQ_URL`
overrides `http://localhost:7070`), including the live event stream, which it
passes through unbuffered. In production the binary serves the app and the API
from one origin, so there is no CORS anywhere.

| | |
|---|---|
| `make ui-gate` | Typecheck (strict), lint, unit tests, the stale-bundle check, and the initial-JS budget (150 KB gzipped). |
| `make ui-build` | Rebuild `internal/ui/dist` from `web/`. Commit the result with the source change. |
| `make ui-check` | Fail if the committed bundle differs from a fresh build. |
| `make e2e` | Playwright against the real binary: it builds `./cmd/relaymq` and starts a broker per test. Run `npx playwright install chromium` once first. |
| `make perf` | The performance budgets: 60 s at ≥2,000 events/s, then a 10-minute memory soak. About 12 minutes; not in the gate. On a laptop, plug in and run it under `caffeinate -i`: a sleeping laptop looks exactly like a hung run. |
| `make load ARGS="..."` | Drive a running broker with simulated producers and consumers. |

Design tokens have one source, `web/src/tokens/tokens.ts`; `tokens.css` is
generated from it. Every visual decision is recorded in `journal/INTERFACE.md`.

Layout:

| | |
|---|---|
| `cmd/relaymq` | CLI and server wiring. |
| `internal/queue` | The message state machine. Pure, single-threaded, no I/O. |
| `internal/broker` | One goroutine owns each queue; commands arrive over channels and are confirmed in fsync'd batches. |
| `internal/wal` | The write-ahead log: framing, crash recovery, compaction. |
| `internal/httpapi` | The JSON API. |
| `internal/ui` | Serves the embedded web UI. |
| `web/` | The UI's source: data layer, views, the flow canvas, the simulator. |
| `docs/` | Concepts, architecture, decisions, roadmap. |
| `journal/` | Design decisions, execution log and learnings. Read it before changing anything. |

## Licence

MIT. See [LICENSE](LICENSE).
