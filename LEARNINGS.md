# LEARNINGS.md — see journal/LEARNINGS.md

RelayMQ keeps its work log in **`journal/`**, not at the repository root (see
CLAUDE.md, "The journal"). This file is a pointer so root-level tooling finds
its way there; it is intentionally not a second copy.

- Canonical file: [journal/LEARNINGS.md](journal/LEARNINGS.md)
- Siblings: [journal/EXECUTION.md](journal/EXECUTION.md), [journal/LEARNINGS.md](journal/LEARNINGS.md), [journal/INTERFACE.md](journal/INTERFACE.md)

## 2026-11-05 19:05 WAT
M0 (Go module + CLI skeleton) and the M1a scaffolding (internal/queue types,
signatures and 28 failing tests) were logged in `journal/LEARNINGS.md` on this date.

## 2026-12-07 09:42 WAT
m6.6 added five learnings to `journal/LEARNINGS.md` (2026-12-07 09:34): menus closing on scroll, popover UA styles, teardown "Failed to fetch", fake timers and multi-round-trip calls, expected 404s logged as console errors. Nothing new so far in m6.7.

## 2026-12-07 09:58 WAT
m6.7 added three learnings to `journal/LEARNINGS.md` (2026-12-07 09:58): aria-labels that break Label in Name, axe measuring contrast mid-fade, and reduced-motion gaps in `@starting-style`, script animations and transitions.

## 2026-12-12 08:48 WAT
Two learnings in `journal/LEARNINGS.md` (2026-12-12 08:48): announce a server only after `net.Listen`, and detect a terminal with the stdlib.

## 2026-12-12 09:06 WAT
Two learnings in `journal/LEARNINGS.md` (2026-12-12 09:06 WAT): deleting a durable directory crash-safely, and a UI check racing the state it reads.

## 2026-12-12 09:44 WAT
Four learnings in `journal/LEARNINGS.md` (2026-12-12 09:44 WAT): `removeAllListeners` breaking a stop() waiter, the double SIGINT behind a launcher, `npx --no` eating flags, and TypeScript 6 refusing `node10` resolution.

## 2026-12-12 09:44 WAT
One more in `journal/LEARNINGS.md` (2026-12-12 09:44 WAT): the repo-wide `bin/` ignore rule hid the npm launcher.

## 2026-12-12 10:02 WAT
One learning in `journal/LEARNINGS.md` (2026-12-12 10:02 WAT): unpublished optional dependencies in package.json make `npm ci` refuse the lockfile.

## 2026-12-12 10:18 WAT
One learning in `journal/LEARNINGS.md` (2026-12-12 10:18 WAT): a new version's metadata appears before its tarball, so an install in between silently skips the optional broker, and npx caches the result.

## 2026-12-12 10:29 WAT
One learning in `journal/LEARNINGS.md` (2026-12-12 10:29 WAT): npm trusted publishers can be limited to `npm stage publish`, and `npm trust` sets them up from the CLI.

## 2026-12-12 10:59 WAT
One learning in `journal/LEARNINGS.md` (2026-12-12 10:59 WAT): on Linux, npm's `sh -c` (dash) dies of a forwarded SIGTERM and orphans the command it ran.

## 2026-12-12 11:57 WAT
One learning in `journal/LEARNINGS.md` (2026-12-12 11:57 WAT): right after approval, `npx relaymq@<new>` can fail with ETARGET from npm's 5-minute metadata cache; the scripts now wait for the install metadata and suggest `--prefer-online`.
