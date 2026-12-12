// Every error this package throws or reports is a RelayMQError, so one
// `instanceof` check catches them all. The subclasses say what went wrong in a
// way a program can act on.

/** The base class of every error from this package. */
export class RelayMQError extends Error {
  override name = "RelayMQError";
}

/**
 * The broker answered with an error. `code` is the broker's stable error code
 * (README "Errors"), such as `queue_not_found` or `not_leased`.
 */
export class ApiError extends RelayMQError {
  override name = "ApiError";
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
  ) {
    super(message);
  }
}

/** The broker could not be reached: it is not running, or the network failed. */
export class ConnectionError extends RelayMQError {
  override name = "ConnectionError";
}

/**
 * A job's lease ended before the job finished: the broker gave the message
 * back to the queue, so another consumer may be working on it now. Anything
 * the job does from here on may be duplicate work. The job's `signal` is
 * aborted with this error, and its result is not acked or nacked.
 */
export class LeaseLostError extends RelayMQError {
  override name = "LeaseLostError";
  constructor(
    readonly queue: string,
    readonly messageId: number,
    message: string,
    options?: ErrorOptions,
  ) {
    super(message, options);
  }
}

/** Wraps an error thrown by a job handler, so onError can tell it from the broker's. */
export class JobFailedError extends RelayMQError {
  override name = "JobFailedError";
  constructor(
    readonly queue: string,
    readonly messageId: number,
    readonly attempt: number,
    options: ErrorOptions,
  ) {
    super(`job ${messageId} on ${queue} failed on attempt ${attempt}: ${describe(options.cause)}`, options);
  }
}

function describe(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}

/** True for the answers that mean "you no longer hold this lease". */
export function isLeaseGone(e: unknown): e is ApiError {
  return e instanceof ApiError && (e.status === 404 || e.status === 409);
}
