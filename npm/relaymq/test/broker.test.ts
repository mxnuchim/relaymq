import { spawn } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { describe, expect, it } from "vitest";
import { binaryPath, startBroker } from "../src/broker.js";
import { RelayMQError } from "../src/index.js";

describe("startBroker()", () => {
  it("starts a broker on a free port, serves the API and the UI, and stops it", async () => {
    const b = await startBroker();
    expect(b.url, "where it listens").toMatch(/^http:\/\/127\.0\.0\.1:\d+$/);
    expect((await b.client.health()).status, "health").toBe("ok");
    const page = await fetch(b.url + "/");
    expect(page.headers.get("content-type"), "the UI is served at /").toContain("text/html");
    await b.stop();
    expect(b.process.exitCode, "it exited cleanly on SIGTERM").toBe(0);
    await expect(fetch(b.url + "/healthz"), "nothing listens after stop").rejects.toThrow();
  });

  it("keeps queues in a data dir across restarts, and keeps nothing in memory mode", async () => {
    const dir = mkdtempSync(join(tmpdir(), "relaymq-data-"));
    try {
      const a = await startBroker({ dataDir: dir });
      await a.client.publish("kept", 1);
      await a.stop();
      const b = await startBroker({ dataDir: dir });
      expect((await b.client.queue("kept")).stats.ready, "after a restart on the same data dir").toBe(1);
      await b.stop();

      const m1 = await startBroker();
      await m1.client.publish("gone", 1);
      await m1.stop();
      const m2 = await startBroker();
      expect(await m2.client.queues(), "a fresh in-memory broker").toEqual([]);
      await m2.stop();
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });

  it("stops at the end of an `await using` scope", async () => {
    let url = "";
    {
      await using b = await startBroker();
      url = b.url;
      expect((await b.client.health()).status).toBe("ok");
    }
    await expect(fetch(url + "/healthz"), "after the scope").rejects.toThrow();
  });

  it("says why it failed when the broker cannot start", async () => {
    const err = await startBroker({ dataDir: "" }).catch((e: unknown) => e);
    expect(err, "the error").toBeInstanceOf(RelayMQError);
    expect((err as Error).message, "it includes the broker's own explanation").toMatch(/data-dir must not be empty/);
  });

  it("passes each log line to onLog", async () => {
    const lines: string[] = [];
    const b = await startBroker({ onLog: (l) => lines.push(l) });
    await b.stop();
    expect(lines.some((l) => l.includes('msg="relaymq listening"')), "the listening line").toBe(true);
    expect(lines.some((l) => l.includes('msg="relaymq stopped"')), "the stopped line").toBe(true);
  });
});

describe("binaryPath()", () => {
  it("uses RELAYMQ_BINARY when set", () => {
    expect(binaryPath(), "the override").toBe(process.env.RELAYMQ_BINARY);
  });

  it("without it, names the missing platform package and how to fix it", () => {
    const was = process.env.RELAYMQ_BINARY;
    delete process.env.RELAYMQ_BINARY;
    try {
      expect(() => binaryPath(), "no platform package is installed in this repo").toThrow(
        new RegExp(`@relaymq/${process.platform}-${process.arch}.*RELAYMQ_BINARY`),
      );
    } finally {
      process.env.RELAYMQ_BINARY = was;
    }
  });
});

describe("the relaymq command", () => {
  const launcher = resolve(import.meta.dirname, "../bin/relaymq.js");
  const run = (args: string[]) =>
    new Promise<{ code: number | null; out: string; err: string }>((done) => {
      const p = spawn(process.execPath, [launcher, ...args], { env: process.env });
      let out = "";
      let err = "";
      p.stdout.on("data", (d: Buffer) => (out += d));
      p.stderr.on("data", (d: Buffer) => (err += d));
      p.on("exit", (code) => done({ code, out, err }));
    });

  it("runs the broker with the arguments it was given, and passes back its output and exit code", async () => {
    const v = await run(["version"]);
    expect(v, "relaymq version").toMatchObject({ code: 0, out: expect.stringMatching(/^relaymq \S+\n$/) });
    const bad = await run(["--nope"]);
    expect(bad.code, "an unknown flag's exit code").toBe(2);
    expect(bad.err, "and its usage text").toContain("Usage:");
  });

  it("passes SIGTERM on, so the broker shuts down gracefully", async () => {
    const p = spawn(process.execPath, [launcher, "--addr", "127.0.0.1:0", "--data-dir", "memory"], { env: process.env });
    let err = "";
    await new Promise<void>((ready) =>
      p.stderr.on("data", (d: Buffer) => {
        err += d;
        if (err.includes("relaymq listening")) ready();
      }),
    );
    const exited = new Promise<number | null>((done) => p.on("exit", (code) => done(code)));
    p.kill("SIGTERM");
    expect(await exited, "the launcher's exit code").toBe(0);
    expect(err, "the broker logged a clean stop").toContain("relaymq stopped");
  });

  // What npx does on Linux: the launcher runs under a shell that does not get
  // out of the way, and the shell is killed. `& … wait` keeps sh in between on
  // every platform, as Ubuntu's dash does for npm.
  const underShell = async (env: NodeJS.ProcessEnv) => {
    const cmd = `'${process.execPath}' '${launcher}' --addr 127.0.0.1:0 --data-dir memory & echo $!; wait`;
    const sh = spawn("sh", ["-c", cmd], { env });
    let out = "";
    let err = "";
    sh.stdout.on("data", (d: Buffer) => (out += d));
    sh.stderr.on("data", (d: Buffer) => (err += d));
    // stderr closes once every process holding it is gone: sh, the launcher and the broker.
    const closed = new Promise<void>((done) => sh.stderr.on("close", () => done()));
    const url = await new Promise<string>((ready) =>
      sh.stderr.on("data", () => {
        const m = /msg="relaymq listening".* url=(\S+)/.exec(err);
        if (m) ready(m[1]!);
      }),
    );
    const launcherPid = Number(out.trim());
    sh.kill("SIGKILL");
    return { url, launcherPid, closed, log: () => err };
  };

  it("under npm, stops the broker gracefully when the shell npm ran it in dies", async () => {
    const r = await underShell({ ...process.env, npm_lifecycle_event: "npx" });
    await r.closed;
    expect(r.log(), "the broker logged a clean stop").toContain("relaymq stopped");
    await expect(fetch(`${r.url}/healthz`), "nothing answers any more").rejects.toThrow();
  });

  it("outside npm, keeps the broker running when the shell it was started from exits", async () => {
    const env = { ...process.env };
    delete env.npm_lifecycle_event;
    const r = await underShell(env);
    try {
      await new Promise((t) => setTimeout(t, 1500));
      const health = await (await fetch(`${r.url}/healthz`)).json();
      expect(health.status, "the broker still answers").toBe("ok");
    } finally {
      process.kill(r.launcherPid, "SIGTERM");
      await r.closed;
    }
  });
});
