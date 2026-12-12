#!/usr/bin/env bash
# Builds the image and uses it the way a user would:
#
#   1. `docker run … version` reports the version it was built with.
#   2. It starts, Docker reports it healthy (`relaymq healthcheck`), and it
#      serves the API and the UI on the published port.
#   3. A message published to it survives `docker stop` (a graceful SIGTERM,
#      exit code 0) and a start of a new container on the same volume.
#
#   tools/docker/smoke.sh            (needs Docker; make docker-smoke)
#
# Everything it creates is named relaymq-smoke-<pid> and removed at the end.
set -euo pipefail
cd "$(dirname "$0")/../.."

image=${IMAGE:-relaymq:smoke}
id=relaymq-smoke-$$
port=${PORT:-17070}
url=http://127.0.0.1:$port

cleanup() {
  docker rm -f "$id" "$id-2" >/dev/null 2>&1 || true
  docker volume rm "$id" >/dev/null 2>&1 || true
}
trap cleanup EXIT
step() { printf '\n» %s\n' "$*"; }
ok() { printf '   ✓ %s\n' "$*"; }
fail() {
  printf '\nsmoke: %s\n' "$*" >&2
  for c in "$id" "$id-2"; do docker logs "$c" 2>&1 | tail -20 | sed "s/^/  [$c] /" >&2 || true; done
  if [ -n "${GITHUB_ACTIONS:-}" ]; then echo "::error title=docker smoke test::$*"; fi
  exit 1
}
# Waits up to 60s for Docker to report the container healthy.
healthy() {
  for _ in $(seq 1 120); do
    case "$(docker inspect -f '{{.State.Health.Status}}' "$1")" in
      healthy) return 0 ;;
      unhealthy) fail "$1 was reported unhealthy" ;;
    esac
    sleep 0.5
  done
  fail "$1 was not healthy after 60s"
}

step "docker build"
if [ -z "${IMAGE:-}" ]; then docker build -t "$image" --build-arg VERSION=smoke .; fi
size=$(docker image inspect -f '{{.Size}}' "$image")
echo "   image: $image, $((size / 1024 / 1024)) MB"

step "1. version"
v=$(docker run --rm "$image" version)
want=${WANT_VERSION:-smoke}
[ "$v" = "relaymq $want" ] || fail "docker run $image version printed \"$v\", want \"relaymq $want\""
ok "docker run $image version → $v"

step "2. it starts, is healthy, and serves the API and the UI"
docker volume create "$id" >/dev/null
docker run -d --name "$id" -p "127.0.0.1:$port:7070" -v "$id:/data" "$image" >/dev/null
healthy "$id"
ok "Docker reports it healthy"
curl -fsS "$url/healthz" | grep -q '"ok"' || fail "GET /healthz did not say ok"
ok "GET /healthz says ok"
ctype=$(curl -fsS -o /dev/null -w '%{content_type}' "$url/")
case "$ctype" in text/html*) ok "GET / serves the UI" ;; *) fail "GET / answered $ctype, want text/html" ;; esac

step "3. a message survives docker stop and a new container on the same volume"
curl -fsS -X POST "$url/v1/queues/smoke/messages" -H 'content-type: application/json' -d '{"body":{"hello":"docker"}}' >/dev/null \
  || fail "publishing failed"
docker stop -t 20 "$id" >/dev/null
code=$(docker inspect -f '{{.State.ExitCode}}' "$id")
[ "$code" = 0 ] || fail "docker stop: the broker exited $code, want 0"
docker logs "$id" 2>&1 | grep -q "relaymq stopped" || fail "the broker did not log a clean stop"
ok "docker stop: a graceful stop, exit code 0"
docker run -d --name "$id-2" -p "127.0.0.1:$port:7070" -v "$id:/data" "$image" >/dev/null
healthy "$id-2"
ready=$(curl -fsS "$url/v1/queues/smoke" | sed -n 's/.*"ready":\([0-9]*\).*/\1/p')
[ "$ready" = 1 ] || fail "after the restart the queue has ready=$ready, want 1"
ok "the message is still there after a new container started on the volume"

printf '\nsmoke: the image %s works.\n' "$image"
