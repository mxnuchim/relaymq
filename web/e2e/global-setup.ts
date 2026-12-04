import { execFileSync } from "node:child_process";
import { mkdtempSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

export default function globalSetup(): void {
  const repo = fileURLToPath(new URL("../..", import.meta.url));
  const bin = join(mkdtempSync(join(tmpdir(), "relaymq-e2e-")), "relaymq");
  execFileSync("go", ["build", "-o", bin, "./cmd/relaymq"], { cwd: repo, stdio: "inherit" });
  process.env.RELAYMQ_BIN = bin;
}
