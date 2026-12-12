#!/usr/bin/env node
// Sets the version of every npm package at once:
//
//   node npm/scripts/version.mjs 0.1.1
//
// relaymq and its six platform packages always share one version: the one in
// npm/relaymq/package.json (and its lockfile). build.mjs gives it to the
// platform packages, pins them to it in the published relaymq, and stamps the
// broker binary with it (-X main.version), so nothing else needs editing.
import { readFileSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";

const next = process.argv[2];
if (!next || !/^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$/.test(next)) {
  console.error("usage: node npm/scripts/version.mjs <version>   (for example 0.1.1 or 0.2.0-rc.1)");
  process.exit(1);
}

const dir = resolve(import.meta.dirname, "../relaymq");
const pkgFile = join(dir, "package.json");
const lockFile = join(dir, "package-lock.json");
const pkg = JSON.parse(readFileSync(pkgFile, "utf8"));
const lock = JSON.parse(readFileSync(lockFile, "utf8"));
const was = pkg.version;

pkg.version = next;
lock.version = next;
lock.packages[""].version = next;

writeFileSync(pkgFile, JSON.stringify(pkg, null, 2) + "\n");
writeFileSync(lockFile, JSON.stringify(lock, null, 2) + "\n");
console.log(`relaymq ${was} → ${next}. Then: git commit -am "release ${next}" && git tag v${next} && git push origin main v${next}`);
