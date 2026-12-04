import { execFileSync } from "node:child_process";
import { mkdtempSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

export default function globalSetup(): void {
  const repo = fileURLToPath(new URL("../..", import.meta.url));
  const dir = mkdtempSync(join(tmpdir(), "relaymq-e2e-"));
  const bin = join(dir, "relaymq");
  const loadgen = join(dir, "loadgen");
  execFileSync("go", ["build", "-o", bin, "./cmd/relaymq"], { cwd: repo, stdio: "inherit" });
  execFileSync("go", ["build", "-o", loadgen, "./tools/loadgen"], { cwd: repo, stdio: "inherit" });
  process.env.RELAYMQ_BIN = bin;
  process.env.RELAYMQ_LOADGEN = loadgen;
}
