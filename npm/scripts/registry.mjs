// What build.mjs, publish.mjs and approve.mjs share: the platform list and two
// questions for the npm registry.

// npm names platforms after process.platform and process.arch; Go after
// GOOS and GOARCH. This is the one place the two are matched up.
export const TARGETS = [
  { name: "darwin-arm64", goos: "darwin", goarch: "arm64", os: "darwin", cpu: "arm64", label: "macOS on Apple silicon" },
  { name: "darwin-x64", goos: "darwin", goarch: "amd64", os: "darwin", cpu: "x64", label: "macOS on Intel" },
  { name: "linux-arm64", goos: "linux", goarch: "arm64", os: "linux", cpu: "arm64", label: "Linux on arm64" },
  { name: "linux-x64", goos: "linux", goarch: "amd64", os: "linux", cpu: "x64", label: "Linux on x64" },
  { name: "win32-arm64", goos: "windows", goarch: "arm64", os: "win32", cpu: "arm64", label: "Windows on arm64" },
  { name: "win32-x64", goos: "windows", goarch: "amd64", os: "win32", cpu: "x64", label: "Windows on x64" },
];
export const PLATFORM_PACKAGES = TARGETS.map((t) => `@relaymq/${t.name}`);

import { spawnSync } from "node:child_process";

// Is name@version public on the registry? A 404 means no; any other error
// stops, because guessing wrong would mean publishing out of order.
export function published(name, version) {
  const r = spawnSync("npm", ["view", `${name}@${version}`, "version", "--json"], { encoding: "utf8" });
  if (r.status === 0) return r.stdout.trim() !== "";
  if (/E404|404 Not Found/.test(r.stderr + r.stdout)) return false;
  throw new Error(`could not ask the registry about ${name}@${version}:\n${r.stderr}`);
}

// Waits, for up to 15 minutes, until an install can get name@version: the
// metadata npm install reads lists it, and its tarball can be downloaded.
// The registry can serve either late. An install before the tarball is
// served silently skips an optional dependency (0.1.0); one before the
// metadata lists it fails with ETARGET. See journal/LEARNINGS.md, 2026-12-12.
export async function downloadable(name, version) {
  const url = `https://registry.npmjs.org/${name}/-/${name.split("/").pop()}-${version}.tgz`;
  const deadline = Date.now() + 15 * 60_000;
  let said = false;
  for (;;) {
    if ((await installable(name, version)) && (await fetch(url, { method: "HEAD" }).catch(() => null))?.ok) {
      if (said) console.log(`  ${name}@${version} can be downloaded now`);
      return;
    }
    if (Date.now() > deadline) throw new Error(`${name}@${version} still cannot be installed (${url}); run this again later: published versions are skipped`);
    if (!said) console.log(`» waiting until ${name}@${version} can be downloaded (the registry is still processing it)`);
    said = true;
    await new Promise((r) => setTimeout(r, 10_000));
  }
}

// Does the abbreviated metadata, the document npm install fetches (the same
// URL and Accept header), list name@version?
async function installable(name, version) {
  const res = await fetch(`https://registry.npmjs.org/${name.replace("/", "%2f")}`, {
    headers: { accept: "application/vnd.npm.install-v1+json" },
  }).catch(() => null);
  if (!res?.ok) return false;
  const doc = await res.json().catch(() => null);
  return Boolean(doc?.versions?.[version]);
}
