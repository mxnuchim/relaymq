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

// Waits, for up to 15 minutes, until name@version's tarball can be downloaded.
// The registry lists a new version at once but serves its tarball minutes
// later, and an install in between silently skips an optional dependency.
// That happened to 0.1.0 (journal/LEARNINGS.md, 2026-12-12).
export async function downloadable(name, version) {
  const url = `https://registry.npmjs.org/${name}/-/${name.split("/").pop()}-${version}.tgz`;
  const deadline = Date.now() + 15 * 60_000;
  let said = false;
  for (;;) {
    const res = await fetch(url, { method: "HEAD" }).catch(() => null);
    if (res?.ok) {
      if (said) console.log(`  ${name}@${version} can be downloaded now`);
      return;
    }
    if (Date.now() > deadline) throw new Error(`${name}@${version} still cannot be downloaded (${url}); run this again later: published versions are skipped`);
    if (!said) console.log(`» waiting until ${name}@${version} can be downloaded (the registry is still processing it)`);
    said = true;
    await new Promise((r) => setTimeout(r, 10_000));
  }
}
