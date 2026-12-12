// Builds the broker from this repository's source once per test run, and
// points the tests at it with RELAYMQ_BINARY. The tests then exercise the
// package against the real broker, never a fake one.
import { execFileSync } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";

export default function setup(): () => void {
  if (process.env.RELAYMQ_BINARY) return () => {};
  const dir = mkdtempSync(join(tmpdir(), "relaymq-npm-test-"));
  const bin = join(dir, process.platform === "win32" ? "relaymq.exe" : "relaymq");
  const repo = resolve(import.meta.dirname, "../../..");
  execFileSync("go", ["build", "-o", bin, "./cmd/relaymq"], { cwd: repo, stdio: "inherit" });
  process.env.RELAYMQ_BINARY = bin;
  return () => rmSync(dir, { recursive: true, force: true });
}
