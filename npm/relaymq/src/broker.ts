// relaymq/broker: run the broker from Node. Node-only (it spawns a process),
// which is why it is a separate entry point from the client.
//
// The broker is a native binary, not JavaScript. It reaches the user the way
// esbuild's does: the relaymq package lists one optional dependency per
// platform (@relaymq/darwin-arm64, @relaymq/linux-x64, ...), each declaring
// its `os` and `cpu`, so npm installs only the one that matches the machine.
import { spawn, type ChildProcess } from "node:child_process";
import { createRequire } from "node:module";
import { RelayMQ } from "./client.js";
import { RelayMQError } from "./errors.js";

/** The platforms with a prebuilt broker, as `${process.platform}-${process.arch}`. */
export const PLATFORMS = ["darwin-arm64", "darwin-x64", "linux-arm64", "linux-x64", "win32-arm64", "win32-x64"] as const;

/**
 * The path of the broker binary for this machine. RELAYMQ_BINARY overrides
 * it, to run a broker built from source.
 */
export function binaryPath(): string {
  const override = process.env.RELAYMQ_BINARY;
  if (override) return override;
  const platform = `${process.platform}-${process.arch}`;
  const exe = process.platform === "win32" ? "relaymq.exe" : "relaymq";
  const pkg = `@relaymq/${platform}`;
  try {
    return createRequire(import.meta.url).resolve(`${pkg}/bin/${exe}`);
  } catch (err) {
    const supported = (PLATFORMS as readonly string[]).includes(platform);
    throw new RelayMQError(
      supported
        ? `the RelayMQ broker for ${platform} is not installed. It comes with relaymq as the optional dependency ${pkg}, ` +
            `and npm skips an optional dependency it cannot get without an error: after --omit=optional, or when the release ` +
            `was only minutes old. Reinstall relaymq (for npx, clear its cache first: npm cache npx rm), ` +
            `or set RELAYMQ_BINARY to a relaymq binary.`
        : `there is no prebuilt RelayMQ broker for ${platform}. Build one from source (go build ./cmd/relaymq) and set RELAYMQ_BINARY to it.`,
      { cause: err },
    );
  }
}

export interface StartBrokerOptions {
  /** Port to listen on. Default 0: any free port (read it from `url`). */
  port?: number;
  /** Interface to listen on. Default 127.0.0.1, so nothing outside this machine can reach it. */
  host?: string;
  /**
   * Where queues are kept. Default "memory": nothing is written to disk and
   * everything is gone when it stops, which suits tests and scripts. Give a
   * directory to keep queues across restarts.
   */
  dataDir?: string;
  /** The broker binary to run. Default: binaryPath(). */
  binary?: string;
  /** Receives each line the broker logs. Default: they are dropped. */
  onLog?: (line: string) => void;
  /** How long to wait for it to start listening. Default 10s. */
  timeoutMs?: number;
}

export interface RunningBroker {
  /** Where it listens, e.g. http://127.0.0.1:53117. */
  readonly url: string;
  /** A client for it. */
  readonly client: RelayMQ;
  readonly process: ChildProcess;
  /** Stops it gracefully (SIGTERM, which drains requests first) and waits for it to exit. */
  stop(): Promise<void>;
  /** `await using broker = await startBroker()` stops it at the end of the scope. */
  [Symbol.asyncDispose](): Promise<void>;
}

/**
 * Starts a broker as a child process and resolves once it is listening. It
 * is stopped when this process exits, and by stop().
 *
 * ```ts
 * import { startBroker } from "relaymq/broker";
 * const broker = await startBroker();
 * await broker.client.publish("emails", { to: "ada@example.com" });
 * await broker.stop();
 * ```
 */
export async function startBroker(options: StartBrokerOptions = {}): Promise<RunningBroker> {
  const bin = options.binary ?? binaryPath();
  const addr = `${options.host ?? "127.0.0.1"}:${options.port ?? 0}`;
  const args = ["--addr", addr, "--data-dir", options.dataDir ?? "memory"];
  const child = spawn(bin, args, { stdio: ["ignore", "ignore", "pipe"], windowsHide: true });

  // Ending this process ends the broker too, so a crashed test run or a
  // script that forgot stop() leaves nothing listening.
  const killOnExit = () => child.kill();
  process.once("exit", killOnExit);
  const exited = new Promise<void>((resolve) => child.once("exit", () => resolve()));
  void exited.then(() => process.off("exit", killOnExit));

  const url = await new Promise<string>((resolve, reject) => {
    const seen: string[] = [];
    let buf = "";
    const timer = setTimeout(() => fail(`it did not start listening within ${options.timeoutMs ?? 10_000}ms`), options.timeoutMs ?? 10_000);
    function fail(why: string) {
      clearTimeout(timer);
      child.kill();
      reject(new RelayMQError(`could not start the broker (${bin} ${args.join(" ")}): ${why}${seen.length ? `\n${seen.join("\n")}` : ""}`));
    }
    const onError = (err: Error) => fail(err.message);
    const onEarlyExit = (code: number | null, signal: NodeJS.Signals | null) => fail(`it exited (${signal ?? `code ${code}`}) before it was ready`);
    child.once("error", onError);
    child.once("exit", onEarlyExit);
    // Keep reading stderr for the broker's whole life: a pipe nobody reads
    // fills up, and then the broker blocks on its next log line.
    child.stderr!.setEncoding("utf8");
    child.stderr!.on("data", (chunk: string) => {
      buf += chunk;
      let nl: number;
      while ((nl = buf.indexOf("\n")) >= 0) {
        const line = buf.slice(0, nl);
        buf = buf.slice(nl + 1);
        options.onLog?.(line);
        if (seen.length < 50) seen.push(line);
        // The broker's own announcement, with the port it actually bound.
        const m = /msg="relaymq listening".* url=(\S+)/.exec(line);
        if (m) {
          clearTimeout(timer);
          // Only these two: stop() is waiting on its own exit listener.
          child.off("exit", onEarlyExit);
          child.off("error", onError);
          resolve(m[1]!);
        }
      }
    });
  });

  const stop = async () => {
    if (child.exitCode === null && child.signalCode === null) {
      child.kill("SIGTERM");
      const force = setTimeout(() => child.kill("SIGKILL"), 10_000);
      await exited;
      clearTimeout(force);
    }
  };
  return { url, client: new RelayMQ(url), process: child, stop, [Symbol.asyncDispose]: stop };
}
