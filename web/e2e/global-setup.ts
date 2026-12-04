import { execFileSync } from "node:child_process";
import { appendFileSync, mkdirSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

/**
 * Builds the broker and loadgen once for the whole run, into a stable path
 * (web/.stale-check/e2e, ignored by git).
 *
 * Each step's wall time is appended to .stale-check/e2e/setup.log. That log is
 * how a run that "hung" for 19 minutes turned out to be a laptop asleep on
 * battery: the build itself takes about a second (LEARNINGS 2026-12-04).
 */
export default function globalSetup(): void {
  const repo = fileURLToPath(new URL("../..", import.meta.url));
  const dir = join(repo, "web", ".stale-check", "e2e");
  mkdirSync(dir, { recursive: true });
  const bin = join(dir, "relaymq");
  const loadgen = join(dir, "loadgen");
  const step = (name: string, fn: () => void) => {
    const t0 = Date.now();
    fn();
    const line = `${new Date().toISOString()} ${name}: ${((Date.now() - t0) / 1000).toFixed(2)}s`;
    appendFileSync(join(dir, "setup.log"), line + "\n");
    if (Date.now() - t0 > 30_000) console.warn(`global-setup: ${line} (was the machine asleep? see pmset -g log)`);
  };
  step("build relaymq", () => execFileSync("go", ["build", "-o", bin, "./cmd/relaymq"], { cwd: repo, stdio: "inherit" }));
  step("build loadgen", () => execFileSync("go", ["build", "-o", loadgen, "./tools/loadgen"], { cwd: repo, stdio: "inherit" }));
  process.env.RELAYMQ_BIN = bin;
  process.env.RELAYMQ_LOADGEN = loadgen;
}
