# relaymq

A lightweight, local-first message broker for background jobs. One install gives you:

- **the broker**: `npx relaymq` starts it, with a live UI at http://localhost:7070;
- **a tiny TypeScript client**: publish jobs, and consume them with leases, retries and dead letters handled for you.

```sh
npm install relaymq
npx relaymq
```

```
  ● RelayMQ is running  v0.1.0

    Open   http://localhost:7070
    API    http://localhost:7070/v1
    Data   relaymq-data (kept across restarts)
```

## Publish and consume

```ts
import { RelayMQ } from "relaymq";

const mq = new RelayMQ(); // http://localhost:7070, or RELAYMQ_URL

// Anywhere in your app: queue a job. The queue is created on first use.
await mq.publish("emails", { to: "ada@example.com", template: "welcome" });

// In a worker:
const worker = mq.consume("emails", async (job) => {
  await sendEmail(job.body);
});
// Returns → the job is acked. Throws → it is retried after a backoff,
// and after the last attempt it becomes a dead letter you can inspect.

process.on("SIGTERM", () => worker.stop()); // finishes running jobs first
```

While a handler runs, its lease is extended for you, so a slow job is never handed to a second worker. If the lease is lost anyway (the process stalled, or the broker could not be reached for too long), `job.signal` is aborted with a `LeaseLostError`: pass it to `fetch` and friends to stop work that no longer counts.

### Options

```ts
mq.consume("emails", handler, {
  concurrency: 4,          // jobs at once; default 1
  consumer: "mailer-1",    // the name the UI shows; default a generated one
  onError: (err, job) => log.warn(err), // failed jobs, lost leases, connection trouble
  signal: abortController.signal,       // stop() when aborted
});

await mq.publish("emails", body, {
  delayMs: 60_000,         // hold it for a minute
  dedupeKey: "welcome-ada" // publishing again with the same key adds nothing
});
```

### Everything else

```ts
await mq.createQueue("emails", { leaseMs: 30_000, maxAttempts: 5, backoffBaseMs: 1_000 });
await mq.queue("emails");          // settings and counts: ready, leased, delayed, acked, dead
await mq.queues();
await mq.deadLetters("emails", { includeBodies: true });
await mq.requeue("emails", id);
await mq.deleteQueue("emails");

// By hand, instead of consume():
const d = await mq.receive("emails", { consumer: "me", waitMs: 20_000 });
if (d) { /* ... */ await d.ack(); } // or d.nack(), d.extend()
```

Every error is a `RelayMQError`: `ApiError` (with the broker's `status` and `code`), `ConnectionError`, `LeaseLostError` or `JobFailedError`.

The client uses only `fetch`, so it runs in Node 20.19+, Bun, Deno, browsers and edge runtimes.

## Run the broker from code

For tests and scripts, start a throwaway broker on a free port:

```ts
import { startBroker } from "relaymq/broker";

await using broker = await startBroker(); // in memory, on a free port
await broker.client.publish("emails", { to: "ada@example.com" });
// stopped at the end of the scope (or call broker.stop())
```

`startBroker({ dataDir: "./data" })` keeps queues on disk across restarts; `port`, `host` and `onLog` are there too.

## The broker command

`npx relaymq` takes the broker's own flags:

| Flag | Environment | Default | |
|---|---|---|---|
| `--addr` | `RELAYMQ_ADDR` | `:7070` | Listen address. |
| `--data-dir` | `RELAYMQ_DATA_DIR` | `relaymq-data` | Where queues are kept. `memory` keeps nothing. |

`npx relaymq version` prints the version. Prebuilt brokers ship for macOS, Linux (including Alpine) and Windows, on x64 and arm64; npm downloads only the one for your machine. It is a single native binary with no dependencies.

Any language can use the broker over HTTP. The [API reference](https://github.com/mxnuchim/relaymq#api-reference) has every endpoint.
