#!/usr/bin/env node
// Installs the packed tarballs (npm/scripts/build.mjs) into a fresh copy of
// examples/node, the way a user's `npm install relaymq` would, and checks
// that what they would get works:
//
//   1. `npx relaymq version` runs the native broker for this machine.
//   2. `npx relaymq` starts the broker and its UI, and the broker stops on SIGTERM;
//      so does the installed `relaymq` command run directly, with exit code 0.
//   3. The example's TypeScript typechecks against the published types,
//      with NodeNext, bundler and node10 (CommonJS) module resolution.
//   4. `npm run demo` runs: startBroker, publish, consume, retries, dead letters.
//   5. CommonJS code can require() both entry points.
//   6. A worker and a producer in separate processes, against `npx relaymq`.
//
// Nothing is published, and the repository is not touched: it all happens in
// a temporary directory, removed at the end unless KEEP=1.
import { execFileSync, spawn, spawnSync } from "node:child_process";
import { cpSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";

const repo = resolve(import.meta.dirname, "../..");
const tarballs = join(repo, "npm/dist/tarballs");
const version = JSON.parse(readFileSync(join(repo, "npm/relaymq/package.json"), "utf8")).version;
const host = `${process.platform}-${process.arch}`;
const files = readdirSync(tarballs);
const main = files.find((f) => f === `relaymq-${version}.tgz`);
const platform = files.find((f) => f === `relaymq-${host}-${version}.tgz`);
if (!main || !platform) fail(`build first (node npm/scripts/build.mjs --host): need relaymq-${version}.tgz and relaymq-${host}-${version}.tgz in ${tarballs}`);

const tmp = mkdtempSync(join(tmpdir(), "relaymq-smoke-"));
const app = join(tmp, "app");
cpSync(join(repo, "examples/node"), app, { recursive: true, filter: (src) => !src.includes("node_modules") });
let failed = false;

try {
  step(`npm install the tarballs into ${app}`);
  sh("npm", ["install", "--no-audit", "--no-fund", join(tarballs, main), join(tarballs, platform)], { cwd: app });

  step("1. npx relaymq version");
  const v = sh("npx", ["relaymq", "version"], { cwd: app }).trim();
  check(v === `relaymq ${version}`, `the installed broker reports "${v}", want "relaymq ${version}"`);

  step("2. npx relaymq serves the API and the UI, and stops on SIGTERM");
  await serveAndStop();

  step("3. the example typechecks against the published types");
  const tsc = join(app, "node_modules/typescript/bin/tsc");
  sh(process.execPath, [tsc, "--noEmit", "-p", "tsconfig.json"], { cwd: app });
  for (const [name, options] of [
    ["bundler", { module: "ESNext", moduleResolution: "bundler" }],
    ["node10", { module: "CommonJS", moduleResolution: "node10", ignoreDeprecations: "6.0" }],
  ]) {
    writeFileSync(
      join(app, `tsconfig.${name}.json`),
      JSON.stringify({
        compilerOptions: { target: "ES2022", strict: true, noEmit: true, skipLibCheck: true, types: ["node"], ...options },
        files: ["check.ts"],
      }),
    );
  }
  writeFileSync(
    join(app, "check.ts"),
    `import { RelayMQ, LeaseLostError, type Job } from "relaymq";\nimport { startBroker } from "relaymq/broker";\n` +
      `const mq: RelayMQ = new RelayMQ();\nconst h = (job: Job<{ n: number }>) => job.body.n + 1;\nmq.consume("q", h);\nvoid startBroker; void LeaseLostError;\n`,
  );
  sh(process.execPath, [tsc, "-p", "tsconfig.bundler.json"], { cwd: app });
  sh(process.execPath, [tsc, "-p", "tsconfig.node10.json"], { cwd: app });

  step("4. npm run demo");
  const demo = sh("npm", ["run", "--silent", "demo"], { cwd: app });
  process.stdout.write(demo);
  check(/done: 18 acked, 2 dead/.test(demo), "the demo ends with 18 acked and 2 dead (jobs 7 and 14 always fail)");

  step("5. require() from CommonJS");
  const cjs = sh(process.execPath, ["-e", `const { RelayMQ } = require("relaymq"); const { startBroker } = require("relaymq/broker"); console.log(typeof RelayMQ, typeof startBroker)`], { cwd: app });
  check(cjs.trim() === "function function", `require() gave "${cjs.trim()}", want "function function"`);

  step("6. a worker and a producer, in their own processes, against npx relaymq");
  await workerAndProducer();
} catch (e) {
  failed = true;
  console.error(`\nsmoke: ${e.message}`);
  // On GitHub Actions, an annotation: readable on the run page without the log.
  if (process.env.GITHUB_ACTIONS) console.log(`::error title=npm smoke test::${e.message.replace(/%/g, "%25").replace(/\r?\n/g, "%0A")}`);
} finally {
  // A broker that ignored SIGTERM would outlive us: stop anything still running from the app.
  spawnSync("pkill", ["-KILL", "-f", app]);
  if (process.env.KEEP) console.log(`\nkept ${tmp}`);
  else rmSync(tmp, { recursive: true, force: true });
}
if (failed) process.exit(1);
console.log(`\nsmoke: relaymq ${version} works as installed from its tarballs, on ${host}.`);

// --- steps -----------------------------------------------------------------

async function serveAndStop() {
  const b = await broker();
  const health = await (await fetch(`${b.url}/healthz`)).json();
  check(health.status === "ok", "GET /healthz says ok");
  const page = await fetch(`${b.url}/`);
  check((page.headers.get("content-type") ?? "").includes("text/html"), "GET / serves the UI");

  // SIGTERM to npx. npm forwards it to its child, a `sh -c` running our
  // launcher. Whether npx itself then exits 0 or "killed by SIGTERM" is up to
  // npm and to which shell sh is (bash, as on macOS, replaces itself with the
  // command; dash, as on Ubuntu, may not), so either is accepted. What users
  // rely on is that the broker stops (journal/LEARNINGS.md, 2026-12-12).
  const tree = processTree(b.pid);
  const npx = await b.stop();
  check(npx.code === 0 || npx.signal === "SIGTERM", `npx relaymq ended with ${JSON.stringify(npx)} on SIGTERM, want exit 0 or SIGTERM`);
  const gone = await stopped(b.url);
  check(gone, `the broker stopped serving after SIGTERM to npx${gone ? "" : `. Processes before the signal:\n${tree}`}`);

  // SIGTERM to the installed command itself, as a process manager would send
  // it: that is all our code, so it must exit 0.
  const d = await broker(0, [join(app, "node_modules/.bin/relaymq")]);
  const direct = await d.stop();
  check(direct.code === 0, `node_modules/.bin/relaymq ended with ${JSON.stringify(direct)} on SIGTERM, want exit 0`);
  check(await stopped(d.url), "the broker stopped serving after SIGTERM to node_modules/.bin/relaymq");
}

/** Waits up to 10s for nothing to answer at url any more. */
async function stopped(url) {
  const end = Date.now() + 10_000;
  while (Date.now() < end) {
    const up = await fetch(`${url}/healthz`, { signal: AbortSignal.timeout(1000) }).then(() => true, () => false);
    if (!up) return true;
    await new Promise((r) => setTimeout(r, 200));
  }
  return false;
}

/** pid's process and its descendants, as ps shows them, for failure messages. */
function processTree(pid) {
  const r = spawnSync("ps", ["-A", "-o", "pid=,ppid=,command="], { encoding: "utf8" });
  const rows = r.stdout.split("\n").map((l) => l.trim().match(/^(\d+)\s+(\d+)\s+(.*)$/)).filter(Boolean);
  const keep = new Set([String(pid)]);
  for (let grew = true; grew; ) {
    grew = false;
    for (const [, p, pp] of rows) if (keep.has(pp) && !keep.has(p)) (keep.add(p), (grew = true));
  }
  return rows.filter(([, p]) => keep.has(p)).map(([, p, pp, cmd]) => `  ${p} (parent ${pp}) ${cmd}`).join("\n");
}

async function workerAndProducer() {
  const b = await broker(7171);
  const env = { ...process.env, RELAYMQ_URL: b.url };
  const worker = spawn(process.execPath, ["worker.ts"], { cwd: app, env, stdio: ["ignore", "pipe", "pipe"] });
  let out = "";
  worker.stdout.on("data", (d) => (out += d));
  worker.stderr.on("data", (d) => (out += d));
  try {
    sh(process.execPath, ["producer.ts", "10"], { cwd: app, env });
    const end = Date.now() + 30_000;
    for (;;) {
      const q = await (await fetch(`${b.url}/v1/queues/emails`)).json();
      if (q.stats.acked + q.stats.dead === 10) break;
      if (Date.now() > end) throw new Error(`the worker had not finished 10 emails after 30s: ${JSON.stringify(q.stats)}\n${out}`);
      await new Promise((r) => setTimeout(r, 200));
    }
    check(/sent welcome to user\d+@example\.com/.test(out), "the worker logged sending emails");
  } finally {
    worker.kill("SIGINT");
    await new Promise((r) => worker.once("exit", r));
    await b.stop();
  }
}

/** Starts `npx relaymq` (or another command) in the app on a port (default: any free one). */
async function broker(port = 0, [cmd, ...pre] = ["npx", "relaymq"]) {
  const p = spawn(cmd, [...pre, "--addr", `127.0.0.1:${port}`, "--data-dir", "memory"], { cwd: app, stdio: ["ignore", "ignore", "pipe"] });
  let log = "";
  const url = await new Promise((ok, no) => {
    const t = setTimeout(() => no(new Error(`npx relaymq did not start within 15s:\n${log}`)), 15_000);
    p.stderr.on("data", (d) => {
      log += d;
      const m = /msg="relaymq listening".* url=(\S+)/.exec(log);
      if (m) {
        clearTimeout(t);
        ok(m[1]);
      }
    });
    p.once("exit", (code) => no(new Error(`npx relaymq exited (${code}) before it was ready:\n${log}`)));
  });
  return {
    url,
    pid: p.pid,
    stop: () =>
      new Promise((done) => {
        p.removeAllListeners("exit");
        p.once("exit", (code, signal) => done({ code, signal }));
        p.kill("SIGTERM");
      }),
  };
}

// --- helpers ---------------------------------------------------------------

function sh(cmd, args, opts) {
  try {
    return execFileSync(cmd, args, { encoding: "utf8", stdio: ["ignore", "pipe", "pipe"], ...opts });
  } catch (e) {
    throw new Error(`${cmd} ${args.join(" ")} failed:\n${e.stdout ?? ""}${e.stderr ?? ""}`);
  }
}
function check(ok, what) {
  if (!ok) throw new Error(what);
  console.log(`   ✓ ${what}`);
}
function step(s) {
  console.log(`\n» ${s}`);
}
function fail(msg) {
  console.error(`smoke: ${msg}`);
  process.exit(1);
}
