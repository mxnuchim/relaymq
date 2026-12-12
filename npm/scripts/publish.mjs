#!/usr/bin/env node
// Publishes the tarballs npm/scripts/build.mjs packed: the six @relaymq/<platform>
// packages first, then relaymq.
//
//   node npm/scripts/publish.mjs --dry-run   check everything, upload nothing
//   node npm/scripts/publish.mjs             publish (npm asks for a 2FA code per package)
//
// The order matters. relaymq lists the platform packages as optionalDependencies,
// and npm skips a missing optional dependency without a word: published the other
// way round, anyone installing in between would get a relaymq with no broker.
//
// A version can never be published twice (npm forbids it, even after an
// unpublish), so this refuses unless the tarballs are a full build of the
// current commit, from a clean working tree. It is safe to run again after a
// failure: versions already on the registry are skipped.
//
// From CI (.github/workflows/release.yml) the same script publishes through
// npm's trusted publishing: no token, and npm attaches provenance itself.
import { execFileSync, spawnSync } from "node:child_process";
import { existsSync, readFileSync } from "node:fs";
import { join, resolve } from "node:path";

const repo = resolve(import.meta.dirname, "../..");
const out = join(repo, "npm/dist");
const pkg = JSON.parse(readFileSync(join(repo, "npm/relaymq/package.json"), "utf8"));
const version = pkg.version;
const dryRun = process.argv.includes("--dry-run");

if (pkg.private) fail('npm/relaymq/package.json still says "private": true');

// 1. The tarballs are a full, clean build of this commit, at this version.
const buildFile = join(out, "build.json");
if (!existsSync(buildFile)) fail("nothing built: run `make npm-build` first");
const build = JSON.parse(readFileSync(buildFile, "utf8"));
const head = git("rev-parse", "HEAD");
if (build.hostOnly) fail("the build is for this machine only (HOST=1); run `make npm-build` without it");
if (build.version !== version) fail(`the build is of ${build.version}, but package.json says ${version}; build again`);
if (build.commit !== head) fail(`the build is of commit ${build.commit.slice(0, 7)}, but HEAD is ${head.slice(0, 7)}; build again`);
if (build.dirty) fail("the build was made with uncommitted changes; commit them and build again");
if (git("status", "--porcelain") !== "") fail("the working tree has uncommitted changes; commit them first");

// 2. All seven tarballs, platforms first. The platforms are the ones the built
// relaymq depends on (build.mjs adds them), so the two cannot disagree.
const built = JSON.parse(readFileSync(join(out, "relaymq/package.json"), "utf8"));
const platforms = Object.keys(built.optionalDependencies ?? {});
if (platforms.length !== 6) fail(`expected six platform packages in the built relaymq, found ${platforms.length}`);
for (const p of platforms) if (built.optionalDependencies[p] !== version) fail(`the built relaymq pins ${p} to ${built.optionalDependencies[p]}, not ${version}`);
const order = [...platforms, pkg.name].map((name) => {
  const file = join(out, "tarballs", `${name.replace(/^@/, "").replace("/", "-")}-${version}.tgz`);
  if (!existsSync(file)) fail(`missing ${file}; run \`make npm-build\``);
  return { name, file };
});

// A prerelease (0.2.0-rc.1) must not become what `npm install relaymq` gets.
const tag = version.includes("-") ? "next" : "latest";

console.log(`${dryRun ? "Dry run: " : ""}publishing relaymq ${version} (commit ${head.slice(0, 7)}, dist-tag ${tag})\n`);
const done = [];
for (const { name, file } of order) {
  // relaymq goes out only once every platform package can be downloaded.
  // The registry lists a new version at once but serves its tarball minutes
  // later, and an install in between silently skips the broker. That happened
  // to 0.1.0, and npx cached the broken install (journal/LEARNINGS.md, 2026-12-12).
  if (name === pkg.name && !dryRun) for (const p of platforms) await downloadable(p);
  if (published(name)) {
    console.log(`» ${name}@${version} is already on the registry; skipping`);
    done.push(`${name}  (already published)`);
    continue;
  }
  console.log(`» npm publish ${name}@${version}`);
  const args = ["publish", file, "--access", "public", "--tag", tag];
  if (dryRun) args.push("--dry-run");
  // stdio is inherited so npm can ask for the 2FA code (or open the browser for it).
  const r = spawnSync("npm", args, { cwd: repo, stdio: "inherit" });
  if (r.status !== 0) {
    fail(`publishing ${name} failed (exit ${r.status}).${done.length ? ` Already done: ${done.join(", ")}.` : ""} Fix it and run this again: published versions are skipped.`);
  }
  done.push(name);
}

if (!dryRun) await downloadable(pkg.name);

console.log(`\n${dryRun ? "Dry run complete: nothing was uploaded." : `Published relaymq ${version}:`}`);
for (const d of done) console.log(`  ${d}`);
if (!dryRun) console.log(`\nTry it: npx relaymq@${version} version`);

// Waits, for up to 15 minutes, until name@version's tarball can be downloaded.
async function downloadable(name) {
  const url = `https://registry.npmjs.org/${name}/-/${name.split("/").pop()}-${version}.tgz`;
  const deadline = Date.now() + 15 * 60_000;
  let said = false;
  for (;;) {
    const res = await fetch(url, { method: "HEAD" }).catch(() => null);
    if (res?.ok) {
      if (said) console.log(`  ${name}@${version} can be downloaded now`);
      return;
    }
    if (Date.now() > deadline) fail(`${name}@${version} still cannot be downloaded (${url}); run this again later: published versions are skipped`);
    if (!said) console.log(`» waiting until ${name}@${version} can be downloaded (the registry is still processing it)`);
    said = true;
    await new Promise((r) => setTimeout(r, 10_000));
  }
}

// Is name@version on the registry? A 404 means no; any other error stops us,
// because guessing wrong would mean publishing out of order.
function published(name) {
  const r = spawnSync("npm", ["view", `${name}@${version}`, "version", "--json"], { cwd: repo, encoding: "utf8" });
  if (r.status === 0) return r.stdout.trim() !== "";
  if (/E404|404 Not Found/.test(r.stderr + r.stdout)) return false;
  fail(`could not ask the registry about ${name}@${version}:\n${r.stderr}`);
}
function git(...args) {
  return execFileSync("git", args, { cwd: repo, encoding: "utf8" }).trim();
}
function fail(msg) {
  console.error(`publish: ${msg}`);
  process.exit(1);
}
