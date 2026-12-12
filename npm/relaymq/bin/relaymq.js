#!/usr/bin/env node
// `npx relaymq [flags]`: runs the native broker for this machine with the
// same arguments, output and exit code. See src/broker.ts for where the
// binary comes from.
import { spawn } from "node:child_process";
import { constants } from "node:os";
import { binaryPath } from "../dist/broker.js";

let bin;
try {
  bin = binaryPath();
} catch (err) {
  console.error(`relaymq: ${err.message}`);
  process.exit(1);
}

const child = spawn(bin, process.argv.slice(2), { stdio: "inherit", windowsHide: false });

// Ctrl-C in a terminal reaches the broker directly, because it is in the same
// process group. Forwarding SIGINT as well would deliver it twice, and the
// broker treats a second interrupt as "stop now, skip the graceful shutdown".
// So SIGINT is only kept from killing this launcher early. SIGTERM and SIGHUP
// usually target this process alone (kill <pid>, a process manager), so they
// are passed on.
process.on("SIGINT", () => {});
for (const sig of ["SIGTERM", "SIGHUP"]) {
  process.on(sig, () => {
    if (child.exitCode === null) child.kill(sig);
  });
}

child.on("error", (err) => {
  console.error(`relaymq: could not run ${bin}: ${err.message}`);
  process.exit(1);
});
child.on("exit", (code, signal) => {
  // A broker ended by a signal exits like a shell reports it: 128 + its number.
  process.exit(code ?? 128 + (constants.signals[signal] ?? 0));
});
