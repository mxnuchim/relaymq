// A request pool for the simulator: at most three requests in flight, in
// priority order.
//
// Why three: the page talks HTTP/1.1 to the broker (Go's server speaks h2
// only over TLS), and a browser opens at most six connections per host. The
// event stream holds one for as long as the page is open. If the simulator
// could use all the rest, a dead-letter page or the queue refresh would wait
// behind it and the UI would feel broken while a simulation runs. Three for
// the simulator leaves two for everything else (LEARNINGS 2026-12-04).
//
// The same reason is why simulated consumers never long-poll: a 20-second
// receive would pin a slot for 20 seconds. They ask with wait=0 on a jittered
// tick instead (see engine.ts).

/** Lower runs first. Settling work already done beats taking on more. */
export const Priority = {
  /** ack, nack, extend: a lease is ticking, so these go first. */
  settle: 0,
  publish: 1,
  receive: 2,
} as const;
export type Priority = (typeof Priority)[keyof typeof Priority];

interface Job {
  run: () => Promise<unknown>;
  resolve: (v: unknown) => void;
  reject: (e: unknown) => void;
}

export class RequestPool {
  private readonly lanes: Job[][] = [[], [], []];
  private active = 0;

  constructor(readonly max = 3) {}

  /** Runs fn when a slot is free, in priority order, first come first served within a priority. */
  run<T>(priority: Priority, fn: () => Promise<T>): Promise<T> {
    return new Promise<T>((resolve, reject) => {
      this.lanes[priority]!.push({ run: fn, resolve: resolve as (v: unknown) => void, reject });
      this.pump();
    });
  }

  /** Requests waiting for a slot, at one priority or in all. */
  waiting(priority?: Priority): number {
    if (priority !== undefined) return this.lanes[priority]!.length;
    return this.lanes.reduce((n, l) => n + l.length, 0);
  }

  get inFlight(): number {
    return this.active;
  }

  /** Drops everything still waiting. Requests already sent finish on their own. */
  clear(reason: unknown = new Error("pool cleared")): void {
    for (const lane of this.lanes) for (const job of lane.splice(0)) job.reject(reason);
  }

  private pump(): void {
    while (this.active < this.max) {
      const job = this.next();
      if (!job) return;
      this.active++;
      // Run on a fresh microtask so a job that throws synchronously still
      // rejects its own promise instead of unwinding the pump.
      Promise.resolve()
        .then(job.run)
        .then(job.resolve, job.reject)
        .finally(() => {
          this.active--;
          this.pump();
        });
    }
  }

  private next(): Job | undefined {
    for (const lane of this.lanes) if (lane.length) return lane.shift();
    return undefined;
  }
}
