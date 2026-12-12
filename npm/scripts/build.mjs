#!/usr/bin/env node
// Builds everything npm needs into npm/dist:
//
//   npm/dist/platforms/<platform>/   one package per platform, holding the broker binary
//   npm/dist/tarballs/*.tgz          `npm pack` of each, and of npm/relaymq
//
// The tarballs are exactly what `npm publish` would upload, so installing them
// into a fresh project (npm/scripts/smoke.mjs) tests what users would get.
//
//   node npm/scripts/build.mjs           every platform
//   node npm/scripts/build.mjs --host    this machine's only (quicker, for local testing)
//
// Needs Go and Node, nothing else. Go cross-compiles without a toolchain per
// platform because the broker uses no cgo (CGO_ENABLED=0): the binaries are
// static, so the Linux ones also run on Alpine/musl.
import { execFileSync } from "node:child_process";
import { chmodSync, cpSync, existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";

const repo = resolve(import.meta.dirname, "../..");
const pkgDir = join(repo, "npm/relaymq");
const out = join(repo, "npm/dist");
const pkg = JSON.parse(readFileSync(join(pkgDir, "package.json"), "utf8"));
const version = pkg.version;

// npm names platforms after process.platform and process.arch; Go after
// GOOS and GOARCH. This is the one place the two are matched up.
const TARGETS = [
  { name: "darwin-arm64", goos: "darwin", goarch: "arm64", os: "darwin", cpu: "arm64", label: "macOS on Apple silicon" },
  { name: "darwin-x64", goos: "darwin", goarch: "amd64", os: "darwin", cpu: "x64", label: "macOS on Intel" },
  { name: "linux-arm64", goos: "linux", goarch: "arm64", os: "linux", cpu: "arm64", label: "Linux on arm64" },
  { name: "linux-x64", goos: "linux", goarch: "amd64", os: "linux", cpu: "x64", label: "Linux on x64" },
  { name: "win32-arm64", goos: "windows", goarch: "arm64", os: "win32", cpu: "arm64", label: "Windows on arm64" },
  { name: "win32-x64", goos: "windows", goarch: "amd64", os: "win32", cpu: "x64", label: "Windows on x64" },
];

const hostOnly = process.argv.includes("--host");
const host = `${process.platform}-${process.arch}`;
const targets = hostOnly ? TARGETS.filter((t) => t.name === host) : TARGETS;
if (targets.length === 0) fail(`no prebuilt target for this machine (${host})`);

// The relaymq package must list exactly these platform packages, at its own version.
const wanted = Object.fromEntries(TARGETS.map((t) => [`@relaymq/${t.name}`, version]));
if (JSON.stringify(sorted(pkg.optionalDependencies ?? {})) !== JSON.stringify(sorted(wanted))) {
  fail(`npm/relaymq/package.json optionalDependencies must be exactly:\n${JSON.stringify(sorted(wanted), null, 2)}`);
}

rmSync(out, { recursive: true, force: true });
mkdirSync(join(out, "tarballs"), { recursive: true });

for (const t of targets) {
  const dir = join(out, "platforms", t.name);
  const exe = t.goos === "windows" ? "relaymq.exe" : "relaymq";
  const bin = join(dir, "bin", exe);
  mkdirSync(join(dir, "bin"), { recursive: true });
  step(`go build ${t.goos}/${t.goarch}`);
  execFileSync("go", ["build", "-trimpath", "-ldflags", `-s -w -X main.version=${version}`, "-o", bin, "./cmd/relaymq"], {
    cwd: repo,
    stdio: "inherit",
    env: { ...process.env, GOOS: t.goos, GOARCH: t.goarch, CGO_ENABLED: "0" },
  });
  chmodSync(bin, 0o755);
  const manifest = {
    name: `@relaymq/${t.name}`,
    version,
    description: `The RelayMQ broker for ${t.label}. Installed by the relaymq package; not meant to be used on its own.`,
    ...(pkg.private ? { private: true } : {}),
    ...(pkg.license ? { license: pkg.license } : {}),
    repository: pkg.repository,
    homepage: pkg.homepage,
    os: [t.os],
    cpu: [t.cpu],
    files: ["bin"],
    // Yarn PnP: unpack it, so the binary is a real file that can be executed.
    preferUnplugged: true,
  };
  writeFileSync(join(dir, "package.json"), JSON.stringify(manifest, null, 2) + "\n");
  writeFileSync(
    join(dir, "README.md"),
    `# @relaymq/${t.name}\n\nThe [RelayMQ](https://github.com/mxnuchim/relaymq) broker binary for ${t.label}.\n\n` +
      "Install [`relaymq`](https://www.npmjs.com/package/relaymq) instead: it pulls in the right one of these for your machine.\n",
  );
  if (existsSync(join(repo, "LICENSE"))) cpSync(join(repo, "LICENSE"), join(dir, "LICENSE"));
}

step("tsc (the relaymq package)");
execFileSync("npm", ["run", "build"], { cwd: pkgDir, stdio: "inherit" });
if (existsSync(join(repo, "LICENSE"))) cpSync(join(repo, "LICENSE"), join(pkgDir, "LICENSE"));

step("npm pack");
const rows = [];
for (const dir of [pkgDir, ...targets.map((t) => join(out, "platforms", t.name))]) {
  const [info] = JSON.parse(execFileSync("npm", ["pack", dir, "--pack-destination", join(out, "tarballs"), "--json"], { cwd: repo, encoding: "utf8" }));
  rows.push({ name: info.name, file: info.filename, packed: info.size, unpacked: info.unpackedSize });
}

console.log(`\nrelaymq ${version}${hostOnly ? ` (host only: ${host})` : ""}`);
for (const r of rows) console.log(`  ${r.name.padEnd(24)} ${kb(r.packed).padStart(9)} packed  ${kb(r.unpacked).padStart(9)} unpacked  ${r.file}`);
console.log(`\nTarballs in ${join(out, "tarballs")}`);

function sorted(o) {
  return Object.fromEntries(Object.entries(o).sort(([a], [b]) => a.localeCompare(b)));
}
function kb(n) {
  return n > 1024 * 1024 ? `${(n / 1024 / 1024).toFixed(1)} MB` : `${(n / 1024).toFixed(1)} KB`;
}
function step(s) {
  console.log(`\n» ${s}`);
}
function fail(msg) {
  console.error(`build: ${msg}`);
  process.exit(1);
}
