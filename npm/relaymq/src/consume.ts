// consume(): the reason to use this package instead of fetch. Three things it
// gets right (docs/ROADMAP.md §4):
//
//  1. Automatic lease extension. While a handler runs, its lease is extended
//     at half the remaining time, and the timer stops the moment it settles.
//  2. Ack on return, nack on throw. No ceremony on the common path.
//  3. Honest failure. If the lease is lost anyway (the process stalled, the
//     broker was unreachable for too long, the queue was deleted), the job's
//     signal is aborted with a LeaseLostError and onError hears about it. The
//     message is then not settled: the broker has already given it to someone
//     else, and an ack would be refused.
import type { RelayMQ } from "./client.js";
import { ApiError, ConnectionError, JobFailedError, LeaseLostError, RelayMQError, isLeaseGone } from "./errors.js";
import { request, queuePath } from "./http.js";
import type { Delivery, Job } from "./types.js";

export type Handler<T = unknown> = (job: Job<T>) => unknown;

export interface ConsumeOptions {
  /** How many jobs to run at once. Default 1: one job at a time, in order of delivery. */
  concurrency?: number;
  /** The consumer id the broker and the UI show. Default: a generated one, like "node-4120-k3f9". */
  consumer?: string;
  /**
   * Called for every failure that does not stop the consumer: a handler that
   * threw (JobFailedError), a lost lease (LeaseLostError), or a broker that
   * could not be reached (ConnectionError, retried with backoff). Default:
   * console.error. It is never called for a deliberate stop().
   */
  onError?: (error: RelayMQError, job?: Job) => void;
  /** Stops the consumer when aborted, like calling stop(). */
  signal?: AbortSignal;
}

/** How long one receive waits for a message before asking again. */
const WAIT_MS = 20_000;
/** How often to look again for a queue that does not exist yet. */
const MISSING_QUEUE_MS = 1_000;
const BACKOFF_MIN_MS = 500;
const BACKOFF_MAX_MS = 10_000;
/** Never extend more often than this, however short the lease looks. */
const MIN_EXTEND_GAP_MS = 100;

interface WireDelivery {
  id: number;
  body: unknown;
  attempt: number;
  lease_deadline: string;
}

/** A running consume() loop. */
export class Consumer {
  readonly queue: string;
  /** The consumer id the broker knows this consumer by. */
  readonly id: string;
  readonly concurrency: number;
  private stopping = false;
  private active = 0;
  /** Ends in-flight receives and backoff sleeps on stop(). */
  private readonly abort = new AbortController();
  private readonly done: Promise<void>;
  private readonly onError: (error: RelayMQError, job?: Job) => void;

  /** @internal Use RelayMQ.consume(). */
  constructor(
    private readonly client: RelayMQ,
    queue: string,
    private readonly handler: Handler<unknown>,
    options: ConsumeOptions,
  ) {
    this.queue = queue;
    this.id = options.consumer ?? defaultConsumerId();
    this.concurrency = Math.max(1, Math.floor(options.concurrency ?? 1));
    this.onError = options.onError ?? ((e) => console.error(`relaymq: ${e.message}`));
    this.done = Promise.all(Array.from({ length: this.concurrency }, () => this.loop())).then(() => undefined);
    if (options.signal) {
      if (options.signal.aborted) void this.stop();
      else options.signal.addEventListener("abort", () => void this.stop(), { once: true });
    }
  }

  /** True until stop() is called. */
  get running(): boolean {
    return !this.stopping;
  }

  /** Jobs whose handler is running right now. */
  get inFlight(): number {
    return this.active;
  }

  /**
   * Stops taking new messages and resolves once every running job has
   * finished and been settled. Jobs are not interrupted; a job that needs to
   * stop early should watch its own signal or a flag of yours.
   */
  stop(): Promise<void> {
    if (!this.stopping) {
      this.stopping = true;
      this.abort.abort();
    }
    return this.done;
  }

  // --- one slot of concurrency --------------------------------------------------

