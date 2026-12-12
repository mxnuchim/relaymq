# EXECUTION.md — see journal/EXECUTION.md

RelayMQ keeps its work log in **`journal/`**, not at the repository root (see
CLAUDE.md, "The journal"). This file is a pointer so root-level tooling finds
its way there; it is intentionally not a second copy.

- Canonical file: [journal/EXECUTION.md](journal/EXECUTION.md)
- Siblings: [journal/EXECUTION.md](journal/EXECUTION.md), [journal/LEARNINGS.md](journal/LEARNINGS.md), [journal/INTERFACE.md](journal/INTERFACE.md)

## 2026-11-05 19:05 WAT
M0 (Go module + CLI skeleton) and the M1a scaffolding (internal/queue types,
signatures and 28 failing tests) were logged in `journal/EXECUTION.md` on this date.

## 2026-12-07 09:42 WAT
m6.6 (failure simulation, commit 9438456) and the first half of m6.7 (performance measured, docs, audits prepared) are logged in `journal/EXECUTION.md` (entries 2026-12-07 09:34 and 09:41).

## 2026-12-07 09:58 WAT
m6.7 closed and milestone 6 complete: see `journal/EXECUTION.md` (2026-12-07 09:58) for the audits, the soak result and the final numbers.

## 2026-12-12 08:48 WAT
Startup banner at a terminal, and "listening" no longer printed before the bind: see `journal/EXECUTION.md` (2026-12-12 08:48).

## 2026-12-12 09:06 WAT
Queues can be deleted (`DELETE /v1/queues/{name}`, `queue_deleted` event), and the simulation panel can remove its sandbox: see `journal/EXECUTION.md` (2026-12-12 09:06 WAT).

## 2026-12-12 09:44 WAT
m7, the npm package (`relaymq`: the broker for six platforms plus a TypeScript client), built, tested and smoke-installed, not published: see `journal/EXECUTION.md` (2026-12-12 09:44 WAT).

## 2026-12-12 09:44 WAT
m7 addendum: `.gitignore` re-includes `npm/relaymq/bin/`, which the bare `bin/` rule had hidden. See `journal/EXECUTION.md` (2026-12-12 09:44 WAT).

## 2026-12-12 10:02 WAT
npm release prep (MIT licence, publish/version scripts, release workflow) and a fix for `npm ci` failing on a fresh clone: see `journal/EXECUTION.md` (2026-12-12 10:02 WAT).

## 2026-12-12 10:18 WAT
relaymq 0.1.0 is on npm. The first npx try missed the broker (registry lag), and publish.mjs now waits for it: see `journal/EXECUTION.md` (2026-12-12 10:18 WAT).

## 2026-12-12 10:29 WAT
Releases now stage from CI and go public only when Manuchim approves with 2FA (`approve.mjs`), matching the trusted publisher he set up: see `journal/EXECUTION.md` (2026-12-12 10:29 WAT).

## 2026-12-12 10:39 WAT
0.1.1 prepared (commit 26f7cbb) and rehearsed from a fresh clone; the tag waits for Manuchim: see `journal/EXECUTION.md` (2026-12-12 10:39 WAT).

## 2026-12-12 10:59 WAT
The v0.1.1 release run failed its Linux smoke test, which uncovered a real bug: on Linux, SIGTERM to `npx relaymq` orphaned the broker. Fixed in the launcher; see `journal/EXECUTION.md` (2026-12-12 10:59 WAT).

## 2026-12-12 11:06 WAT
0.1.1 is staged on npm by the release workflow, and not public; it waits for Manuchim's approval. See `journal/EXECUTION.md` (2026-12-12 11:06 WAT).

## 2026-12-12 11:13 WAT
relaymq 0.1.1 is public: approved by Manuchim, and verified from the registry with provenance. See `journal/EXECUTION.md` (2026-12-12 11:13 WAT).

## 2026-12-12 11:30 WAT
A Docker image (scratch, `relaymq healthcheck`, CI smoke, release to ghcr.io) and payflow, a test project in ~/Documents/payflow with a tested RelayMQ guide: see `journal/EXECUTION.md` (2026-12-12 11:30 WAT).

## 2026-12-12 11:39 WAT
Docker CI is green; payflow can now run entirely in Docker (Compose, guide part C, its own CI); 0.1.2 is prepared and gated, waiting for Manuchim's OK to tag. See `journal/EXECUTION.md` (2026-12-12 11:39 WAT).

## 2026-12-12 11:57 WAT
relaymq 0.1.2 is public (npm and the ghcr.io image). The approve script's "try it" hit ETARGET and is fixed. payflow dropped Docker and passed a full new-computer rehearsal on 0.1.2. See `journal/EXECUTION.md` (2026-12-12 11:57 WAT).

## 2026-12-12 12:07 WAT
payflow without a queue, observed: a bank outage and an API crash, measured; the simulator no longer crashes when a service is down. See `journal/EXECUTION.md` (2026-12-12 12:07 WAT).

## 2026-12-12 12:21 WAT
payflow is one command now (`npm start`), with outages and a crash on demand by curl; every README step and the RelayMQ guide re-run on a fresh clone. See `journal/EXECUTION.md` (2026-12-12 12:21 WAT).
