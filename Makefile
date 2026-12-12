# One command per gate. `make gate` is what must pass before every commit.
.PHONY: gate go-gate ui-gate ui-deps ui-build ui-check e2e perf load fixtures build npm-deps npm-gate npm-build npm-smoke docker docker-smoke

gate: go-gate ui-gate npm-gate

# The Go gate (CLAUDE.md): formatted, vetted, race-tested.
go-gate:
	@out="$$(gofmt -l $$(git ls-files '*.go'))"; if [ -n "$$out" ]; then echo "gofmt:"; echo "$$out"; exit 1; fi
	go vet ./...
	go test -race ./...

# Node is needed only to work on the UI, never to build or run RelayMQ.
ui-deps:
	@cd web && if [ ! -d node_modules ] || [ package-lock.json -nt node_modules/.package-lock.json ]; then npm ci; fi

# The UI gate: types, lint, unit tests, the stale-bundle check (which is a
# production build) and the initial-JS budget.
ui-gate: ui-deps
	cd web && npm run typecheck
	cd web && npm run lint
	cd web && npm test
	cd web && ./scripts/check-stale.sh
	cd web && npm run check-bundle

# Rebuild internal/ui/dist from web/. Commit the result.
ui-build: ui-deps
	cd web && npm run build

ui-check: ui-deps
	cd web && ./scripts/check-stale.sh

# Browser tests against the real binary (builds it with the committed bundle).
e2e: ui-deps
	cd web && npx playwright test

# The performance budgets: minutes long, so not part of the gate.
perf: ui-deps
	cd web && RELAYMQ_PERF=1 npx playwright test perf.spec.ts --workers=1

# Drive a running broker hard: make load ARGS="-rate 800 -for 60s"
load:
	go run ./tools/loadgen $(ARGS)

# Re-record web/fixtures from a real broker (tools/fixtures). The reducer
# tests replay these; re-record after any change to the event format.
fixtures:
	go build -o web/.stale-check/relaymq ./cmd/relaymq
	go build -o web/.stale-check/loadgen ./tools/loadgen
	go run ./tools/fixtures -bin web/.stale-check/relaymq -loadgen web/.stale-check/loadgen -out web/fixtures

build:
	go build -o relaymq ./cmd/relaymq

# The npm package (npm/relaymq): the TypeScript client, startBroker() and the
# `relaymq` launcher. Its tests build the Go binary and run against it.
npm-deps:
	@cd npm/relaymq && if [ ! -d node_modules ] || [ package-lock.json -nt node_modules/.package-lock.json ]; then npm ci; fi

npm-gate: npm-deps
	cd npm/relaymq && npm run typecheck
	cd npm/relaymq && npm test

# Cross-compile the six platform packages and pack every tarball into
# npm/dist/tarballs. HOST=1 builds only this machine's platform.
npm-build: npm-deps
	node npm/scripts/build.mjs $(if $(HOST),--host,)

# Install the packed tarballs into a copy of examples/node and use them the
# way a user would (needs npm-build first).
npm-smoke:
	node npm/scripts/smoke.mjs

# The Docker image (Dockerfile): the broker alone, on scratch. Needs Docker.
docker:
	docker build -t relaymq:dev --build-arg VERSION=$$(node -p 'require("./npm/relaymq/package.json").version')-dev .

# Build the image and use it the way a user would: healthy, serves the UI,
# stops gracefully, keeps its data in the volume across containers.
docker-smoke:
	tools/docker/smoke.sh
