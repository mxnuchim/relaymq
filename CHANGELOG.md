# Changelog

Versions of the `relaymq` npm package, and of the broker binary it carries.

## 0.1.1 · 2026-12-12

- Fixed on Linux: stopping `npx relaymq` (or `npm run` of a script that runs
  `relaymq`) with SIGTERM left the broker running. npm runs commands under
  `sh -c`, and on Linux that shell (dash) dies of the signal without passing
  it on. Run by npm, the `relaymq` command now stops the broker gracefully
  when the process that ran it goes away. Pressing Ctrl-C in a terminal was
  never affected.
- The error for a missing broker binary now names the usual cause. npm skips
  an optional dependency it cannot fetch, without an error: after
  `--omit=optional`, or when the release is only minutes old. The error also
  gives the fix for npx's cache (`npm cache npx rm`). The old message suggested
  only `--omit=optional`.
- The first release made by the release workflow: staged by GitHub Actions
  through trusted publishing, and made public with a 2FA approval.

## 0.1.0 · 2026-12-12

The first release.

- `npx relaymq` starts the broker and its UI, on macOS, Linux and Windows, on
  arm64 or x64.
- `new RelayMQ()`: publish, consume (automatic lease extension; return acks,
  throw retries), queues, dead letters, requeue, and deletion.
- `startBroker()` from `relaymq/broker` starts a throwaway in-memory broker for
  tests and scripts.
