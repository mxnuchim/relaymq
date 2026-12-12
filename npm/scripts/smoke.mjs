#!/usr/bin/env node
// Installs the packed tarballs (npm/scripts/build.mjs) into a fresh copy of
// examples/node, the way a user's `npm install relaymq` would, and checks
// that what they would get works:
//
//   1. `npx relaymq version` runs the native broker for this machine.
//   2. `npx relaymq` starts the broker and its UI, and stops cleanly on SIGTERM.
//   3. The example's TypeScript typechecks against the published types,
//      with NodeNext, bundler and node10 (CommonJS) module resolution.
//   4. `npm run demo` runs: startBroker, publish, consume, retries, dead letters.
//   5. CommonJS code can require() both entry points.
//   6. A worker and a producer in separate processes, against `npx relaymq`.
//
// Nothing is published, and the repository is not touched: it all happens in
// a temporary directory, removed at the end unless KEEP=1.
import { execFileSync, spawn } from "node:child_process";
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
} finally {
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
  const code = await b.stop();
  check(code === 0, `npx relaymq exited ${code} on SIGTERM, want 0`);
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

/** Starts `npx relaymq` in the app on a port (default: any free one). */
async function broker(port = 0) {
  const p = spawn("npx", ["relaymq", "--addr", `127.0.0.1:${port}`, "--data-dir", "memory"], { cwd: app, stdio: ["ignore", "ignore", "pipe"] });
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
    stop: () =>
      new Promise((done) => {
        p.removeAllListeners("exit");
        p.once("exit", (code) => done(code));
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
