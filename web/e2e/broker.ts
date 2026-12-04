// A real broker per test: started on a free port with its own data dir, and
// killable (SIGTERM or SIGKILL) and restartable on the same port and data
// dir, so tests can watch the UI recover.
import { spawn, type ChildProcess } from "node:child_process";
import { mkdtempSync } from "node:fs";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test as base } from "@playwright/test";

async function freePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const srv = createServer();
    srv.listen(0, "127.0.0.1", () => {
      const addr = srv.address();
      if (addr && typeof addr === "object") srv.close(() => resolve(addr.port));
      else reject(new Error("no port"));
    });
  });
}

export class Broker {
  proc: ChildProcess | null = null;
  log = "";
  constructor(
    readonly port: number,
    readonly dataDir: string,
  ) {}

  get url(): string {
    return `http://127.0.0.1:${this.port}`;
  }

  async start(): Promise<void> {
    const bin = process.env.RELAYMQ_BIN;
    if (!bin) throw new Error("RELAYMQ_BIN is not set: run through playwright, which builds it in global-setup");
    this.proc = spawn(bin, ["--addr", `127.0.0.1:${this.port}`, "--data-dir", this.dataDir], { stdio: ["ignore", "pipe", "pipe"] });
    this.proc.stderr?.on("data", (d) => (this.log += String(d)));
    // Wait for /healthz rather than sleeping (LEARNINGS 2026-12-04).
    const deadline = Date.now() + 10_000;
    for (;;) {
      try {
        const r = await fetch(`${this.url}/healthz`);
        if (r.ok) return;
      } catch {
        // not up yet
      }
      if (Date.now() > deadline) throw new Error(`broker did not start:\n${this.log}`);
      await new Promise((r) => setTimeout(r, 50));
    }
  }

  async stop(signal: NodeJS.Signals = "SIGTERM"): Promise<void> {
    const p = this.proc;
    if (!p || p.exitCode !== null) return;
    const exited = new Promise<void>((r) => p.once("exit", () => r()));
    p.kill(signal);
    await exited;
    this.proc = null;
  }

  async api<T = unknown>(method: string, path: string, body?: unknown): Promise<{ status: number; data: T }> {
    const r = await fetch(`${this.url}${path}`, {
      method,
      headers: body === undefined ? undefined : { "Content-Type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
    const text = await r.text();
    return { status: r.status, data: (text ? JSON.parse(text) : null) as T };
  }
}

export const test = base.extend<{ broker: Broker }>({
  broker: async ({}, use) => {
    const b = new Broker(await freePort(), mkdtempSync(join(tmpdir(), "relaymq-data-")));
    await b.start();
    await use(b);
    await b.stop("SIGKILL");
  },
});
export { expect } from "@playwright/test";

/**
 * Runs tools/loadgen against a broker (built in global-setup). Resolves when
 * it exits; it stops by itself after `-for`.
 */
export function runLoad(broker: Broker, args: string[]): Promise<void> {
  const bin = process.env.RELAYMQ_LOADGEN;
  if (!bin) throw new Error("RELAYMQ_LOADGEN is not set: run through playwright, which builds it in global-setup");
  const p = spawn(bin, ["-addr", broker.url, "-quiet", ...args], { stdio: "ignore" });
  return new Promise((resolve, reject) => {
    p.once("exit", (code) => (code === 0 ? resolve() : reject(new Error(`loadgen exited with ${code}`))));
  });
}
