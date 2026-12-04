#!/usr/bin/env bash
# Fails when the committed bundle in internal/ui/dist is not what the current
# source builds to. The bundle is committed so `go build` needs no Node
# (DECISIONS "The built bundle is committed and embedded"); this check is the
# price of that choice.
#
# It builds into web/.stale-check/dist (gitignored). Vite empties that
# directory itself on every build, so nothing here deletes anything.
set -euo pipefail
cd "$(dirname "$0")/.."

node scripts/gen-tokens.mjs --check

RELAYMQ_UI_OUT=".stale-check/dist" npx vite build --logLevel error >/dev/null

if ! diff -r .stale-check/dist ../internal/ui/dist >/dev/null; then
  echo "internal/ui/dist is stale: it differs from a fresh build of web/." >&2
  diff -rq .stale-check/dist ../internal/ui/dist >&2 || true
  echo "Run 'make ui-build' and commit the result." >&2
  exit 1
fi
echo "internal/ui/dist matches a fresh build."