  private async loop(): Promise<void> {
    let backoff = 0;
    const p = new URLSearchParams({ consumer: this.id, wait: `${WAIT_MS}ms` });
    const path = `${queuePath(this.queue)}/receive?${p}`;
    while (!this.stopping) {
      let d: WireDelivery | null;
      try {
        d = await request<WireDelivery>(this.client.transport, "POST", path, undefined, this.abort.signal);
        backoff = 0;
      } catch (e) {
        if (this.stopping) return;
        if (e instanceof ApiError && e.code === "queue_not_found") {
          // Nothing has been published yet; the queue appears with the first message.
          await this.sleep(MISSING_QUEUE_MS);
          continue;
        }
        backoff = backoff === 0 ? BACKOFF_MIN_MS : Math.min(BACKOFF_MAX_MS, backoff * 2);
        this.report(asRelayError(e));
        await this.sleep(backoff * (0.75 + Math.random() * 0.5));
        continue;
      }
      // A delivery that lands just as stop() is called is run anyway: it is
      // leased to us, and finishing it is cheaper than giving it back.
      if (d) await this.run(this.client.delivery(this.queue, this.id, d));
    }
  }

  private async run(d: Delivery<unknown>): Promise<void> {
    this.active++;
    const ctl = new AbortController();
    let lost: LeaseLostError | undefined;
    let finished = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const job: Job<unknown> = {
      queue: d.queue,
      id: d.id,
      body: d.body,
      attempt: d.attempt,
      get leaseDeadline() {
        return d.leaseDeadline;
      },
      consumer: d.consumer,
      signal: ctl.signal,
    };

    const loseLease = (why: string, cause: unknown) => {
      if (lost) return;
      lost = new LeaseLostError(d.queue, d.id, `lost the lease on job ${d.id} in ${d.queue}: ${why}`, { cause });
      ctl.abort(lost);
      this.report(lost, job);
    };

    // Extend at half the time left. The deadline is the broker's clock and
    // Date.now() is ours, so this assumes the two agree to within a fraction
    // of a lease, which holds on one machine and with NTP. A client clock
    // that runs ahead only makes extensions come early.
    const nextIn = () => Math.max(MIN_EXTEND_GAP_MS, (d.leaseDeadline.getTime() - Date.now()) / 2);
    const extend = async () => {
      timer = undefined;
      if (finished || lost) return;
      try {
        await d.extend();
        if (!finished) timer = setTimeout(extend, nextIn());
      } catch (e) {
        if (finished) return;
        if (isLeaseGone(e)) return loseLease(e.message, e);
        if (Date.now() < d.leaseDeadline.getTime()) {
          // The broker did not answer, but the lease may still be ours: keep trying.
          this.report(asRelayError(e), job);
          timer = setTimeout(extend, Math.min(1_000, nextIn()));
        } else {
          loseLease("the broker could not be reached to extend it before it ran out", e);
        }
      }
    };
    timer = setTimeout(extend, nextIn());

    let failed = false;
    let failure: unknown;
    try {
      await this.handler(job);
    } catch (e) {
      failed = true;
      failure = e;
    }
    finished = true;
    if (timer !== undefined) clearTimeout(timer);

    try {
      if (failed) this.report(new JobFailedError(d.queue, d.id, d.attempt, { cause: failure }), job);
      // A lost lease is not settled: the message is already someone else's.
      if (!lost) await (failed ? d.nack() : d.ack());
    } catch (e) {
      if (isLeaseGone(e)) {
        this.report(new LeaseLostError(d.queue, d.id, `lost the lease on job ${d.id} in ${d.queue} before it could be ${failed ? "nacked" : "acked"}: ${e.message}`, { cause: e }), job);
      } else {
        this.report(asRelayError(e), job);
      }
    } finally {
      this.active--;
    }
  }

  private report(e: RelayMQError, job?: Job<unknown>): void {
    try {
      this.onError(e, job);
    } catch {
      // An onError that throws must not take the consumer down with it.
    }
  }

  /** Waits ms, or less if stop() is called. */
  private sleep(ms: number): Promise<void> {
    return new Promise((resolve) => {
      if (this.abort.signal.aborted) return resolve();
      const t = setTimeout(done, ms);
      this.abort.signal.addEventListener("abort", done, { once: true });
      function done() {
        clearTimeout(t);
        resolve();
      }
    });
  }
}

function asRelayError(e: unknown): RelayMQError {
  if (e instanceof RelayMQError) return e;
  return new ConnectionError(e instanceof Error ? e.message : String(e), { cause: e });
}

function defaultConsumerId(): string {
  const pid = (globalThis as { process?: { pid?: number } }).process?.pid;
  const rand = Math.random().toString(36).slice(2, 6);
  return pid === undefined ? `consumer-${rand}` : `node-${pid}-${rand}`;
}
