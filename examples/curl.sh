#!/usr/bin/env bash
#
# examples/curl.sh — the whole RelayMQ flow against a live broker.
#
# Start the broker first:
#     go build -o relaymq ./cmd/relaymq && ./relaymq
#
# Then run this:
#     ./examples/curl.sh [base-url]
#
# It walks the happy path, then the failure paths that make a broker worth
# having: redelivery after a nack, a refused late ack, dead-lettering, and a
# requeue.

set -euo pipefail

BASE="${1:-http://localhost:7070}"
QUEUE="demo-$$" # unique per run, so repeated runs start clean

# --- tiny helpers ----------------------------------------------------------

bold() { printf '\033[1m%s\033[0m\n' "$*"; }
step() { printf '\n\033[1;33m▸ %s\033[0m\n' "$*"; }
note() { printf '  \033[2m%s\033[0m\n' "$*"; }

# req METHOD PATH [BODY] — prints the response body, fails on a 5xx.
req() {
  local method="$1" path="$2" body="${3:-}"
  local out status
  if [ -n "$body" ]; then
    out=$(curl -sS -w $'\n%{http_code}' -X "$method" "$BASE$path" -d "$body")
  else
    out=$(curl -sS -w $'\n%{http_code}' -X "$method" "$BASE$path")
  fi
  status=$(printf '%s' "$out" | tail -n1)
  printf '%s' "$out" | sed '$d'
  printf '  \033[2m[%s %s → %s]\033[0m\n' "$method" "$path" "$status" >&2
  case "$status" in
    5*) echo "unexpected server error" >&2; return 1 ;;
  esac
}

# json FIELD — pulls a top-level field out of a JSON object without jq.
json() { sed -n "s/.*\"$1\":\([0-9]*\).*/\1/p"; }

# --- 0. is the broker up? --------------------------------------------------

if ! curl -sS -f "$BASE/healthz" >/dev/null 2>&1; then
  cat >&2 <<MSG
Cannot reach a broker at $BASE.

Start one first:
    go build -o relaymq ./cmd/relaymq && ./relaymq

Then run this script again.
MSG
  exit 1
fi

bold "RelayMQ demo against $BASE (queue: $QUEUE)"

step "Health"
req GET /healthz

# --- 1. a queue tuned for a quick demo -------------------------------------

step "Create the queue"
note "Short lease and tiny backoff so this script does not sit and wait."
note "max_attempts 2 means the second failure dead-letters the message."
req PUT "/v1/queues/$QUEUE" \
  '{"lease_ms":1000,"max_attempts":2,"backoff_base_ms":200,"backoff_max_ms":200}'

# --- 2. the happy path -----------------------------------------------------

step "Publish a job"
note "The queue would have been created by this publish alone."
FIRST=$(req POST "/v1/queues/$QUEUE/messages" '{"body":{"to":"ada@example.com"}}' | json id)

step "Receive it (long poll, 5s)"
note "Returns as soon as something is available."
req POST "/v1/queues/$QUEUE/receive?consumer=worker-1&wait=5s"

step "Heartbeat: this job is taking a while"
note "extend pushes the lease out by another full lease timeout."
req POST "/v1/queues/$QUEUE/messages/$FIRST/extend" '{"consumer":"worker-1"}'

step "Ack it"
req POST "/v1/queues/$QUEUE/messages/$FIRST/ack" '{"consumer":"worker-1"}'

# --- 3. redelivery after a failure -----------------------------------------

step "Publish a job that will fail"
SECOND=$(req POST "/v1/queues/$QUEUE/messages" '{"body":{"task":"flaky"}}' | json id)

step "Receive and nack it"
req POST "/v1/queues/$QUEUE/receive?consumer=worker-1&wait=5s" >/dev/null
req POST "/v1/queues/$QUEUE/messages/$SECOND/nack" '{"consumer":"worker-1"}'

step "It is now delayed, waiting out its retry backoff"
req GET "/v1/queues/$QUEUE"

step "After the backoff it comes back — note attempt 2"
req POST "/v1/queues/$QUEUE/receive?consumer=worker-2&wait=5s"

step "Second failure, and max_attempts is 2: this dead-letters it"
req POST "/v1/queues/$QUEUE/messages/$SECOND/nack" '{"consumer":"worker-2"}'

step "The dead-letter listing says why it died"
note "Bodies are opt-in: a listing is built by the goroutine that owns the queue."
req GET "/v1/queues/$QUEUE/dead?include_bodies=true"

step "Requeue it with a fresh attempt count"
req POST "/v1/queues/$QUEUE/dead/$SECOND/requeue"
REVIVED=$(req POST "/v1/queues/$QUEUE/receive?consumer=worker-3&wait=5s" | json id)

step "This time the work succeeds, and worker-3 acks the revived message"
note "Acking it here also keeps the next demo honest: an unacked lease would"
note "lapse too, and race the abandoned message for the next consumer."
req POST "/v1/queues/$QUEUE/messages/$REVIVED/ack" '{"consumer":"worker-3"}'

# --- 4. a lease that expires instead of being acked ------------------------

step "Abandon a message: receive it and never ack"
note "This is what a crashed worker looks like to the broker: silence."
THIRD=$(req POST "/v1/queues/$QUEUE/messages" '{"body":{"task":"abandoned"}}' | json id)
req POST "/v1/queues/$QUEUE/receive?consumer=ghost&wait=5s" >/dev/null

step "The lease lapses and the message is handed to someone else"
note "No ack and no nack, so the deadline passing is the only evidence."
note "The long poll below parks until the broker reclaims and re-offers it."
req POST "/v1/queues/$QUEUE/receive?consumer=worker-4&wait=10s"

step "Now the original consumer finishes and acks: refused with 409 wrong_consumer"
note "This is the rule that stops two workers both marking one job done —"
note "worker-4 is still working on it, so ghost must not be able to close it."
req POST "/v1/queues/$QUEUE/messages/$THIRD/ack" '{"consumer":"ghost"}'

step "worker-4, which actually holds the lease, can still ack it"
req POST "/v1/queues/$QUEUE/messages/$THIRD/ack" '{"consumer":"worker-4"}'

# --- 5. idempotent publishing ---------------------------------------------

step "Publish with a dedupe key"
req POST "/v1/queues/$QUEUE/messages" '{"body":{"order":7},"dedupe_key":"order-7"}'

step "The same key again: nothing is enqueued, the original id comes back"
note "This is how a producer retrying a failed request avoids a duplicate job."
req POST "/v1/queues/$QUEUE/messages" '{"body":{"order":7},"dedupe_key":"order-7"}'

step "Publish a job for later"
req POST "/v1/queues/$QUEUE/messages" '{"body":{"task":"scheduled"},"delay_ms":60000}'

# --- 6. where everything ended up ------------------------------------------

step "Final state of the queue"
req GET "/v1/queues/$QUEUE"

step "All queues"
req GET /v1/queues

printf '\n'
bold "Done. Queue $QUEUE is left in place so you can poke at it."
