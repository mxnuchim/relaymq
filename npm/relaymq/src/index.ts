// relaymq: the client. Runs wherever fetch does. The broker launcher
// (startBroker) is Node-only and lives in "relaymq/broker", so importing this
// never pulls a Node module into a browser bundle.
export { RelayMQ, DEFAULT_URL, type ClientOptions } from "./client.js";
export { Consumer, type ConsumeOptions, type Handler } from "./consume.js";
export { RelayMQError, ApiError, ConnectionError, LeaseLostError, JobFailedError } from "./errors.js";
export type {
  DeadCause,
  DeadLetter,
  DeadPage,
  Delivery,
  Job,
  PublishOptions,
  Published,
  QueueConfig,
  QueueInfo,
  QueueStats,
} from "./types.js";
