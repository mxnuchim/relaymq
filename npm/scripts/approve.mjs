#!/usr/bin/env node
// Makes a staged release public: approves, with your 2FA, the seven packages
// the release workflow staged for one version.
//
//   node npm/scripts/approve.mjs 0.1.1             approve them
//   node npm/scripts/approve.mjs 0.1.1 --dry-run   only show what is staged
//
// The order is the one publish.mjs keeps: the six platform packages first,
// then, once each of them can be downloaded, relaymq. Approved the other way
// round, an install in between would get a relaymq with no broker.
//
// Needs `npm login` on this machine. npm asks for 2FA on each approval; its
// browser page offers to skip 2FA for the next five minutes, which covers all
// seven. Safe to run again: packages already public are skipped.
import { spawnSync } from "node:child_process";
import { PLATFORM_PACKAGES, downloadable, published } from "./registry.mjs";

const version = process.argv[2];
const dryRun = process.argv.includes("--dry-run");
if (!version || version.startsWith("-")) fail("usage: node npm/scripts/approve.mjs <version> [--dry-run]");

const order = [...PLATFORM_PACKAGES, "relaymq"];

// Find every stage id first, so a missing one stops us before anything is approved.
const plan = [];
for (const name of order) {
  if (isPublic(name)) {
    plan.push({ name, id: null });
    continue;
  }
  plan.push({ name, id: stageId(name) });
}

console.log(`${dryRun ? "Dry run: " : ""}approving relaymq ${version}\n`);
for (const { name, id } of plan) console.log(`  ${name.padEnd(24)} ${id ? `staged as ${id}` : "already public"}`);
if (dryRun) {
  console.log("\nDry run: nothing was approved.");
  process.exit(0);
}

for (const { name, id } of plan) {
  if (!id) continue;
  if (name === "relaymq") for (const p of PLATFORM_PACKAGES) await wait(p);
  console.log(`\n» npm stage approve ${id}  (${name}@${version})`);
  const r = spawnSync("npm", ["stage", "approve", id], { stdio: "inherit" });
  if (r.status !== 0) fail(`approving ${name}@${version} failed (exit ${r.status}). Run this again: approved packages are skipped.`);
}
await wait("relaymq");

// --prefer-online: this script asked npm about relaymq before approving it,
// and npm keeps that answer, without this version, for up to 5 minutes. A
// plain npx in that time fails with "No matching version found" (ETARGET).
console.log(`\nrelaymq ${version} is public. Try it, from an empty folder: npx --prefer-online relaymq@${version} version`);

// The id of name@version's staged upload. `npm stage list --json` has no
// documented shape, so this accepts any entry that names the version, and an
// id under any of the likely keys; anything else stops with the raw output.
// Seen for 0.1.1 (npm 11.19.1): an array of { id (a UUID), packageName,
// version, tag, createdAt, actor: "GitHub Actions", actorType: "trusted
// automation", access, shasum, status: "validating" }.
function stageId(name) {
  const r = spawnSync("npm", ["stage", "list", name, "--json"], { encoding: "utf8" });
  if (r.status !== 0) fail(`npm stage list ${name} failed:\n${r.stderr}`);
  let list;
  try {
    list = JSON.parse(r.stdout);
  } catch {
    fail(`npm stage list ${name} --json did not print JSON:\n${r.stdout}`);
  }
  const entries = Array.isArray(list) ? list : Object.values(list ?? {}).flat();
  const matches = entries.filter(
    (e) => e && typeof e === "object" && Object.values(e).some((v) => v === version || v === `${name}@${version}`),
  );
  const ids = matches.map((e) => e.id ?? e.stageId ?? e.stage_id ?? e.stagedId).filter((v) => typeof v === "string" || typeof v === "number");
  if (ids.length !== 1) {
    fail(
      `expected one staged ${name}@${version}, found ${ids.length}. What npm stage list said:\n${JSON.stringify(list, null, 2)}\n` +
        `Approve by hand with npm stage approve <id>, platforms first, and record the shape here so this script can read it.`,
    );
  }
  return String(ids[0]);
}
function isPublic(name) {
  try {
    return published(name, version);
  } catch (e) {
    fail(e.message);
  }
}
async function wait(name) {
  try {
    await downloadable(name, version);
  } catch (e) {
    fail(e.message);
  }
}
function fail(msg) {
  console.error(`approve: ${msg}`);
  process.exit(1);
}
